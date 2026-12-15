package models

import (
	"os"
	"strings"
	"testing"

	"github.com/ouqiang/gocron/internal/modules/setting"
)

func TestMySQLConnectionUpgradesLegacyCharset(t *testing.T) {
	for _, charset := range []string{"", "utf8", "utf8mb3", "utf8mb4"} {
		var s setting.Setting
		s.Db.Engine, s.Db.Charset = "mysql", charset
		if !strings.Contains(getDbEngineDSN(&s), "charset=utf8mb4&") {
			t.Fatalf("legacy charset %q did not negotiate utf8mb4", charset)
		}
	}
}

func TestMySQLUnicodeInstall(t *testing.T) {
	password := os.Getenv("GOCRON_MYSQL_FIXTURE_PASSWORD")
	if password == "" {
		t.Skip("requires an isolated database named gc_fixture")
	}
	var s setting.Setting
	s.Db.Engine, s.Db.Host, s.Db.Port = "mysql", "127.0.0.1", 3306
	s.Db.User, s.Db.Password, s.Db.Database = "root", password, "gc_fixture"
	s.Db.Prefix, s.Db.Charset = "compat57_", "utf8"
	db, err := OpenDb(&s)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := new(Migration).InstallWithEngine(db); err != nil {
		t.Fatal(err)
	}
	var charset string
	if err := db.DB().QueryRow("SELECT @@character_set_connection").Scan(&charset); err != nil || charset != "utf8mb4" {
		t.Fatalf("connection=%s err=%v", charset, err)
	}
	for _, bean := range []any{&User{}, &Task{}, &Host{}, &Setting{}, &LoginLog{}, &TaskHost{}, &TaskLog{}, &NotificationOutbox{}, &OperationAudit{}} {
		name := db.TableName(bean, false)
		if err := db.DB().QueryRow("SELECT TABLE_COLLATION FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME=?", name).Scan(&charset); err != nil || !strings.HasPrefix(charset, "utf8mb4_") {
			t.Fatalf("table=%s collation=%s err=%v", name, charset, err)
		}
	}
	const value = "订单同步成功 ✅ 🚀"
	log := TaskLog{Name: "中文任务", Result: value, Status: Finish}
	if _, err := db.Insert(&log); err != nil {
		t.Fatal(err)
	}
	var got TaskLog
	if ok, err := db.ID(log.Id).Get(&got); err != nil || !ok || got.Result != value {
		t.Fatalf("round trip failed: %v", err)
	}
}
