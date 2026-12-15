package manage

import (
	"encoding/json"
	"errors"

	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"gopkg.in/macaron.v1"
)

func Slack(ctx *macaron.Context) string {
	settingModel := new(models.Setting)
	slack, err := settingModel.Slack()
	jsonResp := utils.JsonResponse{}
	if err != nil {
		return settingsFailure("read Slack configuration")
	}

	return jsonResp.Success(utils.SuccessContent, slack)
}

func UpdateSlack(ctx *macaron.Context) string {
	url := ctx.QueryTrim("url")
	template := ctx.QueryTrim("template")
	settingModel := new(models.Setting)
	err := settingModel.UpdateSlack(url, template)

	return settingsUpdateResult("write Slack configuration", err)
}

func CreateSlackChannel(ctx *macaron.Context) string {
	channel := ctx.QueryTrim("channel")
	settingModel := new(models.Setting)
	if channel == "" {
		return (&utils.JsonResponse{}).CommonFailure("Channel不能为空")
	}
	exists, err := settingModel.IsChannelExist(channel)
	if err != nil {
		return settingsFailure("check Slack channel")
	}
	if exists {
		jsonResp := utils.JsonResponse{}

		return jsonResp.CommonFailure("Channel已存在")
	}
	_, err = settingModel.CreateChannel(channel)

	return settingsUpdateResult("create Slack channel", err)
}

func RemoveSlackChannel(ctx *macaron.Context) string {
	id := ctx.ParamsInt(":id")
	settingModel := new(models.Setting)
	_, err := settingModel.RemoveChannel(id)

	return settingsUpdateResult("remove Slack channel", err)
}

// endregion

// region 邮件
func Mail(ctx *macaron.Context) string {
	settingModel := new(models.Setting)
	mail, err := settingModel.Mail()
	jsonResp := utils.JsonResponse{}
	if err != nil {
		return settingsFailure("read SMTP configuration")
	}

	return jsonResp.Success("", mail)
}

type MailServerForm struct {
	Host     string `binding:"Required;MaxSize(100)"`
	Port     int    `binding:"Required;Range(1-65535)"`
	User     string `binding:"Required;MaxSize(64);Email"`
	Password string `binding:"MaxSize(64)"`
}

func UpdateMail(ctx *macaron.Context, form MailServerForm) string {
	config := models.MailServerConfig{Host: form.Host, Port: form.Port, User: form.User, Password: form.Password}
	jsonByte, err := json.Marshal(config)
	if err != nil {
		return settingsFailure("encode SMTP configuration")
	}
	settingModel := new(models.Setting)

	template := ctx.QueryTrim("template")
	err = settingModel.UpdateMail(string(jsonByte), template)
	if errors.Is(err, models.ErrMailPasswordRequired) {
		return (&utils.JsonResponse{}).CommonFailure("首次配置邮件服务器时必须输入密码")
	}

	return settingsUpdateResult("write SMTP configuration", err)
}

func CreateMailUser(ctx *macaron.Context) string {
	username := ctx.QueryTrim("username")
	email := ctx.QueryTrim("email")
	settingModel := new(models.Setting)
	if username == "" || email == "" {
		jsonResp := utils.JsonResponse{}

		return jsonResp.CommonFailure("用户名、邮箱均不能为空")
	}
	_, err := settingModel.CreateMailUser(username, email)

	return settingsUpdateResult("create mail recipient", err)
}

func RemoveMailUser(ctx *macaron.Context) string {
	id := ctx.ParamsInt(":id")
	settingModel := new(models.Setting)
	_, err := settingModel.RemoveMailUser(id)

	return settingsUpdateResult("remove mail recipient", err)
}

func WebHook(ctx *macaron.Context) string {
	settingModel := new(models.Setting)
	webHook, err := settingModel.Webhook()
	jsonResp := utils.JsonResponse{}
	if err != nil {
		return settingsFailure("read Webhook configuration")
	}

	return jsonResp.Success("", webHook)
}

func UpdateWebHook(ctx *macaron.Context) string {
	url := ctx.QueryTrim("url")
	template := ctx.QueryTrim("template")
	settingModel := new(models.Setting)
	err := settingModel.UpdateWebHook(url, template)

	return settingsUpdateResult("write Webhook configuration", err)
}

func settingsUpdateResult(operation string, err error) string {
	if err != nil {
		return settingsFailure(operation)
	}
	return (&utils.JsonResponse{}).Success(utils.SuccessContent, nil)
}

func settingsFailure(operation string) string {
	// DB/driver diagnostics can include bound values, e.g. URL tokens or SMTP secrets.
	logger.Errorf("notification settings: %s failed", operation)
	return (&utils.JsonResponse{}).CommonFailure(utils.FailureContent)
}

// endregion
