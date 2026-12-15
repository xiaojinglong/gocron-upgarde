package models

import (
	"time"

	"github.com/go-xorm/xorm"
)

const (
	NotificationPending = "pending"
	NotificationLeased  = "leased"
	NotificationSent    = "sent"
	NotificationDead    = "dead"
)

// NotificationOutbox holds one delivery per task log, transport and destination.
// Transport configuration and secrets are resolved at delivery time, not stored here.
type NotificationOutbox struct {
	Id          int64  `xorm:"bigint pk autoincr"`
	TaskLogId   int64  `xorm:"bigint notnull unique(notification_event)"`
	Transport   int8   `xorm:"smallint notnull unique(notification_event)"`
	Destination int    `xorm:"int notnull unique(notification_event)"`
	TaskId      int    `xorm:"int notnull"`
	Payload     string `xorm:"mediumtext notnull"`
	State       string `xorm:"varchar(12) notnull index(ready) index(expires)"`
	Attempts    int    `xorm:"int notnull"`
	ReadyAt     int64  `xorm:"bigint notnull index(ready)"`
	LeaseUntil  int64  `xorm:"bigint notnull index(expires)"`
	LastError   string `xorm:"varchar(64) notnull"`
}

// ClaimNotification atomically leases a ready delivery. The incremented attempt
// count fences completions from workers whose lease was recovered by another worker.
func ClaimNotification(db *xorm.Engine, now time.Time, lease time.Duration, maxAttempts int) (*NotificationOutbox, error) {
	stamp := now.UnixMilli()
	ready := "((state = ? AND ready_at <= ?) OR (state = ? AND lease_until <= ?))"
	args := []interface{}{NotificationPending, stamp, NotificationLeased, stamp}
	for i := 0; i < 4; i++ {
		var row NotificationOutbox
		found, err := db.Where(ready, args...).Asc("id").Get(&row)
		if err != nil || !found {
			return nil, err
		}
		if row.Attempts >= maxAttempts {
			if _, err := db.Table(&row).ID(row.Id).Where(ready, args...).And("attempts = ?", row.Attempts).Update(map[string]interface{}{
				"state": NotificationDead, "payload": "", "lease_until": 0, "ready_at": stamp, "last_error": "attempt_limit",
			}); err != nil {
				return nil, err
			}
			continue
		}
		deadline := now.Add(lease).UnixMilli()
		affected, err := db.Table(&row).ID(row.Id).Where(ready, args...).And("attempts = ?", row.Attempts).Update(map[string]interface{}{
			"state": NotificationLeased, "lease_until": deadline, "attempts": row.Attempts + 1,
		})
		if err != nil {
			return nil, err
		}
		if affected == 1 {
			row.State, row.LeaseUntil, row.Attempts = NotificationLeased, deadline, row.Attempts+1
			return &row, nil
		}
	}
	return nil, nil
}

// FinishNotification settles only the specific lease held by the caller.
// Clear task output for completed rows; the durable audit needs only metadata.
func FinishNotification(db *xorm.Engine, row NotificationOutbox, state string, readyAt time.Time, reason string) (bool, error) {
	changes := map[string]interface{}{"state": state, "ready_at": readyAt.UnixMilli(), "lease_until": 0, "last_error": reason}
	if state == NotificationSent || state == NotificationDead {
		changes["payload"] = ""
	}
	affected, err := db.Table(&row).ID(row.Id).Where("state = ? AND attempts = ?", NotificationLeased, row.Attempts).Update(changes)
	return affected == 1, err
}

func PruneNotifications(db *xorm.Engine, before time.Time) error {
	_, err := db.Where("(state = ? OR state = ?) AND ready_at < ?", NotificationSent, NotificationDead, before.UnixMilli()).Delete(&NotificationOutbox{})
	return err
}
