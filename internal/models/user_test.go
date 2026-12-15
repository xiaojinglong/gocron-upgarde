package models

import (
	"os"
	"strings"
	"testing"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/modules/utils"
)

func newAccountTestDB(t *testing.T) {
	t.Helper()
	dsn := os.Getenv("GOCRON_ACCOUNT_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set GOCRON_ACCOUNT_TEST_MYSQL_DSN to a disposable MySQL database")
	}
	engine, err := xorm.NewEngine("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "acct_model_test_"))
	old := Db
	Db = engine
	t.Cleanup(func() {
		Db = old
		if err := engine.DropTables(&User{}); err != nil {
			t.Error(err)
		}
		engine.Close()
	})
	if err := engine.Sync2(&User{}); err != nil {
		t.Fatal(err)
	}
}

func TestAccountCreateHashesAndSaltsLongPasswords(t *testing.T) {
	newAccountTestDB(t)
	password := strings.Repeat("密码", 20)
	first := &User{Name: "first", Email: "first@example.test", Password: password}
	second := &User{Name: "second", Email: "second@example.test", Password: password}
	for _, account := range []*User{first, second} {
		if _, err := account.Create(); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(account.Password, "bcrypt-sha256:$2") {
			t.Fatal("new account did not get a bcrypt password hash")
		}
		if !new(User).Match(account.Email, password) {
			t.Fatal("correct password did not match")
		}
		if new(User).Match(account.Name, password+"!") {
			t.Fatal("different long password matched")
		}
	}
	if first.Password == second.Password {
		t.Fatal("same password produced identical hashes")
	}
}

func TestAccountLegacyLoginUpgradesStoredCredential(t *testing.T) {
	newAccountTestDB(t)
	password := strings.Repeat("legacy long passphrase ", 4)
	legacy := &User{Name: "legacy", Email: "legacy@example.test", Salt: "a1b2c3", Status: Enabled}
	legacy.Password = utils.Md5(password + legacy.Salt)
	if _, err := Db.Insert(legacy); err != nil {
		t.Fatal(err)
	}
	if new(User).Match(legacy.Name, "wrong password") {
		t.Fatal("incorrect password matched")
	}
	before := new(User)
	if err := before.Find(legacy.Id); err != nil || before.Password != legacy.Password {
		t.Fatal("incorrect password changed the stored credential", err)
	}
	if !new(User).Match(legacy.Email, password) {
		t.Fatal("existing account could not log in")
	}
	updated := new(User)
	if err := updated.Find(legacy.Id); err != nil {
		t.Fatal(err)
	}
	if updated.Password == legacy.Password || updated.Salt != "" {
		t.Fatal("successful login did not replace legacy password data")
	}
	if !new(User).Match(legacy.Name, password) {
		t.Fatal("migrated account could not log in")
	}
}

func TestAccountCreateWithEngineDoesNotUseGlobalDB(t *testing.T) {
	newAccountTestDB(t)
	engine := Db
	Db = nil
	defer func() { Db = engine }()
	account := &User{Name: "install_admin", Email: "install@example.test", Password: "installation password", IsAdmin: 1}
	id, err := account.CreateWithEngine(engine)
	if err != nil || id <= 0 {
		t.Fatalf("create using installation engine: id=%d, error=%v", id, err)
	}
	persisted := new(User)
	found, err := engine.ID(id).Get(persisted)
	if err != nil || !found || persisted.AuthVersion == "" || !persisted.MatchesBootstrapPassword("installation password") {
		t.Fatal("installation engine did not persist the account and its credential", err)
	}
	if persisted.MatchesBootstrapPassword("wrong password") {
		t.Fatal("incorrect bootstrap password matched")
	}
	persisted.Status = Disabled
	if persisted.MatchesBootstrapPassword("installation password") {
		t.Fatal("disabled bootstrap account matched")
	}
	persisted.Status, persisted.IsAdmin = Enabled, 0
	if persisted.MatchesBootstrapPassword("installation password") {
		t.Fatal("ordinary account matched bootstrap verification")
	}
}
