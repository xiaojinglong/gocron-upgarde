package service

import (
	"context"
	"errors"
	"sync"

	"github.com/ouqiang/gocron/internal/models"
)

var (
	errSchedulerUnavailable = errors.New("任务调度器尚未启动")
	errSchedulerStopping    = errors.New("任务调度器正在关闭")
	errSchedulerQueueFull   = errors.New("任务等待队列已满")
	errTaskAlreadyAdmitted  = errors.New("同一任务已在等待或执行中")
	errInvalidTaskProtocol  = errors.New("不支持的任务协议")
)

type scheduledRun struct {
	task    models.Task
	handler Handler
}

type schedulerQueue struct {
	mu        sync.Mutex // serializes admission and closure of pending
	ctx       context.Context
	cancel    context.CancelCauseFunc
	pending   chan scheduledRun
	admitted  chan struct{}
	attempts  chan struct{}
	instances Instance
	workers   sync.WaitGroup
	done      chan struct{}
	stopped   bool // protected by mu; parent cancellation does not close pending
}

func newSchedulerQueue(workers, capacity int, execute func(context.Context, models.Task, Handler)) *schedulerQueue {
	return newSchedulerQueueContext(context.Background(), workers, capacity, execute)
}

func newSchedulerQueueContext(parent context.Context, workers, capacity int, execute func(context.Context, models.Task, Handler)) *schedulerQueue {
	ctx, cancel := context.WithCancelCause(parent)
	total := workers + capacity
	q := &schedulerQueue{
		ctx: ctx, cancel: cancel, pending: make(chan scheduledRun, total), done: make(chan struct{}),
		admitted: make(chan struct{}, total), attempts: make(chan struct{}, workers),
	}
	// One dispatcher acquires initial permits in FIFO order. A coordinator
	// keeps its admission until completion but need not hold an attempt permit.
	q.workers.Go(func() {
		for run := range q.pending {
			if !takeAttempt(q.ctx, q.attempts) {
				q.release(run.task)
				continue
			}
			permit := &jobAttemptPermit{slots: q.attempts, initial: true}
			q.workers.Go(func() {
				defer q.release(run.task)
				defer permit.releaseInitial()
				if q.ctx.Err() == nil {
					execute(context.WithValue(q.ctx, attemptPermitKey{}, permit), run.task, run.handler)
				}
			})
		}
	})
	return q
}

func (q *schedulerQueue) release(task models.Task) {
	if task.Multi == 0 {
		q.instances.done(task.Id)
	}
	<-q.admitted
}

func (q *schedulerQueue) submit(task models.Task, handler Handler) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return errSchedulerStopping
	}
	if task.Multi == 0 && !q.instances.tryStart(task.Id) {
		return errTaskAlreadyAdmitted
	}
	select {
	case q.admitted <- struct{}{}:
		q.pending <- scheduledRun{task: task, handler: handler}
		return nil
	default:
		if task.Multi == 0 {
			q.instances.done(task.Id)
		}
		return errSchedulerQueueFull
	}
}

type attemptPermitKey struct{}

// Concurrent node attempts for one job share a single attempt permit.
// The first attempt takes over the initial reservation from the dispatcher.
type jobAttemptPermit struct {
	mu      sync.Mutex
	slots   chan struct{}
	initial bool
	active  int
}

func takeAttempt(ctx context.Context, slots chan struct{}) bool {
	if ctx.Err() != nil {
		return false
	}
	select {
	case slots <- struct{}{}:
		if ctx.Err() != nil {
			<-slots
			return false
		}
		return true
	case <-ctx.Done():
		return false
	}
}

func (p *jobAttemptPermit) acquire(ctx context.Context) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ctx.Err() != nil {
		return false
	}
	if p.initial {
		p.initial = false
	} else if p.active == 0 && !takeAttempt(ctx, p.slots) {
		return false
	}
	p.active++
	return true
}

func (p *jobAttemptPermit) release() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.active--
	if p.active == 0 {
		<-p.slots
	}
}

func (p *jobAttemptPermit) releaseInitial() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.initial {
		p.initial = false
		<-p.slots
	}
}

func (q *schedulerQueue) stop() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped {
		return
	}
	q.stopped = true
	q.cancel(errSchedulerStopping)
	close(q.pending)
	go func() {
		q.workers.Wait()
		close(q.done)
	}()
}
