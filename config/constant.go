package config

const Version = "3.9.2"
const Trial = false
const VersionType = ""

const (
	StatusOK         = 0
	StatusFailed     = -1
	StatusNoLogin    = 1001
	StatusNoAccess   = 1002
	StatusApiSuccess = 200
	StatusGone       = 410 // 分站到期后永久下线（R-920）
)

const (
	CustomFieldTypeText     = "text"
	CustomFieldTypeNumber   = "number"
	CustomFieldTypeTextarea = "textarea"
	CustomFieldTypeEditor   = "editor"
	CustomFieldTypeRadio    = "radio"
	CustomFieldTypeCheckbox = "checkbox"
	CustomFieldTypeSelect   = "select"
	CustomFieldTypeImage    = "image"
	CustomFieldTypeFile     = "file"
	CustomFieldTypeImages   = "images"
	CustomFieldTypeTexts    = "texts"
	CustomFieldTypeArchive  = "archive"
	CustomFieldTypeCategory = "category"
	CustomFieldTypeDate     = "date"
	CustomFieldTypeTime     = "time"
	CustomFieldTypeDatetime = "datetime"
	CustomFieldTypeColor    = "color"
	CustomFieldTypeTimeline = "timeline"
)

// 自定义字段在结构化数据（JSON-LD）里的用途标记，对应 config.CustomField.SchemaRole。
//
// 只标记「字段 → schema 语义」这一层映射，不新增数据表：
//   - property：标量字段（text/number/select 等）→ additionalProperty
//   - faq：texts 字段，条目的 key=问题、value=答案 → FAQPage
//   - howto_steps：timeline 字段，顶层 items → HowTo.step
//   - points：texts 字段，条目文本=要点列表 → 只给模板用；JSON-LD builder 不识别该角色，不产出节点
//
// 类型不匹配的标记在读取时一律忽略（fail closed），不让配错静默产出错误节点。
const (
	SchemaRoleProperty   = "property"
	SchemaRoleFaq        = "faq"
	SchemaRoleHowToSteps = "howto_steps"
	// SchemaRolePoints 是模板侧专用角色：标记「要点列表」字段，
	// 模板用 {% archiveDetail with name="Extra" schemaRole="points" %} 取它渲染摘要块。
	// jsonLdNormalizeSchemaRole 对 points+texts 返回 points 以供角色识别，
	// 但 JSON-LD builder 只认 property/faq/howto，不会为 points 产出任何节点。
	SchemaRolePoints = "points"
)

const (
	CategoryTypeArchive = 1
	CategoryTypePage    = 3

	CategoryShowTypeTree = 0
	CategoryShowTypeNode = 1
	CategoryShowTypeList = 2
)

const (
	ContentStatusDraft  = 0  // 草稿
	ContentStatusOK     = 1  // 正式内容
	ContentStatusPlan   = 2  // 计划内容，等待发布
	ContentStatusDelete = 99 // 已删除
)

const (
	UrlTokenTypeFull = 0
	UrlTokenTypeSort = 1
)

const DefaultQuality = 90

const (
	StorageTypeLocal   = "local" // or empty
	StorageTypeAliyun  = "aliyun"
	StorageTypeTencent = "tencent"
	StorageTypeQiniu   = "qiniu"
	StorageTypeUpyun   = "upyun"
	StorageTypeGoogle  = "google"
	StorageTypeAws     = "awss3"
	StorageTypeR2      = "r2" // Cloudflare R2
	StorageTypeFTP     = "ftp"
	StorageTypeSSH     = "ssh"
)

// 支付状态， 0 待支付，1 已支付待发货，2 已发货待收货，3 已收货，8 申请退款中，9 已退款，-1 订单已关闭
const (
	OrderStatusCanceled   = -1
	OrderStatusWaiting    = 0
	OrderStatusPaid       = 1
	OrderStatusDelivering = 2
	OrderStatusCompleted  = 3

	OrderStatusRefunding = 8
	OrderStatusRefunded  = 9

	OrderRefundStatusWaiting = 0
	OrderRefundStatusDone    = 1
	OrderRefundStatusFailed  = -1 //退款失败

	// 退换货售后单（需求 #30）
	OrderAftersalesTypeReturn   = "return"
	OrderAftersalesTypeExchange = "exchange"

	OrderAftersalesStatusWaiting  = 0  // 待审核
	OrderAftersalesStatusApproved = 1  // 审核同意，待买家寄回
	OrderAftersalesStatusShipped  = 2  // 买家已填写寄回单号
	OrderAftersalesStatusDone     = 3  // 后台确认收货，流程结束
	OrderAftersalesStatusRejected = -1 // 驳回
	OrderAftersalesStatusCanceled = -2 // 买家已撤销

	CommissionStatusWait   = 0 //未提现
	CommissionStatusPaid   = 1 //已提现
	CommissionStatusCancel = -1

	PayWayWechat     = "wechat"     // 微信网页支付
	PayWayWeapp      = "weapp"      // 微信小程序支付
	PayWayAlipay     = "alipay"     // 支付宝支付
	PayWayOffline    = "offline"    // 线下支付
	PayWayBalance    = "balance"    // 余额支付
	PayWayPaypal     = "paypal"     // paypal
	PayWayStripe     = "stripe"     // stripe
	PayWayNowpayment = "nowpayment" // nowpayment（加密货币，NOWPayments）
	PayWayXunhupay   = "xunhupay"   // 虎皮椒（个人微信/支付宝聚合）
	PayWayWaffo      = "waffo"      // Waffo（waffo.com 全球收单，托管收银台）
)

const (
	FinanceIncome = 1
	FinanceOutput = 2

	//资金类型
	FinanceActionSale       = 1
	FinanceActionBuy        = 2
	FinanceActionRefund     = 3
	FinanceActionCharge     = 4
	FinanceActionWithdraw   = 5
	FinanceActionSpread     = 6
	FinanceActionCashBack   = 7
	FinanceActionCommission = 8
)

const (
	CommunicationStatusWaiting  = 0
	CommunicationStatusDoing    = 1 // 沟通中
	CommunicationStatusQuote    = 2
	CommunicationStatusAccepted = 3
	CommunicationStatusCancel   = -1
	CommunicationStatusFinished = 4
	CommunicationStatusRejected = 5
	CommunicationStatusRefund   = 6
)

const (
	WithdrawStatusWaiting  = 0
	WithdrawStatusAgree    = 1
	WithdrawStatusFinished = 2
	WithdrawStatusCanceled = -1
)

const (
	EnginBaidu  = "baidu" // or empty
	Engin360    = "360"
	EnginSogou  = "sogou"
	EnginGoogle = "google"
	EnginBingCn = "bingcn"
	EnginBing   = "bing"
	EnginOther  = "other"

	LanguageZh = "zh-CN"
	LanguageEn = "en"

	CollectModeCollect = 0
	CollectModeCombine = 1

	CollectImageRemove   = 0 // 移除
	CollectImageRetain   = 1 // 保留
	CollectImageInsert   = 2 // 自定义插入
	CollectImageCategory = 3 // 插入指定分类图片
)

// login platform
const (
	PlatformTT       = "tt"       // toutiao
	PlatformSwan     = "swan"     // baidu
	PlatformAlipay   = "alipay"   // alipay
	PlatformQQ       = "qq"       // qq
	PlatformWeapp    = "weapp"    // weapp mini program
	PlatformWechat   = "wechat"   // WeChat official account
	PlatformGoogle   = "google"   // google +
	PlatformInWechat = "inwechat" // in the wechat browser
	PlatformWebsite  = "website"  // normal login way, like email/cellphone/username
	PlatformSms      = "sms"      // phone + sms verification code login
)

const (
	OrderTypeGoods         = "goods"
	OrderTypeVip           = "vip"
	OrderTypeCommunication = "communication"
	OrderTypeIntegral      = "integral" // 积分充值订单
)

const (
	ProductTypeNormal       = 1 // 普通商品
	ProductTypeWholesale    = 2 //批发商品
	ProductTypeCustom       = 3 // 自定义商品
	ProductTypeVirtual      = 4 // 虚拟商品
	ProductTypeService      = 5 // 服务商品
	ProductTypeSubscription = 6 // 订阅商品
)

const (
	OptionTypeNone    = 0 // 无SKU
	OptionTypeCombine = 1 // 组合SKU
	OptionTypePrice   = 2 // 加价SKU
)

const (
	PasswordFindWayFile = "file"
	PasswordFindWayDNS  = "dns"
)

const (
	ArchiveFromDefault = 0
	ArchiveFromCollect = 1 // 采集的文章
	ArchiveFromAi      = 2 // AI生成的文章
)

const (
	AiArticleTypeDefault   = 0
	AiArticleTypeGenerate  = 1
	AiArticleTypeTranslate = 2
	AiArticleTypeAiPseudo  = 3
	AiArticleTypeSelfMedia = 4
)

// SingleArticleCount AI 改写使用， 1000 字一篇
const SingleArticleCount = 1000

const (
	AiArticleStatusCanceled  = -1
	AiArticleStatusWaiting   = 0
	AiArticleStatusDoing     = 1
	AiArticleStatusCompleted = 2
	AiArticleStatusError     = 4
)

const (
	InterferenceModeClass = 0 // 添加随机class
	InterferenceModeText  = 1 // 添加随机隐藏文字
)

const (
	MultiLangTypeDomain    = "domain"
	MultiLangTypeDirectory = "directory"
	MultiLangTypeSame      = "same"

	MultiLangSiteTypeMulti  = "multi"
	MultiLangSiteTypeSingle = "single"
)

const (
	CouponTypeRegister  = 1 // 注册送优惠券,每人一张
	CouponTypeLimit     = 2 // 限量优惠券,每人可领一张
	CouponTypeBuy       = 3 // 购买成功赠送,一次一张
	CouponTypePromotion = 4 // 促销优惠券, 满额直减,不需领取
	CouponTypeFree      = 5 // 自由规则, 请求接口即可获得
	CouponTypeIntegral  = 6 // 积分兑换券, 可以使用对应的积分兑换
	CouponTypeActivity  = 7 // 活动奖品(小游戏奖品)
)

// 用户积分（users.integral / integral_logs）统一枚举。
// 只保留这一套常量，不复用 anqicms 分支遗留的两套同值不同义常量。
const (
	IntegralLogTypeCharge      = 1  // 充值订单发放
	IntegralLogTypeSystem      = 2  // 系统赠送（活动奖励等）
	IntegralLogTypeRegister    = 3  // 注册赠送
	IntegralLogTypeOrderReward = 4  // 订单完成奖励
	IntegralLogTypeRefund      = 7  // 退款扣回
	IntegralLogTypeAdminAdjust = 10 // 后台手动调整（正负均可）
	IntegralLogTypeExchange    = 11 // 优惠券积分兑换
	IntegralLogTypeFreeze      = 12 // 积分冻结（可用积分转入冻结，总积分不变）
	IntegralLogTypeUnfreeze    = 13 // 积分解冻（冻结积分转回可用，总积分不变）
	IntegralLogTypeExpire      = 14 // 积分过期清零（仅清零可用部分，冻结部分保留）
)

// 积分流水状态
const (
	IntegralLogStatusNormal = 1 // 正常
)

const (
	CouponMoneyTypeFixed    = 0 // 固定金额
	CouponMoneyTypeRandom   = 1 // 随机金额
	CouponMoneyTypeDiscount = 2 // 固定折扣

	CouponRangeTypeAll        = 0 // 全部可用
	CouponRangeTypeProduct    = 1 // 指定商品可用
	CouponRangeTypeNotProduct = 2 // 指定商品不可用

	CouponStatusUnused  = 0 // 未使用
	CouponStatusUsing   = 1 // 使用中
	CouponStatusUsed    = 2 // 已使用
	CouponStatusExpired = 3 // 已过期

	OrderServiceTypeFixed      = 0 // 固定金额
	OrderServiceTypePercentage = 2 // 订单金额的百分比
)

const (
	UserStatusActive  = 1  // 已激活
	UserStatusPending = 0  // 待审核
	UserStatusBlocked = -1 // 已封禁
)

const (
	GuestbookPushWayEmail = 0
	GuestbookPushWaySite  = 1
	GuestbookPushWayApi   = 2
)

const (
	PlaceUrlTypeSubdomain = "subdomain"
	PlaceUrlTypeDirectory = "directory"

	PlaceContentTypeDefault = ""
	PlaceContentTypeFull    = "full"
)

const (
	ShippingTypeFixed  = 1 // 固定运费
	ShippingTypeWeight = 2 // 按重量计费
	ShippingTypeVolume = 3 // 按体积计费
	ShippingTypeAmount = 4 // 按金额计费
)
