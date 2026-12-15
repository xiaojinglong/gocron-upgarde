package install

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/lib/pq"
	"github.com/ouqiang/gocron/internal/modules/app"
	"gopkg.in/macaron.v1"
)

func TestInstallDatabaseErrorMessagesAreActionable(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&mysql.MySQLError{Number: 1049}, "请先创建"}, {&pq.Error{Code: "3D000"}, "请先创建"},
		{&mysql.MySQLError{Number: 1045}, "用户名和密码"}, {&pq.Error{Code: "28P01"}, "用户名和密码"},
		{&mysql.MySQLError{Number: 1044}, "权限"}, {&pq.Error{Code: "42501"}, "权限"},
		{&mysql.MySQLError{Number: 1050}, "表前缀"}, {&pq.Error{Code: "42P07"}, "表前缀"},
		{&mysql.MySQLError{Number: 1366}, "utf8mb4"},
		{errors.New("sensitive"), "主机"},
	} {
		got := databaseMessage("gc_fixture", fmt.Errorf("sensitive: %w", tc.err), "连接")
		if !strings.Contains(got, tc.want) || strings.Contains(got, "sensitive") {
			t.Errorf("unexpected message: %s", got)
		}
	}
}

func TestInstallPreflight(t *testing.T) {
	dsn := os.Getenv("GOCRON_INSTALL_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable database")
	}
	db, err := xorm.NewEngine(os.Getenv("GOCRON_INSTALL_TEST_DRIVER"), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "probe_"))
	if _, err = db.Exec("CREATE TABLE probe_task (sentinel INT)"); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP TABLE probe_task")
	msg := tableConflict(context.Background(), db, "gc_fixture")
	if !strings.Contains(msg, "probe_task") || !strings.Contains(msg, "表前缀") {
		t.Fatalf("conflict: %s", msg)
	}
	db.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "new_"))
	if msg := tableConflict(context.Background(), db, "gc_fixture"); msg != "" {
		t.Fatalf("unrelated table: %s", msg)
	}
}

func TestStoreRejectsMissingDatabaseAndConflictBeforeConfig(t *testing.T) {
	if os.Getenv("GOCRON_INSTALL_TEST_HOST") == "" {
		t.Skip("requires isolated database host")
	}
	form := InstallForm{DbType: os.Getenv("GOCRON_INSTALL_TEST_DRIVER"), DbHost: os.Getenv("GOCRON_INSTALL_TEST_HOST"), DbPort: 3306, DbUsername: "root", DbPassword: "fixture_only", DbName: "missing_fixture_db", DbTablePrefix: "check_"}
	if form.DbType == "postgres" {
		form.DbUsername, form.DbPort = "postgres", 5432
	}
	old := app.AppConfig
	app.AppConfig = filepath.Join(t.TempDir(), "app.ini")
	defer func() { app.AppConfig = old }()
	server := macaron.New()
	server.Post("/install", func(ctx *macaron.Context) string { return Store(ctx, form) })
	check := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		server.ServeHTTP(w, httptest.NewRequest("POST", "/install", nil))
		var response struct {
			Code    int
			Message string
		}
		if json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Code == 0 || !strings.Contains(response.Message, want) || strings.Contains(response.Message, form.DbPassword) {
			t.Fatalf("unexpected install result %d: %s", response.Code, response.Message)
		}
		if _, err := os.Stat(app.AppConfig); !os.IsNotExist(err) {
			t.Fatal("configuration changed before checks passed")
		}
	}
	check("请先创建")
	form.DbName = "gc_fixture"
	db, err := xorm.NewEngine(form.DbType, os.Getenv("GOCRON_INSTALL_TEST_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE check_task (sentinel INT)"); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP TABLE check_task")
	check("check_task")
}
