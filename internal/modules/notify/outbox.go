package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/logger"
)

const (
	outboxPoll        = time.Second
	outboxLease       = 90 * time.Second
	outboxSendTimeout = 30 * time.Second
	outboxMaxAttempts = 5
	outboxRetention   = 30 * 24 * time.Hour
	outboxTextLimit   = 8 * 1024
)

type outboxPayload struct {
	Name, Status, Output, Remark string
}

// Enqueue records the requested deliveries in the caller's task-result transaction.
// All deliveries are committed or rolled back together with the task result.
func Enqueue(session *xorm.Session, taskLogID int64, msg Message) error {
	transport, ok := msg["task_type"].(int8)
	if !ok || transport < 1 || transport > 3 || taskLogID <= 0 {
		return errors.New("invalid notification transport or task log ID")
	}
	destinations := []int{0}
	if transport != 3 {
		receivers, _ := msg["task_receiver_id"].(string)
		destinations = nil
		seen := make(map[int]bool)
		for _, receiver := range strings.Split(receivers, ",") {
			id, err := strconv.Atoi(strings.TrimSpace(receiver))
			if err != nil || id <= 0 || seen[id] {
				continue
			}
			seen[id] = true
			destinations = append(destinations, id)
		}
	}
	value := func(key string) string {
		text, _ := msg[key].(string)
		if len(text) <= outboxTextLimit {
			return text
		}
		end := outboxTextLimit
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		return text[:end] + "\n[notification content truncated]"
	}
	payload, err := json.Marshal(outboxPayload{value("name"), value("status"), value("output"), value("remark")})
	if err != nil {
		return errors.New("encode notification payload")
	}
	stamp := time.Now().UnixMilli()
	for _, destination := range destinations {
		if _, err := session.Insert(&models.NotificationOutbox{
			TaskLogId: taskLogID, Transport: transport, Destination: destination,
			TaskId: taskID(msg), Payload: string(payload), State: models.NotificationPending, ReadyAt: stamp,
		}); err != nil {
			return errors.New("insert notification outbox delivery")
		}
	}
	return nil
}

// StartOutbox starts a leased worker. Other scheduler processes may concurrently
// run workers on the same DB. Cancellation stops polling and cancels transport I/O.
func StartOutbox(ctx context.Context, db *xorm.Engine) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		runOutbox(ctx, db)
	}()
	return done
}

func runOutbox(ctx context.Context, db *xorm.Engine) {
	var pruneAt time.Time
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if ctx.Err() != nil {
				return
			}
			now := time.Now()
			if now.After(pruneAt) {
				if err := models.PruneNotifications(db, now.Add(-outboxRetention)); err != nil {
					logger.Warn("notification outbox: cannot prune completed rows")
				}
				pruneAt = now.Add(time.Hour)
			}
			if ctx.Err() != nil {
				return
			}
			row, err := models.ClaimNotification(db, now, outboxLease, outboxMaxAttempts)
			if err != nil {
				logger.Warn("notification outbox: cannot claim delivery")
			}
			if row == nil {
				timer.Reset(outboxPoll)
				continue
			}
			processOutbox(ctx, db, *row)
			timer.Reset(0)
		}
	}
}

func processOutbox(ctx context.Context, db *xorm.Engine, row models.NotificationOutbox) {
	transportCtx, cancel := context.WithTimeout(ctx, outboxSendTimeout)
	retry, err := deliverOutbox(transportCtx, db, row)
	cancel()
	state, reason, readyAt := models.NotificationSent, "", time.Now()
	if err != nil {
		state, reason = models.NotificationDead, err.Error()
		if retry && row.Attempts < outboxMaxAttempts {
			state = models.NotificationPending
			readyAt = readyAt.Add(5 * time.Second << (row.Attempts - 1))
		}
	}
	updated, dbErr := models.FinishNotification(db, row, state, readyAt, reason)
	if dbErr != nil || !updated {
		logger.Warnf("notification outbox: cannot settle delivery=%d task=%d attempt=%d", row.Id, row.TaskId, row.Attempts)
		return
	}
	if err != nil {
		logger.Warnf("notification outbox: delivery=%d task=%d transport=%d attempt=%d state=%s reason=%s", row.Id, row.TaskId, row.Transport, row.Attempts, state, reason)
	}
}

func outboxKey(taskLogID int64, transport int8, destination int) string {
	return fmt.Sprintf("gocron-%d-%d-%d", taskLogID, transport, destination)
}

func deliverOutbox(ctx context.Context, db *xorm.Engine, row models.NotificationOutbox) (bool, error) {
	var payload outboxPayload
	if err := json.Unmarshal([]byte(row.Payload), &payload); err != nil {
		return false, errors.New("invalid notification payload")
	}
	msg := Message{"task_id": row.TaskId, "name": payload.Name, "status": payload.Status, "output": payload.Output, "remark": payload.Remark}
	key := outboxKey(row.TaskLogId, row.Transport, row.Destination)
	setting := new(models.Setting)
	switch row.Transport {
	case 1:
		mail, err := setting.MailFrom(db)
		if err != nil {
			return true, errors.New("cannot read SMTP configuration")
		}
		if mail.Host == "" || mail.Port == 0 || mail.User == "" || mail.Password == "" {
			return false, errors.New("incomplete SMTP configuration")
		}
		for _, receiver := range mail.MailUsers {
			if receiver.Id != row.Destination {
				continue
			}
			body, err := parseNotifyTemplate(mail.Template, msg)
			if err != nil {
				return false, errors.New("cannot render SMTP template")
			}
			return sendOutboxMail(ctx, mail, receiver.Email, body)
		}
		return false, errors.New("SMTP recipient not configured")
	case 2:
		slack, err := setting.SlackFrom(db)
		if err != nil {
			return true, errors.New("cannot read Slack configuration")
		}
		for _, channel := range slack.Channels {
			if channel.Id != row.Destination {
				continue
			}
			body, err := parseNotifyTemplate(slack.Template, msg)
			if err != nil {
				return false, errors.New("cannot render Slack template")
			}
			return postJSONWithKey(ctx, slack.Url, formatSlack(html.UnescapeString(body), channel.Name), key)
		}
		return false, errors.New("Slack channel not configured")
	case 3:
		webhook, err := setting.WebhookFrom(db)
		if err != nil {
			return true, errors.New("cannot read webhook configuration")
		}
		body, err := renderWebhookTemplate(webhook.Template, msg)
		if err != nil {
			return false, err
		}
		return postJSONWithKey(ctx, webhook.Url, string(body), key)
	default:
		return false, errors.New("unsupported notification transport")
	}
}
