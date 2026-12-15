package service

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/setting"
)

type fakeRuntimeLease struct {
	lost     chan error
	released chan struct{}
}

func newFakeRuntimeLease() *fakeRuntimeLease {
	return &fakeRuntimeLease{lost: make(chan error, 1), released: make(chan struct{})}
}

func (l *fakeRuntimeLease) Lost() <-chan error { return l.lost }
func (l *fakeRuntimeLease) Release(context.Context) error {
	close(l.released)
	return nil
}

func waitLifecycle[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for scheduler lifecycle")
		var empty T
		return empty
	}
}

func TestSchedulerSupervisorDrainsBeforeReacquiring(t *testing.T) {
	logger.InitLogger()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, second := newFakeRuntimeLease(), newFakeRuntimeLease()
	firstCanceled, allowDrain := make(chan struct{}), make(chan struct{})
	activated := make(chan runtimeLease, 2)
	attempts := make(chan struct{}, 3)
	var acquired int
	acquire := func(context.Context) (runtimeLease, error) {
		select {
		case <-first.released:
		default:
			t.Error("retried without draining and releasing the preceding epoch")
		}
		attempts <- struct{}{}
		acquired++
		switch acquired {
		case 1:
			return nil, errors.New("database unavailable")
		case 2:
			return nil, models.ErrSchedulerLeaseHeld
		default:
			return second, nil
		}
	}
	activate := func(epoch context.Context, lease runtimeLease) (func(), error) {
		activated <- lease
		return func() {
			if lease == first {
				if epoch.Err() == nil {
					t.Error("workers were not canceled before drain")
				}
				close(firstCanceled)
				<-allowDrain
			}
		}, nil
	}
	started := make(chan error, 1)
	done := make(chan error, 1)
	go func() {
		done <- superviseScheduler(ctx, first, acquire, activate, started, time.Millisecond, 3*time.Millisecond)
	}()
	if err := waitLifecycle(t, started); err != nil {
		t.Fatal(err)
	}
	if lease := waitLifecycle(t, activated); lease != first {
		t.Fatal("did not activate the original lease")
	}
	first.lost <- errors.New("lost database session")
	waitLifecycle(t, firstCanceled)
	select {
	case <-attempts:
		t.Error("acquisition began while workers were still draining")
	default:
	}
	close(allowDrain)
	if lease := waitLifecycle(t, activated); lease != second || len(attempts) != 3 {
		t.Fatalf("did not retry through DB outage and conflicting lease: %d attempts", len(attempts))
	}
	cancel()
	if err := waitLifecycle(t, done); err != nil {
		t.Fatal(err)
	}
	waitLifecycle(t, second.released)
}

func TestSchedulerRestartsWithOnlyCurrentSchedules(t *testing.T) {
	logger.InitLogger()
	ctx := context.Background()
	old := models.Task{Id: 1, Level: models.TaskLevelParent, Protocol: models.TaskHTTP, Spec: "0 0 12 * * *", Status: models.Enabled}
	current := old
	current.Id = 2
	if err := ServiceTask.startEpoch(ctx, 1, []models.Task{old}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ServiceTask.Shutdown(ctx) })
	if ServiceTask.NextRunTime(old).IsZero() {
		t.Fatal("original schedule was not loaded")
	}
	if err := ServiceTask.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := ServiceTask.startEpoch(ctx, 1, []models.Task{current}); err != nil {
		t.Fatal(err)
	}
	if !ServiceTask.NextRunTime(old).IsZero() || ServiceTask.NextRunTime(current).IsZero() {
		t.Fatal("new epoch did not replace the old schedules")
	}
}

func TestSchedulerEpochCancellationLeavesRunForReconciliation(t *testing.T) {
	logger.InitLogger()
	dsn := os.Getenv("GOCRON_STORAGE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires GOCRON_STORAGE_TEST_DSN for a disposable database")
	}
	driver := os.Getenv("GOCRON_STORAGE_TEST_DRIVER")
	if driver == "" {
		driver = "mysql"
	}
	db, err := xorm.NewEngine(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "runtime_cancel_"))
	if err := db.Sync2(&models.TaskLog{}); err != nil {
		t.Fatal(err)
	}
	defer db.DropTables(&models.TaskLog{})
	previousDB := models.Db
	models.Db = db
	defer func() { models.Db = previousDB }()
	started := make(chan struct{})
	epoch, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer func() { cancel(); server.Close() }()
	task := models.Task{Id: 1, Level: models.TaskLevelParent, Protocol: models.TaskHTTP, HttpMethod: models.TaskHTTPMethodGet, Command: server.URL}
	done := make(chan struct{})
	go func() {
		defer close(done)
		executeScheduledRun(epoch, task, &HTTPHandler{})
	}()
	waitLifecycle(t, started)
	cancel()
	waitLifecycle(t, done)
	var got models.TaskLog
	if found, err := db.Where("task_id = ?", task.Id).Get(&got); err != nil || !found || got.Status != models.Running {
		t.Fatalf("canceled epoch wrote terminal outcome: found=%v row=%+v err=%v", found, got, err)
	}
}

func TestSchedulerResumesAfterDatabaseSessionLoss(t *testing.T) {
	dsn := os.Getenv("GOCRON_STORAGE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires GOCRON_STORAGE_TEST_DSN for a disposable database")
	}
	driver := os.Getenv("GOCRON_STORAGE_TEST_DRIVER")
	if driver == "" {
		driver = "mysql"
	}
	logger.InitLogger()
	db, err := xorm.NewEngine(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "runtime_recovery_"))
	beans := []any{&models.Task{}, &models.TaskLog{}, &models.TaskHost{}, &models.Host{}, &models.NotificationOutbox{}}
	if err := db.Sync2(beans...); err != nil {
		t.Fatal(err)
	}
	defer db.DropTables(beans...)

	previousDB, previousSetting := models.Db, app.Setting
	models.Db, app.Setting = db, &setting.Setting{ConcurrencyQueue: 1}
	defer func() { models.Db, app.Setting = previousDB, previousSetting }()
	t.Cleanup(func() {
		runtimeState.Lock()
		runtimeState.run, runtimeState.stopping = nil, false
		runtimeState.Unlock()
	})
	hits := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case hits <- struct{}{}:
		default:
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer server.Close()
	old := models.Task{Name: "old schedule", Level: models.TaskLevelParent, Protocol: models.TaskHTTP, HttpMethod: models.TaskHTTPMethodGet, Status: models.Enabled, Spec: "0 0 12 * * *", Command: server.URL}
	if _, err := db.Insert(&old); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	lease, err := models.AcquireSchedulerLease(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// Identify our precise advisory lock: other package tests can hold locks
	// in this same disposable database at the same time.
	var holder int64
	var scope string
	table := db.TableName(&models.Task{}, false)
	var idQuery, kill string
	var args []any
	if driver == "postgres" {
		if err := db.DB().QueryRowContext(ctx, "SELECT current_schema()").Scan(&scope); err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256([]byte("gocron/scheduler\x00" + scope + "\x00" + table))
		idQuery, kill = `SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND classid = $1::oid AND objid = $2::oid AND objsubid = 1`, "SELECT pg_terminate_backend(%d)"
		args = []any{int64(binary.BigEndian.Uint32(hash[:4])), int64(binary.BigEndian.Uint32(hash[4:8]))}
	} else {
		var caseMode int
		if err := db.DB().QueryRowContext(ctx, "SELECT DATABASE(), @@lower_case_table_names").Scan(&scope, &caseMode); err != nil {
			t.Fatal(err)
		}
		if caseMode != 0 {
			scope, table = strings.ToLower(scope), strings.ToLower(table)
		}
		hash := sha256.Sum256([]byte("gocron/scheduler\x00" + scope + "\x00" + table))
		idQuery, kill = "SELECT IS_USED_LOCK(?)", "KILL CONNECTION %d"
		args = []any{hex.EncodeToString(hash[:])}
	}
	if err := db.DB().QueryRowContext(ctx, idQuery, args...).Scan(&holder); err != nil {
		_ = lease.Release(context.Background())
		t.Fatal(err)
	}
	if err := StartRuntime(lease, db); err != nil {
		t.Fatal(err)
	}
	defer func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := StopRuntime(stopCtx); err != nil {
			t.Errorf("stop runtime: %v", err)
		}
	}()
	if !SchedulerReady() || ServiceTask.NextRunTime(old).IsZero() {
		t.Fatal("initial schedule was not loaded")
	}
	interrupted := models.TaskLog{TaskId: old.Id, Status: models.Running, StartTime: time.Now()}
	if _, err := db.Insert(&interrupted); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(kill, holder)); err != nil {
		t.Fatal(err)
	}
	var competing *models.SchedulerLease
	for {
		competing, err = models.AcquireSchedulerLease(ctx, db)
		if err == nil {
			break
		}
		if !errors.Is(err, models.ErrSchedulerLeaseHeld) {
			t.Fatal(err)
		}
		select {
		case <-time.After(20 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("killed session did not release the scheduler lease")
		}
	}
	defer competing.Release(context.Background())
	waitFor := func(description string, condition func() bool) {
		t.Helper()
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for !condition() {
			select {
			case <-ticker.C:
			case <-ctx.Done():
				t.Fatalf("timed out: %s", description)
			}
		}
	}
	waitFor("lease loss stops admissions", func() bool { return !SchedulerReady() })
	if err := ServiceTask.TryRun(old); err == nil {
		t.Fatal("accepted work without lease")
	}
	current := old
	current.Id, current.Name = 0, "current schedule"
	if _, err := db.ID(old.Id).Delete(&models.Task{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Insert(&current); err != nil {
		t.Fatal(err)
	}
	if err := competing.Release(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor("recovery while keeping same service", SchedulerReady)
	if !ServiceTask.NextRunTime(old).IsZero() || ServiceTask.NextRunTime(current).IsZero() {
		t.Fatal("did not load current schedule snapshot after loss")
	}
	var got models.TaskLog
	if found, err := db.ID(interrupted.Id).Get(&got); err != nil || !found || got.Status != models.Cancel {
		t.Fatalf("interrupted run not reconciled: found=%v row=%+v err=%v", found, got, err)
	}
	select {
	case <-hits:
		t.Fatal("interrupted run was replayed")
	default:
	}
	if err := ServiceTask.TryRun(current); err != nil {
		t.Fatal(err)
	}
	waitLifecycle(t, hits)
	waitFor("new execution outcome committed", func() bool {
		var completed models.TaskLog
		found, err := db.Where("task_id = ? AND status = ?", current.Id, models.Finish).Get(&completed)
		return err == nil && found
	})
}
