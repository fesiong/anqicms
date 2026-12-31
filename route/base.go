package route

import (
	"embed"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/controller"
	"kandaoni.com/anqicms/controller/graphql"
	"kandaoni.com/anqicms/middleware"
	"kandaoni.com/anqicms/provider"
)

func Register(app *iris.Application, systemFiles embed.FS) {
	// 启动阶段的就绪/进度端点。必须在通配路由之前注册（静态路径优先），
	// 且不挂在任何需要站点上下文的中间件上：站点还没初始化完时，
	// 这是唯一能告诉外界"进程活着、在干什么"的出口，也是负载均衡的就绪探针。
	app.Get(provider.StartupStatusPath, middleware.StartupStatus)

	//注册macros
	//设置错误
	app.Use(controller.Inspect)
	app.OnErrorCode(iris.StatusNotFound, controller.NotFound)
	app.OnErrorCode(iris.StatusInternalServerError, controller.InternalServerError)
	app.Use(controller.CheckTemplateType)
	app.Use(controller.Common)

	//由于使用了自定义路由，它不能同时解析两条到一起，因此这里不能启用fileserver，需要用nginx设置，有没研究出方法了再改进
	//app.HandleDir("/", fmt.Sprintf("%spublic", config.ExecPath)
	// 前端页面同时接受 HEAD：探活、部分爬虫与 CDN 回源会先发 HEAD。
	// iris 的 Get 只注册 GET（FireMethodNotAllowed 默认关闭 → 未注册方法直接 404），
	// 所以之前 HEAD 请求拿不到 200。这里复用同一条 GET 处理链：
	// 响应体由 net/http 自动丢弃，状态码与响应头与 GET 完全一致。
	// 不要为了省渲染而给 HEAD 单独开一条"只解析不渲染"的捷径——301/404/410
	// 这些状态码只有真的走完路由解析（含模板存在性判断）才知道。
	app.HandleMany("GET HEAD", "/{path:path}", middleware.Check301, middleware.ParseUserToken, middleware.HandlerTimeout, controller.ReRouteContext)

	app.Get("/install", controller.Install)
	app.Post("/install", controller.InstallForm)
	app.HandleMany(iris.MethodPost, "/comment/publish /{base:string}/comment/publish", middleware.ParseUserToken, controller.CommentPublish)
	app.HandleMany(iris.MethodPost, "/comment/praise /{base:string}/comment/praise", middleware.ParseUserToken, middleware.UserAuth, controller.CommentPraise)
	app.HandleMany(iris.MethodGet, "/comment/{id:uint} /{base:string}/comment/{id:uint}", middleware.ParseUserToken, middleware.HandlerTimeout, controller.CommentList)

	app.HandleMany("GET HEAD", "/guestbook.html /{base:string}/guestbook.html", middleware.ParseUserToken, middleware.HandlerTimeout, controller.GuestbookPage)
	app.HandleMany(iris.MethodPost, "/guestbook.html /{base:string}/guestbook.html", middleware.ParseUserToken, controller.GuestbookForm)

	// 内容导入API

	app.HandleMany(iris.MethodPost, "/attachment/upload /{base:string}/attachment/upload", middleware.ParseUserToken, controller.VerifyApiToken, controller.AttachmentUpload)
	app.HandleMany("GET POST", "/api/import/archive /{base:string}/api/import/archive", middleware.ParseUserToken, controller.VerifyApiToken, controller.ApiImportArchive)
	app.HandleMany("GET POST", "/api/import/categories /{base:string}/api/import/categories", middleware.ParseUserToken, controller.VerifyApiToken, controller.ApiImportGetCategories)
	app.HandleMany(iris.MethodPost, "/api/import/sitemap /{base:string}/api/import/sitemap", middleware.ParseUserToken, controller.VerifyApiToken, controller.ApiImportMakeSitemap)
	app.HandleMany(iris.MethodPost, "/api/import/review /{base:string}/api/import/review", middleware.ParseUserToken, controller.VerifyApiToken, controller.ApiImportReview)

	// login and register（页面同样接受 HEAD，理由见上面 /{path:path} 的注释）
	app.HandleMany("GET HEAD", "/login /login/{platform:string}", controller.LoginPage)
	app.HandleMany("GET HEAD", "/register /register/{platform:string}", controller.RegisterPage)
	// /logout 故意只留 GET：它是有副作用的动作（清登录态），不能靠 HEAD 触发。
	app.Get("/logout", middleware.ParseUserToken, controller.AccountLogout)
	// account party
	app.HandleMany("GET HEAD", "/account/password/reset", controller.AccountPasswordResetPage)
	app.HandleMany("GET HEAD", "/account/{route:path}", middleware.ParseUserToken, controller.AccountIndexPage)
	// order
	app.HandleMany("GET HEAD", "/order/{route:path}", middleware.ParseUserToken, controller.OrderIndexPage)

	api := app.Party("/api", middleware.ParseUserToken)
	{
		// 注册GraphQL API v2路由
		graphql.RegisterRoutes(api)
		api.Get("/captcha", controller.GenerateCaptcha)
		// WeChat official account api
		api.Get("/wechat/auth", controller.WechatAuthApi)
		api.Get("/wechat", controller.WechatApi)
		api.Post("/wechat", controller.WechatApi)
		// google
		api.Get("/google/url", controller.GoogleAuthUrl)
		api.Get("/log", controller.ApiLogStatistic)
		// 运行时事件统计：脚本从 location/document 读取页面 URL 与来源，
		// 不受 CDN 缓存命中页共享首访 URL 的影响。
		api.Get("/stats/tracker.js", controller.ApiStatsTracker)
		api.Post("/stats/collect", controller.ApiStatsCollect)
		api.Get("/stats/pixel.gif", controller.ApiStatsPixel)

		// 友链API
		api.Post("/friendlink/create", controller.VerifyApiLinkToken, controller.ApiImportCreateFriendLink)
		api.Post("/friendlink/delete", controller.VerifyApiLinkToken, controller.ApiImportDeleteFriendLink)
		api.Get("/friendlink/check", controller.VerifyApiLinkToken, controller.ApiImportCheckFriendLink)
		api.Post("/friendlink/check", controller.VerifyApiLinkToken, controller.ApiImportCheckFriendLink)
		// 前端api
		api.Post("/login", controller.ApiLogin)
		api.Post("/sms/send", controller.ApiSmsSend)
		// 短信找回密码：独立端点，不挂 AccountProbeGuard（其预算语义围绕三个邮箱探针，R94）。
		api.Post("/sms/password/reset", controller.ApiSmsPasswordReset)
		// 手机号换绑：要求登录态（R94）。
		api.Post("/sms/phone/bind", middleware.UserAuth, controller.ApiSmsPhoneBind)
		// 下面三个端点都能判断「某个邮箱是否已注册」，共用一份按 IP 的预算：
		// register 报「已注册」、verify/email 报「用户不存在」、state=exist 回布尔值。
		api.Post("/register", middleware.AccountProbeGuard, controller.ApiRegister)
		api.Get("/verify/email", middleware.AccountProbeGuard, controller.ApiVerifyEmail)
		api.Post("/verify/email", middleware.AccountProbeGuard, controller.ApiSendVerifyEmail)
		api.Post("/password/reset", controller.ApiResetUserPassword)
		api.Get("/user/detail", middleware.UserAuth, controller.ApiGetUserDetail)
		api.Post("/user/detail", middleware.UserAuth, controller.ApiUpdateUserDetail)
		// 改绑邮箱两步验证（已填写邮箱不允许清空/直接改绑）
		api.Post("/user/email/code", middleware.UserAuth, controller.ApiSendChangeEmailCode)
		api.Post("/user/email/confirm", middleware.UserAuth, controller.ApiConfirmChangeEmail)
		api.Post("/user/avatar", middleware.UserAuth, controller.ApiUpdateUserAvatar)
		api.Get("/user/groups", controller.ApiGetUserGroups)
		api.Get("/user/group/detail", controller.ApiGetUserGroupDetail)
		api.Post("/user/password", middleware.UserAuth, controller.ApiUpdateUserPassword)
		api.Get("/integral/logs", middleware.UserAuth, controller.ApiGetIntegralLogs)
		api.Get("/orders", middleware.UserAuth, controller.ApiGetOrders)
		api.Get("/orders/statistics", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiGetOrdersStatistics)
		api.Get("/orders/chart", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiGetOrderChartData)
		api.Post("/order/checkout", middleware.ShopModeGuard, controller.ApiGetOrderCheckout)
		api.Post("/order/create", controller.ApiCreateOrder)
		api.Get("/order/addresses", middleware.UserAuth, controller.ApiGetOrderAddresses)
		api.Get("/order/address", middleware.UserAuth, controller.ApiGetOrderAddress)
		api.Post("/order/address", middleware.UserAuth, controller.ApiSaveOrderAddress)
		api.Get("/order/services", middleware.ShopModeGuard, controller.ApiGetOrderServices)
		api.Get("/order/detail", controller.ApiGetOrderDetail)
		api.Post("/order/cancel", middleware.UserAuth, controller.ApiCancelOrder)
		api.Post("/order/refund", middleware.UserAuth, controller.ApiApplyRefundOrder)
		api.Post("/order/aftersales/apply", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiApplyAftersales)
		api.Get("/order/aftersales/detail", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiGetAftersales)
		api.Post("/order/aftersales/ship", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiShipAftersales)
		api.Post("/order/aftersales/cancel", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiCancelAftersales)
		api.Post("/order/finish", middleware.UserAuth, controller.ApiFinishedOrder)
		api.Post("/order/payment", controller.ApiCreateOrderPayment)
		api.Get("/order/custom_form", middleware.ShopModeGuard, controller.ApiGetOrderCustomForm)
		api.Post("/order/custom_form", middleware.ShopModeGuard, controller.ApiSaveOrderCustomForm)
		api.Post("/weapp/qrcode", middleware.UserAuth, controller.ApiCreateWeappQrcode)
		// 地址补全
		api.Get("/place/countries", middleware.ShopModeGuard, controller.ApiPlaceCountries)
		api.Get("/place/country/states", middleware.ShopModeGuard, controller.ApiPlaceCountryStates)
		api.Get("/place/country/cities", middleware.ShopModeGuard, controller.ApiPlaceCountryCities)
		api.Post("/place/autocomplete", middleware.ShopModeGuard, controller.ApiPlaceAutocomplete)
		api.Get("/activity/list", middleware.ShopModeGuard, controller.ApiActivities)
		api.Get("/activity/detail", middleware.ShopModeGuard, controller.ApiActivityDetail)
		api.Get("/archive/sku", middleware.ShopModeGuard, controller.GetArchiveSku)
		api.Get("/archive/activity", middleware.ShopModeGuard, controller.ApiGetArchiveActivity)
		//检查支付情况
		api.Get("/archive/order/check", controller.ApiArchiveOrderCheck)
		api.Get("/payment/check", controller.ApiPaymentCheck)
		api.Post("/archive/password/check", controller.ApiCheckArchivePassword)
		// retailer/info 会返回完整会员记录，必须登录；handler 内部还限制只能读自己或公开资料。
		api.Get("/retailer/info", middleware.UserAuth, controller.ApiGetRetailerInfo)
		api.Get("/retailer/statistics", middleware.UserAuth, controller.ApiGetRetailerStatistics)
		api.Post("/retailer/update", middleware.UserAuth, controller.ApiUpdateRetailerInfo)
		api.Get("/retailer/orders", middleware.UserAuth, controller.ApiGetRetailerOrders)
		api.Get("/retailer/withdraw", middleware.UserAuth, controller.ApiGetRetailerWithdraws)
		api.Post("/retailer/withdraw", middleware.UserAuth, controller.ApiRetailerWithdraw)
		api.Get("/retailer/members", middleware.UserAuth, controller.ApiGetRetailerMembers)
		api.Get("/retailer/commissions", middleware.UserAuth, controller.ApiGetRetailerCommissions)
		api.Get("/wishlist/list", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiWishlist)
		api.Post("/wishlist/add", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiWishlistAdd)
		api.Post("/wishlist/delete", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiWishlistDelete)
		api.Get("/coupon/valid", middleware.ShopModeGuard, controller.ApiGetValidCoupons)
		api.Get("/coupon/codes", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiGetCouponCodes)
		api.Post("/coupon/code", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiGenerateCouponCode)
		api.Post("/coupon/check", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiCheckCoupon)
		api.Get("/shipping/info", middleware.ShopModeGuard, controller.ApiGetShippingInfo)
		api.Get("/favorite/list", middleware.UserAuth, controller.ApiGetFavorites)
		api.Post("/favorite/check", middleware.UserAuth, controller.ApiCheckFavorites)
		api.Post("/favorite/add", middleware.UserAuth, controller.ApiAddFavorite)
		api.Post("/favorite/delete", middleware.UserAuth, controller.ApiDeleteFavorite)
		api.Get("/cart/list", middleware.ShopModeGuard, controller.ApiCartList)
		api.Post("/cart/add", middleware.ShopModeGuard, controller.ApiCartAdd)
		api.Post("/cart/update", middleware.ShopModeGuard, controller.ApiCartUpdate)
		api.Post("/cart/remove", middleware.ShopModeGuard, controller.ApiCartDelete)
		api.Get("/communication/fields", middleware.ShopModeGuard, controller.ApiGetCommunicationOrderFields)
		api.Get("/communication/orders", middleware.ShopModeGuard, controller.ApiGetCommunicationOrderList)
		api.Post("/communication/order/create", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiCreateCommunicationOrder) // 创建订单
		api.Get("/communication/order/detail", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiGetCommunicationOrderDetail)
		api.Post("/communication/order/update", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiCommunicationOrderUpdate) // 更新订单字段
		api.Post("/communication/order/accept", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiCommunicationOrderAcceptQuote)
		api.Get("/communication/messages", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiGetCommunicationMessages)
		api.Post("/communication/message/send", middleware.ShopModeGuard, middleware.UserAuth, controller.ApiSendCommunicationMessage)

		// 发布文档
		api.Post("/archive/publish", middleware.UserAuth, controller.ApiArchivePublish)
		// common api
		api.Get("/archive/detail", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiArchiveDetail)
		api.Get("/archive/filters", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiArchiveFilters)
		api.Get("/archive/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiArchiveList)
		api.Get("/archive/params", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiArchiveParams)
		api.Get("/category/detail", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiCategoryDetail)
		api.Get("/category/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiCategoryList)
		api.Get("/module/detail", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiModuleDetail)
		api.Get("/module/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiModuleList)
		api.Get("/comment/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiCommentList)
		api.Get("/setting/contact", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiContact)
		api.Get("/setting/system", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiSystem)
		api.Get("/setting/diy", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiDiyField)
		api.Get("/setting/index", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiIndexTdk)
		api.Get("/languages", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiLanguages)
		api.Get("/guestbook/fields", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiGuestbook)
		api.Get("/friendlink/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiLinkList)
		api.Get("/nav/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiNavList)
		api.Get("/archive/next", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiNextArchive)
		api.Get("/archive/prev", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiPrevArchive)
		api.Get("/page/detail", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiPageDetail)
		api.Get("/page/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiPageList)
		api.Get("/tag/detail", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiTagDetail)
		api.Get("/tag/data/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiTagDataList)
		api.Get("/tag/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiTagList)
		api.Get("/banner/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiBannerList)
		api.Get("/place/detail", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiPlaceDetail)
		api.Get("/place/list", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiPlaceList)
		api.Get("/metadata", controller.CheckApiOpen, middleware.HandlerTimeout, controller.ApiMetadata)
		api.Get("/review/list", middleware.ShopModeGuard, controller.CheckApiOpen, controller.ApiReviewList)
		api.Post("/review/publish", middleware.ShopModeGuard, controller.CheckApiOpen, controller.ApiReviewPublish)
		api.Post("/review/praise", middleware.ShopModeGuard, controller.CheckApiOpen, middleware.UserAuth, controller.ApiReviewPraise)
		api.Post("/attachment/upload", controller.CheckApiOpen, controller.ApiAttachmentUpload)
		api.Post("/comment/publish", controller.CheckApiOpen, controller.ApiCommentPublish)
		api.Post("/comment/praise", controller.CheckApiOpen, middleware.UserAuth, controller.ApiCommentPraise)
		api.Post("/guestbook.html", controller.CheckApiOpen, controller.ApiGuestbookForm)
		api.Post("/subscription", controller.CheckApiOpen, controller.ApiAddSubscriber)
	}

	notify := app.Party("/notify")
	{
		notify.Get("/weapp/msg", controller.NotifyWeappMsg)
		notify.Post("/wechat/pay", controller.NotifyWechatPay)
		notify.Post("/alipay/pay", controller.NotifyAlipay)
		notify.Post("/paypal/pay", controller.NotifyPayPal)
		notify.Post("/stripe/pay", middleware.ShopModeGuard, controller.NotifyStripe)
		notify.Post("/xunhupay/pay", middleware.ShopModeGuard, controller.NotifyXunhupay)
		notify.Post("/nowpayment/pay", middleware.ShopModeGuard, controller.NotifyNowpayment)
		notify.Post("/waffo/pay", middleware.ShopModeGuard, controller.NotifyWaffo)
	}

	returnParty := app.Party("/return")
	{
		returnParty.Get("/paypal/pay", controller.PaypalReturnResult)
		returnParty.Get("/paypal/cancel", controller.PaypalCancelResult)
	}

	//后台管理路由相关
	manageRoute(app, systemFiles)

	// MCP 对外端点：按域名解析站点 + Bearer token 鉴权
	app.Any("/api/mcp", middleware.McpTokenAuth, controller.McpStreamableHTTP)
}
