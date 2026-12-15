package models

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/go-xorm/xorm"
)

// LoadSchedulerTasks obtains one cancellable snapshot of enabled parent tasks
// and their endpoints. Xorm's Find API does not support query contexts.
func LoadSchedulerTasks(ctx context.Context, engine *xorm.Engine) ([]Task, error) {
	table := func(bean any) string { return engine.Quote(engine.TableName(bean)) }
	query := fmt.Sprintf(`SELECT t.id, t.name, t.level, t.dependency_task_id,
		t.dependency_status, t.spec, t.protocol, t.command, t.http_method, t.timeout,
		t.multi, t.retry_times, t.retry_interval, t.notify_status, t.notify_type,
		t.notify_receiver_id, t.notify_keyword, t.disable_execution_log, t.tag, t.remark, t.status,
		h.id, h.name, h.alias, h.port, th.id
		FROM %s t LEFT JOIN %s th ON th.task_id = t.id
		LEFT JOIN %s h ON h.id = th.host_id
		WHERE t.status = %d AND t.level = %d
		AND (t.deleted IS NULL OR t.deleted = '0001-01-01 00:00:00')
		ORDER BY t.id, th.id`, table(&Task{}), table(&TaskHost{}), table(&Host{}), Enabled, TaskLevelParent)
	rows, err := engine.DB().QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []Task
	for rows.Next() {
		var task Task
		var hostID, hostPort, linkID sql.NullInt64
		var hostName, hostAlias sql.NullString
		if err := rows.Scan(&task.Id, &task.Name, &task.Level, &task.DependencyTaskId,
			&task.DependencyStatus, &task.Spec, &task.Protocol, &task.Command, &task.HttpMethod, &task.Timeout,
			&task.Multi, &task.RetryTimes, &task.RetryInterval, &task.NotifyStatus, &task.NotifyType,
			&task.NotifyReceiverId, &task.NotifyKeyword, &task.DisableExecutionLog, &task.Tag, &task.Remark, &task.Status,
			&hostID, &hostName, &hostAlias, &hostPort, &linkID); err != nil {
			return nil, err
		}
		if len(tasks) == 0 || tasks[len(tasks)-1].Id != task.Id {
			tasks = append(tasks, task)
		}
		if hostID.Valid {
			last := &tasks[len(tasks)-1]
			last.Hosts = append(last.Hosts, TaskHostDetail{
				TaskHost: TaskHost{Id: int(linkID.Int64), TaskId: task.Id, HostId: int16(hostID.Int64)},
				Name:     hostName.String, Port: int(hostPort.Int64), Alias: hostAlias.String,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return tasks, nil
}
