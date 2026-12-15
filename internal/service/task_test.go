package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/rpc/grpcpool"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"google.golang.org/grpc"
)

func TestHTTPHandlerAcceptsSuccessful2xxResponses(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusCreated, http.StatusNoContent} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			defer server.Close()
			_, err := (&HTTPHandler{}).Run(models.Task{Command: server.URL, HttpMethod: models.TaskHTTPMethodGet}, 1)
			if err != nil {
				t.Fatalf("successful response %d reported as failure: %v", status, err)
			}
		})
	}
}

func TestHTTPHandlerPostPreservesQuestionMarksInBody(t *testing.T) {
	const body = "redirect=https://example.test/next?mode=view&enabled=true"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.RawQuery != "" {
			t.Errorf("want POST with no URL query, got %s %s", r.Method, r.URL)
		}
		got, err := io.ReadAll(r.Body)
		if err != nil || string(got) != body {
			t.Errorf("received body %q, want %q (err=%v)", got, body, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	if _, err := (&HTTPHandler{}).Run(models.Task{Command: server.URL + "?" + body, HttpMethod: models.TaskHttpMethodPost, Timeout: 3}, 1); err != nil {
		t.Fatal(err)
	}
}

func TestRPCHandlerRejectsEmptyHostList(t *testing.T) {
	if _, err := (&RPCHandler{}).Run(models.Task{}, 1); err == nil {
		t.Fatal("Shell execution without any target node must not report success")
	}
}

func TestTaskLogHostnamePreservesExactFit(t *testing.T) {
	hosts := []models.TaskHostDetail{
		{Alias: strings.Repeat("机", 32), Name: strings.Repeat("a", 64)},
		{Alias: "second", Name: strings.Repeat("b", 12)},
	}
	want := hosts[0].Alias + " - " + hosts[0].Name + "<br>" + hosts[1].Alias + " - " + hosts[1].Name + "<br>"
	if got := taskLogHostname(hosts); got != want {
		t.Errorf("hostname summary = %q, want %q", got, want)
	}
}

type panickingHandler struct{}

func (panickingHandler) Run(models.Task, int64) (string, error) {
	panic("test handler failure")
}

func TestExecJobReportsPanicAsFailure(t *testing.T) {
	configureTestLogger(t)
	result := execJobContext(context.Background(), panickingHandler{}, models.Task{}, 1)
	if result.Err == nil || !strings.Contains(result.Result, "test handler failure") {
		t.Fatalf("panic should be reported in the failed task result: %+v", result)
	}
}

func TestInstanceAdmitsOneConcurrentRunPerTask(t *testing.T) {
	var instances Instance
	const contenders = 32
	ready := make(chan struct{})
	claimed := make(chan bool, contenders)
	for range contenders {
		go func() {
			<-ready
			claimed <- instances.tryStart(17)
		}()
	}
	close(ready)
	winners := 0
	for range contenders {
		if <-claimed {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("admitted %d runs for the same task, want 1", winners)
	}
	if !instances.tryStart(18) {
		t.Fatal("a separate task ID should not be blocked")
	}
	instances.done(17)
	if !instances.tryStart(17) {
		t.Fatal("the task should be admitted after release")
	}
}

func TestStopRunCancelsShellWithoutRetry(t *testing.T) {
	configureTestNodes(t)
	node := &testTaskNode{failures: 1, called: make(chan struct{})}
	task := models.Task{Id: 81, Protocol: models.TaskRPC, Hosts: []models.TaskHostDetail{startTestTaskNode(t, node)}, RetryTimes: 1, RetryInterval: 60, Timeout: 5}
	const runID = 82
	ctx, finishRun := registerShellRun(context.Background(), task.Id, runID)
	t.Cleanup(finishRun)
	done := make(chan TaskResult, 1)
	go func() { done <- execJobContext(ctx, testRPCHandler(task.Hosts), task, runID) }()
	select {
	case <-node.called:
	case <-time.After(3 * time.Second):
		t.Fatal("initial attempt did not reach node")
	}
	if ServiceTask.StopRun(task.Id+1, runID) {
		t.Fatal("stop should reject a mismatched task ID")
	}
	if !ServiceTask.StopRun(task.Id, runID) {
		t.Fatal("registered run was not found by task ID and log ID")
	}
	select {
	case result := <-done:
		if result.Err == nil || !strings.Contains(result.Result, "手动停止") || result.RetryTimes != 0 || node.calls() != 1 {
			t.Fatalf("stopped run should fail without another attempt, got %+v, calls=%d", result, node.calls())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stopped run remained in retry wait")
	}
	finishRun()
	if ServiceTask.StopRun(task.Id, runID) {
		t.Fatal("finished run should not remain registered")
	}
}

// retryJob uses Done only when selecting on the retry timer; observing it
// ensures cancellation happens in backoff rather than during the first RPC.
type backoffObservation struct {
	context.Context
	entered chan struct{}
}

func (ctx backoffObservation) Done() <-chan struct{} {
	close(ctx.entered)
	return ctx.Context.Done()
}

func TestRetryJobCancelsDuringBackoff(t *testing.T) {
	configureTestLogger(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	backoff := backoffObservation{Context: ctx, entered: make(chan struct{})}
	done := make(chan TaskResult, 1)
	go func() {
		done <- retryJob(backoff, models.Task{RetryTimes: 1}, func() (string, error) {
			return "", errors.New("synthetic failure")
		})
	}()
	select {
	case <-backoff.entered:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("retry backoff was not entered")
	}
	select {
	case result := <-done:
		if !errors.Is(result.Err, context.Canceled) || result.RetryTimes != 0 {
			t.Fatalf("expected cancellation before any retry, got %+v", result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("retry backoff did not honor cancellation")
	}
}

// These local test nodes only produce synthetic responses; no command runs.
type testTaskNode struct {
	mu       sync.Mutex
	attempts int
	failures int
	called   chan struct{}
}

func (n *testTaskNode) Run(context.Context, *pb.TaskRequest) (*pb.TaskResponse, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.attempts++
	if n.called != nil && n.attempts == 1 {
		close(n.called)
	}
	if n.attempts <= n.failures {
		return &pb.TaskResponse{Error: "synthetic node failure"}, nil
	}
	return &pb.TaskResponse{Output: "synthetic success"}, nil
}

func (n *testTaskNode) calls() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.attempts
}

func startTestTaskNode(t *testing.T, node *testTaskNode) models.TaskHostDetail {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	pb.RegisterTaskServer(server, node)
	go server.Serve(lis)
	t.Cleanup(func() {
		grpcpool.Pool.Release(lis.Addr().String())
		server.Stop()
	})
	addr := lis.Addr().(*net.TCPAddr)
	return models.TaskHostDetail{TaskHost: models.TaskHost{HostId: int16(addr.Port%30000 + 1)}, Name: addr.IP.String(), Port: addr.Port}
}

func testRPCHandler(hosts []models.TaskHostDetail) *RPCHandler {
	return &RPCHandler{lookup: func(id int) (*models.Host, []byte, error) {
		for _, h := range hosts {
			if int(h.HostId) == id {
				return &models.Host{Id: h.HostId, Name: h.Name, Port: h.Port}, make([]byte, 32), nil
			}
		}
		return nil, nil, errors.New("fixture host not found")
	}}
}

func configureTestNodes(t *testing.T) {
	t.Helper()
	configureTestLogger(t)
	previous := app.Setting
	app.Setting = &setting.Setting{}
	t.Cleanup(func() { app.Setting = previous })
}

func configureTestLogger(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	logger.InitLogger()
}

func TestRPCJobRetriesOnlyFailedNodes(t *testing.T) {
	configureTestNodes(t)
	stable, transient := new(testTaskNode), &testTaskNode{failures: 1}
	task := models.Task{
		Protocol:      models.TaskRPC,
		Hosts:         []models.TaskHostDetail{startTestTaskNode(t, stable), startTestTaskNode(t, transient)},
		RetryTimes:    1,
		RetryInterval: 1,
		Timeout:       2,
	}
	result := execJobContext(context.Background(), testRPCHandler(task.Hosts), task, 23)
	if result.Err != nil || result.RetryTimes != 1 || stable.calls() != 1 || transient.calls() != 2 {
		t.Fatalf("got stable calls=%d, transient calls=%d, result=%+v", stable.calls(), transient.calls(), result)
	}
}
