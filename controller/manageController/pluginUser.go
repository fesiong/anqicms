package manageController

import (
	"encoding/json"
	"errors"
	"kandaoni.com/anqicms/library/dialect"
	"regexp"
	"strings"

	"github.com/kataras/iris/v12"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// PluginUserFieldsSetting 获取当前站点的用户插件设置，包括用户扩展字段配置。
func PluginUserFieldsSetting(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.PluginUser,
	})
}

// PluginUserFieldsSettingForm 保存用户插件设置，包括默认用户组、默认状态和用户扩展字段，并同步用户表结构。
func PluginUserFieldsSettingForm(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req config.PluginUserConfig
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 部分更新：以现值为基底，仅覆盖请求体中显式出现的字段，未传字段保持原配置。
	body, err := ctx.GetBody()
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	req = *currentSite.PluginUser
	if err := library.MergeJSONPayload(payload, &req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	var fields []*config.CustomField
	var existsFields = map[string]struct{}{}
	for _, v := range req.Fields {
		if !v.IsSystem {
			if v.FieldName == "" {
				v.FieldName = strings.ReplaceAll(library.GetPinyin(v.Name, currentSite.Content.UrlTokenType == config.UrlTokenTypeSort), "-", "_")
			}
		}
		// 检查fields
		match, err := regexp.MatchString(`^[a-z][0-9a-z_]+$`, v.FieldName)
		if err != nil || !match {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  v.FieldName + ctx.Tr("IncorrectNaming"),
			})
			return
		}
		v.Required = false
		if _, ok := existsFields[v.FieldName]; !ok {
			existsFields[v.FieldName] = struct{}{}
			fields = append(fields, v)
		}
	}

	if req.RegisterIntegral < 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("IntegralConfigInvalid"),
		})
		return
	}
	if req.IntegralMax < 0 || req.IntegralExpireDays < 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("IntegralConfigInvalid"),
		})
		return
	}

	currentSite.PluginUser.DefaultGroupId = req.DefaultGroupId
	currentSite.PluginUser.DefaultStatus = req.DefaultStatus
	currentSite.PluginUser.RequireEmailVerify = req.RequireEmailVerify
	currentSite.PluginUser.EmailUniqueLogin = req.EmailUniqueLogin
	currentSite.PluginUser.RegisterIntegral = req.RegisterIntegral
	currentSite.PluginUser.IntegralMax = req.IntegralMax
	currentSite.PluginUser.IntegralExpireDays = req.IntegralExpireDays
	currentSite.PluginUser.RegisterAgreementOpen = req.RegisterAgreementOpen
	currentSite.PluginUser.RegisterAgreementPageId = req.RegisterAgreementPageId
	currentSite.PluginUser.RegisterAgreementVersion = req.RegisterAgreementVersion
	currentSite.PluginUser.Fields = fields

	err = currentSite.SaveSettingValue(provider.UserSettingKey, currentSite.PluginUser)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// sync table
	currentSite.MigrateUserTable(fields, true)

	currentSite.AddAdminLog(ctx, ctx.Tr("ModifyUserExtraField"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ConfigurationUpdated"),
	})
}

// PluginUserFieldsDelete 删除指定的用户扩展字段。
//
// 参数说明：
//   - 请求体 "id": 字段 ID（缺省）。
//   - 请求体 "field_name": 字段名称。
func PluginUserFieldsDelete(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ModuleFieldRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	if !requireNonEmpty(ctx, req.FieldName, "field_name") {
		return
	}

	err := currentSite.DeleteUserField(req.FieldName)

	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("DeleteUserFieldLog", req.Id, req.FieldName))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("FieldDeleted"),
	})
}

// PluginUserList 获取用户列表，支持分页和多条件筛选。
//
// 参数说明：
//   - 查询参数 "current": 当前页码，默认为 1。
//   - 查询参数 "pageSize": 每页条数，默认为 20。
//   - 查询参数 "id": 用户 ID 精确筛选。
//   - 查询参数 "group_id": 用户组 ID 筛选。
//   - 查询参数 "user_name": 用户名模糊搜索。
//   - 查询参数 "real_name": 真实姓名模糊搜索。
//   - 查询参数 "phone": 手机号精确搜索。
//   - 查询参数 "email": 邮箱模糊搜索。
//   - 查询参数 "q": 对用户名、真实姓名、手机号、邮箱的综合模糊搜索。
//   - 查询参数 "status": 用户状态筛选，可选 normal、blocked、pending。
//   - 查询参数 "user_type": 用户类型筛选，可选 all、subscribed、ordered、repurchase。
func PluginUserList(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	userId := uint(ctx.URLParamIntDefault("id", 0))
	groupId := uint(ctx.URLParamIntDefault("group_id", 0))
	userName := ctx.URLParam("user_name")
	realName := ctx.URLParam("real_name")
	phone := ctx.URLParam("phone")
	email := ctx.URLParam("email")
	q := ctx.URLParam("q")
	status := ctx.URLParam("status")
	userType := ctx.URLParam("user_type") // all, subscribed, ordered,repurchase

	ops := func(tx *gorm.DB) *gorm.DB {
		if userId > 0 {
			tx = tx.Where(dialect.Q(tx, "`id` = ?"), userId)
		}
		if groupId > 0 {
			tx = tx.Where(dialect.Q(tx, "`group_id` = ?"), groupId)
		}
		if q != "" {
			tx = tx.Where(dialect.Like(tx, "`user_name` like ? or `real_name` like ? or `phone` like ? or `email` like ?"), "%"+q+"%", "%"+q+"%", "%"+q+"%", "%"+q+"%")
		} else {
			if phone != "" {
				tx = tx.Where(dialect.Q(tx, "`phone` = ?"), phone)
			}
			if email != "" {
				tx = tx.Where(dialect.Like(tx, "`email` like ?"), "%"+email+"%")
			}
			if userName != "" {
				tx = tx.Where(dialect.Like(tx, "`user_name` like ?"), "%"+userName+"%")
			}
			if realName != "" {
				tx = tx.Where(dialect.Like(tx, "`real_name` like ?"), "%"+realName+"%")
			}
		}
		if status != "" {
			if status == "normal" {
				tx = tx.Where(dialect.Q(tx, "`status` = ?"), 1)
			} else if status == "blocked" {
				tx = tx.Where(dialect.Q(tx, "`status` = ?"), -1)
			} else if status == "pending" {
				tx = tx.Where(dialect.Q(tx, "`status` = ?"), 0)
			}
		}
		// 订阅
		if userType == "subscribed" {
			tx = tx.Where(dialect.Q(tx, "`subscribed` = ?"), true)
		} else if userType == "ordered" {
			tx = tx.Where("order_count > 0")
		} else if userType == "repurchase" {
			tx = tx.Where("order_count > 1")
		}
		tx = tx.Order("users.id desc")
		return tx
	}
	users, total := currentSite.GetUserList(ops, currentPage, pageSize)
	// 备注列在模型上是 json:"-"，后台列表显式投影到 remark 字段。
	for i := range users {
		users[i].AdminRemark = users[i].Remark
	}

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  users,
	})
}

// PluginUserDetail 获取指定 ID 的用户详情。
//
// 参数说明：
//   - 查询参数 "id": 用户 ID，必填。
func PluginUserDetail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	id := uint(ctx.URLParamIntDefault("id", 0))

	user, err := currentSite.GetUserInfoById(id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	user.AdminRemark = user.Remark

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": user,
	})
}

// userSaveData 构造保存用户成功后的回执数据。
//
// 只回 id + user_name：调用方（后台表单、AI 的 commerce user_create）最需要知道的是
// 「刚刚写进去的是哪一条」，拿到 id 才能接着 user_update；把整个 model.User 回吐会把
// email/phone/google_id 这些与本次写入无关的字段一起带出去，没必要。
// 独立成函数是为了让这条契约能被单测锁住（见 pluginUser_save_data_test.go）。
func userSaveData(user *model.User) iris.Map {
	return iris.Map{
		"id":        user.Id,
		"user_name": user.UserName,
	}
}

// PluginUserDetailForm 保存（新增或更新）用户信息。
//
// 参数说明：
//   - 请求体 "id": 用户 ID，大于 0 表示更新。
func PluginUserDetailForm(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// UpdateAll 决定「未传的字段」怎么处理：
	//   true  —— 全量覆盖。未传=零值的字段会被清空。这是**表单提交**的语义：
	//            前端提交整个表单，某个字段没出现在表单里就意味着用户清空了它。
	//   false —— PATCH 语义。只覆盖显式传入的字段，未传的一律保持库里的原值。
	//            这是 **AI/程序化调用**需要的语义：只想改标题，不该动其它字段。
	//
	// 用 Partial（反向开关）而非直接暴露 UpdateAll，是为了区分「调用方没传这个字段」
	// 与「调用方显式传了 false」——Go 的 bool 零值做不到，前端又不传该字段。
	// Partial 优先于调用方传的 update_all。
	if !req.Partial {
		req.UpdateAll = true
	}

	user, err := currentSite.SaveUserInfo(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateUserLog", user.Id, user.UserName))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": userSaveData(user),
	})
}

// PluginUserChangeBalance 变更指定用户的余额，金额和备注必填。
//
// 参数说明：
//   - 请求体 "user_id": 用户 ID。
//   - 请求体 "amount": 变更金额，不能为 0，单位：分。
//   - 请求体 "remark": 变更备注。
func PluginUserChangeBalance(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ApiUserBalanceRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	if req.Amount == 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PleaseEnterTheAmount"),
		})
		return
	}

	if req.Remark == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PleaseEnterRemarks"),
		})
		return
	}

	err := currentSite.UpdateUserBalance(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateUserLog", req.UserId, "balance"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
	})
}

// PluginUserChangeIntegral 调整指定用户的积分，正数增加、负数扣减，变动值与原因必填。
//
// 参数说明：
//   - 请求体 "user_id": 用户 ID。
//   - 请求体 "amount": 积分变动值，正数增加、负数扣减，不能为 0。
//   - 请求体 "remark": 调整原因，必填。
func PluginUserChangeIntegral(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ApiUserIntegralRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	if req.Amount == 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("IntegralAmountCannotBeZero"),
		})
		return
	}

	if strings.TrimSpace(req.Remark) == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PleaseEnterRemarks"),
		})
		return
	}

	_, err := currentSite.ChangeUserIntegral(req.UserId, req.Amount, config.IntegralLogTypeAdminAdjust, "", req.Remark)
	if err != nil {
		msg := err.Error()
		switch {
		case errors.Is(err, provider.ErrIntegralInsufficient):
			msg = ctx.Tr("InsufficientIntegral")
		case errors.Is(err, provider.ErrIntegralLimitExceeded):
			msg = ctx.Tr("IntegralLimitExceeded")
		case errors.Is(err, provider.ErrIntegralUserNotFound):
			msg = ctx.Tr("UserDoesNotExist")
		case errors.Is(err, provider.ErrIntegralAmountZero):
			msg = ctx.Tr("IntegralAmountCannotBeZero")
		case errors.Is(err, provider.ErrIntegralRemarkRequired):
			msg = ctx.Tr("PleaseEnterRemarks")
		}
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  msg,
		})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateUserLog", req.UserId, "integral"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
	})
}

// PluginUserFreezeIntegral 冻结或解冻指定用户的积分，变动值与原因必填。
//
// 参数说明：
//   - 请求体 "user_id": 用户 ID。
//   - 请求体 "amount": 冻结积分变动值，正数冻结、负数解冻，不能为 0。
//   - 请求体 "remark": 冻结/解冻原因，必填。
func PluginUserFreezeIntegral(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ApiUserIntegralFreezeRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	if req.Amount == 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("IntegralAmountCannotBeZero"),
		})
		return
	}

	if strings.TrimSpace(req.Remark) == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PleaseEnterRemarks"),
		})
		return
	}

	if _, err := currentSite.FreezeUserIntegral(req.UserId, req.Amount, req.Remark); err != nil {
		msg := err.Error()
		switch {
		case errors.Is(err, provider.ErrIntegralFreezeExceeded):
			msg = ctx.Tr("IntegralFreezeExceeded")
		case errors.Is(err, provider.ErrIntegralUserNotFound):
			msg = ctx.Tr("UserDoesNotExist")
		case errors.Is(err, provider.ErrIntegralAmountZero):
			msg = ctx.Tr("IntegralAmountCannotBeZero")
		case errors.Is(err, provider.ErrIntegralRemarkRequired):
			msg = ctx.Tr("PleaseEnterRemarks")
		}
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  msg,
		})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateUserLog", req.UserId, "integral_freeze"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
	})
}

// PluginUserIntegralLogs 分页查询用户积分流水，结果按 id 倒序。
//
// 参数说明：
//   - 查询参数 "current": 当前页码，默认为 1。
//   - 查询参数 "pageSize": 每页条数，默认为 20。
//   - 查询参数 "user_id": 用户 ID 筛选，0 表示不筛选。
//   - 查询参数 "type": 流水类型筛选，0 表示不筛选。
//   - 查询参数 "order_id": 关联订单号精确筛选，空表示不筛选。
//   - 查询参数 "start_time": created_time 下界（含），Unix 秒，0 表示不限。
//   - 查询参数 "end_time": created_time 上界（含），Unix 秒，0 表示不限。
func PluginUserIntegralLogs(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	userId := uint(ctx.URLParamIntDefault("user_id", 0))
	logType := ctx.URLParamIntDefault("type", 0)
	orderId := ctx.URLParam("order_id")
	startTime := ctx.URLParamInt64Default("start_time", 0)
	endTime := ctx.URLParamInt64Default("end_time", 0)

	logs, total, err := currentSite.GetIntegralLogs(func(tx *gorm.DB) *gorm.DB {
		if userId > 0 {
			tx = tx.Where(dialect.Q(tx, "`user_id` = ?"), userId)
		}
		if logType > 0 {
			tx = tx.Where(dialect.Q(tx, "`type` = ?"), logType)
		}
		if orderId != "" {
			tx = tx.Where(dialect.Q(tx, "`order_id` = ?"), orderId)
		}
		if startTime > 0 {
			tx = tx.Where(dialect.Q(tx, "`created_time` >= ?"), startTime)
		}
		if endTime > 0 {
			tx = tx.Where(dialect.Q(tx, "`created_time` <= ?"), endTime)
		}
		return tx
	}, currentPage, pageSize)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  logs,
	})
}

// PluginUserIntegralLogsExport 按筛选条件导出用户积分流水。
//
// 参数说明：
//   - 请求体 "user_id": 用户 ID 筛选，0 表示不筛选。
//   - 请求体 "type": 流水类型筛选，0 表示不筛选。
//   - 请求体 "order_id": 关联订单号精确筛选，空表示不筛选。
//   - 请求体 "start_time": created_time 下界（含），Unix 秒，0 表示不限。
//   - 请求体 "end_time": created_time 上界（含），Unix 秒，0 表示不限。
func PluginUserIntegralLogsExport(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.IntegralLogExportRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	header, content := currentSite.ExportIntegralLogs(&req)

	currentSite.AddAdminLog(ctx, ctx.Tr("ExportIntegralLog"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"header":  header,
			"content": content,
		},
	})
}

// PluginUserDelete 把客户移入回收站（软删除，不再硬删）。
//
// 参数说明：
//   - 请求体 "id": 单个客户 ID（兼容旧调用）。
//   - 请求体 "ids": 客户 ID 列表（批量删除）。
func PluginUserDelete(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.RecycleRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	affected, err := currentSite.SoftDeleteUsers(recycleTargets(req))
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("DeleteUserLog", req.Id, "recycle"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("DeleteSuccessful"),
		"data": iris.Map{"affected": affected},
	})
}

// PluginUserGroupList 获取当前站点的全部用户组列表。
func PluginUserGroupList(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	groups := currentSite.GetUserGroups()

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": groups,
	})
}

// PluginUserGroupDetail 获取指定 ID 的用户组详情。
//
// 参数说明：
//   - 查询参数 "id": 用户组 ID，必填。
func PluginUserGroupDetail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	id := uint(ctx.URLParamIntDefault("id", 0))

	group, err := currentSite.GetUserGroupInfo(id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// GetUserGroupInfo 不带授权栏目（它在 ParseUserToken 的热路径上），
	// 详情接口需要回显，单独补一次查询。
	currentSite.AttachUserGroupPublishCategories(group)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": group,
	})
}

// PluginUserGroupDetailForm 保存（新增或更新）用户组信息。
//
// 参数说明：
//   - 请求体 "id": 用户组 ID，大于 0 表示更新。
//   - 请求体 "title": 用户组名称。
func PluginUserGroupDetailForm(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserGroupRequest
	if !readJSONPayload(ctx, &req) {
		return
	}

	// 与 PluginUserDetailForm 同一口径：表单提交是全量覆盖（UpdateAll），
	// AI/程序化调用传 partial=true 才是 PATCH。
	if !req.Partial {
		req.UpdateAll = true
	}

	group, err := currentSite.SaveUserGroupInfo(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateUserGroupLog", group.Id, group.Title))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": group,
	})
}

// PluginUserGroupDelete 根据指定 ID 删除对应用户组。
func PluginUserGroupDelete(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserGroupDeleteRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	group, err := currentSite.GetUserGroupInfo(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	err = currentSite.DeleteUserGroup(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("DeleteUserGroupLog", req.Id, group.Title))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("DeleteSuccessful"),
	})
}
