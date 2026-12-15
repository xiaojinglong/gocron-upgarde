package notify

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/logger"
)

func outboxTestDB(t *testing.T) *xorm.Engine {
	t.Helper()
	dsn := os.Getenv("GOCRON_STORAGE_TEST_DSN")
	if dsn == "" {
		t.Skip("set GOCRON_STORAGE_TEST_DSN to a disposable database")
	}
	driver := os.Getenv("GOCRON_STORAGE_TEST_DRIVER")
	if driver == "" {
		driver = "mysql"
	}
	db, err := xorm.NewEngine(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "notice_outbox_test_"))
	if err := db.Sync2(&models.NotificationOutbox{}, &models.Setting{}); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DropTables(&models.NotificationOutbox{}, &models.Setting{}); db.Close() })
	return db
}

func TestOutboxRollbackAndLeaseRecovery(t *testing.T) {
	db := outboxTestDB(t)
	msg := Message{"task_type": int8(3), "task_id": 123, "name": "job", "status": "success"}
	rejected := errors.New("rollback test")
	if _, err := db.Transaction(func(tx *xorm.Session) (interface{}, error) {
		if err := Enqueue(tx, 77, msg); err != nil {
			return nil, err
		}
		return nil, rejected
	}); !errors.Is(err, rejected) {
		t.Fatalf("rollback: %v", err)
	}
	if count, err := db.Count(&models.NotificationOutbox{}); count != 0 || err != nil {
		t.Fatalf("rolled back: count=%d err=%v", count, err)
	}
	if _, err := db.Transaction(func(tx *xorm.Session) (interface{}, error) {
		return nil, Enqueue(tx, 77, msg)
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Second)
	const lease = 10 * time.Second
	var wg sync.WaitGroup
	claims := make(chan *models.NotificationOutbox, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			row, err := models.ClaimNotification(db, now, lease, 5)
			if err != nil {
				t.Error(err)
			}
			if row != nil {
				claims <- row
			}
		}()
	}
	wg.Wait()
	if len(claims) != 1 {
		t.Fatalf("got %d claims; want exactly one", len(claims))
	}
	first := <-claims
	if claimed, err := models.ClaimNotification(db, now.Add(lease-time.Second), lease, 5); claimed != nil || err != nil {
		t.Fatalf("active lease claimed: %+v, %v", claimed, err)
	}
	next, err := models.ClaimNotification(db, now.Add(lease), lease, 5)
	if err != nil || next == nil || next.Id != first.Id || next.Attempts != first.Attempts+1 {
		t.Fatalf("failed to reclaim expired lease: %+v, %v", next, err)
	}
	if updated, err := models.FinishNotification(db, *first, models.NotificationSent, now, ""); updated || err != nil {
		t.Fatalf("stale lease updated: %t, %v", updated, err)
	}
	if updated, err := models.FinishNotification(db, *next, models.NotificationSent, now, ""); !updated || err != nil {
		t.Fatalf("current lease failed to update: %t, %v", updated, err)
	}
}

func TestOutboxWebhookCarriesStableIdempotencyKey(t *testing.T) {
	keys := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys <- r.Header.Get("Idempotency-Key")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	for i := 0; i < 2; i++ {
		if _, err := postJSONWithKey(context.Background(), server.URL, `{}`, outboxKey(42, 3, 0)); err != nil {
			t.Fatal(err)
		}
	}
	if first, second := <-keys, <-keys; first == "" || first != second {
		t.Fatalf("expected matching non-empty keys, got %q and %q", first, second)
	}
}

func TestOutboxWorkerDeliversPersistedEventAndClearsPayload(t *testing.T) {
	db := outboxTestDB(t)
	logger.InitLogger()
	requests := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Header.Get("Idempotency-Key")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	if _, err := db.Insert(&models.Setting{Code: models.WebhookCode, Key: models.WebhookUrlKey, Value: server.URL},
		&models.Setting{Code: models.WebhookCode, Key: models.WebhookTemplateKey, Value: `{"result":"{{.Result}}"}`}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Transaction(func(tx *xorm.Session) (interface{}, error) {
		return nil, Enqueue(tx, 78, Message{"task_type": int8(3), "output": strings.Repeat("\n", 1<<16)})
	}); err != nil {
		t.Fatal(err)
	}
	// Simulate restarting before any worker gets a chance to read the queued event.
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); runOutbox(ctx, db) }()
	defer func() { cancel(); <-stopped }()
	select {
	case key := <-requests:
		if key == "" {
			t.Fatal("expected idempotency key")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("persisted webhook event was not delivered")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var row models.NotificationOutbox
		found, err := db.Get(&row)
		if !found || err != nil {
			t.Fatalf("cannot load delivered event: %t %v", found, err)
		}
		if row.State == models.NotificationSent {
			if row.Payload != "" || row.Attempts != 1 {
				t.Fatal("unexpected payload retention or duplicate claim")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("sent event not settled")
}

func TestOutboxPersistsRetryAndFinalFailureWithoutResponseBody(t *testing.T) {
	db := outboxTestDB(t)
	logger.InitLogger()
	statuses := make(chan int, 2)
	statuses <- http.StatusServiceUnavailable
	statuses <- http.StatusBadRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(<-statuses)
		w.Write([]byte("test-only-response-body"))
	}))
	defer server.Close()
	if _, err := db.Insert(&models.Setting{Code: models.WebhookCode, Key: models.WebhookUrlKey, Value: server.URL},
		&models.Setting{Code: models.WebhookCode, Key: models.WebhookTemplateKey, Value: `{}`}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Transaction(func(tx *xorm.Session) (interface{}, error) {
		return nil, Enqueue(tx, 79, Message{"task_type": int8(3)})
	}); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []struct {
		state, reason string
	}{
		{models.NotificationPending, "HTTP status 503"},
		{models.NotificationDead, "HTTP status 400"},
	} {
		row, err := models.ClaimNotification(db, time.Now().Add(time.Minute), time.Minute, 5)
		if row == nil || err != nil {
			t.Fatalf("claim delivery: found=%t err=%v", row != nil, err)
		}
		processOutbox(context.Background(), db, *row)
		stored := models.NotificationOutbox{Id: row.Id}
		found, err := db.Get(&stored)
		if !found || err != nil || stored.State != expected.state || stored.LastError != expected.reason {
			t.Fatalf("expected %s and %s", expected.state, expected.reason)
		}
	}
}
