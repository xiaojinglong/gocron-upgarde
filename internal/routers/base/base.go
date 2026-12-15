package base

import (
	"github.com/ouqiang/gocron/internal/models"
	"github.com/ouqiang/gocron/internal/modules/logger"
	"github.com/ouqiang/gocron/internal/modules/utils"
	"gopkg.in/macaron.v1"
)

// ListFailure keeps the API envelope while distinguishing query failures from empty lists.
func ListFailure(resource string, err error) string {
	logger.Errorf("%s list query failed: %v", resource, err)
	resp := utils.JsonResponse{}
	return resp.Failure(utils.ServerError, "列表加载失败，请稍后重试")
}

// ParsePageAndPageSize 解析查询参数中的页数和每页数量
func ParsePageAndPageSize(ctx *macaron.Context, params models.CommonMap) {
	page := ctx.QueryInt("page")
	pageSize := ctx.QueryInt("page_size")
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = models.PageSize
	}

	params["Page"] = page
	params["PageSize"] = pageSize
}
