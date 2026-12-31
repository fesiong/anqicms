package controller

import (
	"crypto/subtle"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/provider/sms"
	"kandaoni.com/anqicms/request"
)

func ApiRegister(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ApiRegisterRequest
	var err error
	if err = ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 重新读取一遍
	var extraFields map[string]interface{}
	ctx.ReadJSON(&extraFields)
	req.Extra = extraFields

	tmpInvite := ctx.GetCookie("invite")
	if tmpInvite != "" {
		tmpId, _ := strconv.Atoi(tmpInvite)
		req.InviteId = uint(tmpId)
	}
	req.UserName = strings.TrimSpace(req.UserName)
	req.Phone = strings.TrimSpace(req.Phone)
	req.Email = strings.TrimSpace(req.Email)
	req.Password = strings.TrimSpace(req.Password)
	if req.UserName == "" && req.FirstName == "" {
		req.UserName = req.FirstName
		if req.LastName != "" {
			req.UserName += "_" + req.LastName
		}
	}
	if req.UserName == "" && req.Email != "" {
		req.UserName = strings.Split(req.Email, "@")[0]
	}
	// S-10：注册必勾电子协议。检查顺序在短信验证码校验与任何建号/发信动作之前。
	if currentSite.PluginUser != nil && currentSite.PluginUser.RegisterAgreementOpen {
		info, err := currentSite.GetRegisterAgreement()
		if err != nil {
			log.Printf("register agreement invalid: %v", err)
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		if !req.AgreeTerms {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("PleaseAgreeToTheRegistrationAgreement"),
			})
			return
		}
		req.AgreedTermsAt = time.Now().Unix()
		req.AgreedTermsVersion = info.Version
	}
	// R90：传了 phone 就必须先按 §6.2 六道闸门归一化校验（含 ITU 区号成员），
	// 拒绝伪造区号；成功后回填已校验的区号/号码并置内部标记 PhoneNormalized。
	// 短信渠道已开启（Provider 非空）时再强制校验 register 场景码，失败整单拒；
	// code 为空也不得旁路（空码会在 HMAC 比对处落错码错误）。后台未开启短信
	// （PluginSms 为 nil 或 Provider 为空）时没有发码/验码链路，只跳过短信码校验，
	// 归一化照常执行、注册继续往下走，否则用户永远收不到码、注册无法完成。
	// 不传 phone 时整段不进入，行为与 BASE 逐字一致。
	if req.Phone != "" {
		p, e := sms.NormalizePhone(req.PhoneCountry, req.Phone)
		if e != nil {
			respondSmsError(ctx, currentSite, e)
			return
		}
		req.PhoneCountry = p.Country
		req.Phone = p.Local
		req.PhoneNormalized = true
		if currentSite.PluginSms != nil && currentSite.PluginSms.Provider != "" {
			if e = currentSite.VerifySmsCode(p.Country, p.Local, sms.SceneRegister, req.Code); e != nil {
				respondSmsError(ctx, currentSite, e)
				return
			}
			// 只有真正通过注册场景验证码校验，手机号才算已验证；未配置短信渠道时
			// 仅做格式归一化，不能标成已验证。
			req.PhoneVerified = true
		}
	}
	user, err := currentSite.RegisterUser(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	if user.EmailVerified == false {
		// 提示验证，并且不登录。
		// 验证邮件已由 RegisterUser 发给用户；这里不能再发一次给管理员，
		// 否则注册记录里会多出一封与用户无关的“请验证邮箱”。
		template, exist := currentSite.GetEmailTemplateInfo("register")
		if exist && template.Open {
			ctx.JSON(iris.Map{
				"code": config.StatusOK,
				"msg":  ctx.Tr("PleaseVerifyEmail"),
				"data": user,
			})
			return
		}
	}

	// 访问统计身份关联（§5.3）：注册后自动登录成功时同样关联当前匿名访问。
	currentSite.RecordStatLogin(user.Id, ctx.GetCookie("_aq_id"), ctx.GetCookie("_aq_ses"))

	// set token to cookie
	t := iris.CookieExpires(24 * time.Hour)
	ctx.SetCookieKV("token", user.Token, iris.CookiePath("/"), t)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": user,
	})
}

func ApiLogin(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ApiLoginRequest
	var err error
	if err = ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	tmpInvite := ctx.GetCookie("invite")
	if tmpInvite != "" {
		tmpId, _ := strconv.Atoi(tmpInvite)
		req.InviteId = uint(tmpId)
	}

	var user *model.User

	if req.Platform == config.PlatformTT {
		//头条的登录逻辑
		// todo
	} else if req.Platform == config.PlatformSwan {
		//百度的登录逻辑
		//todo
	} else if req.Platform == config.PlatformAlipay {
		//支付宝的登录逻辑
		// todo
	} else if req.Platform == config.PlatformQQ {
		//QQ的登录逻辑
		// todo
	} else if req.Platform == config.PlatformWeapp {
		//weapp  login
		user, err = currentSite.LoginViaWeapp(&req)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	} else if req.Platform == config.PlatformWechat {
		// WeChat official account login
		user, err = currentSite.LoginViaWechat(&req)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	} else if req.Platform == config.PlatformGoogle {
		user, err = currentSite.LoginViaGoogle(&req)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	} else if req.Platform == config.PlatformSms {
		// 短信验证码登录（未注册自动注册，规格 §7.1 / §6.5）。
		// 统一走 respondSmsError（R81）：不得把审核/封禁提示吞成 TplTr("LoginFailed")。
		user, err = currentSite.LoginViaSms(&req)
		if err != nil {
			respondSmsError(ctx, currentSite, err)
			return
		}
	} else {
		// login via user_name/email/cellphone and password
		if currentSite.Safe.Captcha == 1 {
			// 验证 captcha
			if req.CaptchaId == "" {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  currentSite.TplTr("GraphicCodeIncorrect"),
				})
				return
			}
			if ok := Store.Verify(req.CaptchaId, req.Captcha, true); !ok {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  currentSite.TplTr("GraphicCodeIncorrect"),
				})
				return
			}
		}
		if req.Email != "" {
			req.UserName = req.Email
		} else if req.Phone != "" {
			req.UserName = req.Phone
		}
		req.UserName = strings.TrimSpace(req.UserName)
		req.Password = strings.TrimSpace(req.Password)
		// #11/#19：开启“邮箱唯一登录”时强制用邮箱登录。
		if currentSite.PluginUser.EmailUniqueLogin {
			req.UserName = strings.ToLower(strings.TrimSpace(req.UserName))
			if !currentSite.VerifyEmailFormat(req.UserName) {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  currentSite.TplTr("IncorrectEmail"),
				})
				return
			}
		}

		if req.UserName == "" {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("PleaseEnterAccount"),
			})
			return
		}
		//验证密码
		if len(req.Password) < 6 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("PleaseEnterAPasswordOf6CharactersOrMore"),
			})
			return
		}

		//开始登录用户
		user, err = currentSite.LoginViaPassword(&req)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("LoginFailed"),
			})
			return
		}
	}

	if user == nil {
		// 记录日志
		loginLog := model.LoginLog{
			UserId:   0,
			Ip:       ctx.RemoteAddr(),
			Status:   0,
			UserName: req.UserName,
			Password: req.Password,
		}
		currentSite.DB.Create(&loginLog)

		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("LoginFailed"),
		})
		return
	}
	// 回收站里的客户禁止登录。放在所有平台汇合之后、状态检查之前，
	// 一处覆盖密码/短信/微信/小程序/Google，不用在每个 LoginViaXxx 里各写一遍。
	if user.RecycledAt > 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UserNotActive"),
		})
		return
	}
	// #11/#19：开关开启时，未验证邮箱的账号禁止登录（默认关闭，不影响存量）。
	if currentSite.PluginUser.RequireEmailVerify && user.Email != "" && !user.EmailVerified {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("PleaseVerifyEmail"),
		})
		return
	}
	// 记录日志
	loginLog := model.LoginLog{
		UserId:   user.Id,
		Ip:       ctx.RemoteAddr(),
		Status:   1,
		UserName: req.UserName,
		Password: "",
	}
	currentSite.DB.Create(&loginLog)

	_ = currentSite.ShopCountLog.Write(&request.LogStatisticRequest{Action: request.LogActionUser, Type: request.LogTypeUserLogin, Id: int64(user.Id)})

	// 审核和封禁中的用户不能登录
	if user.Status != config.UserStatusActive {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UserNotActive"),
		})
		return
	}

	// 已封禁的用户不能登录
	if user.Status == config.UserStatusBlocked {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UserBlocked"),
		})
		return
	}

	if user.Status == config.UserStatusPending {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UserPending"),
		})
		return
	}

	// 审核和封禁中的用户不能登录
	if user.Status != config.UserStatusActive {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UserNotActive"),
		})
		return
	}

	// 已封禁的用户不能登录
	if user.Status == config.UserStatusBlocked {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UserBlocked"),
		})
		return
	}

	if user.Status == config.UserStatusPending {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UserPending"),
		})
		return
	}

	// 访问统计身份关联（§5.3）：登录成功后把匿名访问映射到用户；helper 自带 no-op 保护。
	currentSite.RecordStatLogin(user.Id, ctx.GetCookie("_aq_id"), ctx.GetCookie("_aq_ses"))

	// set token to cookie
	t := iris.CookieExpires(24 * time.Hour)
	// 记住会记住30天
	if req.Remember {
		t = iris.CookieExpires(30 * 24 * time.Hour)
	}
	ctx.SetCookieKV("token", user.Token, iris.CookiePath("/"), t)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": user,
	})
}

// ApiSendVerifyEmail 发送验证邮件, state := verify = 邮件验证|reset = 重置密码|exist = 检查邮箱已存在|login = 登录
// 允许快速登录
func ApiSendVerifyEmail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ApiRegisterRequest
	var err error
	if err = ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if !currentSite.VerifyEmailFormat(req.Email) {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("invalidParameter"),
		})
		return
	}

	user, err := currentSite.GetUserInfoByEmail(req.Email)
	if err != nil {
		if req.State == "login" {
			// 快速登录, 用户尚未注册的，先完成注册
			user = &model.User{
				UserName: strings.Split(req.Email, "@")[0],
				Email:    req.Email,
				GroupId:  currentSite.PluginUser.DefaultGroupId,
			}
		} else {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("UserDoesNotExist"),
			})
			return
		}
	}
	err = currentSite.SendVerifyEmail(user, req.State)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("PleaseVerifyEmail"),
	})
}

// ApiVerifyEmail 验证邮箱, state := verify = 邮件验证|reset = 重置密码|exist = 检查邮箱已存在|login = 登录
// 允许快速登录
func ApiVerifyEmail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	token := ctx.URLParam("token")
	code := ctx.URLParam("code")
	email := ctx.URLParam("email")
	state := ctx.URLParam("state")
	returnType := ctx.URLParam("return")
	if state == "exist" || state == "login" {
		returnType = "json"
	}
	if !currentSite.VerifyEmailFormat(email) {
		if returnType == "json" {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("invalidParameter"),
			})
		} else {
			ShowMessage(ctx, currentSite.TplTr("invalidParameter"), []Button{{Name: currentSite.TplTr("Home"), Link: "/"}})
		}
		return
	}
	user, err := currentSite.GetUserInfoByEmail(email)
	if err != nil && state != "login" {
		if returnType == "json" {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("UserDoesNotExist"),
			})
		} else {
			ShowMessage(ctx, currentSite.TplTr("UserDoesNotExist"), []Button{{Name: currentSite.TplTr("Home"), Link: "/"}})
		}
		return
	}
	// 验证用户是否存在
	if state == "exist" {
		// 只能是JSON格式返回。
		// 只回布尔值：data.id 曾一并返回，它是「邮箱 → 站内 user id」的关联键，
		// 而 /api/comment/list?user_id= 与 /api/review/list?user_id= 都不需要登录，
		// 于是「邮箱 → id → 该用户全部公开评论」构成去匿名化链路；email 回显更是
		// 零信息量（输入就是调用方自己给的）。code 语义保持不变，模板仍靠 code 判断。
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": iris.Map{
				"exist": true,
			},
		})
		return
	}
	// 验证Token
	// state=reset 只是把它带到重置页，验证码要留给随后的 POST /api/password/reset 消费；
	// 这里提前 clear 会让用户提交时永远校验失败。
	// 缓存键与发信端一致用归一化邮箱（provider.SendVerifyEmail 同样用归一化邮箱作 key），
	// 校验统一走 CodeCache.Verify：空码一律拒绝，且错码不消费有效验证码。
	codeKey := provider.NormalizeEmail(email)
	if user != nil {
		codeKey = provider.NormalizeEmail(user.Email)
	}
	if !library.CodeCache.Verify(codeKey, code, state != "reset") {
		if returnType == "json" {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("InvalidToken"),
			})
		} else {
			ShowMessage(ctx, currentSite.TplTr("InvalidToken"), []Button{{Name: currentSite.TplTr("Home"), Link: "/"}})
		}
		return
	}
	if state == "reset" {
		// 重置密码
		// 跳到重置密码页面
		frontUrl := currentSite.System.BaseUrl
		if currentSite.System.FrontUrl != "" {
			frontUrl = currentSite.System.FrontUrl
		}
		ctx.Redirect(frontUrl + "/account/password/reset?token=" + token + "&code=" + code + "&email=" + user.Email)
		return
	}
	if state == "login" && user == nil {
		// 快速登录, 用户尚未注册的，先完成注册
		// 邮箱按统一口径归一化后再落库，否则后续按归一化邮箱查不到这个账号。
		normalizedEmail := provider.NormalizeEmail(email)
		user = &model.User{
			UserName:      strings.Split(normalizedEmail, "@")[0],
			Email:         normalizedEmail,
			GroupId:       currentSite.PluginUser.DefaultGroupId,
			Status:        currentSite.PluginUser.GetDefaultStatus(),
			ResetPassword: true,
		}
		err = provider.SaveUserWithoutIntegral(currentSite.DB, user).Error
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	}
	// 验证通过
	if user.EmailVerified != true {
		user.EmailVerified = true
		currentSite.DB.Model(user).UpdateColumn("email_verified", true)
	}
	// 生成登录Token
	user.Token = currentSite.GetUserAuthToken(user.Id, true)
	_ = user.LogLogin(currentSite.DB)
	// 访问统计身份关联（§5.3）：邮箱验证/快速登录成功时同样关联匿名访问。
	currentSite.RecordStatLogin(user.Id, ctx.GetCookie("_aq_id"), ctx.GetCookie("_aq_ses"))
	// set token to cookie
	t := iris.CookieExpires(24 * time.Hour)
	ctx.SetCookieKV("token", user.Token, iris.CookiePath("/"), t)
	if returnType == "json" {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  currentSite.TplTr("verificationSuccessful"),
			"data": user,
		})
	} else {
		ShowMessage(ctx, currentSite.TplTr("verificationSuccessful"), []Button{{Name: currentSite.TplTr("Home"), Link: "/"}})
	}
	return
}

func ApiGetUserDetail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)

	user, err := currentSite.GetUserInfoById(userId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 带上所属用户组及其「可投稿栏目」，前台投稿页据此只渲染有权限的栏目，
	// 而不是让用户选完再被打回一个权限错误。
	if userGroup, err := currentSite.GetUserGroupInfo(user.GroupId); err == nil {
		currentSite.AttachUserGroupPublishCategories(userGroup)
		user.Group = userGroup
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  nil,
		"data": user,
	})
}

// ApiGetIntegralLogs 分页返回当前登录用户的积分流水（id 倒序）。
func ApiGetIntegralLogs(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	userId := ctx.Values().GetUintDefault("userId", 0)

	logs, total, err := currentSite.GetIntegralLogs(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`user_id` = ?"), userId)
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

func ApiUpdateUserDetail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 只 Trim 调用方真的传了的字段：nil 代表「不改」，不能在这里补成空串。
	req.UserName = strings.TrimSpace(req.UserName)
	if req.RealName != nil {
		v := strings.TrimSpace(*req.RealName)
		req.RealName = &v
	}
	if req.FirstName != nil {
		v := strings.TrimSpace(*req.FirstName)
		req.FirstName = &v
	}
	if req.LastName != nil {
		v := strings.TrimSpace(*req.LastName)
		req.LastName = &v
	}
	if req.FirstName != nil && *req.FirstName != "" {
		realName := *req.FirstName + " " + library.Deref(req.LastName)
		req.RealName = &realName
	}
	if req.Phone != nil {
		v := strings.TrimSpace(*req.Phone)
		req.Phone = &v
	}
	if req.Email != nil {
		v := strings.TrimSpace(*req.Email)
		req.Email = &v
	}
	if req.Introduce != nil {
		v := strings.TrimSpace(*req.Introduce)
		req.Introduce = &v
	}
	// 职务（job_title）会作为 author.jobTitle 进结构化数据，是 E-E-A-T 的资质信号，
	// 只能由后台「用户管理」设置。这里不透传：否则任何登录用户都能把自己写成
	// 「首席专家 / 主任医师」，批量生产虚假资质且不会报错。
	// UpdateUserInfo 是 PATCH 语义，置 nil = 不改库，后台设置的值不会被这次保存冲掉。
	req.JobTitle = nil
	// 资质（hasCredential）与社交账号（sameAs）同理：都是「这个人凭什么可信」的信号，
	// 由本人自填等于允许自助认证。一并置 nil，PATCH 语义下库里已有的值不受影响。
	req.Credentials = nil
	req.SocialProfiles = nil
	// 后台备注只在后台显示和编辑：不允许登录用户自己写，避免污染管理员核对记录。
	// UpdateUserInfo 是 PATCH 语义，置 nil = 不改库。
	req.Remark = nil
	userId := ctx.Values().GetUintDefault("userId", 0)

	err := currentSite.UpdateUserInfo(userId, &req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("SaveSuccessfully"),
	})
}

// ApiSendChangeEmailCode 向新邮箱发送改绑验证码（登录态）。
// 请求体：{"email":"new@example.com"}；同一用户 60 秒内最多发送一次。
func ApiSendChangeEmailCode(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserEmailCodeRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	if err := currentSite.SendChangeEmailCode(userId, req.Email); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("PleaseVerifyEmail"),
	})
}

// ApiConfirmChangeEmail 校验改绑验证码并完成邮箱换绑（登录态）。
// 请求体：{"email":"new@example.com","code":"123456"}；错误 5 次后验证码作废需重新发码。
func ApiConfirmChangeEmail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserEmailConfirmRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	user, err := currentSite.ConfirmChangeEmail(userId, req.Email, req.Code)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("SaveSuccessfully"),
		"data": user,
	})
}

func ApiUpdateUserAvatar(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)
	// Receive user avatar file
	file, _, err := ctx.FormFile("file")
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	defer file.Close()

	avatarUrl, err := currentSite.UploadUserAvatar(userId, file)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("FileSaveFailed"),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("FileUploadCompleted"),
		"data": iris.Map{
			"avatar_url": avatarUrl,
		},
	})
}

func ApiGetUserGroups(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	groups := currentSite.GetUserGroups()
	userId := ctx.Values().GetUintDefault("userId", 0)
	if userId > 0 {
		userInfo, _ := ctx.Values().Get("userInfo").(*model.User)
		discount, _ := currentSite.GetUserDiscount(userId, userInfo)
		for i := range groups {
			if groups[i].Price > 0 {
				if discount > 0 {
					groups[i].FavorablePrice = groups[i].Price * discount / 100
				}
			}
		}
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": groups,
	})
}

func ApiGetUserGroupDetail(ctx iris.Context) {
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
	userId := ctx.Values().GetUintDefault("userId", 0)
	if userId > 0 {
		userInfo, _ := ctx.Values().Get("userInfo").(*model.User)
		discount, _ := currentSite.GetUserDiscount(userId, userInfo)
		if group.Price > 0 {
			if discount > 0 {
				group.FavorablePrice = group.Price * discount / 100
			}
		}
	}
	// 与后台详情接口口径一致：默认不查授权（GetUserGroupInfo 在登录中间件热路径上），
	// 这里是页面要用的详情，补一次。
	currentSite.AttachUserGroupPublishCategories(group)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": group,
	})
}

func ApiUpdateUserPassword(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserPasswordRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	req.Password = strings.TrimSpace(req.Password)
	req.OldPassword = strings.TrimSpace(req.OldPassword)
	if len(req.Password) < 6 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("PleaseFillInAPasswordOfMoreThan6Digits"),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	user, err := currentSite.GetUserInfoById(userId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("PleaseLogIn"),
		})
		return
	}

	// 如果初次设置密码，则不需要检查
	if user.Password != "" {
		if !user.CheckPassword(req.OldPassword) {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("OldPasswordIsWrong"),
			})
			return
		}
	}
	err = user.EncryptPassword(req.Password)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	provider.SaveUserWithoutIntegral(currentSite.DB, user)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("PasswordChangedSuccessfully"),
	})
}

func ApiResetUserPassword(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.UserPasswordRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	req.Password = strings.TrimSpace(req.Password)
	if len(req.Password) < 6 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("PleaseFillInAPasswordOfMoreThan6Digits"),
		})
		return
	}
	if !currentSite.VerifyEmailFormat(req.Email) || len(req.Token) == 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("invalidParameter"),
		})
		return
	}
	user, err := currentSite.GetUserInfoByEmail(req.Email)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UserDoesNotExist"),
		})
		return
	}
	// 验证凭据：与发信端（provider.SendVerifyEmail）共用 provider.ResetPasswordToken，
	// 混入站点 TokenSecret。不能再用 Md5(email+password) —— Google / 公众号 / 邮箱验证码
	// 注册的账号密码是空串，凭据会退化成 Md5(email)，知道邮箱就能改密。
	verifyToken := provider.ResetPasswordToken(currentSite.TokenSecret, user.Email, user.Password)
	if subtle.ConstantTimeCompare([]byte(verifyToken), []byte(req.Token)) != 1 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("InvalidToken"),
		})
		return
	}
	// 验证邮件验证码：CodeCache 以归一化 email 为 key（与发信端一致；
	// 历史实现错写成 req.Token，永远取不到值，于是留了个空分支，等于完全不校验）。
	// 这里不清除，输错可以重试；成功后统一消费。空码由 Verify 直接拒绝。
	emailKey := provider.NormalizeEmail(req.Email)
	if !library.CodeCache.Verify(emailKey, req.Code, false) {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("VerificationCodeIsIncorrect"),
		})
		return
	}

	err = user.EncryptPassword(req.Password)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	provider.SaveUserWithoutIntegral(currentSite.DB, user)
	// 凭据与验证码都是一次性的，改密成功后立即失效
	library.CodeCache.Delete(emailKey)
	// 不直接登录

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("PasswordChangedSuccessfully"),
	})
}
