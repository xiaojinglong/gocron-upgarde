package dashboard

import (
	"os"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"github.com/ouqiang/gocron/internal/routers/user"
	"gopkg.in/macaron.v1"
)

var displayZone = loadDisplayZone(strings.TrimSpace(os.Getenv("GOCRON_DASHBOARD_TIMEZONE")))
var cachedSummary summaryCache

func loadDisplayZone(name string) *time.Location {
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil && name != "Local" {
			return loc
		}
		// Configuration is read before the application's file logger starts.
		// Fall back to the default zone without using the uninitialized logger.
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	return loc
}

func Index(ctx *macaron.Context) string {
	resp := utils.JsonResponse{}
	if !user.IsAdmin(ctx) {
		return resp.Failure(utils.UnauthorizedError, "您无权限访问")
	}
	now := time.Now()
	summary, err := cachedSummary.load(now, displayZone, func() (models.DashboardSummary, error) {
		return models.LoadDashboard(models.Db, now, displayZone)
	})
	if err != nil {
		logger.Warn("dashboard query failed")
		return resp.Failure(utils.ServerError, "统计数据加载失败")
	}
	return resp.Success(utils.SuccessContent, summary)
}

func OperationLog(ctx *macaron.Context) string {
	resp := utils.JsonResponse{}
	if !user.IsAdmin(ctx) {
		return resp.Failure(utils.UnauthorizedError, "您无权限访问")
	}
	const limit = 20
	entries, err := models.ListOperationAudit(models.Db, ctx.QueryInt64("before_id"), limit+1)
	if err != nil {
		logger.Warn("operation audit query failed")
		return resp.Failure(utils.ServerError, "操作审计加载失败")
	}
	var nextID int64
	if len(entries) > limit {
		entries = entries[:limit]
		nextID = entries[len(entries)-1].ID
	}
	return resp.Success(utils.SuccessContent, map[string]interface{}{"data": entries, "next_before_id": nextID})
}
