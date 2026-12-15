package install

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/go-xorm/xorm"
	"github.com/lib/pq"
	"github.com/ouqiang/gocron/internal/models"
)

func databaseMessage(name string, err error, stage string) string {
	var my *mysql.MySQLError
	var pg *pq.Error
	var number uint16
	var code string
	if errors.As(err, &my) {
		number = my.Number
	}
	if errors.As(err, &pg) {
		code = string(pg.Code)
	}
	switch {
	case number == 1049 || code == "3D000":
		return fmt.Sprintf("数据库「%s」不存在。请先创建该数据库，或填写已有的数据库名称后重试。GoCron 只创建表，不会自动建库。", name)
	case number == 1045 || code == "28P01" || code == "28000":
		return "数据库身份验证失败，请检查用户名和密码，以及是否允许从调度器所在主机连接。"
	case number == 1044 || number == 1142 || number == 1143 || code == "42501":
		return fmt.Sprintf("数据库「%s」权限不足。请确认安装账号可访问该库，并有建表、建索引和读写权限。", name)
	case number == 1050 || code == "42P07":
		return "数据库中已有同名表或索引。新安装请更换表前缀或使用独立空库；旧系统请恢复原配置，不要删表。"
	case number == 1366:
		return "数据库无法写入当前字符或字段值。请检查目标表和列是否使用 utf8mb4，先备份再处理已有数据，不要删库。"
	case errors.Is(err, context.DeadlineExceeded):
		return "数据库连接或检查超时，请确认数据库服务已启动，且主机和端口可从调度器访问。"
	case stage == "连接":
		return "数据库连接失败，请检查主机、端口和数据库服务状态。容器内的 127.0.0.1 指向调度器自身。"
	default:
		return fmt.Sprintf("数据库「%s」%s失败。请检查连接、账号权限及表结构，保留原数据，不要删库。", name, stage)
	}
}

func tableConflict(ctx context.Context, db *xorm.Engine, name string) string {
	var hits []string
	for _, bean := range []any{&models.User{}, &models.Task{}, &models.TaskLog{}, &models.Host{}, &models.Setting{}, &models.LoginLog{}, &models.TaskHost{}, &models.NotificationOutbox{}, &models.OperationAudit{}} {
		table := db.TableName(bean, false)
		query := "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name=?)"
		if db.DriverName() == "postgres" {
			query = "SELECT to_regclass($1) IS NOT NULL"
			table = db.Quote(table)
		}
		var exists bool
		if err := db.DB().QueryRowContext(ctx, query, table).Scan(&exists); err != nil {
			return databaseMessage(name, err, "检查已有表")
		}
		if exists {
			hits = append(hits, db.TableName(bean, false))
		}
	}
	if len(hits) == 0 {
		return ""
	}
	return fmt.Sprintf("数据库「%s」中已有同名表：%s。已停止安装，未覆盖这些表。新安装请使用空库或换一个未使用的表前缀（例如 gc2_）；恢复旧系统请使用原配置和数据卷，不要删表。", name, strings.Join(hits, "、"))
}
