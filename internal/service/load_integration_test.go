package service

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/rpc/auth"
	"github.com/ouqiang/gocron/internal/modules/rpc/grpcpool"
	pb "github.com/ouqiang/gocron/internal/modules/rpc/proto"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type cronLoadFixture struct {
	mu       sync.Mutex
	hits     map[string]int
	active   atomic.Int32
	peak     atomic.Int32
	canceled atomic.Int32
	verifier *auth.CommandVerifier
}

func (f *cronLoadFixture) record(name string) (int, func()) {
	active := f.active.Add(1)
	for value := f.peak.Load(); active > value && !f.peak.CompareAndSwap(value, active); value = f.peak.Load() {
	}
	f.mu.Lock()
	f.hits[name]++
	attempt := f.hits[name]
	f.mu.Unlock()
	return attempt, func() { f.active.Add(-1) }
}

func (f *cronLoadFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	attempt, release := f.record(name)
	defer release()
	switch {
	case strings.HasPrefix(name, "timeout-"):
		select {
		case <-r.Context().Done():
			f.canceled.Add(1)
		case <-time.After(5 * time.Second):
			http.Error(w, "fixture fallback, expected client cancellation", http.StatusGatewayTimeout)
		}
		return
	case strings.HasPrefix(name, "error-"), strings.HasPrefix(name, "retry-") && attempt == 1:
		http.Error(w, "fixture failure "+name, http.StatusServiceUnavailable)
	default:
		// Keep enough attempts in flight to observe real concurrency.
		time.Sleep(125 * time.Millisecond)
		_, _ = fmt.Fprint(w, "fixture success "+name)
	}
}

func (f *cronLoadFixture) Run(ctx context.Context, req *pb.TaskRequest) (*pb.TaskResponse, error) {
	if err := f.verifier.Verify(ctx, req); err != nil {
		return nil, err
	}
	name, ok := strings.CutPrefix(req.GetCommand(), "echo ")
	if !ok || !strings.HasPrefix(name, "rpc-") {
		return nil, status.Error(codes.InvalidArgument, "unexpected fixture command")
	}
	_, release := f.record(name)
	defer release()
	// Do not execute a shell in this fixture. Verify auth above, then return synthetic output.
	time.Sleep(125 * time.Millisecond)
	return &pb.TaskResponse{Output: "fixture success " + name}, nil
}

// TestCronLoad120 is opt-in and accepts only a disposable database. No HTTP
// management login or external task endpoints are used.
func TestCronLoad120(t *testing.T) {
	dsn := os.Getenv("GOCRON_LOAD_TEST_DSN")
	if dsn == "" {
		t.Skip("set GOCRON_LOAD_TEST_DSN to a disposable MySQL or PostgreSQL database")
	}
	driver := os.Getenv("GOCRON_LOAD_TEST_DRIVER")
	if driver == "" {
		driver = "mysql"
	}
	configureTestLogger(t)
	db, err := xorm.NewEngine(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	prefix := fmt.Sprintf("load_%x_", time.Now().UnixNano())
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, prefix))
	db.SetMaxOpenConns(80)
	db.SetMaxIdleConns(70)
	beans := []any{&models.Task{}, &models.TaskLog{}, &models.TaskHost{}, &models.Host{}, &models.NotificationOutbox{}}
	t.Cleanup(func() {
		if err := db.DropTables(beans...); err != nil {
			t.Errorf("drop isolated tables: %v", err)
		}
	})
	if err := db.Sync2(beans...); err != nil {
		t.Fatal(err)
	}
	const parallelism = 64
	const total = 120
	const storageRoot = "synthetic-test-only-node-storage-secret"
	previousDB, previousSetting := models.Db, app.Setting
	models.Db, app.Setting = db, &setting.Setting{ConcurrencyQueue: parallelism, NodeKeyStorageSecret: storageRoot}
	t.Cleanup(func() { models.Db, app.Setting = previousDB, previousSetting })

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lis.Close() })
	host := models.Host{Name: "127.0.0.1", Port: lis.Addr().(*net.TCPAddr).Port, Alias: "load-fixture"}
	key, err := host.CreateWithNodeKey(storageRoot)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := auth.NewCommandVerifier(int64(host.Id), key)
	if err != nil {
		t.Fatal(err)
	}
	// Honor the real verifier's 60s replay-protection quarantine, with room to finish setup.
	fireAt := time.Now().Add(66 * time.Second).Truncate(time.Second)
	spec := fmt.Sprintf("%d %d %d %d %d *", fireAt.Second(), fireAt.Minute(), fireAt.Hour(), fireAt.Day(), fireAt.Month())
	fixture := &cronLoadFixture{hits: map[string]int{}, verifier: verifier}
	httpServer := httptest.NewServer(fixture)
	t.Cleanup(httpServer.Close)
	rpcServer := grpc.NewServer()
	pb.RegisterTaskServer(rpcServer, fixture)
	t.Cleanup(func() { grpcpool.Pool.Release(lis.Addr().String()); rpcServer.Stop() })
	go func() { _ = rpcServer.Serve(lis) }()

	type scenario struct {
		kind     string
		count    int
		status   models.Status
		attempts int
	}
	scenarios := []scenario{
		{"ok", 70, models.Finish, 1},
		{"retry", 15, models.Finish, 2},
		{"error", 15, models.Failure, 1},
		{"timeout", 10, models.Failure, 1},
		{"rpc", 10, models.Finish, 1},
	}
	tasks, expected := make([]models.Task, 0, total), map[int]scenario{}
	for _, s := range scenarios {
		for i := range s.count {
			name := fmt.Sprintf("%s-%02d", s.kind, i)
			task := models.Task{Name: name, Status: models.Enabled, Level: models.TaskLevelParent, Spec: spec,
				Protocol: models.TaskHTTP, HttpMethod: models.TaskHTTPMethodGet, Command: httpServer.URL + "/" + name,
				Timeout: 5, RetryTimes: int8(s.attempts - 1), RetryInterval: 1}
			switch s.kind {
			case "timeout":
				task.Timeout = 1
			case "rpc":
				task.Protocol, task.Command = models.TaskRPC, "echo "+name
			}
			if _, err := db.Insert(&task); err != nil {
				t.Fatal(err)
			}
			if s.kind == "rpc" {
				if err := (&models.TaskHost{}).Add(task.Id, []int{int(host.Id)}); err != nil {
					t.Fatal(err)
				}
			}
			tasks, expected[task.Id] = append(tasks, task), s
		}
	}
	if len(tasks) != total || len(expected) != total {
		t.Fatalf("loaded %d tasks (%d distinct IDs), want %d", len(tasks), len(expected), total)
	}
	ctx, cancel := context.WithDeadline(context.Background(), fireAt.Add(25*time.Second))
	defer cancel()
	lease, err := models.AcquireSchedulerLease(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if err := StartRuntime(lease, db); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := StopRuntime(stopCtx); err != nil {
			t.Errorf("stop runtime: %v", err)
			return
		}
		runtimeState.Lock()
		runtimeState.run, runtimeState.stopping = nil, false
		runtimeState.Unlock()
	})
	if !SchedulerReady() {
		t.Fatal("runtime did not become ready")
	}
	for _, task := range tasks {
		if next := ServiceTask.NextRunTime(task); !next.Equal(fireAt) {
			t.Fatalf("task %d scheduled for %s, want %s", task.Id, next, fireAt)
		}
	}
	t.Logf("cron scheduled %d distinct tasks for %s (parallelism %d, admission capacity %d)", total, fireAt.Format(time.RFC3339), parallelism, 2*parallelism)
	select {
	case <-time.After(time.Until(fireAt)):
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var rows []models.TaskLog
	var counts map[models.Status]int
	for {
		rows = nil
		if err := db.Find(&rows); err != nil {
			t.Fatal(err)
		}
		counts = map[models.Status]int{}
		for _, row := range rows {
			counts[row.Status]++
		}
		if counts[models.Finish]+counts[models.Failure]+counts[models.Cancel] >= total {
			break
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("deadline: persisted %d/%d rows; status counts=%v; fixture peak=%d", len(rows), total, counts, fixture.peak.Load())
		}
	}
	completed := time.Since(fireAt).Round(time.Millisecond)
	seen := map[int]bool{}
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	for _, row := range rows {
		s, ok := expected[row.TaskId]
		if !ok || seen[row.TaskId] {
			t.Errorf("unexpected or duplicate run row: task_id=%d log_id=%d", row.TaskId, row.Id)
			continue
		}
		seen[row.TaskId] = true
		if row.Status != s.status || int(row.RetryTimes) != s.attempts-1 || fixture.hits[row.Name] != s.attempts {
			t.Errorf("%s status/retries/hits=%d/%d/%d want %d/%d/%d; result=%q", row.Name, row.Status, row.RetryTimes, fixture.hits[row.Name], s.status, s.attempts-1, s.attempts, row.Result)
		}
		contains := "fixture success " + row.Name
		if s.kind == "error" {
			contains = "fixture failure " + row.Name
		} else if s.kind == "timeout" {
			continue // Assert request context cancellation independently below.
		}
		if !strings.Contains(row.Result, contains) {
			t.Errorf("%s returned %q, expected %q", row.Name, row.Result, contains)
		}
	}
	if len(rows) != total || len(seen) != total || len(fixture.hits) != total {
		t.Errorf("rows=%d executed IDs=%d fixture tasks=%d, want %d each", len(rows), len(seen), len(fixture.hits), total)
	}
	peak := fixture.peak.Load()
	if peak < 2 || peak > parallelism {
		t.Errorf("fixture attempt peak %d outside [2,%d]", peak, parallelism)
	}
	if n := fixture.canceled.Load(); n != 10 {
		t.Errorf("fixture saw %d HTTP context cancellations, want 10", n)
	}
	attempts := 0
	for _, n := range fixture.hits {
		attempts += n
	}
	t.Logf("load_result tasks=%d persisted=%d finished=%d failed=%d running=%d canceled=%d attempts=%d http_timeout_context_canceled=%d peak_attempts=%d cron_to_terminal=%s",
		total, len(rows), counts[models.Finish], counts[models.Failure], counts[models.Running], counts[models.Cancel], attempts, fixture.canceled.Load(), peak, completed)
}
