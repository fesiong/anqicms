package manageController

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// recycleTargets 合并单个 id 与批量 ids；旧调用只传 id 也能工作。
func recycleTargets(req request.RecycleRequest) []uint {
	ids := append([]uint(nil), req.Ids...)
	if req.Id > 0 {
		ids = append(ids, req.Id)
	}
	return ids
}

func recycleResult(ctx iris.Context, affected int64, err error) iris.Map {
	if err != nil {
		return iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		}
	}
	return iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("OperationSuccessful"),
		"data": iris.Map{"affected": affected},
	}
}

// ==================== 订单回收站 ====================

// PluginOrderRecycleList 分页列出回收站中的订单。
//
// 参数说明：
//   - 查询参数 "current": 当前页码，默认 1。
//   - 查询参数 "pageSize": 每页数量，默认 20。
func PluginOrderRecycleList(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	page := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	orders, total := currentSite.GetRecycleOrderList(page, pageSize)
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  orders,
	})
}

// PluginOrderDelete 把订单移入回收站（软删除）。
//
// 参数说明：
//   - 请求体 "id": 单个订单 ID（兼容旧调用）。
//   - 请求体 "ids": 订单 ID 列表（批量删除）。
func PluginOrderDelete(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.RecycleRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	affected, err := currentSite.SoftDeleteOrders(recycleTargets(req))
	if err == nil {
		currentSite.AddAdminLog(ctx, ctx.Tr("DeleteSuccessful"))
	}
	ctx.JSON(recycleResult(ctx, affected, err))
}

// PluginOrderRestore 从回收站恢复订单。
//
// 参数说明：
//   - 请求体 "ids": 订单 ID 列表。
func PluginOrderRestore(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.RecycleRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	affected, err := currentSite.RestoreOrders(recycleTargets(req))
	ctx.JSON(recycleResult(ctx, affected, err))
}

// PluginOrderPurge 彻底删除回收站中的订单，保留财务流水。
//
// 参数说明：
//   - 请求体 "ids": 订单 ID 列表。只允许删除已在回收站的记录。
func PluginOrderPurge(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.RecycleRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	affected, err := currentSite.PurgeOrders(recycleTargets(req))
	if err == nil {
		currentSite.AddAdminLog(ctx, ctx.Tr("DeleteSuccessful"))
	}
	ctx.JSON(recycleResult(ctx, affected, err))
}

// ==================== 客户回收站 ====================

// PluginUserRecycleList 分页列出回收站中的客户。
//
// 参数说明：
//   - 查询参数 "current": 当前页码，默认 1。
//   - 查询参数 "pageSize": 每页数量，默认 20。
func PluginUserRecycleList(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	page := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	users, total := currentSite.GetRecycleUserList(page, pageSize)
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  users,
	})
}

// PluginUserRestore 从回收站恢复客户。
//
// 参数说明：
//   - 请求体 "ids": 客户 ID 列表。
func PluginUserRestore(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.RecycleRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	affected, err := currentSite.RestoreUsers(recycleTargets(req))
	ctx.JSON(recycleResult(ctx, affected, err))
}

// PluginUserPurge 彻底删除回收站中的客户，保留财务流水。
//
// 参数说明：
//   - 请求体 "ids": 客户 ID 列表。只允许删除已在回收站的记录。
func PluginUserPurge(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.RecycleRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	affected, err := currentSite.PurgeUsers(recycleTargets(req))
	ctx.JSON(recycleResult(ctx, affected, err))
}
