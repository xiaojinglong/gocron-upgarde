package models

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/go-xorm/xorm"
)

type Setting struct {
	Id    int    `xorm:"int pk autoincr"`
	Code  string `xorm:"varchar(32) notnull"`
	Key   string `xorm:"varchar(64) notnull"`
	Value string `xorm:"varchar(4096) notnull default '' "`
}

const slackTemplate = `
任务ID:  {{.TaskId}}
任务名称: {{.TaskName}}
状态:    {{.Status}}
执行结果: {{.Result}}
备注: {{.Remark}}
`
const emailTemplate = `
任务ID:  {{.TaskId}}
任务名称: {{.TaskName}}
状态:    {{.Status}}
执行结果: {{.Result}}
备注: {{.Remark}}
`
const webhookTemplate = `
{
  "task_id": "{{.TaskId}}",
  "task_name": "{{.TaskName}}",
  "status": "{{.Status}}",
  "result": "{{.Result}}",
  "remark": "{{.Remark}}"
}
`

const (
	SlackCode        = "slack"
	SlackUrlKey      = "url"
	SlackTemplateKey = "template"
	SlackChannelKey  = "channel"
)

const (
	MailCode        = "mail"
	MailTemplateKey = "template"
	MailServerKey   = "server"
	MailUserKey     = "user"
)

const (
	WebhookCode        = "webhook"
	WebhookTemplateKey = "template"
	WebhookUrlKey      = "url"
)

// region slack配置

type Slack struct {
	Url      string    `json:"url"`
	Channels []Channel `json:"channels"`
	Template string    `json:"template"`
}

type Channel struct {
	Id   int    `json:"id"`
	Name string `json:"name"`
}

func (setting *Setting) Slack() (Slack, error) {
	return setting.SlackFrom(Db)
}

func (setting *Setting) SlackFrom(db *xorm.Engine) (Slack, error) {
	list := make([]Setting, 0)
	err := db.Where("code = ?", SlackCode).Find(&list)
	slack := Slack{}
	if err != nil {
		return slack, err
	}

	setting.formatSlack(list, &slack)

	return slack, err
}

func (setting *Setting) formatSlack(list []Setting, slack *Slack) {
	for _, v := range list {
		switch v.Key {
		case SlackUrlKey:
			slack.Url = v.Value
		case SlackTemplateKey:
			slack.Template = v.Value
		default:
			slack.Channels = append(slack.Channels, Channel{
				v.Id, v.Value,
			})
		}
	}
}

func (setting *Setting) UpdateSlack(url, template string) error {
	return updateSettings(
		Setting{Code: SlackCode, Key: SlackUrlKey, Value: url},
		Setting{Code: SlackCode, Key: SlackTemplateKey, Value: template},
	)
}

// 创建slack渠道
func (setting *Setting) CreateChannel(channel string) (int64, error) {
	setting.Code = SlackCode
	setting.Key = SlackChannelKey
	setting.Value = channel

	return Db.Insert(setting)
}

func (setting *Setting) IsChannelExist(channel string) (bool, error) {
	setting.Code = SlackCode
	setting.Key = SlackChannelKey
	setting.Value = channel

	return Db.Exist(setting)
}

// 删除slack渠道
func (setting *Setting) RemoveChannel(id int) (int64, error) {
	setting.Code = SlackCode
	setting.Key = SlackChannelKey
	setting.Id = id
	return Db.Delete(setting)
}

// endregion

type Mail struct {
	Host        string     `json:"host"`
	Port        int        `json:"port"`
	User        string     `json:"user"`
	Password    string     `json:"-"`
	HasPassword bool       `json:"has_password"`
	MailUsers   []MailUser `json:"mail_users"`
	Template    string     `json:"template"`
}

// MailServerConfig is the write/storage format; never return it from a settings handler.
type MailServerConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
}

var ErrMailPasswordRequired = errors.New("SMTP password required for initial setup")

type MailUser struct {
	Id       int    `json:"id"`
	Username string `json:"username"`
	Email    string `json:"email"`
}

// region 邮件配置
func (setting *Setting) Mail() (Mail, error) {
	return setting.MailFrom(Db)
}

func (setting *Setting) MailFrom(db *xorm.Engine) (Mail, error) {
	list := make([]Setting, 0)
	err := db.Where("code = ?", MailCode).Find(&list)
	mail := Mail{MailUsers: make([]MailUser, 0)}
	if err != nil {
		return mail, err
	}

	if err := setting.formatMail(list, &mail); err != nil {
		return Mail{}, err
	}
	return mail, nil
}

func (setting *Setting) formatMail(list []Setting, mail *Mail) error {
	for _, v := range list {
		switch v.Key {
		case MailServerKey:
			var config MailServerConfig
			if err := decodeMailServer(v.Value, &config); err != nil {
				return err
			}
			mail.Host, mail.Port, mail.User, mail.Password = config.Host, config.Port, config.User, config.Password
			mail.HasPassword = config.Password != ""
		case MailUserKey:
			var mailUser MailUser
			if err := json.Unmarshal([]byte(v.Value), &mailUser); err != nil {
				return fmt.Errorf("invalid mail recipient setting (id=%d)", v.Id)
			}
			mailUser.Id = v.Id
			mail.MailUsers = append(mail.MailUsers, mailUser)
		case MailTemplateKey:
			mail.Template = v.Value
		}
	}
	return nil
}

func (setting *Setting) UpdateMail(config, template string) error {
	var incoming MailServerConfig
	if err := decodeMailServer(config, &incoming); err != nil {
		return err
	}
	_, err := Db.Transaction(func(session *xorm.Session) (interface{}, error) {
		server, err := lockSetting(session, MailCode, MailServerKey)
		if err != nil {
			return nil, err
		}
		if incoming.Password == "" {
			var stored MailServerConfig
			if err := decodeMailServer(server.Value, &stored); err != nil {
				return nil, err
			}
			if stored.Password == "" {
				return nil, ErrMailPasswordRequired
			}
			incoming.Password = stored.Password
		}
		encoded, err := json.Marshal(incoming)
		if err != nil {
			return nil, err
		}
		if err := writeSetting(session, server, string(encoded)); err != nil {
			return nil, err
		}
		mailTemplate, err := lockSetting(session, MailCode, MailTemplateKey)
		if err != nil {
			return nil, err
		}
		return nil, writeSetting(session, mailTemplate, template)
	})
	return err
}

func decodeMailServer(value string, config *MailServerConfig) error {
	if value != "" {
		if err := json.Unmarshal([]byte(value), config); err != nil {
			return errors.New("invalid SMTP server setting")
		}
	}
	return nil
}

func (setting *Setting) CreateMailUser(username, email string) (int64, error) {
	setting.Code = MailCode
	setting.Key = MailUserKey
	mailUser := MailUser{0, username, email}
	jsonByte, err := json.Marshal(mailUser)
	if err != nil {
		return 0, err
	}
	setting.Value = string(jsonByte)

	return Db.Insert(setting)
}

func (setting *Setting) RemoveMailUser(id int) (int64, error) {
	setting.Code = MailCode
	setting.Key = MailUserKey
	setting.Id = id
	return Db.Delete(setting)
}

type WebHook struct {
	Url      string `json:"url"`
	Template string `json:"template"`
}

func (setting *Setting) Webhook() (WebHook, error) {
	return setting.WebhookFrom(Db)
}

func (setting *Setting) WebhookFrom(db *xorm.Engine) (WebHook, error) {
	list := make([]Setting, 0)
	err := db.Where("code = ?", WebhookCode).Find(&list)
	webHook := WebHook{}
	if err != nil {
		return webHook, err
	}

	setting.formatWebhook(list, &webHook)

	return webHook, err
}

func (setting *Setting) formatWebhook(list []Setting, webHook *WebHook) {
	for _, v := range list {
		switch v.Key {
		case WebhookUrlKey:
			webHook.Url = v.Value
		case WebhookTemplateKey:
			webHook.Template = v.Value
		}

	}
}

func (setting *Setting) UpdateWebHook(url, template string) error {
	return updateSettings(
		Setting{Code: WebhookCode, Key: WebhookUrlKey, Value: url},
		Setting{Code: WebhookCode, Key: WebhookTemplateKey, Value: template},
	)
}

func updateSettings(values ...Setting) error {
	_, err := Db.Transaction(func(session *xorm.Session) (interface{}, error) {
		for _, value := range values {
			row, err := lockSetting(session, value.Code, value.Key)
			if err != nil {
				return nil, err
			}
			if err := writeSetting(session, row, value.Value); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	return err
}

func lockSetting(session *xorm.Session, code, key string) (Setting, error) {
	row := Setting{Code: code, Key: key}
	found, err := session.ForUpdate().Get(&row)
	if err != nil {
		return Setting{}, fmt.Errorf("read %s/%s setting: %w", code, key, err)
	}
	if !found {
		return Setting{}, fmt.Errorf("missing %s/%s setting", code, key)
	}
	return row, nil
}

func writeSetting(session *xorm.Session, row Setting, value string) error {
	_, err := session.ID(row.Id).Cols("value").Update(&Setting{Value: value})
	if err != nil {
		return fmt.Errorf("update %s/%s setting: %w", row.Code, row.Key, err)
	}
	return nil // MySQL can report zero changed rows for an unchanged value.
}

// endregion
