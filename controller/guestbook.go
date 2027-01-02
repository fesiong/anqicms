package controller

import (
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/response"
)

func GuestbookPage(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	base := ctx.Params().Get("base")
	if base != strings.TrimLeft(currentSite.BaseURI, "/") {
		ctx.StatusCode(404)
		ShowMessage(ctx, "Not Found", nil)
		return
	}

	fields := currentSite.GetGuestbookFields()

	ctx.ViewData("fields", fields)

	if webInfo, ok := ctx.Value("webInfo").(*response.WebInfo); ok {
		webInfo.Title = currentSite.TplTr("OnlineMessage")
		webInfo.PageName = "guestbook"
		webInfo.CanonicalUrl = currentSite.GetUrl("/guestbook.html", nil, 0)
		ctx.ViewData("webInfo", webInfo)
	}

	tplName, ok := currentSite.TemplateExist("guestbook/index.html", "guestbook.html")
	if !ok {
		NotFound(ctx)
		return
	}
	err := renderView(ctx, GetViewPath(ctx, tplName))
	if err != nil {
		ctx.Values().Set("message", err.Error())
	}
}

func GuestbookForm(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)
	if !strings.HasPrefix(ctx.RequestPath(false), currentSite.BaseURI) {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "Not Found",
		})
		return
	}
	// 支持返回为 json 或html， 默认 html
	returnType := ctx.PostValueTrim("return")
	fields := currentSite.GetGuestbookFields()
	var req = map[string]string{}
	// 采用post接收
	extraData := map[string]interface{}{}
	for _, item := range fields {
		var val string
		if item.Type == config.CustomFieldTypeCheckbox {
			tmpVal, _ := ctx.PostValues(item.FieldName + "[]")
			tmpVal2, _ := ctx.PostValues(item.FieldName)
			if tmpVal2 != nil {
				tmpVal = tmpVal2
			}
			val = strings.Trim(strings.Join(tmpVal, ","), ",")
		} else if item.Type == config.CustomFieldTypeImage || item.Type == config.CustomFieldTypeFile {
			// 留言表单的附件上传
			file, info, err := ctx.FormFile(item.FieldName)
			if err == nil {
				attach, err := currentSite.AttachmentUpload(file, info, 0, 0, userId, "")
				if err == nil {
					val = attach.Logo
					if attach.Logo == "" {
						val = attach.FileLocation
					}
				}
			}
		} else {
			val = ctx.PostValueTrim(item.FieldName)
		}

		if item.Required && val == "" {
			msg := currentSite.TplTr("%sIsRequired", item.Name)
			if returnType == "json" {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  msg,
				})
			} else {
				ShowMessage(ctx, msg, nil)
			}
			return
		}
		if !item.IsSystem {
			extraData[item.Name] = val
		}
		req[item.FieldName] = val
	}
	hookCtx := &provider.HookContext{
		Point: provider.BeforeGuestbookPost,
		Site:  currentSite,
		Data:  req,
	}
	if err := provider.TriggerHook(hookCtx); err != nil {
		if returnType == "json" {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
		} else {
			ShowMessage(ctx, err.Error(), nil)
		}
		return
	}

	// reCAPTCHA 校验
	setting := currentSite.GetAkismetSetting(false)
	if setting.RecaptchaOpen && setting.RecaptchaSiteKey != "" && setting.RecaptchaPrivateKey != "" {
		recaptchaToken := ctx.PostValueTrim("recaptcha_token")
		resp, err := provider.VerifyRecaptcha(ctx.Request().Context(), setting.RecaptchaPrivateKey, recaptchaToken, ctx.RemoteAddr())
		if err != nil || resp == nil || !resp.Success {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("CaptchaVerificationFailed"),
			})
			return
		}
	}

	if ok := SafeVerify(ctx, req, returnType, "guestbook"); !ok {
		return
	}

	//先填充默认字段
	guestbook := &model.Guestbook{
		UserName:  req["user_name"],
		Contact:   req["contact"],
		Content:   req["content"],
		Ip:        ctx.RemoteAddr(),
		Refer:     ctx.Request().Referer(),
		ExtraData: extraData,
	}

	err := currentSite.SaveGuestbookWithNotification(guestbook)
	if err != nil {
		msg := currentSite.TplTr("SaveFailed")
		if returnType == "json" {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  msg,
			})
		} else {
			ShowMessage(ctx, msg, nil)
		}
		return
	}

	hookCtx.Point = provider.AfterGuestbookPost
	hookCtx.Data = guestbook
	_ = provider.TriggerHook(hookCtx)
	// 访问统计身份关联（§5.3）：模板 POST 与 API 留言共用同一写入点；
	// 只在保存成功后调用，helper 自带 no-op 保护，失败不影响留言结果。
	// tracker 写入 form.guestbook-form 的隐藏字段不在自定义留言字段清单里，
	// 需单独透传给 Form 兜底（同意状态仍由服务端账本判定，不接受客户端自报）。
	form := make(map[string]string, len(req)+11)
	for k, v := range req {
		form[k] = v
	}
	for _, key := range []string{
		"_aq_click_id", "_aq_platform", "_aq_landing_url", "_aq_visitor_id",
		"_aq_session_id", "_aq_event_id", "_aq_utm_source", "_aq_utm_medium",
		"_aq_utm_campaign", "_aq_utm_content", "_aq_utm_term",
	} {
		if v := ctx.PostValueTrim(key); v != "" {
			form[key] = v
		}
	}
	currentSite.RecordStatGuestbook(guestbook, userId, ctx.GetCookie("_aq_id"), ctx.GetCookie("_aq_ses"), provider.StatEventInput{
		Ip:        provider.ClientIP(ctx, currentSite),
		UserAgent: ctx.Request().UserAgent(),
		SiteHost:  ctx.Host(),
		Now:       time.Now(),
		UserId:    userId,
		Form:      form,
	})
	// akismet 验证
	go func() {
		enabled := currentSite.AkismetCheckEnabled(provider.CheckTypeGuestbook)
		spamStatus, isChecked := currentSite.AkismentCheck(ctx, provider.CheckTypeGuestbook, guestbook)
		if isChecked {
			currentSite.DB.Model(guestbook).UpdateColumn("status", spamStatus)
		}
		// 两段式转化回传：反垃圾检测完成后放行或取消 hold 的回传。
		if enabled {
			currentSite.ReleaseConversionLead(guestbook.Id, spamStatus != 2)
		}
		currentSite.ProcessGuestbook(guestbook, spamStatus)
		outcome := provider.AkismetOutcomeNotConfigured
		if enabled {
			if isChecked {
				outcome = provider.AkismetOutcomeChecked
			} else {
				outcome = provider.AkismetOutcomeFailed
			}
		}
		currentSite.ProcessGuestbookNotification(guestbook, spamStatus, outcome)
	}()

	msg := currentSite.PluginGuestbook.ReturnMessage
	if msg == "" {
		msg = currentSite.TplTr("ThankYouForYourMessage!")
	}

	if returnType == "json" {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  msg,
		})
	} else {
		link := currentSite.GetUrl("/guestbook.html", nil, 0)
		refer := ctx.GetReferrer()
		if refer.URL != "" {
			link = refer.URL
		}

		ShowMessage(ctx, msg, []Button{
			{Name: currentSite.TplTr("ClickToContinue"), Link: link},
		})
	}
}
