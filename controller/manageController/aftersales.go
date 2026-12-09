package manageController

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// PluginAftersalesList 分页列出退换货售后单。
//
// 参数说明：
//   - 查询参数 "current": 当前页码，默认 1。
//   - 查询参数 "pageSize": 每页数量，默认 20。
//   - 查询参数 "status": 按售后状态筛选，留空为全部。
func PluginAftersalesList(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	page := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	status := ctx.URLParam("status")
	items, total := currentSite.GetAftersalesList(status, page, pageSize)
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  items,
	})
}

// PluginAftersalesAudit 审核退换货申请。同意时写入后台预设退货地址快照。
//
// 参数说明：
//   - 请求体 "id": 售后单 ID。
//   - 请求体 "status": 1=同意，-1=驳回。
//   - 请求体 "remark": 审核备注。
func PluginAftersalesAudit(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.AftersalesAuditRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	item, err := currentSite.AuditAftersales(req.Id, req.Status, req.Remark)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("OperationSuccessful"),
		"data": item,
	})
}

// PluginAftersalesReceive 确认收到寄回商品：退货触发退款，换货标记重发完成。
//
// 参数说明：
//   - 请求体 "id": 售后单 ID。
func PluginAftersalesReceive(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.AftersalesReceiveRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	item, err := currentSite.ReceiveAftersales(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("OperationSuccessful"),
		"data": item,
	})
}
