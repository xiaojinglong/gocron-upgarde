package task

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/ouqiang/gocron/internal/service"
	"gopkg.in/macaron.v1"
)

func TestManualAndScheduledLogSwitch(t *testing.T) {
	dsn := os.Getenv("GOCRON_STORAGE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable test database")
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
	logger.InitLogger()
	const prefix = "manual_log_regression_"
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, prefix))
	old, oldSetting, oldPrefix := models.Db, app.Setting, models.TablePrefix
	models.Db, app.Setting, models.TablePrefix = db, &setting.Setting{ConcurrencyQueue: 4}, prefix
	defer func() { models.Db, app.Setting, models.TablePrefix = old, oldSetting, oldPrefix }()
	beans := []any{&models.Task{}, &models.TaskHost{}, &models.Host{}, &models.TaskLog{}, &models.NotificationOutbox{}}
	if err := db.Sync2(beans...); err != nil {
		t.Fatal(err)
	}
	defer db.DropTables(beans...)
	requests := make(chan string, 32)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests <- r.URL.Path; fmt.Fprint(w, "done") }))
	defer target.Close()
	child := models.Task{Name: "child", Level: 2, Protocol: 1, HttpMethod: 1, Command: target.URL + "/child", Status: 1, DisableExecutionLog: true}
	if _, err := db.Insert(&child); err != nil {
		t.Fatal(err)
	}
	parent := models.Task{Name: "parent", Level: 1, Protocol: 1, HttpMethod: 1, Command: target.URL + "/manual", Spec: "0 0 0 1 1 *", DisableExecutionLog: true, DependencyTaskId: fmt.Sprint(child.Id), DependencyStatus: 1}
	timer := models.Task{Name: "scheduled", Level: 1, Protocol: 1, HttpMethod: 1, Command: target.URL + "/timer", Spec: "*/1 * * * * *", Status: 1, DisableExecutionLog: true}
	if _, err := db.Insert(&parent, &timer); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	lease, err := models.AcquireSchedulerLease(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if err := service.StartRuntime(lease, db); err != nil {
		t.Fatal(err)
	}
	defer service.StopRuntime(ctx)
	m := macaron.New()
	m.Get("/run/:id", Run)
	run := func(off bool) {
		w := httptest.NewRecorder()
		m.ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/run/%d", parent.Id), nil))
		var res struct {
			Code    int
			Message string
		}
		if json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Code != 0 || strings.Contains(res.Message, "不新增日志") != off {
			t.Fatalf("unexpected manual response: %s", w.Body.String())
		}
	}
	run(true)
	seen := map[string]bool{}
	for len(seen) < 3 {
		select {
		case path := <-requests:
			seen[path] = true
		case <-ctx.Done():
			t.Fatalf("missing execution: %v", seen)
		}
	}
	if count, err := db.Count(new(models.TaskLog)); err != nil || count != 0 {
		t.Fatalf("expected zero task log rows, got %d: %v", count, err)
	}
	if _, err := db.Table(&models.Task{}).ID(parent.Id).Update(map[string]any{"disable_execution_log": false}); err != nil {
		t.Fatal(err)
	}
	run(false)
	for {
		select {
		case path := <-requests:
			if path == "/child" {
				var rows []models.TaskLog
				if err := db.Find(&rows); err != nil || len(rows) != 1 || rows[0].TaskId != parent.Id || rows[0].Result != "done" || rows[0].Spec != "手动运行" {
					t.Fatalf("unexpected logged runs: %+v %v", rows, err)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("dependency did not run")
		}
	}
}
