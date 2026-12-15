package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/notify"
	"github.com/ouqiang/gocron/internal/routers/base"
)

type runtimeLease interface {
	Lost() <-chan error
	Release(context.Context) error
}

type schedulerSupervisor struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error // published by closing done
}

var runtimeState struct {
	sync.Mutex
	stopping bool
	run      *schedulerSupervisor
}

// StartRuntime takes ownership of the initial lease, including on error. The
// initial schema migration must be finished and the DB/config published first.
func StartRuntime(lease *models.SchedulerLease, db *xorm.Engine) error {
	runtimeState.Lock()
	if runtimeState.stopping || runtimeState.run != nil {
		runtimeState.Unlock()
		_ = releaseRuntimeLease(lease)
		return errors.New("cannot start a second or stopped scheduler runtime")
	}
	ctx, cancel := context.WithCancel(context.Background())
	run := &schedulerSupervisor{cancel: cancel, done: make(chan struct{})}
	runtimeState.run = run
	runtimeState.Unlock()

	acquire := func(ctx context.Context) (runtimeLease, error) {
		return models.AcquireSchedulerLease(ctx, db)
	}
	activate := func(ctx context.Context, candidate runtimeLease) (func(), error) {
		// HTTP changes to task/host schedules must either precede this snapshot
		// or see the replacement cron when applying their in-memory changes.
		base.ScheduleMutation.Lock()
		defer base.ScheduleMutation.Unlock()
		loadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		lease := candidate.(*models.SchedulerLease)
		if _, err := lease.ReconcileInterruptedTaskLogs(loadCtx, db); err != nil {
			return nil, err
		}
		tasks, err := models.LoadSchedulerTasks(loadCtx, db)
		if err != nil {
			return nil, fmt.Errorf("reload schedules: %w", err)
		}
		if err := lease.Check(loadCtx); err != nil {
			return nil, err
		}
		if err := ServiceTask.startEpoch(ctx, app.Setting.ConcurrencyQueue, tasks); err != nil {
			return nil, err
		}
		outboxDone := notify.StartOutbox(ctx, db)
		cleanupDone := startGraceCleanup(ctx)
		return func() {
			// Never reacquire while work from the old generation can still run.
			_ = ServiceTask.Shutdown(context.Background())
			<-outboxDone
			<-cleanupDone
		}, nil
	}

	started := make(chan error, 1)
	go func() {
		run.err = superviseScheduler(ctx, lease, acquire, activate, started, time.Second, 30*time.Second)
		close(run.done)
	}()
	err := <-started
	if err != nil {
		<-run.done
		runtimeState.Lock()
		runtimeState.run = nil
		runtimeState.Unlock()
	}
	return err
}

func releaseRuntimeLease(lease runtimeLease) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return lease.Release(ctx)
}

func superviseScheduler(ctx context.Context, first runtimeLease, acquire func(context.Context) (runtimeLease, error),
	activate func(context.Context, runtimeLease) (drain func(), err error), started chan<- error, minDelay, maxDelay time.Duration) error {
	lease, delay := first, minDelay
	initial := true
	for {
		if lease == nil {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			attemptCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			candidate, err := acquire(attemptCtx)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					logger.Warnf("scheduler recovery: lease acquisition failed: %v", err)
				}
				delay = min(delay*2, maxDelay)
				continue
			}
			lease = candidate
		}

		epoch, cancelEpoch := context.WithCancelCause(ctx)
		watchDone := make(chan struct{})
		go func(lease runtimeLease) {
			defer close(watchDone)
			select {
			case err := <-lease.Lost():
				cancelEpoch(err)
			case <-epoch.Done():
			}
		}(lease)

		drain, err := activate(epoch, lease)
		if err == nil && epoch.Err() == nil {
			delay = minDelay
			if initial {
				started <- nil
				initial = false
			} else {
				logger.Info("scheduler recovery: lease acquired; scheduling resumed")
			}
			<-epoch.Done()
		} else if err == nil {
			err = context.Cause(epoch)
		}
		cancelEpoch(err)
		<-watchDone
		if ctx.Err() == nil {
			logger.Warnf("scheduler epoch stopped; draining before recovery: %v", context.Cause(epoch))
		}
		if drain != nil {
			drain()
		}
		releaseErr := releaseRuntimeLease(lease)
		lease = nil
		if initial {
			started <- err
			return err
		}
		if ctx.Err() != nil {
			return releaseErr
		}
		if err != nil {
			delay = min(delay*2, maxDelay)
		}
	}
}

// StopRuntime prevents recovery from starting another epoch and waits for
// shutdown. A deadline bounds the caller's wait, not the worker drain.
func StopRuntime(ctx context.Context) error {
	runtimeState.Lock()
	runtimeState.stopping = true
	run := runtimeState.run
	runtimeState.Unlock()
	if run == nil {
		return nil
	}
	run.cancel()
	select {
	case <-run.done:
		return run.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// SchedulerReady reports whether this process can currently admit task runs.
func SchedulerReady() bool {
	schedulerMu.Lock()
	defer schedulerMu.Unlock()
	return serviceQueue != nil && serviceQueue.ctx.Err() == nil
}
