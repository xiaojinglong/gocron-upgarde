package models

import (
	"fmt"
	"time"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
)

// OperationAudit accepts only a fixed action/resource/outcome and structured
// account and target identifiers; it has no field for request or response data.
type OperationAudit struct {
	ID         int64     `json:"id" xorm:"'id' bigint pk autoincr"`
	ActorID    int       `json:"actor_id" xorm:"'actor_id' int notnull default 0"`
	Actor      string    `json:"actor" xorm:"varchar(32) notnull"`
	Action     string    `json:"action" xorm:"varchar(32) notnull"`
	Resource   string    `json:"resource" xorm:"varchar(32) notnull"`
	ResourceID int64     `json:"resource_id" xorm:"'resource_id' bigint notnull default 0"`
	Outcome    string    `json:"outcome" xorm:"varchar(8) notnull"`
	Created    time.Time `json:"created" xorm:"datetime notnull created"`
}

func (*Migration) EnsureOperationAuditSchema(db *xorm.Engine) error {
	name := db.TableName(&OperationAudit{})
	exists, err := db.IsTableExist(name)
	if err != nil {
		return err
	}
	if exists {
		_, columns, err := db.Dialect().GetColumns(name)
		if err != nil {
			return err
		}
		// An earlier schema used XORM's default acronym splitting. Rename in
		// place so the primary key, generated IDs and audit history survive.
		for _, c := range []struct{ from, to, mysqlType string }{
			{"i_d", "id", "BIGINT NOT NULL AUTO_INCREMENT"},
			{"actor_i_d", "actor_id", "INT NOT NULL DEFAULT 0"},
			{"resource_i_d", "resource_id", "BIGINT NOT NULL DEFAULT 0"},
		} {
			if columns[c.from] == nil {
				continue
			}
			if columns[c.to] != nil {
				return fmt.Errorf("ambiguous operation audit schema: both %s and %s exist", c.from, c.to)
			}
			var statement string
			switch db.Dialect().DBType() {
			case core.MYSQL:
				statement = fmt.Sprintf("ALTER TABLE %s CHANGE COLUMN %s %s %s", db.Quote(name), db.Quote(c.from), db.Quote(c.to), c.mysqlType)
			case core.POSTGRES:
				statement = fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s", db.Quote(name), db.Quote(c.from), db.Quote(c.to))
			default:
				return fmt.Errorf("unsupported audit migration dialect: %s", db.Dialect().DBType())
			}
			if _, err := db.Exec(statement); err != nil {
				return err
			}
		}
	}
	return db.Sync2(&OperationAudit{})
}

func ListOperationAudit(db *xorm.Engine, beforeID int64, limit int) ([]OperationAudit, error) {
	entries := make([]OperationAudit, 0, limit)
	session := db.Desc("id").Limit(limit)
	defer session.Close()
	if beforeID > 0 {
		session.Where("id < ?", beforeID)
	}
	err := session.Find(&entries)
	return entries, err
}
