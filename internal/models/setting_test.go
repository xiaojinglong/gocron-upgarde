package models

import (
	"encoding/json"
	"testing"

	"github.com/go-xorm/core"
)

func TestMailJSONOmitsSMTPPassword(t *testing.T) {
	mail := Mail{Host: "smtp.example.test", Password: "test-only-placeholder"}
	raw, err := json.Marshal(mail)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["password"]; ok {
		t.Fatal("mail JSON must not contain the password field")
	}
}

func TestSettingUpdateReturnsDatabaseError(t *testing.T) {
	engine := storageTestDB(t)
	engine.Close()
	setting := new(Setting)
	for name, update := range map[string]func() error{
		"slack":   func() error { return setting.UpdateSlack("url", "template") },
		"mail":    func() error { return setting.UpdateMail(`{"host":"smtp.example.test"}`, "template") },
		"webhook": func() error { return setting.UpdateWebHook("url", "template") },
	} {
		t.Run(name, func(t *testing.T) {
			if err := update(); err == nil {
				t.Fatal("operation unexpectedly succeeded on a closed database")
			}
		})
	}
}

func TestUpdateSlackRollsBackWhenTemplateSettingIsMissing(t *testing.T) {
	engine := storageTestDB(t)
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "notification_regression_"))
	if err := engine.CreateTables(&Setting{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Setting{}) })
	if _, err := engine.Insert(&Setting{Code: SlackCode, Key: SlackUrlKey, Value: "old"}); err != nil {
		t.Fatal(err)
	}
	setting := new(Setting)
	if err := setting.UpdateSlack("new", "template"); err == nil {
		t.Fatal("expected missing template setting to fail the update")
	}
	slack, err := setting.Slack()
	if err != nil || slack.Url != "old" {
		t.Fatalf("URL should be unchanged after rollback, got %+v, %v", slack, err)
	}
}

func TestUpdateMailPreservesStoredPasswordOnBlank(t *testing.T) {
	engine := storageTestDB(t)
	engine.SetTableMapper(core.NewPrefixMapper(core.SnakeMapper{}, "notification_regression_"))
	if err := engine.CreateTables(&Setting{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { engine.DropTables(&Setting{}) })
	if err := seedNotificationSettings(engine); err != nil {
		t.Fatal(err)
	}
	setting := new(Setting)
	if err := setting.UpdateMail(`{"Host":"old.example.test","Port":465,"User":"ops@example.test","Password":"test-only-placeholder"}`, "old"); err != nil {
		t.Fatal(err)
	}
	if err := setting.UpdateMail(`{"Host":"new.example.test","Port":465,"User":"ops@example.test","Password":""}`, "new"); err != nil {
		t.Fatal(err)
	}
	mail, err := setting.Mail()
	if err != nil || mail.Host != "new.example.test" || mail.Template != "new" || mail.Password != "test-only-placeholder" {
		t.Fatal("mail update did not retain the stored password and apply the new settings")
	}
}
