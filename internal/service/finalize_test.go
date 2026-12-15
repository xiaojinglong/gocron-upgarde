package service

import (
	"os"
	"strings"
	"testing"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
)

func TestFinalizationPersistsOutcomeAndOneNotification(t *testing.T) {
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
	defer db.Close()
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "gocron_finalize_test_"))
	if err := db.Sync2(&models.TaskLog{}, &models.NotificationOutbox{}); err != nil {
		t.Fatal(err)
	}
	defer db.DropTables(&models.TaskLog{}, &models.NotificationOutbox{})
	old := models.Db
	models.Db = db
	defer func() { models.Db = old }()
	task := models.Task{Id: 11, Name: "fixture", Level: models.TaskLevelChild, NotifyStatus: 2, NotifyType: 3}
	id, err := createTaskLog(task, models.Running)
	if err != nil || id == 0 {
		t.Fatalf("creating fixture run: id=%d err=%v", id, err)
	}
	if changed, err := persistOutcome(task, TaskResult{Result: "completed"}, id); err != nil || !changed {
		t.Fatalf("recording outcome: changed=%v err=%v", changed, err)
	}
	if changed, err := persistOutcome(task, TaskResult{Result: "duplicate"}, id); err != nil || changed {
		t.Fatalf("repeating outcome: changed=%v err=%v", changed, err)
	}
	var log models.TaskLog
	if ok, err := db.ID(id).Get(&log); err != nil || !ok || log.Status != models.Finish || log.Result != "completed" {
		t.Fatalf("terminal record not preserved: %+v err=%v", log, err)
	}
	if count, err := db.Where("task_log_id = ?", id).Count(&models.NotificationOutbox{}); err != nil || count != 1 {
		t.Fatalf("outbox count=%d err=%v", count, err)
	}
	task.DisableExecutionLog = true
	task.Command = "fixture sensitive command"
	id, err = createTaskLog(task, models.Running)
	if err != nil || id == 0 {
		t.Fatalf("creating compact run: id=%d err=%v", id, err)
	}
	if changed, err := persistOutcome(task, TaskResult{Result: "fixture private output"}, id); err != nil || !changed {
		t.Fatalf("recording compact outcome: changed=%v err=%v", changed, err)
	}
	log = models.TaskLog{}
	if ok, err := db.ID(id).Get(&log); err != nil || ok {
		t.Fatalf("logging disabled but task_log row persisted: found=%v err=%v", ok, err)
	}
	var delivery models.NotificationOutbox
	if ok, err := db.Where("task_log_id = ?", id).Get(&delivery); err != nil || !ok || strings.Contains(delivery.Payload, "fixture private output") {
		t.Fatalf("expected notification with redacted output, found=%v err=%v", ok, err)
	}
	task.DisableExecutionLog = false
	task.NotifyType, task.NotifyReceiverId = 0, "7"
	id, err = createTaskLog(task, models.Running)
	if err != nil || id == 0 {
		t.Fatalf("creating run with invalid notification settings: id=%d err=%v", id, err)
	}
	if changed, err := persistOutcome(task, TaskResult{Result: "completed"}, id); err != nil || !changed {
		t.Fatalf("invalid notification settings prevented finalization: changed=%v err=%v", changed, err)
	}
	log = models.TaskLog{}
	if ok, err := db.ID(id).Get(&log); err != nil || !ok || log.Status != models.Finish {
		t.Fatalf("invalid notification settings left nonterminal status: %+v err=%v", log, err)
	}
	if count, err := db.Where("task_log_id = ?", id).Count(&models.NotificationOutbox{}); err != nil || count != 0 {
		t.Fatalf("unexpected outbox count=%d err=%v", count, err)
	}
}

func TestNotificationMessageRejectsUnsupportedTransport(t *testing.T) {
	for _, transport := range []int8{-1, 0, 4} {
		task := models.Task{Id: 12, NotifyStatus: 2, NotifyType: transport, NotifyReceiverId: "7"}
		if msg := notificationMessage(task, TaskResult{}); msg != nil {
			t.Errorf("invalid notification transport %d produced a delivery", transport)
		}
	}
}

func TestShellRunLogAcceptsLongHostSummary(t *testing.T) {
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
	defer db.Close()
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "gocron_host_summary_test_"))
	if err := db.Sync2(&models.TaskLog{}); err != nil {
		t.Fatal(err)
	}
	defer db.DropTables(&models.TaskLog{})
	old := models.Db
	models.Db = db
	defer func() { models.Db = old }()
	firstHost := models.TaskHostDetail{Alias: strings.Repeat("机", 32), Name: strings.Repeat("a", 64)}
	task := models.Task{
		Id: 11, Name: "multinode fixture", Protocol: models.TaskRPC,
		Hosts: []models.TaskHostDetail{firstHost, {Alias: "second", Name: strings.Repeat("b", 64)}},
	}
	id, err := createTaskLog(task, models.Running)
	if err != nil || id == 0 {
		t.Fatalf("valid multi-node task could not create its run log: id=%d err=%v", id, err)
	}
	var log models.TaskLog
	if ok, err := db.ID(id).Get(&log); err != nil || !ok {
		t.Fatalf("reading run log: found=%v err=%v", ok, err)
	}
	if want := firstHost.Alias + " - " + firstHost.Name + "<br>… (+1)"; log.Hostname != want {
		t.Errorf("hostname summary = %q, want %q", log.Hostname, want)
	}
}
