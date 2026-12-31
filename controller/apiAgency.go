package controller

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// ApiGetRetailerInfo 获取分销员信息。
//
// 该接口会返回会员记录（邮箱、手机号、余额、邀请码等），路由必须挂
// middleware.UserAuth：未登录不能读取任何会员资料。handler 内再做两层收敛，
// 即使路由漏挂中间件也不能把完整记录交出去：
//   - 未识别到登录用户（userId==0）直接按未登录拒绝（fail closed）；
//   - 读自己（未传 retailer_id 或等于登录用户）：返回完整记录，前台「我是分销员」
//     页面依赖自己的推广链接与会员组配置，令牌永远不返回；
//   - 读他人：只允许查询正常状态的分销员（非分销员/已回收/已禁用与不存在同一口径
//     报查询失败，避免按 id 探测普通用户），且只返回 SanitizePublicUser 保留的
//     公开资料字段。
func ApiGetRetailerInfo(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)
	if userId == 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusNoLogin,
			"msg":  currentSite.TplTr("ThisOperationRequiresLogin"),
		})
		return
	}
	retailerId := uint(ctx.URLParamIntDefault("retailer_id", 0))
	if retailerId == 0 {
		retailerId = userId
	}
	user, err := currentSite.GetUserInfoById(retailerId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("QueryFailed"),
		})
		return
	}
	if retailerId != userId {
		if user.IsRetailer != 1 || user.Status != config.UserStatusActive || user.RecycledAt > 0 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("QueryFailed"),
			})
			return
		}
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": provider.SanitizePublicUser(user, false),
		})
		return
	}
	user.Group, _ = currentSite.GetUserGroupInfo(user.GroupId)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": provider.SanitizePublicUser(user, true),
	})
}

func ApiGetRetailerStatistics(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)
	user, err := currentSite.GetUserInfoById(userId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("LoginFailed"),
		})
		return
	}

	// 可提现佣金
	var canWithdrawAmount response.SumAmount
	currentSite.DB.Model(&model.Commission{}).Where(dialect.Q(currentSite.DB, "`user_id` = ? and `status` = ?"), user.Id, config.CommissionStatusWait).Select(dialect.Q(currentSite.DB, "SUM(`amount`) as total")).Take(&canWithdrawAmount)
	// 已提现佣金
	var paidWithdrawAmount response.SumAmount
	currentSite.DB.Model(&model.Commission{}).Where(dialect.Q(currentSite.DB, "`user_id` = ? and `status` = ?"), user.Id, config.CommissionStatusPaid).Select(dialect.Q(currentSite.DB, "SUM(`amount`) as total")).Take(&paidWithdrawAmount)
	// 未结算佣金
	// 未结算佣金从订单中计算
	var unfinishedWithdrawAmount response.SumAmount
	currentSite.DB.Model(&model.Order{}).Where(dialect.Q(currentSite.DB, "(`share_user_id` = ? or `share_parent_user_id` = ?) and `status` IN(?)"), user.Id, user.Id, []int{config.OrderStatusPaid, config.OrderStatusDelivering}).Select(dialect.Q(currentSite.DB, "SUM(`amount`) as total")).Take(&unfinishedWithdrawAmount)
	// 我的团队人数
	var memberCount int64
	currentSite.DB.Model(&model.User{}).Where(dialect.Q(currentSite.DB, "`parent_id` = ?"), user.Id).Count(&memberCount)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"can_withdraw_amount":        canWithdrawAmount.Total,
			"paid_withdraw_amount":       paidWithdrawAmount.Total,
			"unfinished_withdraw_amount": unfinishedWithdrawAmount.Total,
			"member_count":               memberCount,
		},
	})
}

func ApiUpdateRetailerInfo(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)

	// 没传 real_name 就别动它：原来无条件 UpdateColumn，请求体里漏了这个字段
	// 就会把用户的真实姓名刷成空串。
	if req.RealName != nil {
		err := currentSite.DB.Model(model.User{}).Where(dialect.Q(currentSite.DB, "`id` = ?"), userId).UpdateColumn("real_name", *req.RealName).Error
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("UpdateInfoFailed"),
			})
			return
		}
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("SaveSuccessfully"),
	})
}

func ApiGetRetailerOrders(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)

	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)

	orders, total := currentSite.GetRetailerOrders(userId, currentPage, pageSize)

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  orders,
	})
}

func ApiGetRetailerWithdraws(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)

	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)

	withdraws, total := currentSite.GetRetailerWithdraws(userId, currentPage, pageSize)

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  withdraws,
	})
}

func ApiRetailerWithdraw(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)

	// 执行提现操作
	_, err := currentSite.RetailerApplyWithdraw(userId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusFailed,
		"msg":  currentSite.TplTr("WithdrawalApplicationSubmitted"),
	})
}

func ApiGetRetailerMembers(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)

	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)

	members, total := currentSite.GetRetailerMembers(userId, currentPage, pageSize)

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  members,
	})
}

func ApiGetRetailerCommissions(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)

	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)

	commissions, total := currentSite.GetRetailerCommissions(userId, currentPage, pageSize)

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  commissions,
	})
}
