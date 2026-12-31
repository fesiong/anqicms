package route

import (
	"embed"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/controller"
	"kandaoni.com/anqicms/controller/manageController"
	"kandaoni.com/anqicms/middleware"
)

func manageRoute(app *iris.Application, systemFiles embed.FS) {
	system := app.Party("/system", middleware.ParseAdminUrlFile, manageController.AdminFileServ)
	{
		system.HandleDir("/", systemFiles)
	}
	manage := system.Party("/api", middleware.ParseAdminUrl)
	{
		manage.Post("/login", manageController.AdminLogin)
		manage.Get("/captcha", manageController.GenerateCaptcha)
		manage.Get("/siteinfo", manageController.GetCurrentSiteInfo)
		manage.Post("/anqi/feedback", manageController.AnqiSendFeedback)

		password := manage.Party("/password")
		{
			password.Post("/choose", manageController.FindPasswordChooseWay)
			password.Get("/verify", manageController.FindPasswordVerify)
			password.Post("/reset", manageController.FindPasswordReset)
		}

		version := manage.Party("/version", middleware.ParseAdminToken)
		{
			version.Get("/info", manageController.Version)
			version.Get("/check", manageController.CheckVersion)
			version.Post("/upgrade", manageController.VersionUpgrade)
		}

		anqi := manage.Party("/anqi", middleware.ParseAdminToken)
		{
			anqi.Get("/info", manageController.GetAnqiInfo)
			anqi.Get("/check", manageController.CheckAnqiInfo)
			anqi.Post("/login", manageController.AnqiLogin)
			anqi.Post("/register", manageController.AnqiRegister)
			anqi.Get("/packages", manageController.GetAnqiPackages)
			anqi.Post("/recharge", manageController.AnqiRecharge)
			anqi.Get("/recharge/status", manageController.AnqiRechargeStatus)
			anqi.Post("/upload", manageController.AnqiUploadAttachment)
			anqi.Post("/template/share", manageController.AnqiShareTemplate)
			anqi.Post("/template/download", manageController.AnqiDownloadTemplate)
			anqi.Post("/translate", manageController.AnqiTranslateArticle)
			anqi.Post("/ai/pseudo", manageController.AnqiAiPseudoArticle)
			anqi.Post("/ai/stream", manageController.AuthAiGenerateStream)
			anqi.Get("/ai/stream/data", manageController.AuthAiGenerateStreamData)
			anqi.Post("/ai/chat", manageController.AiChat)
			anqi.Post("/ai/chat/confirm", manageController.AiToolConfirm)
			anqi.Post("/ai/upload", manageController.AiChatUpload)
			anqi.Get("/ai/settings", manageController.GetAiSettings)
			anqi.Post("/ai/settings", manageController.SaveAiSettings)
			anqi.Get("/ai/history", manageController.GetAiHistory)
			anqi.Get("/ai/sessions", manageController.GetAiSessions)
			anqi.Get("/ai/agents", manageController.AiAgentList)
			anqi.Get("/ai/agents/{id}/logs", manageController.AiAgentLog)
			anqi.Post("/ai/agents/{id}/chat", manageController.AiAgentChat)
			anqi.Get("/ai/health", manageController.AiHealth)
			anqi.Get("/ai/chat/trace", manageController.AiChatTrace)
			anqi.Post("/ai/image", manageController.AuthAiGenerateImage)
			anqi.Post("/ai/image/confirm", manageController.AuthAiGenerateImageConfirm)
			anqi.Get("/ai/image/histories", manageController.AuthAiGenerateImageHistories)
			anqi.Post("/extract/keywords", manageController.AuthExtractKeywords)
			anqi.Post("/extract/description", manageController.AuthExtractDescription)
			anqi.Get("/skill/list", manageController.SkillList)
			anqi.Get("/skill/detail", manageController.SkillDetail)
			anqi.Post("/skill/edit", manageController.SkillEdit)
			anqi.Post("/skill/delete", manageController.SkillDelete)
			anqi.Post("/skill/reload", manageController.SkillReload)
			anqi.Post("/restart", manageController.RestartAnqicms)
		}

		// list/info 是页面公共读取接口（多站点页、留言设置等），普通管理员登录后也要能访问。
		// 会改变站点配置/删除站点/签发登录票据的写操作仅限站点超管：
		// /website/login 会为目标站点第一个管理员（默认站点即超管）签发一次性登录票据，
		// 任何非超管拿到它都能提权为超管；这些 URI 多数不在菜单清单里，不能依赖 AdminPermission。
		website := manage.Party("/website", middleware.ParseAdminToken)
		{
			website.Get("/list", manageController.GetWebsiteList)
			website.Get("/info", manageController.GetWebsiteInfo)
			website.Post("/save", middleware.AdminSuperRequired, manageController.SaveWebsiteInfo)
			website.Post("/delete", middleware.AdminSuperRequired, manageController.DeleteWebsite)
			website.Post("/login", middleware.AdminSuperRequired, manageController.LoginSubWebsite)
		}

		admin := manage.Party("/admin", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			admin.Get("/menus", manageController.AdminMenus)
			admin.Get("/list", manageController.AdminList)
			admin.Get("/detail", manageController.AdminDetail)
			admin.Post("/detail", manageController.AdminDetailForm)
			admin.Post("/delete", manageController.AdminDetailDelete)
			admin.Post("/logout", manageController.AdminLogout)
			admin.Get("/logs/login", manageController.GetAdminLoginLog)
			admin.Get("/logs/action", manageController.GetAdminLog)
			admin.Get("/group/list", manageController.AdminGroupList)
			admin.Get("/group/detail", manageController.AdminGroupDetail)
			admin.Post("/group/detail", manageController.AdminGroupDetailForm)
			admin.Post("/group/delete", manageController.AdminGroupDelete)
		}

		setting := manage.Party("/setting", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			setting.Get("/system", manageController.SettingSystem)
			setting.Get("/content", manageController.SettingContent)
			setting.Get("/index", manageController.SettingIndex)
			setting.Get("/nav", manageController.SettingNav)
			setting.Get("/nav/type", manageController.SettingNavType)
			setting.Get("/contact", manageController.SettingContact)
			setting.Get("/cache", manageController.SettingCache)
			setting.Get("/safe", manageController.SettingSafe)
			setting.Get("/diyfield", manageController.SettingDiyField)
			setting.Get("/ai", manageController.SettingAi)

			setting.Post("/ai", manageController.SettingAiForm)
			setting.Post("/ai/test", manageController.SettingAiTest)
			setting.Post("/system", manageController.SettingSystemForm)
			setting.Post("/robots-preset", manageController.SettingRobotsPreset)
			setting.Post("/content", manageController.SettingContentForm)
			video := setting.Party("/video", middleware.AdminPermissionRequired)
			{
				video.Get("/ffmpeg", manageController.SettingVideoFFmpeg)
				video.Post("/ffmpeg/install", middleware.AdminSuperRequired, manageController.SettingVideoFFmpegInstall)
				video.Get("/tasks", manageController.SettingVideoTaskList)
				video.Post("/tasks/retry", manageController.SettingVideoTaskRetry)
				video.Post("/tasks/historical", manageController.SettingVideoTaskHistorical)
			}
			setting.Post("/thumb/rebuild", manageController.SettingThumbRebuild)
			setting.Post("/index", manageController.SettingIndexForm)
			setting.Post("/nav", manageController.SettingNavForm)
			setting.Post("/nav/delete", manageController.SettingNavDelete)
			setting.Post("/nav/sort", manageController.SortSettingNav)
			setting.Post("/nav/type", manageController.SettingNavTypeForm)
			setting.Post("/nav/type/delete", manageController.SettingNavTypeDelete)
			setting.Post("/contact", manageController.SettingContactForm)
			setting.Post("/cache", manageController.SettingCacheForm)
			setting.Post("/convert/webp", manageController.ConvertImageToWebp)
			setting.Post("/safe", manageController.SettingSafeForm)
			setting.Post("/diyfield", manageController.SettingDiyFieldForm)
			setting.Post("/favicon", manageController.SaveSystemFavicon)
			setting.Post("/favicon/delete", manageController.DeleteSystemFavicon)
			setting.Get("/banner", manageController.SettingBanner)
			setting.Post("/banner", manageController.SettingBannerForm)
			setting.Post("/banner/delete", manageController.DeleteSettingBanner)
			setting.Post("/banner/sort", manageController.SortSettingBanner)
			setting.Get("/sensitive/words", manageController.SettingSensitiveWords)
			setting.Post("/sensitive/words", manageController.SettingSensitiveWordsForm)
			setting.Post("/sensitive/check", manageController.SettingSensitiveWordsCheck)
			setting.Post("/sensitive/sync", manageController.SettingSensitiveWordsSync)
			setting.Post("/migratedb", manageController.SettingMigrateDB)
			setting.Get("/currency", manageController.SettingCurrency)
			setting.Post("/currency", manageController.SettingCurrencyForm)
		}

		collector := manage.Party("/collector", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			//采集全局设置
			collector.Get("/setting", manageController.HandleCollectSetting)
			collector.Post("/setting", manageController.HandleSaveCollectSetting)
			//批量替换文章内容
			collector.Post("/article/replace", manageController.HandleReplaceArticles)
			collector.Post("/article/collect", manageController.HandleArticleCollect)
			collector.Post("/article/start", manageController.HandleStartArticleCollect)
			collector.Post("/article/combination/get", manageController.HandleArticleCombinationGet)
			collector.Post("/keyword/dig", manageController.HandleDigKeywords)
		}

		attachment := manage.Party("/attachment", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			attachment.Get("/list", manageController.AttachmentList)
			attachment.Get("/detail", manageController.AttachmentDetail)
			attachment.Post("/upload", manageController.AttachmentUpload)
			attachment.Post("/addurl", manageController.AttachmentAddRemoteUrl)
			attachment.Post("/delete", manageController.AttachmentDelete)
			attachment.Post("/edit", manageController.AttachmentEdit)
			attachment.Post("/scan", manageController.AttachmentScanUploads)
			attachment.Post("/category", manageController.AttachmentChangeCategory)
			attachment.Get("/folders", manageController.AttachmentFolderList)
			attachment.Post("/folder/detail", manageController.AttachmentFolderDetail)
			attachment.Post("/folder/delete", manageController.AttachmentFolderDelete)
			attachment.Post("/folder/change", manageController.AttachmentChangeFolder)
		}

		module := manage.Party("/module", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			module.Get("/list", manageController.ModuleList)
			module.Get("/detail", manageController.ModuleDetail)
			module.Post("/detail", manageController.ModuleDetailForm)
			module.Post("/delete", manageController.ModuleDelete)
			module.Post("/field/delete", manageController.ModuleFieldsDelete)
			module.Post("/geo-fields/ensure", manageController.EnsureGeoFields)
		}

		category := manage.Party("/category", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			category.Get("/list", manageController.CategoryList)
			category.Get("/detail", manageController.CategoryDetail)
			category.Post("/detail", manageController.CategoryDetailForm)
			category.Post("/delete", manageController.CategoryDelete)
			category.Post("/count", manageController.CategoryUpdateArchiveCount)
		}

		archive := manage.Party("/archive", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			archive.Get("/list", manageController.ArchiveList)
			archive.Get("/detail", manageController.ArchiveDetail)
			archive.Post("/detail", manageController.ArchiveDetailForm)
			archive.Post("/delete", manageController.ArchiveDelete)
			archive.Post("/delete/image", manageController.ArchiveDeleteImage)
			archive.Post("/recover", manageController.ArchiveRecover)
			archive.Post("/release", manageController.ArchiveRelease)
			archive.Post("/recommend", manageController.UpdateArchiveRecommend)
			archive.Post("/status", manageController.UpdateArchiveStatus)
			archive.Post("/time", manageController.UpdateArchiveTime)
			archive.Post("/sort", manageController.UpdateArchiveSort)
			archive.Post("/parent", manageController.UpdateArchiveParent)
			archive.Post("/plan", manageController.UpdateArchiveReleasePlan)
			archive.Post("/category", manageController.UpdateArchiveCategory)
			archive.Post("/import", manageController.QuickImportArchive)
			archive.Post("/tags", manageController.UpdateArchiveTags)
			archive.Post("/fill-img-alt", manageController.ArchiveFillImgAlt)
			archive.Get("/import/status", manageController.GetQuickImportArchiveStatus)
			archive.Post("/import/exceltemplate", manageController.GetQuickImportExcelTemplate)
		}

		statistic := manage.Party("/statistic", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			statistic.Get("/spider", manageController.StatisticSpider)
			statistic.Get("/traffic", manageController.StatisticTraffic)
			statistic.Get("/dates", manageController.StatisticDates)
			statistic.Get("/detail", manageController.StatisticDetail)
			statistic.Post("/detail/export", manageController.StatisticDetailExport)
			statistic.Get("/include", manageController.GetSpiderInclude)
			statistic.Get("/include/detail", manageController.GetSpiderIncludeDetail)
			statistic.Get("/summary", manageController.GetStatisticsSummary)
			statistic.Get("/dashboard", manageController.GetStatisticsDashboard)
			statistic.Get("/conversion", manageController.GetStatisticConversion)
			statistic.Get("/coupon", manageController.GetStatisticCoupon)
			statistic.Get("/customer", manageController.GetStatisticCustomer)
			statistic.Get("/live", manageController.GetStatisticLive)
			statistic.Get("/order", manageController.GetStatisticOrder)
			statistic.Get("/product", manageController.GetStatisticProduct)
			statistic.Get("/search", manageController.GetStatisticSearch)
			statistic.Get("/search/detail", manageController.GetStatisticSearchDetail)
			statistic.Get("/archive", manageController.GetStatisticArchive)
			statistic.Get("/geo/crawl", manageController.GeoCrawlDaily)
			statistic.Get("/geo/crawl/detail", manageController.GeoCrawlDetail)
			statistic.Get("/geo/referrer", manageController.GeoReferrer)
			statistic.Get("/onboarding", manageController.GetOnboarding)
			statistic.Post("/onboarding/dismiss", manageController.SetOnboardingDismissed)
			// 运行时事件统计：设置与归因/页面报表。
			statistic.Get("/setting", manageController.GetStatisticSetting)
			statistic.Post("/setting", manageController.SaveStatisticSetting)
			statistic.Get("/geoip/status", manageController.GetStatisticGeoIPStatus)
			statistic.Post("/geoip/download", manageController.DownloadStatisticGeoIP)
			statistic.Get("/overview", manageController.GetStatisticOverview)
			// 概览页实时区块专用别名：/statistic/overview 前缀映射到 overview 菜单，
			// 避免只有 overview 权限的非超管调 /statistic/realtime 被 403。
			statistic.Get("/overview/realtime", manageController.GetStatisticRealtimeReport)
			statistic.Get("/page", manageController.GetStatisticPageReport)
			statistic.Get("/source", manageController.GetStatisticSourceReport)
			statistic.Get("/campaign", manageController.GetStatisticCampaignReport)
			statistic.Get("/realtime", manageController.GetStatisticRealtimeReport)
			// P1：设备/地域/事件/目标、内容表现、隐私请求与 CSV 导出。
			statistic.Get("/device", manageController.GetStatisticDeviceReport)
			statistic.Get("/geo", manageController.GetStatisticGeoReport)
			statistic.Get("/event", manageController.GetStatisticEventReport)
			statistic.Get("/goal", manageController.GetStatisticGoalList)
			statistic.Post("/goal/save", manageController.SaveStatisticGoal)
			statistic.Post("/goal/delete", manageController.DeleteStatisticGoal)
			statistic.Get("/goal/report", manageController.GetStatisticGoalReport)
			statistic.Get("/content", manageController.GetStatisticContentReport)
			statistic.Post("/export", manageController.ExportStatisticReport)
			statistic.Post("/visitor/export", manageController.ExportStatisticVisitor)
			statistic.Post("/visitor/delete", manageController.DeleteStatisticVisitor)
			statistic.Post("/events/clear", manageController.ClearStatisticEvents)
			// P3：预设细分、固定模板漏斗、跨站汇总、CDN 日志导入、请求权预览。
			statistic.Get("/segment/report", manageController.GetStatisticSegmentReport)
			statistic.Get("/segment/options", manageController.GetStatisticSegmentOptions)
			statistic.Get("/segment/presets", manageController.GetStatisticSegmentPresets)
			statistic.Get("/funnel/templates", manageController.GetStatisticFunnelTemplates)
			statistic.Get("/funnel", manageController.GetStatisticFunnel)
			statistic.Get("/sites", manageController.GetStatisticSites)
			statistic.Post("/cdn/import", manageController.ImportStatisticCdnLog)
			statistic.Post("/visitor/preview", manageController.PreviewStatisticVisitor)
		}
		// 广告转化归因与回传（P2）：与旧 /statistic/conversion 电商漏斗隔离。
		conversion := manage.Party("/conversion", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			conversion.Get("/setting", manageController.GetConversionSetting)
			conversion.Post("/setting", manageController.SaveConversionSetting)
			conversion.Get("/summary", manageController.GetConversionSummary)
			conversion.Get("/attribution", manageController.GetConversionAttributionList)
			conversion.Get("/postback", manageController.GetConversionPostbackList)
			conversion.Post("/postback/retry", manageController.RetryConversionPostback)
			conversion.Post("/lead/mark", manageController.MarkConversionLead)
			conversion.Get("/consent", manageController.GetConversionConsentList)
		}

		design := manage.Party("/design", middleware.ParseAdminToken, middleware.AdminPermissionRequired)
		{
			design.Get("/list", manageController.GetDesignList)
			design.Get("/info", manageController.GetDesignInfo)
			design.Post("/save", manageController.SaveDesignInfo)
			design.Post("/delete", manageController.DeleteDesignInfo)
			design.Post("/download", manageController.DownloadDesignInfo)
			design.Get("/upload/check", manageController.CheckUploadDesignInfo)
			design.Post("/upload", manageController.UploadDesignInfo)
			design.Post("/use", manageController.UseDesignInfo)
			design.Post("/data/restore", manageController.RestoreDesignData)
			design.Post("/data/backup", manageController.BackupDesignData)
			design.Get("/file/info", manageController.GetDesignFileDetail)
			design.Get("/file/histories", manageController.GetDesignFileHistories)
			design.Get("/file/history/info", manageController.GetDesignFileHistoryDetail)
			design.Post("/file/history/delete", manageController.DeleteDesignFileHistories)
			design.Post("/file/restore", manageController.RestoreDesignFile)
			design.Post("/file/save", manageController.SaveDesignFile)
			design.Post("/file/copy", manageController.CopyDesignFile)
			design.Post("/file/upload", manageController.UploadDesignFile)
			design.Post("/file/delete", manageController.DeleteDesignFile)
			design.Get("/docs", manageController.GetDesignDocs)
			design.Get("/helpers", manageController.GetDesignTplHelpers)
			design.Get("/file/templates", manageController.GetDesignTemplateFiles)
		}

		plugin := manage.Party("/plugin", middleware.ParseAdminToken, middleware.AdminPermission)
		{
			plugin.Get("/push", manageController.PluginPush)
			plugin.Post("/push", manageController.PluginPushForm)
			plugin.Post("/push/push", manageController.PluginPushUrls)
			plugin.Get("/push/logs", manageController.PluginPushLogList)

			plugin.Get("/robots", manageController.PluginRobots)
			plugin.Post("/robots", manageController.PluginRobotsForm)

			plugin.Get("/sitemap", manageController.PluginSitemap)
			plugin.Post("/sitemap", manageController.PluginSitemapForm)
			plugin.Post("/sitemap/build", manageController.PluginSitemapBuild)

			plugin.Get("/rewrite", manageController.PluginRewrite)
			plugin.Post("/rewrite", manageController.PluginRewriteForm)

			plugin.Get("/storage", manageController.PluginStorageConfig)
			plugin.Post("/storage", manageController.PluginStorageConfigForm)
			plugin.Post("/storage/upload", manageController.PluginStorageUploadFile)

			link := plugin.Party("/link")
			{
				link.Get("/list", manageController.PluginLinkList)
				link.Post("/detail", manageController.PluginLinkDetailForm)
				link.Post("/delete", manageController.PluginLinkDelete)
				link.Post("/check", manageController.PluginLinkCheck)
			}

			comment := plugin.Party("/comment")
			{
				comment.Get("/list", manageController.PluginCommentList)
				comment.Get("/detail", manageController.PluginCommentDetail)
				comment.Post("/detail", manageController.PluginCommentDetailForm)
				comment.Post("/delete", manageController.PluginCommentDelete)
				comment.Post("/check", manageController.PluginCommentCheck)
			}

			anchor := plugin.Party("/anchor")
			{
				anchor.Get("/list", manageController.PluginAnchorList)
				anchor.Get("/detail", manageController.PluginAnchorDetail)
				anchor.Post("/detail", manageController.PluginAnchorDetailForm)
				anchor.Post("/replace", manageController.PluginAnchorReplace)
				anchor.Post("/delete", manageController.PluginAnchorDelete)
				anchor.Post("/export", manageController.PluginAnchorExport)
				anchor.Post("/import", manageController.PluginAnchorImport)
				anchor.Get("/setting", manageController.PluginAnchorSetting)
				anchor.Post("/setting", manageController.PluginAnchorSettingForm)
				anchor.Post("/addfromtitle", manageController.PluginAnchorAddFromTitle)
			}

			guestbook := plugin.Party("/guestbook")
			{
				guestbook.Get("/list", manageController.PluginGuestbookList)
				guestbook.Get("/detail", manageController.PluginGuestbookDetail)
				guestbook.Post("/status", manageController.PluginGuestbookUpdateStatus)
				guestbook.Post("/delete", manageController.PluginGuestbookDelete)
				guestbook.Post("/export", manageController.PluginGuestbookExport)
				guestbook.Get("/setting", manageController.PluginGuestbookSetting)
				guestbook.Post("/setting", manageController.PluginGuestbookSettingForm)
			}

			keyword := plugin.Party("/keyword")
			{
				keyword.Get("/setting", manageController.PluginKeywordSetting)
				keyword.Post("/setting", manageController.PluginSaveKeywordSetting)
				keyword.Get("/list", manageController.PluginKeywordList)
				keyword.Post("/detail", manageController.PluginKeywordDetailForm)
				keyword.Post("/delete", manageController.PluginKeywordDelete)
				keyword.Post("/export", manageController.PluginKeywordExport)
				keyword.Post("/import", manageController.PluginKeywordImport)
			}

			fileUpload := plugin.Party("/fileupload")
			{
				fileUpload.Get("/list", manageController.PluginFileUploadList)
				fileUpload.Post("/upload", manageController.PluginFileUploadUpload)
				fileUpload.Post("/delete", manageController.PluginFileUploadDelete)
			}

			material := plugin.Party("/material")
			{
				material.Post("/convert/file", manageController.ConvertFileToUtf8)
				material.Get("/list", manageController.PluginMaterialList)
				material.Get("/detail", manageController.PluginMaterialDetail)
				material.Post("/detail", manageController.PluginMaterialDetailForm)
				material.Post("/import", manageController.PluginMaterialImport)
				material.Post("/delete", manageController.PluginMaterialDelete)

				material.Get("/category/list", manageController.PluginMaterialCategoryList)
				material.Post("/category/detail", manageController.PluginMaterialCategoryDetailForm)
				material.Post("/category/delete", manageController.PluginMaterialCategoryDelete)
			}

			sendmail := plugin.Party("/sendmail")
			{
				sendmail.Get("/list", manageController.PluginSendmailList)
				sendmail.Get("/setting", manageController.PluginSendmailSetting)
				sendmail.Post("/setting", manageController.PluginSendmailSettingForm)
				sendmail.Get("/templates", manageController.PluginGetEmailTemplates)
				sendmail.Get("/template", manageController.PluginGetEmailTemplateDetail)
				sendmail.Post("/template", manageController.PluginSendmailSaveTemplate)
				sendmail.Post("/template/preview", manageController.PluginSendmailTemplatePreview)
				sendmail.Post("/test", manageController.PluginSendmailTest)
			}

			sms := plugin.Party("/sms", middleware.AdminPermissionRequired)
			{
				sms.Get("/setting", manageController.PluginSmsSetting)
				sms.Post("/setting", manageController.PluginSmsSettingForm)
				sms.Post("/test", manageController.PluginSmsTest)
				sms.Get("/logs", manageController.PluginSmsLogs)
			}

			importApi := plugin.Party("/import")
			{
				importApi.Get("/api", manageController.PluginImportApi)
				importApi.Post("/token", manageController.PluginUpdateApiToken)
			}

			tag := plugin.Party("/tag")
			{
				tag.Get("/list", manageController.PluginTagList)
				tag.Get("/detail", manageController.PluginTagDetail)
				tag.Post("/detail", manageController.PluginTagDetailForm)
				tag.Post("/delete", manageController.PluginTagDelete)
				tag.Get("/fields", manageController.PluginTagFields)
				tag.Post("/fields", manageController.PluginTagFieldsForm)
			}

			redirect := plugin.Party("/redirect")
			{
				redirect.Get("/list", manageController.PluginRedirectList)
				redirect.Post("/detail", manageController.PluginRedirectDetailForm)
				redirect.Post("/delete", manageController.PluginRedirectDelete)
				redirect.Post("/import", manageController.PluginRedirectImport)
			}

			transfer := plugin.Party("/transfer")
			{
				transfer.Get("/task", manageController.GetTransferTask)
				transfer.Post("/download", manageController.DownloadClientFile)
				transfer.Post("/create", manageController.CreateTransferTask)
				transfer.Post("/modules", manageController.GetTransferModules)
				transfer.Post("/start", manageController.TransferWebData)
			}

			user := plugin.Party("/user")
			{
				user.Get("/fields", manageController.PluginUserFieldsSetting)
				user.Post("/fields", manageController.PluginUserFieldsSettingForm)
				user.Post("/field/delete", manageController.PluginUserFieldsDelete)
				user.Get("/list", manageController.PluginUserList)
				user.Get("/detail", manageController.PluginUserDetail)
				user.Post("/detail", manageController.PluginUserDetailForm)
				user.Post("/balance", manageController.PluginUserChangeBalance)
				user.Post("/integral", manageController.PluginUserChangeIntegral)
				user.Post("/integral/freeze", manageController.PluginUserFreezeIntegral)
				user.Get("/integral/logs", manageController.PluginUserIntegralLogs)
				user.Post("/integral/logs/export", manageController.PluginUserIntegralLogsExport)
				user.Post("/delete", manageController.PluginUserDelete)
				user.Get("/group/list", manageController.PluginUserGroupList)
				user.Get("/group/detail", manageController.PluginUserGroupDetail)
				user.Post("/group/detail", manageController.PluginUserGroupDetailForm)
				user.Post("/group/delete", manageController.PluginUserGroupDelete)
				// 客户回收站
				user.Get("/recycle", manageController.PluginUserRecycleList)
				user.Post("/restore", manageController.PluginUserRestore)
				user.Post("/purge", manageController.PluginUserPurge)
			}

			weapp := plugin.Party("/weapp")
			{
				weapp.Get("/config", manageController.PluginWeappConfig)
				weapp.Post("/config", manageController.PluginWeappConfigForm)
			}

			wechat := plugin.Party("/wechat")
			{
				wechat.Get("/config", manageController.PluginWechatConfig)
				wechat.Post("/config", manageController.PluginWechatConfigForm)
				wechat.Get("/message/list", manageController.PluginWechatMessages)
				wechat.Post("/message/delete", manageController.PluginWechatMessageDelete)
				wechat.Post("/message/reply", manageController.PluginWechatMessageReply)
				wechat.Get("/reply/rule/list", manageController.PluginWechatReplyRules)
				wechat.Post("/reply/rule/delete", manageController.PluginWechatReplyRuleDelete)
				wechat.Post("/reply/rule/save", manageController.PluginWechatReplyRuleForm)
				wechat.Get("/menu/list", manageController.PluginWechatMenus)
				wechat.Post("/menu/save", manageController.PluginWechatMenuSave)
				wechat.Post("/menu/delete", manageController.PluginWechatMenuDelete)
				wechat.Post("/menu/sync", manageController.PluginWechatMenuSync)
			}

			retailer := plugin.Party("/retailer")
			{
				retailer.Get("/list", manageController.PluginGetRetailers)
				retailer.Get("/detail", manageController.PluginUserDetail)
				retailer.Get("/config", manageController.PluginRetailerConfig)
				retailer.Post("/config", manageController.PluginRetailerConfigForm)
				retailer.Post("/realname", manageController.PluginRetailerSetRealName)
				retailer.Post("/apply", manageController.PluginRetailerApply)
			}

			pay := plugin.Party("/pay")
			{
				pay.Get("/accounts", manageController.PluginGetPaymentAccounts)
				pay.Get("/detail", manageController.PluginGetPaymentAccountDetail)
				pay.Post("/detail", manageController.PluginSavePaymentAccount)
				pay.Post("/delete", manageController.PluginDeletePaymentAccount)
				pay.Post("/upload", manageController.PluginPayUploadFile)
				pay.Get("/statistic", manageController.PluginPayStatistic)
			}

			order := plugin.Party("/order")
			{
				order.Get("/config", manageController.PluginOrderConfig)
				order.Post("/config", manageController.PluginOrderConfigForm)
				order.Get("/list", manageController.PluginOrderList)
				order.Get("/detail", manageController.PluginOrderDetail)
				order.Post("/pay", manageController.PluginOrderSetPay)
				order.Post("/deliver", manageController.PluginOrderSetDeliver)
				order.Post("/finished", manageController.PluginOrderSetFinished)
				order.Post("/canceled", manageController.PluginOrderSetCanceled)
				order.Post("/refund", manageController.PluginOrderSetRefund)
				order.Post("/refund/apply", manageController.PluginOrderApplyRefund)
				order.Post("/export", manageController.PluginOrderExport)
				order.Get("/reviews", manageController.PluginGetOrderReviews)
				order.Get("/review", manageController.PluginGetOrderReview)
				order.Post("/review/save", manageController.PluginSaveOrderReview)
				order.Post("/review/delete", manageController.PluginDeleteOrderReview)
				// 附加服务
				order.Get("/services", manageController.PluginGetOrderServices)
				order.Get("/service", manageController.PluginGetOrderService)
				order.Post("/service/save", manageController.PluginSaveOrderService)
				order.Post("/service/delete", manageController.PluginDeleteOrderService)
				// 订单回收站
				order.Get("/recycle", manageController.PluginOrderRecycleList)
				order.Post("/delete", manageController.PluginOrderDelete)
				order.Post("/restore", manageController.PluginOrderRestore)
				order.Post("/purge", manageController.PluginOrderPurge)
				// 退换货售后
				order.Get("/aftersales/list", manageController.PluginAftersalesList)
				order.Post("/aftersales/audit", manageController.PluginAftersalesAudit)
				order.Post("/aftersales/receive", manageController.PluginAftersalesReceive)
			}
			communication := plugin.Party("/communication")
			{
				communication.Get("/setting", manageController.GetCommunicationSetting)
				communication.Post("/setting", manageController.SaveCommunicationSetting)
				communication.Get("/order/list", manageController.CommunicationOrderList)
				communication.Get("/order/detail", manageController.CommunicationOrderDetail)
				communication.Post("/order/images/save", manageController.CommunicationOrderSaveImages)
				communication.Post("/order/close", manageController.CommunicationOrderClose)
				communication.Post("/quote/send", manageController.CommunicationSendQuote)
				communication.Post("/message/send", manageController.CommunicationMessageSend)
				communication.Post("/message/delete", manageController.CommunicationMessageDelete)
				communication.Get("/message/list", manageController.CommunicationMessageList)
			}

			activity := plugin.Party("/activity")
			{
				activity.Get("/list", manageController.PluginActivityList)
				activity.Get("/detail", manageController.PluginActivityDetail)
				activity.Post("/detail", manageController.PluginActivityDetailForm)
				activity.Post("/delete", manageController.PluginActivityDelete)
			}

			withdraw := plugin.Party("/withdraw")
			{
				withdraw.Get("/list", manageController.PluginWithdrawList)
				withdraw.Get("/detail", manageController.PluginWithdrawDetail)
				withdraw.Post("/approval", manageController.PluginWithdrawSetApproval)
				withdraw.Post("/finished", manageController.PluginWithdrawSetFinished)
				withdraw.Post("/apply", manageController.PluginWithdrawSetApply)
			}

			commission := plugin.Party("/commission")
			{
				commission.Get("/list", manageController.PluginCommissionList)
				commission.Get("/detail", manageController.PluginCommissionDetail)
			}

			finance := plugin.Party("/finance")
			{
				finance.Get("/list", manageController.PluginFinanceList)
				finance.Get("/detail", manageController.PluginFinanceDetail)
			}

			// 全文索引
			fulltext := plugin.Party("/fulltext")
			{
				fulltext.Get("/config", manageController.PluginFulltextConfig)
				fulltext.Post("/config", manageController.PluginFulltextConfigForm)
				fulltext.Post("/rebuild", manageController.PluginFulltextRebuild)
				fulltext.Get("/status", manageController.PluginFulltextStatus)
			}

			backup := plugin.Party("/backup")
			{
				backup.Get("/list", manageController.PluginBackupList)
				backup.Post("/dump", manageController.PluginBackupDump)
				backup.Get("/status", manageController.PluginBackupStatus)
				backup.Post("/restore", manageController.PluginBackupRestore)
				backup.Post("/delete", manageController.PluginBackupDelete)
				backup.Get("/export", manageController.PluginBackupExport)
				backup.Post("/import", manageController.PluginBackupImport)
				backup.Post("/cleanup", manageController.PluginBackupCleanup)
				backup.Post("/remark", manageController.PluginBackupRemark)
				backup.Get("/schedule", manageController.PluginBackupSchedule)
				backup.Post("/schedule", manageController.PluginBackupScheduleForm)
				backup.Post("/schedule/preview", manageController.PluginBackupSchedulePreview)
				backup.Get("/oss", manageController.PluginBackupOss)
				backup.Post("/oss", manageController.PluginBackupOssForm)
				backup.Post("/oss/test", manageController.PluginBackupOssTest)
			}

			replace := plugin.Party("/replace")
			{
				replace.Post("/values", manageController.PluginReplaceValues)
			}

			titleImage := plugin.Party("/titleimage")
			{
				titleImage.Get("/config", manageController.PluginTitleImageConfig)
				titleImage.Post("/config", manageController.PluginTitleImageConfigForm)
				titleImage.Get("/preview", manageController.PluginTitleImagePreview)
				titleImage.Post("/upload", manageController.PluginTitleImageUploadFile)
				titleImage.Post("/generate", manageController.PluginTitleImageGenerate)
			}

			watermark := plugin.Party("/watermark")
			{
				watermark.Get("/config", manageController.PluginWatermarkConfig)
				watermark.Post("/config", manageController.PluginWatermarkConfigForm)
				watermark.Get("/preview", manageController.PluginWatermarkPreview)
				watermark.Post("/upload", manageController.PluginWatermarkUploadFile)
				watermark.Post("/generate", manageController.PluginWatermarkGenerate)
			}

			htmlcache := plugin.Party("/htmlcache")
			{
				htmlcache.Get("/config", manageController.PluginHtmlCacheConfig)
				htmlcache.Post("/config", manageController.PluginHtmlCacheConfigForm)
				htmlcache.Post("/build", manageController.PluginHtmlCacheBuild)
				htmlcache.Post("/build/index", manageController.PluginHtmlCacheBuildIndex)
				htmlcache.Post("/build/category", manageController.PluginHtmlCacheBuildCategory)
				htmlcache.Post("/build/archive", manageController.PluginHtmlCacheBuildArchive)
				htmlcache.Post("/build/tag", manageController.PluginHtmlCacheBuildTag)
				htmlcache.Get("/build/status", manageController.PluginHtmlCacheBuildStatus)
				htmlcache.Post("/clean", manageController.PluginCleanHtmlCache)
				htmlcache.Post("/upload", manageController.PluginHtmlCacheUploadFile)
				htmlcache.Post("/push", manageController.PluginHtmlCachePush)
				htmlcache.Get("/push/status", manageController.PluginHtmlCachePushStatus)
				htmlcache.Get("/push/logs", manageController.PluginHtmlCachePushLogs)
			}

			// 这里的中间件不能漏：aigenerate 是 manage 的子组，而 manage 组本身只挂了
			// ParseAdminUrl。漏了 ParseAdminToken 就能不带 token 读写 AI 配置、触发批量生成。
			aiGenerate := manage.Party("/aigenerate", middleware.ParseAdminToken, middleware.AdminPermission)
			{
				//采集全局设置
				aiGenerate.Get("/checkapi", manageController.HandleAiGenerateCheckApi)
				aiGenerate.Get("/setting", manageController.HandleAiGenerateSetting)
				aiGenerate.Post("/setting", manageController.HandleAiGenerateSettingSave)
				//批量替换文章内容
				aiGenerate.Post("/article/collect", manageController.HandleArticleAiGenerate)
				aiGenerate.Post("/article/start", manageController.HandleStartArticleAiGenerate)
				// 获取AI plan
				aiGenerate.Get("/plans", manageController.HandleAiGenerateGetPlans)
			}

			timeFactor := plugin.Party("/timefactor")
			{
				timeFactor.Get("/setting", manageController.PluginTimeFactorSetting)
				timeFactor.Post("/setting", manageController.PluginTimeFactorSettingSave)
			}

			interference := plugin.Party("/interference")
			{
				interference.Get("/config", manageController.PluginInterferenceConfig)
				interference.Post("/config", manageController.PluginInterferenceConfigForm)
			}
			limiter := plugin.Party("/limiter")
			{
				limiter.Get("/setting", manageController.PluginGetLimiterSetting)
				limiter.Post("/setting", manageController.PluginSaveLimiterSetting)
				limiter.Get("/blockedips", manageController.PluginGetBlockedIPs)
				limiter.Post("/blockedip/remove", manageController.PluginRemoveBlockedIP)
			}
			multiLang := plugin.Party("/multilang")
			{
				multiLang.Get("/config", manageController.PluginGetMultiLangConfig)
				multiLang.Post("/config", manageController.PluginSaveMultiLangConfig)
				multiLang.Get("/sites", manageController.PluginGetMultiLangSites)
				multiLang.Get("/validsites", manageController.GetValidWebsiteList)
				multiLang.Post("/site/remove", manageController.PluginRemoveMultiLangSite)
				multiLang.Post("/site/save", manageController.PluginSaveMultiLangSite)
				multiLang.Post("/site/sync", manageController.PluginSyncMultiLangSiteContent)
				multiLang.Get("/site/sync/status", manageController.PluginMultiSiteSyncStatus)
				multiLang.Get("/site/html/logs", manageController.GetTranslateHtmlLogs)
				multiLang.Get("/site/html/caches", manageController.GetTranslateHtmlCaches)
				multiLang.Post("/site/html/cache/remove", manageController.PluginRemoveTranslateHtmlCache)
				multiLang.Post("/site/html/cache/prewarm", manageController.PluginPrewarmMultiLangTranslateCache)
				multiLang.Get("/site/html/cache/prewarm/status", manageController.GetMultiLangCachePrewarmStatus)
			}
			translate := plugin.Party("/translate")
			{
				translate.Get("/config", manageController.PluginGetTranslateConfig)
				translate.Post("/config", manageController.PluginSaveTranslateConfig)
				translate.Post("/config/test", manageController.PluginTestTranslateConfig)
				translate.Get("/logs", manageController.PluginTranslateLogList)
				translate.Get("/log/texts", manageController.PluginGetTranslateTextLog)
				translate.Post("/log/text/remove", manageController.PluginRemoveTranslateTextLog)
				translate.Post("/log/text/save", manageController.PluginSaveTranslateTextLog)
			}
			jsonLd := plugin.Party("/jsonld")
			{
				jsonLd.Get("/config", manageController.PluginGetJsonLdConfig)
				jsonLd.Post("/config", manageController.PluginSaveJsonLdConfig)
			}
			// GEO：实体单一事实源 + 就绪度审计。setting 是配置，audit 是只读审计。
			geoPlugin := plugin.Party("/geo")
			{
				geoPlugin.Get("/setting", manageController.PluginGetGeoSetting)
				geoPlugin.Post("/setting", manageController.PluginSaveGeoSetting)
				geoPlugin.Get("/seed", manageController.PluginGeoSeedCandidates)
				geoPlugin.Post("/seed", manageController.PluginApplyGeoSeed)
				geoPlugin.Post("/ai", manageController.PluginGeoAiStructure)
				geoPlugin.Post("/audit", manageController.PluginGeoAudit)
				geoPlugin.Get("/audit/status", manageController.PluginGetGeoAuditStatus)
				geoPlugin.Get("/audit/latest", manageController.PluginGeoAuditLatest)
				geoPlugin.Get("/audit/reports", manageController.PluginGeoAuditReports)
				geoPlugin.Get("/report/:id", manageController.PluginGeoAuditReport)
				geoPlugin.Get("/overview", manageController.PluginGeoVisibilityOverview)
				geoPlugin.Get("/monitor/setting", manageController.PluginGeoMonitorGetSetting)
				geoPlugin.Post("/monitor/setting", manageController.PluginGeoMonitorSaveSetting)
				geoPlugin.Get("/questions", manageController.PluginGeoQuestionList)
				geoPlugin.Get("/questions/export", manageController.PluginGeoQuestionExport)
				geoPlugin.Post("/questions/import", manageController.PluginGeoQuestionImport)
				geoPlugin.Post("/question/save", manageController.PluginGeoQuestionSave)
				geoPlugin.Post("/question/status", manageController.PluginGeoQuestionStatus)
				geoPlugin.Post("/question/brief", manageController.PluginGeoQuestionBrief)
				geoPlugin.Get("/samples", manageController.PluginGeoAnswerSampleList)
				geoPlugin.Get("/samples/export", manageController.PluginGeoAnswerSampleExport)
				geoPlugin.Post("/samples/import", manageController.PluginGeoAnswerSampleImport)
				geoPlugin.Post("/samples/confirm", manageController.PluginGeoAnswerSamplesConfirm)
				geoPlugin.Get("/sample/:id", manageController.PluginGeoAnswerSampleDetail)
				geoPlugin.Post("/sample/save", manageController.PluginGeoAnswerSampleSave)
				geoPlugin.Post("/sample/analyze", manageController.PluginGeoAnswerSampleAnalyze)
				geoPlugin.Post("/sample/status", manageController.PluginGeoAnswerSampleStatus)
				geoPlugin.Get("/sources", manageController.PluginGeoSourceList)
				geoPlugin.Get("/sources/export", manageController.PluginGeoSourceExport)
				geoPlugin.Post("/sources/import", manageController.PluginGeoSourceImport)
				geoPlugin.Post("/source/save", manageController.PluginGeoSourceSave)
				geoPlugin.Post("/source/status", manageController.PluginGeoSourceStatus)
				geoPlugin.Post("/source/verify", manageController.PluginGeoSourceVerify)
				geoPlugin.Get("/actions", manageController.PluginGeoActionList)
				geoPlugin.Post("/action/save", manageController.PluginGeoActionSave)
				geoPlugin.Post("/action/status", manageController.PluginGeoActionStatus)
			}
			akismet := plugin.Party("/akismet")
			{
				akismet.Get("/setting", manageController.PluginGetAkismetSetting)
				akismet.Post("/setting", manageController.PluginSaveAkismetSetting)
			}
			google := plugin.Party("/google")
			{
				google.Get("/setting", manageController.PluginGetGoogleSetting)
				google.Post("/setting", manageController.PluginSaveGoogleSetting)
			}
			llms := plugin.Party("/llms")
			{
				llms.Get("/status", manageController.PluginGetLLMsStatus)
				llms.Post("/build", manageController.PluginLLMsBuild)
				llms.Get("/setting", manageController.PluginGetLLMsSetting)
				llms.Post("/setting", manageController.PluginSaveLLMsSetting)
			}
			subscriber := plugin.Party("/subscriber")
			{
				subscriber.Get("/list", manageController.PluginGetSubscribers)
				subscriber.Get("/detail", manageController.PluginGetSubscriber)
				subscriber.Post("/save", manageController.PluginSaveSubscriber)
				subscriber.Post("/delete", manageController.PluginDeleteSubscriber)
				subscriber.Post("/send", manageController.SendSubscriberMail)
				subscriber.Get("/send/status", manageController.GetSubscriberSendStatus)
				subscriber.Get("/category/list", manageController.GetSubscriberCategories)
				subscriber.Post("/category/save", manageController.SaveSubscriberCategory)
				subscriber.Post("/category/delete", manageController.DeleteSubscriberCategory)
			}

			wishlist := plugin.Party("/wishlist")
			{
				wishlist.Get("/list", manageController.PluginGetWishlist)
			}

			coupon := plugin.Party("/coupon")
			{
				coupon.Get("/list", manageController.GetCouponList)
				coupon.Get("/detail", manageController.CouponDetail)
				coupon.Post("/detail", manageController.CouponDetailForm)
				coupon.Post("/delete", manageController.DeleteCoupon)
				coupon.Get("/code/list", manageController.GetCouponCodeList)
				coupon.Post("/code/make", manageController.MakeCouponCode)
				coupon.Post("/code/delete", manageController.DeleteCouponCode)
				coupon.Post("/code/detail", manageController.SaveCouponCode)
				coupon.Get("/archives", manageController.GetCouponArchives)
				coupon.Post("/archives/add", manageController.AddCouponArchives)
				coupon.Post("/archives/delete", manageController.DeleteCouponArchives)
			}

			googlemerchant := plugin.Party("/googlemerchant")
			{
				googlemerchant.Get("/config", manageController.PluginGoogleMerchantConfig)
				googlemerchant.Post("/config", manageController.PluginGoogleMerchantConfigSave)
				googlemerchant.Get("/auth/url", manageController.PluginGoogleMerchantAuthUrl)
				googlemerchant.Post("/callback", manageController.PluginGoogleMerchantCallback)
				googlemerchant.Post("/account/select", manageController.PluginGoogleMerchantAccountSelect)
				googlemerchant.Post("/sync", manageController.PluginGoogleMerchantSync)
				googlemerchant.Post("/sync/delete", manageController.PluginGoogleMerchantSyncDelete)
				googlemerchant.Get("/sync/statuses", manageController.PluginGoogleMerchantSyncStatusList)
				googlemerchant.Get("/sync/logs", manageController.PluginGoogleMerchantSyncLogs)
			}

			place := plugin.Party("/place")
			{
				place.Get("/setting", manageController.PluginGetPlaceSetting)
				place.Post("/setting", manageController.PluginSavePlaceSetting)
				place.Get("/list", manageController.PluginPlaceList)
				place.Get("/detail", manageController.PlaceDetail)
				place.Post("/detail", manageController.PlaceDetailForm)
				place.Post("/delete", manageController.PlaceDelete)
				// 后台运费设置的国家/州/城市级联。这三个 handler 同时服务前台
				// /api/place/*，后台过去没有注册同路径，导致 PlaceCascader 404。
				place.Get("/countries", controller.ApiPlaceCountries)
				place.Get("/country/states", controller.ApiPlaceCountryStates)
				place.Get("/country/cities", controller.ApiPlaceCountryCities)
				// 站群：区域库（省市区县）与业务线
				place.Get("/regions", manageController.PluginPlaceRegionList)
				place.Get("/region-count", manageController.PluginPlaceRegionCount)
				place.Post("/region/form", manageController.PluginPlaceRegionForm)
				place.Post("/region/delete", manageController.PluginPlaceRegionDelete)
				place.Get("/business/list", manageController.PluginPlaceBusinessList)
				place.Get("/business/detail", manageController.PluginPlaceBusinessDetail)
				place.Post("/business/form", manageController.PluginPlaceBusinessForm)
				place.Post("/business/delete", manageController.PluginPlaceBusinessDelete)
				// 站群：批量建站 / 批量删除
				place.Post("/batch-generate", manageController.PluginPlaceBatchGenerate)
				place.Get("/batch-generate/status", manageController.PluginPlaceBatchGenerateStatus)
				place.Post("/batch-delete", manageController.PluginPlaceBatchDelete)
				// 内容工厂：标题池 / 写作计划 place 维度 / 定量发布任务（B13）
				place.Get("/title-pool", manageController.PluginPlaceTitlePool)
				place.Post("/title/allocate", manageController.PluginPlaceTitleAllocate)
				place.Get("/publish-task/list", manageController.PluginPlacePublishTaskList)
				place.Post("/publish-task/form", manageController.PluginPlacePublishTaskForm)
				place.Post("/publish-task/delete", manageController.PluginPlacePublishTaskDelete)
			}

			shipping := plugin.Party("/shipping")
			{
				shipping.Get("/setting", manageController.PluginGetShippingSetting)
				shipping.Post("/setting", manageController.PluginSaveShippingSetting)
			}
		}

		// 企业 IM 渠道（飞书长连接 / 钉钉 Stream）的连接配置、状态与能力清单。
		// 用 AdminPermissionRequired 而不是 AdminPermission：后台历史行为对「不在菜单里的
		// 路径」是放行的，而渠道端点能改平台凭据、能开聊天管理，必须显式授权（规格 §10）。
		channels := manage.Party("/channels", middleware.ParseAdminToken, middleware.AdminPermissionRequired)
		{
			channels.Get("/", manageController.ChannelList)
			channels.Get("/detail", manageController.ChannelDetail)
			channels.Post("/detail", manageController.ChannelDetailForm)
			channels.Post("/delete", manageController.ChannelDelete)
			channels.Get("/status", manageController.ChannelStatus)
			channels.Get("/capabilities", manageController.ChannelCapabilities)
			channels.Post("/test", manageController.ChannelTestSend)
			channels.Post("/binding/token", manageController.ChannelBindingToken)
			channels.Get("/bindings", manageController.ChannelBindings)
			channels.Post("/binding/revoke", manageController.ChannelBindingRevoke)
			channels.Get("/targets", manageController.ChannelTargets)
			channels.Post("/target", manageController.ChannelTargetSave)
			channels.Get("/rules", manageController.ChannelRules)
			channels.Post("/rule", manageController.ChannelRuleSave)
			channels.Post("/rule/delete", manageController.ChannelRuleDelete)
			channels.Get("/templates", manageController.ChannelTemplates)
			channels.Post("/template", manageController.ChannelTemplateSave)
			channels.Post("/template/preview", manageController.ChannelTemplatePreview)
			channels.Get("/records", manageController.ChannelRecords)
			channels.Post("/delivery/retry", manageController.ChannelDeliveryRetry)
		}
	}
}
