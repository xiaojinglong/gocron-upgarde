package models

import (
	"fmt"
	"math"

	"github.com/go-xorm/xorm"
)

type TaskHost struct {
	Id     int   `json:"id" xorm:"int pk autoincr"`
	TaskId int   `json:"task_id" xorm:"int not null index"`
	HostId int16 `json:"host_id" xorm:"smallint not null index"`
}

type TaskHostDetail struct {
	TaskHost `xorm:"extends"`
	Name     string `json:"name"`
	Port     int    `json:"port"`
	Alias    string `json:"alias"`
}

func (TaskHostDetail) TableName() string {
	return TablePrefix + "task_host"
}

func hostTableName() []string {
	return []string{TablePrefix + "host", "h"}
}

func (th *TaskHost) Remove(taskId int) error {
	return th.remove(Db, taskId)
}

func (th *TaskHost) remove(session xorm.Interface, taskId int) error {
	_, err := session.Where("task_id = ?", taskId).Delete(new(TaskHost))

	return err
}

func (th *TaskHost) Add(taskId int, hostIds []int) error {
	_, err := Db.Transaction(func(session *xorm.Session) (interface{}, error) {
		if len(hostIds) > 0 {
			if err := validateTaskHosts(session, hostIds); err != nil {
				return nil, err
			}
		}
		return nil, th.replace(session, taskId, hostIds)
	})
	return err
}

func (th *TaskHost) replace(session *xorm.Session, taskId int, hostIds []int) error {
	if err := th.remove(session, taskId); err != nil {
		return err
	}
	if len(hostIds) == 0 {
		return nil
	}

	taskHosts := make([]TaskHost, len(hostIds))
	for i, value := range hostIds {
		taskHosts[i].TaskId = taskId
		taskHosts[i].HostId = int16(value)
	}

	_, err := session.Insert(&taskHosts)

	return err
}

func (th *TaskHost) GetHostIdsByTaskId(taskId int) ([]TaskHostDetail, error) {
	return th.getHosts(Db, taskId)
}

func (th *TaskHost) getHosts(session xorm.Interface, taskId int) ([]TaskHostDetail, error) {
	list := make([]TaskHostDetail, 0)
	fields := "th.id,th.host_id,h.alias,h.name,h.port"
	err := session.Alias("th").
		Join("INNER", hostTableName(), "th.host_id=h.id").
		Where("th.task_id = ?", taskId).
		Cols(fields).
		Find(&list)

	return list, err
}

func validateTaskHosts(session *xorm.Session, hostIDs []int) error {
	if len(hostIDs) == 0 {
		return fmt.Errorf("%w: select at least one host", ErrInvalidTaskHosts)
	}
	seen := make(map[int]bool, len(hostIDs))
	for _, id := range hostIDs {
		if id <= 0 || id > math.MaxInt16 || seen[id] {
			return fmt.Errorf("%w: invalid or duplicate host ID %d", ErrInvalidTaskHosts, id)
		}
		seen[id] = true
	}
	var hosts []Host
	if err := session.In("id", hostIDs).Cols("id").Find(&hosts); err != nil {
		return err
	}
	if len(hosts) != len(hostIDs) {
		return fmt.Errorf("%w: one or more hosts do not exist", ErrInvalidTaskHosts)
	}
	return nil
}

func (th *TaskHost) GetTaskIdsByHostId(hostId int16) ([]interface{}, error) {
	list := make([]TaskHost, 0)
	err := Db.Where("host_id = ?", hostId).Cols("task_id").Find(&list)
	if err != nil {
		return nil, err
	}

	taskIds := make([]interface{}, len(list))
	for i, value := range list {
		taskIds[i] = value.TaskId
	}

	return taskIds, err
}

// 判断主机id是否有引用
func (th *TaskHost) HostIdExist(hostId int16) (bool, error) {
	count, err := Db.Where("host_id = ?", hostId).Count(th)

	return count > 0, err
}
