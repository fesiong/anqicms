package manageController

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// GetStatisticContentReport 返回内容表现报表（文章/产品 → 浏览、线索、订单）。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围
//   - 查询参数 current: 页码，默认 1
//   - 查询参数 pageSize: 每页条数，默认 20，上限 200
//   - 查询参数 keyword: 路径关键词
//   - 查询参数 order_by: pv|visitors|leads|orders
//   - 查询参数 order: asc|desc
func GetStatisticContentReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	current := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	rows, total := currentSite.GetStatContentReport(
		startDay, endDay,
		ctx.URLParam("keyword"),
		ctx.URLParam("order_by"), ctx.URLParam("order"),
		current, pageSize,
	)
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"data":  rows,
		"total": total,
	})
}

// ExportStatisticVisitor 按访客标识（visitor_id/visitor_hash/session_id/phone）导出
// 原始事件与身份关联（IP 脱敏，ip_hash 清空）。
func ExportStatisticVisitor(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.StatVisitorRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	data, err := currentSite.ExportStatVisitor(req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, "导出访客统计")
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": data,
	})
}

// DeleteStatisticVisitor 按访客标识删除原始事件与身份关联（不改动留言/订单本身）。
func DeleteStatisticVisitor(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.StatVisitorRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	deletedEvents, deletedIdentities, err := currentSite.DeleteStatVisitor(req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, "删除访客统计")
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"deleted_events":     deletedEvents,
			"deleted_identities": deletedIdentities,
		},
	})
}

// ClearStatisticEvents 清空本站原始统计事件（stat_event），聚合表保留不动。
func ClearStatisticEvents(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	deleted, err := currentSite.ClearStatEvents()
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, "清空原始统计事件")
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"deleted_events": deleted,
		},
	})
}
