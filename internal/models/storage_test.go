package models

import (
	"os"
	"strings"
	"testing"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
)

func storageTestDB(t *testing.T) *xorm.Engine {
	t.Helper()
	dsn := os.Getenv("GOCRON_STORAGE_TEST_DSN")
	if dsn == "" {
		t.Skip("set GOCRON_STORAGE_TEST_DSN to a dedicated disposable MySQL database")
	}
	driver := os.Getenv("GOCRON_STORAGE_TEST_DRIVER")
	if driver == "" {
		driver = "mysql"
	}
	engine, err := xorm.NewEngine(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	previousDB, previousPrefix := Db, TablePrefix
	Db, TablePrefix = engine, "storage_regression_"
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, TablePrefix))
	t.Cleanup(func() {
		Db, TablePrefix = previousDB, previousPrefix
		engine.Close()
	})
	return engine
}

func TestCommandColumnsSupport2000Characters(t *testing.T) {
	db := storageTestDB(t)
	if err := db.Sync2(&Task{}, &TaskLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.DropTables(&TaskLog{}, &Task{}) })
	for _, table := range []any{&Task{}, &TaskLog{}} {
		name := db.TableName(table)
		_, cols, err := db.Dialect().GetColumns(name)
		if err != nil || cols["command"] == nil || cols["command"].Length != 2000 {
			t.Fatalf("%s: expected command VARCHAR(2000), got %v", name, err)
		}
		ddl := " MODIFY COLUMN command VARCHAR(256) NOT NULL"
		if db.Dialect().DBType() == core.POSTGRES {
			ddl = " ALTER COLUMN command TYPE VARCHAR(256)"
		}
		if _, err := db.Exec("ALTER TABLE " + db.Quote(name) + ddl); err != nil {
			t.Fatal(err)
		}
	}
	task := Task{Name: "legacy", Command: "echo old", Spec: "0 * * * * *", Protocol: TaskRPC}
	if _, err := db.Insert(&task); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := new(Migration).EnsureExecutionLogSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	var existing Task
	if ok, err := db.ID(task.Id).Get(&existing); err != nil || !ok || existing.Command != task.Command {
		t.Fatal("legacy command was lost")
	}
	command := strings.Repeat("中🚀", 1000)
	if _, err := db.ID(task.Id).Cols("command").Update(&Task{Command: command}); err != nil {
		t.Fatal(err)
	}
	log := TaskLog{Name: "long", Command: command}
	if _, err := db.Insert(&log); err != nil {
		t.Fatal(err)
	}
	var saved TaskLog
	if ok, err := db.ID(log.Id).Get(&saved); err != nil || !ok || saved.Command != command {
		t.Fatal("log command was truncated")
	}
}

func TestExecutionLogSchemaUpgradeIsIdempotent(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Task{}, &TaskLog{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&TaskLog{}, &Task{}) })
	for _, fixture := range []struct {
		bean any
		name string
	}{{&Task{}, "disable_execution_log"}, {&TaskLog{}, "details_omitted"}} {
		table := engine.Quote(engine.TableName(fixture.bean))
		if _, err := engine.Exec("ALTER TABLE " + table + " DROP COLUMN " + engine.Quote(fixture.name)); err != nil {
			t.Fatal(err)
		}
	}
	m := new(Migration)
	for range 2 {
		if err := m.EnsureExecutionLogSchema(engine); err != nil {
			t.Fatal(err)
		}
	}
	task := Task{Name: "compact task", Protocol: TaskHTTP, DisableExecutionLog: true}
	if _, err := engine.Insert(&task); err != nil {
		t.Fatal(err)
	}
	var got Task
	if ok, err := engine.ID(task.Id).Get(&got); err != nil || !ok || !got.DisableExecutionLog {
		t.Fatalf("cannot save log policy: ok=%v task=%+v err=%v", ok, got, err)
	}
	task.DisableExecutionLog = false
	if _, err := task.UpdateBean(task.Id); err != nil {
		t.Fatal(err)
	}
	got = Task{}
	if ok, err := engine.ID(task.Id).Get(&got); err != nil || !ok || got.DisableExecutionLog {
		t.Fatalf("cannot re-enable logging: ok=%v task=%+v err=%v", ok, got, err)
	}
}

func TestTaskSaveRollsBackTaskAndHosts(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.Sync2(&Task{}, &Host{}, &TaskHost{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&TaskHost{}, &Host{}, &Task{}) })
	initialHost := &Host{Name: "initial"}
	badHost := &Host{Name: "rejected"}
	for _, h := range []*Host{initialHost, badHost} {
		if _, err := h.Create(); err != nil {
			t.Fatal(err)
		}
	}
	input := &Task{Name: "parent", Level: TaskLevelParent, Protocol: TaskRPC, Status: Enabled}
	saved, err := input.SaveWithHosts(0, []int{int(initialHost.Id)})
	if err != nil || len(saved.Hosts) != 1 || saved.Hosts[0].HostId != initialHost.Id {
		t.Fatalf("save initial task and host: %+v, %v", saved, err)
	}
	// MySQL 5.7 parses CHECK but never enforces it. Force an actual write
	// failure after the original association has been removed, on both engines.
	if _, err := engine.Insert(&TaskHost{TaskId: saved.Id + 1, HostId: badHost.Id}); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Exec("ALTER TABLE " + engine.Quote(engine.TableName(&TaskHost{})) +
		" ADD CONSTRAINT storage_reject_second_host UNIQUE (host_id)"); err != nil {
		t.Fatal(err)
	}
	input.Name, input.Level = "child", TaskLevelChild
	if _, err := input.SaveWithHosts(saved.Id, []int{int(badHost.Id)}); err == nil {
		t.Fatal("expected association write to be rejected")
	}
	current, err := input.Detail(saved.Id)
	if err != nil || current.Name != "parent" || current.Level != TaskLevelParent || len(current.Hosts) != 1 || current.Hosts[0].HostId != initialHost.Id {
		t.Fatalf("failed edit changed task or associations: %+v, %v", current, err)
	}
	if _, err := new(Task).Delete(saved.Id); err != nil {
		t.Fatal(err)
	}
	if count, err := engine.Where("task_id = ?", saved.Id).Count(&TaskHost{}); err != nil || count != 0 {
		t.Fatalf("task delete left %d host links, err=%v", count, err)
	}
}

func TestLegacySchemaMigrationCanRetry(t *testing.T) {
	engine := storageTestDB(t)
	m := new(Migration)
	if err := m.InstallWithEngine(engine); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		engine.DropTables(&User{}, &Task{}, &TaskLog{}, &Host{}, &Setting{}, &LoginLog{}, &TaskHost{})
	})
	for _, col := range []string{"http_method", "retry_interval", "notify_keyword"} {
		if _, err := engine.Exec("ALTER TABLE " + engine.Quote(engine.TableName(&Task{})) + " DROP COLUMN " + col); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := m.upgrade(engine, 130); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := engine.Count(&Setting{}); err != nil || count != 6 {
		t.Fatalf("upgrade retries must preserve a single copy of each default: %d, %v", count, err)
	}
}

func TestEnsureAccountSchemaPreservesLegacyPassword(t *testing.T) {
	engine := storageTestDB(t)
	table := engine.Quote(engine.TableName(&User{}))
	if _, err := engine.Exec("CREATE TABLE " + table + " (password CHAR(32) NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&User{}) })
	legacyHash := "01234567890123456789012345678901"
	if _, err := engine.Exec("INSERT INTO "+table+" (password) VALUES (?)", legacyHash); err != nil {
		t.Fatal(err)
	}
	m := new(Migration)
	for range 2 {
		if err := m.EnsureAccountSchema(engine); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := engine.QueryString("SELECT password, auth_version FROM " + table)
	if err != nil || len(rows) != 1 || rows[0]["password"] != legacyHash || rows[0]["auth_version"] != "" {
		t.Fatalf("legacy password or default changed: %+v, %v", rows, err)
	}
	if _, err := engine.Exec("UPDATE "+table+" SET password = ?", legacyHash+legacyHash); err != nil {
		t.Fatalf("password column did not widen: %v", err)
	}
}

func TestInstallResumesAfterPartialSchema(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.CreateTables(&Host{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		engine.DropTables(&User{}, &Task{}, &TaskLog{}, &Host{}, &Setting{}, &LoginLog{}, &TaskHost{})
	})
	m := new(Migration)
	if err := m.Install(""); err != nil {
		t.Fatalf("install from partial schema: %v", err)
	}
	if _, err := engine.Cols("value").Update(&Setting{Value: "preserved"}, &Setting{Code: MailCode, Key: MailTemplateKey}); err != nil {
		t.Fatal(err)
	}
	if err := m.Install(""); err != nil {
		t.Fatalf("repeated install: %v", err)
	}
	var defaults []Setting
	if err := engine.Find(&defaults); err != nil {
		t.Fatal(err)
	}
	if len(defaults) != 6 {
		t.Fatalf("want 6 defaults, got %d", len(defaults))
	}
	for _, item := range defaults {
		if item.Code == MailCode && item.Key == MailTemplateKey && item.Value != "preserved" {
			t.Errorf("existing mail template was overwritten: %q", item.Value)
		}
	}
}

func TestTaskUpdatePersistsLevel(t *testing.T) {
	engine := storageTestDB(t)
	if err := engine.CreateTables(&Task{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Task{}) })
	parent := &Task{Name: "parent", Level: TaskLevelParent, Protocol: TaskHTTP}
	id, err := parent.Create()
	if err != nil {
		t.Fatal(err)
	}
	parent.Level = TaskLevelChild
	if _, err := parent.UpdateBean(id); err != nil {
		t.Fatal(err)
	}
	var got Task
	if ok, err := engine.ID(id).Get(&got); err != nil || !ok || got.Level != TaskLevelChild {
		t.Fatalf("want saved child level, got %d (found=%t, err=%v)", got.Level, ok, err)
	}
}
