package service

import (
	"strings"
	"time"

	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/notify"
)

func afterExecJob(task models.Task, result TaskResult, runID int64) {
	changed, err := persistOutcome(task, result, runID)
	if err != nil {
		logger.Errorf("写入运行结果及通知失败#运行ID-%d", runID)
		return
	}
	if changed {
		execDependencyTask(task, result)
	}
}

func persistOutcome(task models.Task, result TaskResult, runID int64) (bool, error) {
	if task.DisableExecutionLog {
		// No task_log row exists. Still deliver configured notifications and
		// allow afterExecJob to schedule dependencies when finalization succeeds.
		msg := notificationMessage(task, result)
		if msg == nil {
			return true, nil
		}
		_, err := models.Db.Transaction(func(session *xorm.Session) (interface{}, error) {
			return nil, notify.Enqueue(session, runID, msg)
		})
		return err == nil, err
	}
	status := models.Finish
	if result.Err != nil {
		status = models.Failure
	}
	changed, err := models.Db.Transaction(func(session *xorm.Session) (interface{}, error) {
		count, err := session.NoAutoTime().Table(&models.TaskLog{}).ID(runID).Where("status = ?", models.Running).Update(models.CommonMap{
			"retry_times": result.RetryTimes, "status": status, "result": executionLogText(task, result.Result), "end_time": time.Now(),
		})
		if err != nil || count != 1 {
			return false, err
		}
		if msg := notificationMessage(task, result); msg != nil {
			if err := notify.Enqueue(session, runID, msg); err != nil {
				return false, err
			}
		}
		return true, nil
	})
	return changed == true, err
}

func executionLogText(task models.Task, value string) string {
	if task.DisableExecutionLog {
		return ""
	}
	return value
}

func notificationMessage(task models.Task, result TaskResult) notify.Message {
	switch task.NotifyStatus {
	case 1:
		if result.Err == nil {
			return nil
		}
	case 2:
	case 3:
		if task.NotifyKeyword == "" || !strings.Contains(result.Result, task.NotifyKeyword) {
			return nil
		}
	default:
		return nil
	}
	switch task.NotifyType {
	case 1, 2:
		if task.NotifyReceiverId == "" {
			return nil
		}
	case 3:
	default:
		// Unsupported legacy settings must not roll back the task outcome.
		return nil
	}
	status := "成功"
	if result.Err != nil {
		status = "失败"
	}
	return notify.Message{
		"task_type": task.NotifyType, "task_receiver_id": task.NotifyReceiverId,
		"name": task.Name, "output": executionLogText(task, result.Result), "status": status,
		"task_id": task.Id, "remark": task.Remark,
	}
}
