// Command gocron
//go:generate statik -src=../../web/public -dest=../../internal -f

package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	macaron "gopkg.in/macaron.v1"

	"github.com/ouqiang/gocron"
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/app"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/setting"
	"github.com/ouqiang/gocron/internal/routers"
	"github.com/ouqiang/gocron/internal/service"
	"github.com/ouqiang/goutil"
	"github.com/urfave/cli"
)

var (
	AppVersion           = "1.5.3"
	BuildDate, GitCommit string
)

// web服务器默认端口
const DefaultPort = 5920

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--licenses" {
		if err := notices.Write(os.Stdout); err != nil {
			os.Exit(1)
		}
		return
	}
	cliApp := cli.NewApp()
	cliApp.Name = "gocron"
	cliApp.Usage = "gocron service"
	cliApp.Version, _ = goutil.FormatAppVersion(AppVersion, GitCommit, BuildDate)
	cliApp.Commands = append(getCommands(), localNodeProvisionCommand())
	cliApp.Flags = append(cliApp.Flags, []cli.Flag{}...)
	err := cliApp.Run(os.Args)
	if err != nil {
		logger.Fatal(err)
	}
}

// getCommands
func getCommands() []cli.Command {
	command := cli.Command{
		Name:   "web",
		Usage:  "run web server",
		Action: runWeb,
		Flags: []cli.Flag{
			cli.StringFlag{
				Name:  "host",
				Value: "0.0.0.0",
				Usage: "bind host",
			},
			cli.IntFlag{
				Name:  "port,p",
				Value: DefaultPort,
				Usage: "bind port",
			},
			cli.StringFlag{
				Name:  "env,e",
				Value: "prod",
				Usage: "runtime environment, dev|test|prod",
			},
		},
	}

	return []cli.Command{command}
}

func runWeb(ctx *cli.Context) {
	// 设置运行环境
	setEnvironment(ctx)
	// 初始化应用
	app.InitEnv(AppVersion)
	if err := configureDockerIdentity(filepath.Dir(app.AppConfig)); err != nil {
		logger.Fatalf("Docker TLS 初始化失败，请检查外部配置、卷权限或从备份恢复原始 conf，勿重新安装: %s", err)
	}
	// 捕捉信号,配置热更新等
	go catchSignal()
	// 初始化模块 DB、定时任务等
	initModule()
	m := macaron.Classic()
	// 注册路由
	routers.Register(m)
	// 注册中间件.
	routers.RegisterMiddleware(m)
	host := parseHost(ctx)
	port := parsePort(ctx)
	m.Run(host, port)
}

func initModule() {
	recoverLock, err := missingInstallLock()
	if err != nil {
		logger.Fatal("安装状态检查失败", err)
	}
	if !app.Installed.Load() && !recoverLock {
		return
	}

	config, err := setting.Read(app.AppConfig)
	if err != nil {
		logger.Fatal("读取应用配置失败", err)
	}
	app.Setting = config

	// 初始化DB
	models.Db = models.CreateDb()
	lease, err := waitForLease(context.Background(), func(ctx context.Context) (*models.SchedulerLease, error) {
		return models.AcquireSchedulerLease(ctx, models.Db)
	}, time.Second, 15*time.Second)
	if err != nil {
		logger.Fatalf("无法取得调度器独占锁: %s", err)
	}
	if recoverLock {
		if err := restoreInstallLock(); err != nil {
			logger.Fatal("无法恢复安装状态，请保留数据库并检查原配置", err)
		}
	}
	// 版本升级
	upgradeIfNeed()
	if err := new(models.Migration).EnsureAccountSchema(models.Db); err != nil {
		logger.Fatalf("账户数据表升级失败: %s", err)
	}
	if err := new(models.Migration).EnsureNotificationSchema(models.Db); err != nil {
		logger.Fatalf("通知队列数据表升级失败: %s", err)
	}
	if err := new(models.Migration).EnsureExecutionLogSchema(models.Db); err != nil {
		logger.Fatalf("任务执行日志数据表升级失败: %s", err)
	}
	if err := new(models.Migration).EnsureDashboardIndex(models.Db); err != nil {
		logger.Fatalf("任务执行日志时间索引升级失败: %s", err)
	}
	if err := new(models.Migration).EnsureOperationAuditSchema(models.Db); err != nil {
		logger.Fatalf("操作审计数据表升级失败: %s", err)
	}
	if err := new(models.Migration).EnsureNodeKeySchema(models.Db); err != nil {
		logger.Fatalf("节点密钥数据表升级失败: %s", err)
	}
	if err := new(models.Migration).EnsureNodeKeyRotationSchema(models.Db); err != nil {
		logger.Fatalf("节点轮换数据表升级失败: %s", err)
	}
	if err := new(models.Migration).EnsureStandaloneHostSchema(models.Db); err != nil {
		logger.Fatalf("独立节点数据表升级失败: %s", err)
	}
	if err := new(models.Migration).EnsureHostProgramSchema(models.Db); err != nil {
		logger.Fatalf("节点程序数据表升级失败: %s", err)
	}

	// 初始化定时任务
	if err := service.StartRuntime(lease, models.Db); err != nil {
		logger.Fatalf("调度器恢复失败: %s", err)
	}
}

// 解析端口
func parsePort(ctx *cli.Context) int {
	port := DefaultPort
	if ctx.IsSet("port") {
		port = ctx.Int("port")
	}
	if port <= 0 || port >= 65535 {
		port = DefaultPort
	}

	return port
}

func parseHost(ctx *cli.Context) string {
	if ctx.IsSet("host") {
		return ctx.String("host")
	}

	return "0.0.0.0"
}

func setEnvironment(ctx *cli.Context) {
	env := "prod"
	if ctx.IsSet("env") {
		env = ctx.String("env")
	}

	switch env {
	case "test":
		macaron.Env = macaron.TEST
	case "dev":
		macaron.Env = macaron.DEV
	default:
		macaron.Env = macaron.PROD
	}
}

// 捕捉信号
func catchSignal() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	for {
		s := <-c
		logger.Info("收到信号 -- ", s)
		switch s {
		case syscall.SIGHUP:
			logger.Info("收到终端断开信号, 忽略")
		case syscall.SIGINT, syscall.SIGTERM:
			shutdown(0)
		}
	}
}

// 应用退出
func shutdown(exitCode int) {
	defer func() {
		logger.Info("已退出")
		os.Exit(exitCode)
	}()

	logger.Info("应用准备退出")
	// 停止所有任务调度
	logger.Info("停止定时任务调度")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := service.StopRuntime(ctx); err != nil {
		logger.Errorf("停止调度器失败: %s", err)
		exitCode = 1
	}
}

// 判断应用是否需要升级, 当存在版本号文件且版本小于app.VersionId时升级
func upgradeIfNeed() {
	currentVersionId := app.GetCurrentVersionId()
	// 没有版本号文件
	if currentVersionId == 0 {
		return
	}
	if currentVersionId >= app.VersionId {
		return
	}

	migration := new(models.Migration)
	logger.Infof("版本升级开始, 当前版本号%d", currentVersionId)

	migration.Upgrade(currentVersionId)
	app.UpdateVersionFile()

	logger.Infof("已升级到最新版本%d", app.VersionId)
}
