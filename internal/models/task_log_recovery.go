package models

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/go-xorm/xorm"
)

// ReconcileInterruptedTaskLogs marks unfinished runs from a previous scheduler
// session as interrupted; their external work may already have happened, so
// this function never replays them. Call only after acquiring the scheduler
// lease and before starting the scheduler.
func ReconcileInterruptedTaskLogs(ctx context.Context, engine *xorm.Engine) (int64, error) {
	return reconcileInterruptedTaskLogs(ctx, engine, engine.DB())
}

// ReconcileInterruptedTaskLogs issues the update on the advisory-lock session
// so it cannot continue on a different session after a disconnect.
func (l *SchedulerLease) ReconcileInterruptedTaskLogs(ctx context.Context, engine *xorm.Engine) (int64, error) {
	if err := l.Check(ctx); err != nil {
		return 0, err
	}
	return reconcileInterruptedTaskLogs(ctx, engine, l.conn)
}

func reconcileInterruptedTaskLogs(ctx context.Context, engine *xorm.Engine, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}) (int64, error) {
	table := engine.Quote(engine.TableName(&TaskLog{}))
	query := fmt.Sprintf("UPDATE %s SET status = ?, result = ?, end_time = CURRENT_TIMESTAMP WHERE status = ?", table)
	if engine.DriverName() == "postgres" {
		query = fmt.Sprintf("UPDATE %s SET status = $1, result = $2, end_time = CURRENT_TIMESTAMP WHERE status = $3", table)
	}
	result, err := db.ExecContext(ctx, query, Cancel,
		"Scheduler interrupted before recording the outcome; execution may have completed. Not replayed.", Running)
	if err != nil {
		return 0, fmt.Errorf("reconcile interrupted task logs: %w", err)
	}
	return result.RowsAffected()
}
