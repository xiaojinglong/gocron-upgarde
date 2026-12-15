package models

import (
	"crypto/sha256"
	"fmt"

	"github.com/go-xorm/core"
	"github.com/go-xorm/xorm"
)

// EnsureDashboardIndex adds a secondary index without rebuilding the table.
// Keep this outside a transaction because PostgreSQL builds it concurrently.
func (*Migration) EnsureDashboardIndex(db *xorm.Engine) error {
	name := db.TableName(&TaskLog{})
	table := db.Quote(name)
	// PostgreSQL indexes are schema-global; distinguish tables with different
	// configured prefixes without exceeding either engine's identifier limit.
	suffix := sha256.Sum256([]byte(name))
	indexName := fmt.Sprintf("gocron_task_log_start_time_%x", suffix[:8])
	index := db.Quote(indexName)
	switch db.Dialect().DBType() {
	case core.MYSQL:
		indexes, err := db.Dialect().GetIndexes(name)
		if err != nil {
			return err
		}
		for _, existing := range indexes {
			if len(existing.Cols) > 0 && existing.Cols[0] == "start_time" {
				return nil
			}
		}
		_, err = db.Exec("ALTER TABLE " + table + " ADD INDEX " + index + " (start_time), ALGORITHM=INPLACE, LOCK=NONE")
		return err
	case core.POSTGRES:
		// Failed/interrupted concurrent builds can leave a named invalid
		// index. Inspect validity explicitly so a retry actually repairs it.
		var state struct {
			Valid bool
		}
		found, err := db.SQL(`SELECT i.indisvalid AS valid FROM pg_index i
			JOIN pg_class c ON c.oid = i.indexrelid
			WHERE i.indrelid = to_regclass(?) AND c.relname = ?`, table, indexName).Get(&state)
		if err != nil || (found && state.Valid) {
			return err
		}
		if found {
			if _, err := db.Exec("DROP INDEX CONCURRENTLY " + index); err != nil {
				return err
			}
		}
		_, err = db.Exec("CREATE INDEX CONCURRENTLY " + index + " ON " + table + " (start_time)")
		return err
	default:
		return fmt.Errorf("unsupported dashboard index dialect: %s", db.Dialect().DBType())
	}
}
