package models

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
)

func TestSchedulerLeaseExcludesSameScopeAndAllowsDifferentPrefix(t *testing.T) {
	engine := storageTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	first, err := AcquireSchedulerLease(ctx, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release(context.Background())
	if second, err := AcquireSchedulerLease(ctx, engine); !errors.Is(err, ErrSchedulerLeaseHeld) {
		if second != nil {
			second.Release(context.Background())
		}
		t.Fatalf("second acquisition of same scope: %v", err)
	}
	differentPrefix, err := xorm.NewEngine(engine.DriverName(), engine.DataSourceName())
	if err != nil {
		t.Fatal(err)
	}
	defer differentPrefix.Close()
	differentPrefix.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "storage_other_prefix_"))
	other, err := AcquireSchedulerLease(ctx, differentPrefix)
	if err != nil {
		t.Fatalf("different table prefix should be independent: %v", err)
	}
	defer other.Release(context.Background())
	// Let the ownership probe run at least once on both live sessions.
	select {
	case err := <-first.Lost():
		t.Fatalf("healthy lease reported loss: %v", err)
	case err := <-other.Lost():
		t.Fatalf("healthy lease on another prefix reported loss: %v", err)
	case <-time.After(leaseCheckInterval + time.Second):
	}
	if err := first.Release(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-first.Lost():
		t.Fatalf("intentional release reported loss: %v", err)
	default:
	}
	replacement, err := AcquireSchedulerLease(ctx, engine)
	if err != nil {
		t.Fatalf("could not acquire after release: %v", err)
	}
	defer replacement.Release(context.Background())
}

func TestSchedulerLeaseSignalsLostSession(t *testing.T) {
	engine := storageTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	lease, err := AcquireSchedulerLease(ctx, engine)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release(context.Background())
	var pid int64
	var sessionID, terminateSession string
	switch engine.DriverName() {
	case "mysql":
		sessionID = "SELECT CONNECTION_ID()"
		terminateSession = "KILL CONNECTION %d"
	case "postgres":
		sessionID = "SELECT pg_backend_pid()"
		terminateSession = "SELECT pg_terminate_backend(%d)"
	}
	if err := lease.conn.QueryRowContext(ctx, sessionID).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Exec(fmt.Sprintf(terminateSession, pid)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-lease.Lost():
		if err == nil {
			t.Fatal("missing lease-loss error")
		}
	case <-ctx.Done():
		t.Fatal("lost ownership was not reported")
	}
	replacement, err := AcquireSchedulerLease(ctx, engine)
	if err != nil {
		t.Fatalf("killed session should not retain ownership: %v", err)
	}
	defer replacement.Release(context.Background())
}

func TestReconcileInterruptedTaskLogsTouchesOnlyRunning(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&TaskLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&TaskLog{}) })
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	statuses := []Status{Running, Finish, Failure, Cancel}
	for i, status := range statuses {
		if _, err := engine.NoAutoTime().Insert(&TaskLog{Id: int64(i + 1), Status: status, Result: "original result", EndTime: old}); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := ReconcileInterruptedTaskLogs(ctx, engine); count != 1 || err != nil {
		t.Fatalf("wanted one interrupted log, got %d, %v", count, err)
	}
	if count, err := ReconcileInterruptedTaskLogs(ctx, engine); count != 0 || err != nil {
		t.Fatalf("repeated reconciliation was not a no-op: %d, %v", count, err)
	}
	var logs []TaskLog
	if err := engine.Asc("id").Find(&logs); err != nil || len(logs) != len(statuses) {
		t.Fatalf("reconciled logs: %+v, %v", logs, err)
	}
	for i, log := range logs {
		if i == 0 {
			if log.Status != Cancel || log.Result == "original result" || !log.EndTime.After(old.Add(time.Minute)) {
				t.Fatalf("running log not marked as interrupted: %+v", log)
			}
		} else if log.Status != statuses[i] || log.Result != "original result" || !log.EndTime.Equal(old) {
			t.Fatalf("terminal log changed: %+v", log)
		}
	}
}
