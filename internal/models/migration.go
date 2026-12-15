package models

import (
	"fmt"
	"strings"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/modules/logger"
)

type Migration struct{}

var notificationDefaults = []Setting{
	{Code: SlackCode, Key: SlackUrlKey},
	{Code: SlackCode, Key: SlackTemplateKey, Value: slackTemplate},
	{Code: MailCode, Key: MailServerKey},
	{Code: MailCode, Key: MailTemplateKey, Value: emailTemplate},
	{Code: WebhookCode, Key: WebhookTemplateKey, Value: webhookTemplate},
	{Code: WebhookCode, Key: WebhookUrlKey},
}

// Install is kept for callers using the active database.
func (m *Migration) Install(_ string) error {
	return m.InstallWithEngine(Db)
}

// InstallWithEngine completes a fresh or interrupted installation. It does not
// publish the engine as the active database or overwrite configured settings.
func (m *Migration) InstallWithEngine(engine *xorm.Engine) error {
	if err := engine.Sync2(&User{}, &Task{}, &Host{}, &Setting{}, &LoginLog{}, &TaskHost{}, &NotificationOutbox{}, &OperationAudit{}, &HostProgram{}); err != nil {
		return err
	}
	// Sync2 drops indexes not declared on the bean. The task log has an
	// independently managed online index; use additive schema sync here.
	if err := engine.Sync(&TaskLog{}); err != nil {
		return err
	}
	if err := ensureTaskCommandLength(engine); err != nil {
		return err
	}
	if err := m.EnsureDashboardIndex(engine); err != nil {
		return err
	}
	return seedNotificationSettings(engine)
}

func (m *Migration) EnsureNotificationSchema(engine *xorm.Engine) error {
	return engine.Sync2(&NotificationOutbox{})
}

func (m *Migration) EnsureExecutionLogSchema(engine *xorm.Engine) error {
	if err := addMigrationColumn(engine, &Task{}, "disable_execution_log", "BOOLEAN NOT NULL DEFAULT FALSE"); err != nil {
		return err
	}
	if err := addMigrationColumn(engine, &TaskLog{}, "details_omitted", "BOOLEAN NOT NULL DEFAULT FALSE"); err != nil {
		return err
	}
	return ensureTaskCommandLength(engine)
}

// Widen legacy varchar columns without shrinking larger or unbounded columns.
func ensureTaskCommandLength(engine *xorm.Engine) error {
	for _, model := range []any{&Task{}, &TaskLog{}} {
		name := engine.TableName(model)
		_, columns, err := engine.Dialect().GetColumns(name)
		if err != nil {
			return err
		}
		col := columns["command"]
		if col == nil {
			return fmt.Errorf("missing command column in %s", name)
		}
		if col.Length <= 0 || col.Length >= MaxTaskCommandLength || !strings.EqualFold(col.SQLType.Name, core.Varchar) {
			continue
		}
		var change string
		switch engine.Dialect().DBType() {
		case core.MYSQL:
			change = "MODIFY COLUMN command VARCHAR(%d) NOT NULL"
		case core.POSTGRES:
			change = "ALTER COLUMN command TYPE VARCHAR(%d)"
		default:
			return fmt.Errorf("unsupported database dialect: %s", engine.Dialect().DBType())
		}
		if _, err := engine.Exec("ALTER TABLE " + engine.Quote(name) + " " + fmt.Sprintf(change, MaxTaskCommandLength)); err != nil {
			return fmt.Errorf("widen %s.command: %w", name, err)
		}
	}
	return nil
}

func seedNotificationSettings(engine *xorm.Engine) error {
	_, err := engine.Transaction(func(session *xorm.Session) (interface{}, error) {
		for _, value := range notificationDefaults {
			found, err := session.Exist(&Setting{Code: value.Code, Key: value.Key})
			if err != nil {
				return nil, err
			}
			if !found {
				if _, err := session.Insert(&value); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	})
	return err
}

// EnsureAccountSchema widens the legacy password column without rewriting
// passwords and adds the session generation column if needed. It is safe to
// run on startup regardless of the historical migration version marker.
func (m *Migration) EnsureAccountSchema(engine *xorm.Engine) error {
	tableName := engine.TableName(&User{})
	_, columns, err := engine.Dialect().GetColumns(tableName)
	if err != nil {
		return err
	}
	password := columns["password"]
	if password == nil {
		return fmt.Errorf("missing password column in %s", tableName)
	}
	table := engine.Quote(tableName)
	if strings.EqualFold(password.SQLType.Name, core.Char) || (password.Length > 0 && password.Length < 128) {
		var sql string
		switch engine.Dialect().DBType() {
		case core.MYSQL:
			sql = fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN password VARCHAR(128) NOT NULL", table)
		case core.POSTGRES:
			sql = fmt.Sprintf("ALTER TABLE %s ALTER COLUMN password TYPE VARCHAR(128)", table)
		default:
			return fmt.Errorf("unsupported database dialect: %s", engine.Dialect().DBType())
		}
		if _, err := engine.Exec(sql); err != nil {
			return err
		}
	}
	if columns["auth_version"] == nil {
		_, err := engine.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN auth_version VARCHAR(32) NOT NULL DEFAULT ''", table))
		return err
	}
	return nil
}

// Upgrade replays migrations from the recorded version. DDL and DML are
// deliberately separated: MySQL commits implicitly around ALTER TABLE, so a
// transaction cannot atomically protect all migration steps on both databases.
func (m *Migration) Upgrade(oldVersionID int) {
	if err := m.upgrade(Db, oldVersionID); err != nil {
		logger.Fatal(err)
	}
}

func (m *Migration) upgrade(engine *xorm.Engine, oldVersionID int) error {
	if oldVersionID == 120 {
		return fmt.Errorf("database version 1.2 does not support automatic upgrade")
	}
	steps := []struct {
		version int
		update  func(*xorm.Engine) error
	}{
		{110, m.upgradeFor110},
		{122, m.upgradeFor122},
		{130, m.upgradeFor130},
		{140, m.upgradeFor140},
		{150, m.upgradeFor150},
	}
	for _, step := range steps {
		if step.version <= oldVersionID {
			continue
		}
		if err := step.update(engine); err != nil {
			return fmt.Errorf("upgrade database to version %d: %w", step.version, err)
		}
	}
	return nil
}

func migrationColumnExists(engine *xorm.Engine, table interface{}, name string) (bool, error) {
	_, columns, err := engine.Dialect().GetColumns(engine.TableName(table))
	return columns[name] != nil, err
}

func addMigrationColumn(engine *xorm.Engine, table interface{}, name, definition string) error {
	if found, err := migrationColumnExists(engine, table, name); err != nil || found {
		return err
	}
	_, err := engine.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s",
		engine.Quote(engine.TableName(table)), engine.Quote(name), definition))
	return err
}

func (m *Migration) upgradeFor110(engine *xorm.Engine) error {
	if err := engine.Sync2(&TaskHost{}); err != nil {
		return err
	}
	if found, err := migrationColumnExists(engine, &Task{}, "host_id"); err != nil || !found {
		return err
	}
	tasks := engine.Quote(engine.TableName(&Task{}))
	hosts := engine.Quote(engine.TableName(&TaskHost{}))
	if _, err := engine.Exec(fmt.Sprintf(`INSERT INTO %s (task_id, host_id)
		SELECT t.id, t.host_id FROM %s t WHERE t.host_id > 0
		AND NOT EXISTS (SELECT 1 FROM %s h WHERE h.task_id = t.id AND h.host_id = t.host_id)`, hosts, tasks, hosts)); err != nil {
		return err
	}
	_, err := engine.Exec(fmt.Sprintf("ALTER TABLE %s DROP COLUMN host_id", tasks))
	return err
}

func (m *Migration) upgradeFor122(engine *xorm.Engine) error {
	return addMigrationColumn(engine, &Task{}, "tag", "VARCHAR(32) NOT NULL DEFAULT ''")
}

func (m *Migration) upgradeFor130(engine *xorm.Engine) error {
	if found, err := migrationColumnExists(engine, &User{}, "deleted"); err != nil || !found {
		return err
	}
	_, err := engine.Exec(fmt.Sprintf("ALTER TABLE %s DROP COLUMN deleted", engine.Quote(engine.TableName(&User{}))))
	return err
}

func (m *Migration) upgradeFor140(engine *xorm.Engine) error {
	if err := addMigrationColumn(engine, &Task{}, "retry_interval", "SMALLINT NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	typ := "SMALLINT"
	if engine.Dialect().DBType() == core.MYSQL {
		typ = "TINYINT"
	}
	return addMigrationColumn(engine, &Task{}, "http_method", typ+" NOT NULL DEFAULT 1")
}

func (m *Migration) upgradeFor150(engine *xorm.Engine) error {
	if err := addMigrationColumn(engine, &Task{}, "notify_keyword", "VARCHAR(128) NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	return seedNotificationSettings(engine)
}
