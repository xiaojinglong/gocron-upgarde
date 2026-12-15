package install

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	macaron "gopkg.in/macaron.v1"

	"github.com/go-macaron/binding"
	"github.com/go-xorm/xorm"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"github.com/ouqiang/gocron/internal/service"
)

// 系统安装

type InstallForm struct {
	DbType               string `binding:"In(mysql,postgres)"`
	DbHost               string `binding:"Required;MaxSize(50)"`
	DbPort               int    `binding:"Required;Range(1,65535)"`
	DbUsername           string `binding:"Required;MaxSize(50)"`
	DbPassword           string `binding:"Required;MaxSize(256)"`
	DbName               string `binding:"Required;MaxSize(50)"`
	DbTablePrefix        string `binding:"MaxSize(20)"`
	AdminUsername        string `binding:"Required;MinSize(3)"`
	AdminPassword        string `binding:"Required;MinSize(6)"`
	ConfirmAdminPassword string `binding:"Required;MinSize(6)"`
	AdminEmail           string `binding:"Required;Email;MaxSize(50)"`
}

func (f InstallForm) Error(ctx *macaron.Context, errs binding.Errors) {
	if len(errs) == 0 {
		return
	}
	json := utils.JsonResponse{}
	content := json.CommonFailure("表单验证失败, 请检测输入")
	ctx.Write([]byte(content))
}

// 安装
var installMu sync.Mutex

func Store(ctx *macaron.Context, form InstallForm) string {
	installMu.Lock()
	defer installMu.Unlock()
	json := utils.JsonResponse{}
	if app.Installed.Load() {
		return json.CommonFailure("系统已安装!")
	}
	if form.AdminPassword != form.ConfirmAdminPassword {
		return json.CommonFailure("两次输入密码不匹配")
	}
	form.DbName = strings.TrimSpace(form.DbName)
	form.DbTablePrefix = strings.TrimSpace(form.DbTablePrefix)
	if form.DbName == "" {
		return json.CommonFailure("请输入已创建的数据库名称")
	}
	config := installDatabase(form)
	db, err := models.OpenDb(&config)
	if err != nil {
		return json.CommonFailure(databaseMessage(form.DbName, err, "连接"))
	}
	published := false
	defer func() {
		if !published {
			db.Close()
		}
	}()
	leaseCtx, cancel := context.WithTimeout(ctx.Req.Context(), 8*time.Second)
	defer cancel()
	if err := db.DB().PingContext(leaseCtx); err != nil {
		return json.CommonFailure(databaseMessage(form.DbName, err, "连接"))
	}
	lease, err := models.AcquireSchedulerLease(leaseCtx, db)
	if err != nil {
		if errors.Is(err, models.ErrSchedulerLeaseHeld) {
			return json.CommonFailure("该数据库和表前缀已被另一台 GoCron 调度器使用。请检查原实例；新安装请使用独立数据库或其他表前缀。")
		}
		return json.CommonFailure(databaseMessage(form.DbName, err, "取得调度锁"))
	}
	leaseTransferred := false
	defer func() {
		if !leaseTransferred {
			releaseCtx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			_ = lease.Release(releaseCtx)
		}
	}()
	// Inspect the actual prefixed tables under the scheduler lease, before any writes.
	if msg := tableConflict(leaseCtx, db, form.DbName); msg != "" {
		return json.CommonFailure(msg)
	}
	if err = writeConfig(form); err != nil {
		return json.CommonFailure("无法写入数据库配置，请检查配置目录的写入权限")
	}
	appConfig, err := setting.Read(app.AppConfig)
	if err != nil {
		return json.CommonFailure("无法读取安装配置，请检查配置目录")
	}
	// 创建数据库表
	migration := new(models.Migration)
	err = migration.InstallWithEngine(db)
	if err != nil {
		return json.CommonFailure(databaseMessage(form.DbName, err, "创建数据表或索引"))
	}

	// 创建管理员账号
	err = createAdminUser(db, form)
	if err != nil {
		return json.CommonFailure("创建管理员账号失败", err)
	}

	// 创建安装锁
	err = app.CreateInstallLock()
	if err != nil {
		return json.CommonFailure("创建文件安装锁失败", err)
	}

	// 更新版本号文件
	app.UpdateVersionFile()

	app.Setting = appConfig
	models.Db = db
	models.TablePrefix = appConfig.Db.Prefix
	leaseTransferred = true
	if err := service.StartRuntime(lease, db); err != nil {
		return json.CommonFailure("启动调度器失败，请重启服务", err)
	}
	published = true
	app.Installed.Store(true)

	return json.Success("安装成功", nil)
}

// 配置写入文件
func writeConfig(form InstallForm) error {
	dbConfig := []string{
		"db.engine", form.DbType,
		"db.host", form.DbHost,
		"db.port", strconv.Itoa(form.DbPort),
		"db.user", form.DbUsername,
		"db.password", form.DbPassword,
		"db.database", form.DbName,
		"db.prefix", form.DbTablePrefix,
		"db.charset", installDatabase(form).Db.Charset,
		"db.max.idle.conns", "5",
		"db.max.open.conns", "100",
		"allow_ips", "",
		"app.name", "定时任务管理系统", // 应用名称
		"api.key", "",
		"api.secret", "",
		"enable_tls", "false",
		"concurrency.queue", "500",
		"auth_secret", utils.RandAuthToken(),
		"ca_file", "",
		"cert_file", "",
		"key_file", "",
	}

	return setting.Write(dbConfig, app.AppConfig)
}

// 创建管理员账号
func createAdminUser(db *xorm.Engine, form InstallForm) error {
	// Only resume an interrupted bootstrap with the same account and password.
	var existing models.User
	found, err := db.Where("name = ?", form.AdminUsername).Get(&existing)
	if err != nil {
		return err
	}
	if found {
		if existing.Email == form.AdminEmail && existing.MatchesBootstrapPassword(form.AdminPassword) {
			return nil
		}
		return errors.New("安装管理员已存在且凭据不匹配")
	}
	count, err := db.Count(new(models.User))
	if err != nil {
		return err
	}
	if count != 0 {
		return errors.New("数据库已包含账户，不能初始化新管理员")
	}
	user := new(models.User)
	user.Name = form.AdminUsername
	user.Password = form.AdminPassword
	user.Email = form.AdminEmail
	user.IsAdmin = 1
	_, err = user.CreateWithEngine(db)

	return err
}

func installDatabase(form InstallForm) setting.Setting {
	var s setting.Setting
	s.Db.Engine = form.DbType
	s.Db.Host = form.DbHost
	s.Db.Port = form.DbPort
	s.Db.User = form.DbUsername
	s.Db.Password = form.DbPassword
	s.Db.Database = form.DbName
	s.Db.Prefix = form.DbTablePrefix
	s.Db.MaxIdleConns = 5
	s.Db.MaxOpenConns = 100
	s.Db.Charset = "utf8"
	if form.DbType == "mysql" {
		s.Db.Charset = "utf8mb4"
	}
	return s
}
