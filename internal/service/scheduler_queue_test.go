package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ouqiang/gocron/internal/models"
)

func TestSchedulerQueueBoundsAdmissionAndPreservesFIFO(t *testing.T) {
	started := make(chan int, 4)
	continueRun := make(chan struct{})
	q := newSchedulerQueue(1, 2, func(ctx context.Context, task models.Task, _ Handler) {
		started <- task.Id
		select {
		case <-continueRun:
		case <-ctx.Done():
		}
	})
	t.Cleanup(q.stop)
	submit := func(id int) error { return q.submit(models.Task{Id: id}, &HTTPHandler{}) }
	if err := submit(1); err != nil {
		t.Fatal(err)
	}
	assertSchedulerStart(t, started, 1)
	for _, id := range []int{2, 3} {
		if err := submit(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := submit(2); !errors.Is(err, errTaskAlreadyAdmitted) {
		t.Fatalf("queued duplicate was not rejected: %v", err)
	}
	if err := submit(4); !errors.Is(err, errSchedulerQueueFull) {
		t.Fatalf("full queue did not reject a distinct task: %v", err)
	}
	close(continueRun)
	assertSchedulerStart(t, started, 2)
	assertSchedulerStart(t, started, 3)
}

func TestSchedulerShutdownCancelsRunningAndDoesNotStartQueued(t *testing.T) {
	started := make(chan int, 2)
	cancelCause := make(chan error, 1)
	release := make(chan struct{})
	q := newSchedulerQueue(1, 1, func(ctx context.Context, task models.Task, _ Handler) {
		started <- task.Id
		<-ctx.Done()
		cancelCause <- context.Cause(ctx)
		<-release
	})
	t.Cleanup(q.stop)
	t.Cleanup(func() { close(release) })
	for i := 1; i <= 2; i++ {
		if err := q.submit(models.Task{Id: i}, &HTTPHandler{}); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			assertSchedulerStart(t, started, 1)
		}
	}
	q.stop()
	if err := q.submit(models.Task{Id: 3}, &HTTPHandler{}); !errors.Is(err, errSchedulerStopping) {
		t.Fatalf("scheduler accepted work during shutdown: %v", err)
	}
	select {
	case err := <-cancelCause:
		if !errors.Is(err, errSchedulerStopping) {
			t.Fatalf("wrong shutdown cancellation cause: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("running job was not cancelled")
	}
	select {
	case <-q.done:
		t.Fatal("shutdown reported completion before running worker finished")
	default:
	}
	release <- struct{}{}
	select {
	case <-q.done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not finish after active worker returned")
	}
	select {
	case id := <-started:
		t.Fatalf("queued task %d ran during shutdown", id)
	default:
	}
}

func assertSchedulerStart(t *testing.T, started <-chan int, want int) {
	t.Helper()
	select {
	case got := <-started:
		if got != want {
			t.Fatalf("started task %d, want %d", got, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("task %d did not start", want)
	}
}

func TestSchedulerShutdownCancelsHTTPInFlight(t *testing.T) {
	started := make(chan struct{})
	proceed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		close(started)
		select {
		case <-req.Context().Done():
		case <-proceed:
		}
	}))
	defer server.Close()
	defer close(proceed)
	finished := make(chan TaskResult, 1)
	q := newSchedulerQueue(1, 1, func(ctx context.Context, task models.Task, h Handler) {
		finished <- execJobContext(ctx, h, task, 1)
	})
	defer q.stop()
	if err := q.submit(models.Task{Command: server.URL, HttpMethod: models.TaskHTTPMethodGet, RetryTimes: 1}, &HTTPHandler{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP request did not start")
	}
	q.stop()
	select {
	case result := <-finished:
		if !errors.Is(result.Err, errSchedulerStopping) || result.RetryTimes != 0 {
			t.Fatalf("unexpected shutdown result: %+v", result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP handler didn't honor shutdown")
	}
}

func TestSchedulerRunsFreshJobWhileAnotherWaitsToRetry(t *testing.T) {
	configureTestLogger(t)
	firstAttempt := make(chan struct{})
	freshAttempt := make(chan struct{})
	finished := make(chan TaskResult, 1)
	q := newSchedulerQueue(1, 1, func(ctx context.Context, task models.Task, _ Handler) {
		if task.Id == 1 {
			finished <- retryJob(ctx, task, func() (string, error) {
				close(firstAttempt)
				return "", errors.New("synthetic failure")
			})
		} else {
			close(freshAttempt)
		}
	})
	defer q.stop()
	if err := q.submit(models.Task{Id: 1, RetryTimes: 1, RetryInterval: 60}, &HTTPHandler{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstAttempt:
	case <-time.After(3 * time.Second):
		t.Fatal("first job did not attempt execution")
	}
	if err := q.submit(models.Task{Id: 2}, &HTTPHandler{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-freshAttempt:
	case <-time.After(3 * time.Second):
		t.Fatal("fresh job was blocked by another job's retry backoff")
	}
	q.stop()
	select {
	case result := <-finished:
		if !errors.Is(result.Err, errSchedulerStopping) || result.RetryTimes != 0 {
			t.Fatalf("shutdown should prevent the retry: %+v", result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("retry wait did not stop on shutdown")
	}
}

func TestSchedulerAttemptPermitSharesFanoutButExcludesOtherJobs(t *testing.T) {
	configureTestLogger(t)
	nodes := make(chan int, 2)
	other := make(chan struct{})
	release := make(chan struct{})
	q := newSchedulerQueue(1, 1, func(ctx context.Context, task models.Task, _ Handler) {
		if task.Id == 2 {
			close(other)
			return
		}
		finished := make(chan struct{}, 2)
		for i := range 2 {
			go func() {
				retryJob(ctx, task, func() (string, error) {
					nodes <- i
					select {
					case <-release:
					case <-ctx.Done():
					}
					return "", nil
				})
				finished <- struct{}{}
			}()
		}
		<-finished
		<-finished
	})
	defer q.stop()
	if err := q.submit(models.Task{Id: 1}, &RPCHandler{}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case <-nodes:
		case <-time.After(3 * time.Second):
			t.Fatal("two nodes of the same job could not use the attempt slot together")
		}
	}
	if err := q.submit(models.Task{Id: 2}, &HTTPHandler{}); err != nil {
		t.Fatal(err)
	}
	if err := q.submit(models.Task{Id: 3}, &HTTPHandler{}); !errors.Is(err, errSchedulerQueueFull) {
		t.Fatalf("admission should remain bounded: %v", err)
	}
	select {
	case <-other:
		t.Fatal("another job entered an occupied slot")
	default:
	}
	close(release)
	select {
	case <-other:
	case <-time.After(3 * time.Second):
		t.Fatal("attempt slot did not become available after node fanout completed")
	}
}
