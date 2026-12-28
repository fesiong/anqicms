package request

import "kandaoni.com/anqicms/config"

type PluginRobotsConfig struct {
	Robots string `json:"robots"` // robots.txt 内容
}

type PluginLink struct {
	Id       uint   `json:"id"`        // 链接 ID，新增时不需要传
	Title    string `json:"title"`     // 链接名称
	Link     string `json:"link"`      // 链接地址
	BackLink string `json:"back_link"` // 对方放置本站链接的页面URL
	MyTitle  string `json:"my_title"`  // 我的关键词
	MyLink   string `json:"my_link"`   // 我的链接
	Contact  string `json:"contact"`   // 对方联系方式
	Remark   string `json:"remark"`    // 备注
	Nofollow uint   `json:"nofollow"`  // 是否添加 nofollow：0=否，1=是
	Sort     uint   `json:"sort"`      // 排序，数值越小越靠前
	Status   uint   `json:"status" ast:"-"`
	Logo     string `json:"logo"` // 站点图标
}

type PluginLinkDeleteRequest struct {
	Id uint `json:"id"` // 链接 ID
}

type PluginComment struct {
	Id        uint   `json:"id"`
	ArchiveId int64  `json:"archive_id"`
	UserId    uint   `json:"user_id"`
	UserName  string `json:"user_name"`
	Email     string `json:"email"`
	Ip        string `json:"ip"`
	VoteCount uint   `json:"vote_count"`
	Content   string `json:"content"`
	ParentId  uint   `json:"parent_id"`
	ToUid     uint   `json:"to_uid"`
	Status    uint   `json:"status"`
	CaptchaId string `json:"captcha_id"`
	Captcha   string `json:"captcha"`
}

type PluginCommentDeleteRequest struct {
	Id uint `json:"id"` // 评论 ID
}

type PluginCommentApprovalRequest struct {
	Id     uint   `json:"id"`     // 评论 ID
	Status uint   `json:"status"` // 状态：0=待审核，1=正常
	Ids    []uint `json:"ids"`    // 批量 ID，和 ID 二选一
}

type PluginCommentUpdateRequest struct {
	Id        uint   `json:"id"`         // 评论 ID，为 0 时表示新增
	ArchiveId int64  `json:"archive_id"` // 所属文档 ID，新增时必填
	Status    uint   `json:"status"`     // 状态：0=待审核，1=正常
	UserName  string `json:"user_name"`  // 用户名
	Email     string `json:"email"`      // 邮箱
	Rating    int    `json:"rating"`     // 评分：1-5，0=不评分
	Content   string `json:"content"`    // 评论内容
	Ip        string `json:"ip"`         // 评论IP，为空时使用请求端地址。
}

type PluginAnchor struct {
	Id     uint   `json:"id"`     // 锚文本 ID，新增时不需要传
	Title  string `json:"title"`  // 锚文本名称，需唯一
	Link   string `json:"link"`   // 锚文本链接
	Weight int    `json:"weight"` // 锚文本权重
}

type PluginAnchorReplaceRequest struct {
	Id uint `json:"id"` // 锚文本 ID

}

type PluginAnchorDelete struct {
	Id  uint   `json:"id"`
	Ids []uint `json:"ids"`
}

type PluginAnchorAddFromTitle struct {
	Type string `json:"type"` // 导入类型：category=分类，archive=文档，tag=标签
	Ids  []uint `json:"ids"`  // 类型关联的 ID
}

type PluginGuestbookStatus struct {
	Id     uint   `json:"id"`
	Ids    []uint `json:"ids"`
	Status int    `json:"status"`
}

// PluginGuestbookDelete 是留言的删除入参。删单条传 id，删多条传 ids；
// 两者都给时只按 id 删一条，ids 被忽略。
type PluginGuestbookDelete struct {
	Id     uint   `json:"id"`     // 单条留言 ID，优先于 ids
	Ids    []uint `json:"ids"`    // 批量删除的留言 ID 列表，逐条删除，不存在的跳过
	Status int    `json:"status"` // 当前实现未使用（历史遗留字段），传了也不生效
}

type PluginKeyword struct {
	Id         uint   `json:"id"`
	Title      string `json:"title"`
	CategoryId uint   `json:"category_id"`
}

type PluginKeywordDelete struct {
	Id  uint   `json:"id"`
	Ids []uint `json:"ids"`
	All bool   `json:"all"`
}

type PluginFileUploadDelete struct {
	Hash string `json:"hash"` // 文件 hash
}

// PluginMaterial 素材保存请求。指针字段语义见 request/archive.go 顶部注释：
// nil = 没提这个字段（保持原值），非 nil = 明确写入（含 0 / 空串）。
//
// Title 也必须是指针：空串在旧实现里有特殊含义（「没给标题就自动从正文截取」），
// 值类型下它同时是「未传」，PATCH 改正文就会把已有的标题重算一遍。
type PluginMaterial struct {
	Id         uint    `json:"id"`          // 素材 ID，新增时不需要传
	Title      *string `json:"title"`       // 素材名称；传空串=按正文自动截取，不传=保持原值
	CategoryId *uint   `json:"category_id"` // 素材分类 ID
	Content    *string `json:"content"`     // 素材内容
	Status     *uint   `json:"status"`      // 素材状态：0=禁用，1=启用
	AutoUpdate *uint   `json:"auto_update"` // 素材更新时，是否自动更新引用该素材的文档
	UpdateAll  bool    `json:"update_all" ast:"-"`
	// Partial 走 PATCH 语义：只覆盖显式传入的字段，未传的一律保持原值。
	// 与 UpdateAll 互为反向开关，且优先——控制器用 req.UpdateAll = !req.Partial 归一。
	Partial bool `json:"partial" ast:"-"`
}

type PluginMaterialDelete struct {
	Id uint `json:"id"` // 素材 ID
}

// PluginMaterialCategory 素材分类保存请求。Status 原本不存在，
// 导致 SaveMaterialCategory 只能硬编码 `Status = 1` —— 素材分类永远无法停用。
type PluginMaterialCategory struct {
	Id        uint    `json:"id"`     // 分类 ID，新增时不需要传
	Title     *string `json:"title"`  // 分类名称
	Status    *uint   `json:"status"` // 状态：0=停用，1=启用
	UpdateAll bool    `json:"update_all" ast:"-"`
	Partial   bool    `json:"partial" ast:"-"`
}

type PluginMaterialCategoryDelete struct {
	Id uint `json:"id"` // 分类 ID
}

type PluginMaterialImportRequest struct {
	Materials []*PluginMaterial `json:"materials"` // 素材列表
}

// PluginTag 标签保存请求。指针字段语义见 request/archive.go 顶部注释：
// nil = 没提这个字段（保持原值），非 nil = 明确写入（含 0 / 空串）。
type PluginTag struct {
	Id          uint                   `json:"id"`             // 标签 ID
	Title       string                 `json:"title"`          // 标签名称（必填，空值非法）
	CategoryId  *uint                  `json:"category_id"`    // 分类 ID；显式传 0 表示不分类
	UrlToken    string                 `json:"url_token"`      // URL 别名（空表示自动生成）
	SeoTitle    *string                `json:"seo_title"`      // SEO 标题；传空串表示清空
	Keywords    *string                `json:"keywords"`       // 标签关键词；传空串表示清空
	Description *string                `json:"description"`    // 描述；传空串表示清空
	FirstLetter *string                `json:"first_letter"`   // 索引字母，A-Z；传空串表示清空
	Content     *string                `json:"content"`        // 标签内容；传空串表示清空
	Logo        *string                `json:"logo"`           // 标签图标地址；传空串表示清空
	Template    *string                `json:"template"`       // 标签自定义模板；传空串表示用默认模板
	Status      *uint                  `json:"status" ast:"-"` // 状态：1=正常，0=隐藏
	Extra       map[string]interface{} `json:"extra"`          // 标签的自定义字段内容
	UpdateAll   bool                   `json:"update_all" ast:"-"`
	// Partial 走 PATCH 语义：只覆盖显式传入的字段，未传的一律保持原值。
	// 与 UpdateAll 互为反向开关，且优先——控制器用 req.UpdateAll = !req.Partial 归一。
	Partial bool `json:"partial" ast:"-"`
}

type PluginTagDeleteRequest struct {
	Id uint `json:"id"` // 标签 ID
}

type PluginRedirectRequest struct {
	Id      uint   `json:"id"`       // 链接ID，新增的时候不用传
	FromUrl string `json:"from_url"` // 访问地址（URI）
	ToUrl   string `json:"to_url"`   // 跳转地址
}

type PluginRedirectDeleteRequest struct {
	Id uint `json:"id"` // 链接ID
}

type PluginRedirectsRequest struct {
	Urls []PluginRedirectRequest `json:"urls"`
}

type PluginBackupRequest struct {
	Name   string `json:"name"`   // 备份文件名称
	Remark string `json:"remark"` // 备份文件备注
}

type PluginBackupSchedulePreviewRequest struct {
	Frequency string `json:"frequency"`   // daily|weekly|monthly|cron，留空沿用当前配置
	TimeOfDay string `json:"time_of_day"` // 备份时刻 HH:MM
	Weekday   int    `json:"weekday"`     // 每周几 1-7
	MonthDay  int    `json:"month_day"`   // 每月几号 1-31
	CronExpr  string `json:"cron_expr"`   // 自定义 cron 表达式
	Count     int    `json:"count"`       // 预览次数，默认 5，最大 20
}

type PluginCleanupRequest struct {
	CleanUploads bool `json:"clean_uploads"` // 是否清理上传文件
}

type PluginRestoreRequest struct {
	Name string `json:"name"` // 备份文件名称
}

type PluginReplaceRequest struct {
	ReplaceTag bool                    `json:"replace_tag"` // 是否替换HTML标签内容
	Places     []string                `json:"places"`      // 替换类型：setting|archive|category|tag|anchor|keyword|comment|attachment|nav|link|redirect|place|guestbook|template
	Keywords   []config.ReplaceKeyword `json:"keywords"`    // 替换关键词组，[{"from": "A","to":"B"}]
}

type PluginHtmlCachePushRequest struct {
	All   bool     `json:"all"`
	Paths []string `json:"paths"`
}

type PluginTestSendmailRequest struct {
	Recipient string `json:"recipient"` // 收件人邮箱地址
	Subject   string `json:"subject"`   // 邮件主题
	Message   string `json:"message"`   // 邮件正文内容
}

type PluginMultiLangSiteRequest struct {
	Id           uint   `json:"id"`            // 多语言站点 ID（站点数据类型为共用主站数据时不用传）
	ParentId     uint   `json:"parent_id"`     // 父级多语言站点 ID
	Language     string `json:"language"`      // 语言
	LanguageIcon string `json:"language_icon"` // 语言图标
	BaseUrl      string `json:"base_url"`      // 站点根 URL（多语言路由类型为 domain 的时候需要填写）
	Timezone     string `json:"timezone"`      // 时区（仅主站点模式，每个语言站点可单独设置）
}

type PluginMultiLangSiteSyncRequest struct {
	Id       uint `json:"id"`
	ParentId uint `json:"parent_id" ast:"-"`
	Focus    bool `json:"focus" ast:"-"`
}

type PluginMultiLangSiteDeleteRequest struct {
	Id       uint   `json:"id"`
	Language string `json:"language"`
}

type PluginLimiterRemoveIPRequest struct {
	Ip string `json:"ip"` // 要解除访问限制的 IP 地址
}

type PluginMultiLangCacheRemoveRequest struct {
	Uris []string `json:"uris"` // 缓存 URI列表
	All  bool     `json:"all"`  // 是否删除所有缓存
}

type PluginMultiLangCachePrewarmRequest struct {
	Language string `json:"language"` // 目标语言
	Force    bool   `json:"force"`    // true 表示清除已有缓存后全部重新翻译
}

type SubscriberRequest struct {
	Id         int64  `json:"id"`          // 订阅用户ID，大于 0 时为更新。
	Email      string `json:"email"`       // 订阅用户 Email 地址
	Remark     string `json:"remark"`      // 备注信息
	CategoryId int64  `json:"category_id"` // 订阅用户分类 ID
	Status     int    `json:"status"`      // 用户状态：1=有效，0=无效
	CaptchaId  string `json:"captcha_id"`  // 图形验证码 ID（Safe.SubscriberCaptcha=1 时必填）
	Captcha    string `json:"captcha"`     // 图形验证码答案
}

type SubscriberDeleteRequest struct {
	Id  int64  `json:"id"`  // 订阅用户ID（单个删除，兼容旧调用）
	Ids []uint `json:"ids"` // 订阅用户ID列表（批量删除）
}

type SubscriberMailRequest struct {
	Type       string   `json:"type"`        // 发送类别：all=向全部订阅用户发送，category=向指定分类发送，email=向指定 Email 列表发送
	CategoryId int64    `json:"category_id"` // 分类 ID，type=category 时提供
	Emails     []string `json:"emails"`      // Email 列表，type=email 时提供
	Subject    string   `json:"subject"`     // 邮件标题
	Content    string   `json:"content"`     // 邮件内容，支持使用 anqicms 标签
}

type SubscriberCategoryRequest struct {
	Id    int64  `json:"id"`    // 订阅分类 ID
	Title string `json:"title"` // 订阅分类名称
}

type PluginPushUrlsRequest struct {
	Urls []string `json:"urls"` // 本站的文档链接
}

type TranslateTextLogDeleteRequest struct {
	Id  uint `json:"id"`            // 记录 ID
	All bool `json:"all,omitempty"` // 是否全部
}

type TranslateTextLog struct {
	Id         uint   `json:"id"`          // 记录 ID
	Md5        string `json:"md5" ast:"-"` // md5 的来源是 language-to_language-Text
	Language   string `json:"language"`    // 原语言，默认取主站语言
	ToLanguage string `json:"to_language"` // 译文语言，对应多语言站点语言
	Text       string `json:"text"`        // 原文
	Translated string `json:"translated"`  // 译文
}

type SensitiveWordsRequest []string

type SensitiveWordsCheckRequest struct {
	Title   string `json:"title"`   // 待检查的标题
	Content string `json:"content"` // 待检查的内容
}
