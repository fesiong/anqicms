package controller

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// ApiApplyAftersales 买家发起退货/换货申请。
//
// 参数说明：
//   - 请求体 "order_id": 订单号。
//   - 请求体 "detail_id": 订单明细 ID，0 表示整单。
//   - 请求体 "type": return=退货，exchange=换货。
//   - 请求体 "reason": 文字说明，必填。
//   - 请求体 "media": 图/视频地址列表，至少一个。
func ApiApplyAftersales(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.AftersalesApplyRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	item, err := currentSite.ApplyAftersales(userId, &req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("RefundApplicationSubmitted"),
		"data": item,
	})
}

// ApiGetAftersales 买家查看自己订单的售后单进度。
//
// 参数说明：
//   - 查询参数 "order_id": 订单号。
func ApiGetAftersales(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)
	item, err := currentSite.GetUserAftersales(ctx.URLParam("order_id"), userId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": nil,
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": item,
	})
}

// ApiShipAftersales 买家填写寄回快递公司与单号。
//
// 参数说明：
//   - 请求体 "id": 售后单 ID。
//   - 请求体 "express_company": 快递公司。
//   - 请求体 "tracking_number": 快递单号。
func ApiShipAftersales(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.AftersalesShipRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	item, err := currentSite.ShipAftersales(req.Id, userId, &req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("OperationSuccessful"),
		"data": item,
	})
}

// ApiCancelAftersales 买家撤销自己的售后申请（仅待审核/审核同意待寄回可撤销）。
//
// 参数说明：
//   - 请求体 "id": 售后单 ID。
func ApiCancelAftersales(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.AftersalesCancelRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	item, err := currentSite.CancelAftersales(req.Id, userId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("OperationSuccessful"),
		"data": item,
	})
}
