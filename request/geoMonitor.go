package request

import "kandaoni.com/anqicms/config"

// GeoMonitorSettingSave 是保存 GEO 监测配置的请求体。
// 端点固定采用部分更新语义：只覆盖请求体里出现的字段。
type GeoMonitorSettingSave struct {
	Open            bool                        `json:"open"`             // 是否启用 GEO 可见度监测
	BrandNames      []string                    `json:"brand_names"`      // 品牌 / 产品别名
	CompetitorNames []string                    `json:"competitor_names"` // 竞品名称列表
	OwnedDomains    []string                    `json:"owned_domains"`    // 额外自有域名
	Platforms       []config.GeoMonitorPlatform `json:"platforms"`        // 可选平台配置（key/label/enabled）
	DefaultLocale   string                      `json:"default_locale"`   // 默认语言，如 zh-CN
	DefaultRegion   string                      `json:"default_region"`   // 默认地区
	MinSampleN      int                         `json:"min_sample_n"`     // 最小样本量（1-100）
}

// GeoQuestionSave 是新建 / 编辑 GEO 问题的请求体（id=0 新建，id>0 部分更新）。
type GeoQuestionSave struct {
	Id           uint     `json:"id"`             // 问题 ID；0 为新建
	Question     string   `json:"question"`       // 问题原文（trim 后 1-500 字符）
	IntentType   string   `json:"intent_type"`    // 意图类型：brand/product/compare/price/region/problem/procurement/reputation/howto/other
	FunnelStage  string   `json:"funnel_stage"`   // 采购阶段：awareness/consideration/decision/post_purchase
	Locale       string   `json:"locale"`         // 语言，默认 zh-CN
	RegionCode   string   `json:"region_code"`    // 区域代码，可空；须匹配 geo_regions.code
	PlaceId      uint     `json:"place_id"`       // 分站 ID，0 表示全站 / 主站
	BusinessId   uint     `json:"business_id"`    // 业务线 ID，0 表示未指定
	Priority     int      `json:"priority"`       // 优先级：1 低 / 2 普通 / 3 高
	Status       int      `json:"status"`         // 状态：1 启用 / 0 暂停 / 2 归档
	Tags         []string `json:"tags"`           // 标签，最多 10 个，每个最长 32 字符
	TargetUrls   []string `json:"target_urls"`    // 目标内容 URL，最多 5 个 http/https
	OwnerAdminId uint     `json:"owner_admin_id"` // 负责人管理员 ID，0 未指定
	Notes        string   `json:"notes"`          // 备注，最长 1000 字符
}

// GeoQuestionStatus 是批量修改问题状态的请求体。
type GeoQuestionStatus struct {
	Ids    []uint `json:"ids"`    // 问题 ID 列表，最多 500 个
	Status int    `json:"status"` // 目标状态：1 启用 / 0 暂停 / 2 归档
}

// GeoCitationInput 是一条引用 URL 输入。
type GeoCitationInput struct {
	Url   string `json:"url"`   // 引用 URL，仅接受 http/https
	Title string `json:"title"` // 引用标题，可空
}

// GeoAnswerSampleSave 是新建 / 编辑 AI 答案样本的请求体（id=0 新建，id>0 部分更新）。
type GeoAnswerSampleSave struct {
	Id                  uint               `json:"id"`                   // 样本 ID；0 为新建
	QuestionId          uint               `json:"question_id"`          // 关联问题 ID
	Platform            string             `json:"platform"`             // 平台 key，须在监测配置 platforms 中存在
	ModelName           string             `json:"model_name"`           // 具体模型 / 模式名，最长 64
	SearchMode          string             `json:"search_mode"`          // 是否开启联网搜索：on/off/unknown
	Locale              string             `json:"locale"`               // 语言，最长 16
	Region              string             `json:"region"`               // 地区，最长 64
	SampledAt           int64              `json:"sampled_at"`           // 采样时间（Unix 秒）
	QueryVariant        string             `json:"query_variant"`        // 实际提问问法，最长 500
	AnswerText          string             `json:"answer_text"`          // 回答原文，最长 100000 字符
	ScreenshotIds       []uint             `json:"screenshot_ids"`       // 截图附件 ID，最多 5 个
	Citations           []GeoCitationInput `json:"citations"`            // 引用列表，最多 30 条
	CitationObservable  bool               `json:"citation_observable"`  // 是否能观察到平台引用来源
	BrandMentioned      *int               `json:"brand_mentioned"`      // 品牌提及：0 否 / 1 是 / 2 待确认
	RecommendationLevel *int               `json:"recommendation_level"` // 推荐层级：0-4 / 9 待确认
	Sentiment           *int               `json:"sentiment"`            // 情感：0 中性 / 1 正面 / 2 负面 / 9 待确认
	AccuracyStatus      *int               `json:"accuracy_status"`      // 事实准确率：0 未核查 / 1 准确 / 2 部分准确 / 3 错误 / 4 无法核验
	Competitors         []string           `json:"competitors"`          // 竞品列表，最多 20 个
	ExternalKey         string             `json:"external_key"`         // CSV 幂等键，最长 128，大小写敏感
	Notes               string             `json:"notes"`                // 备注，最长 1000
	Confirm             *bool              `json:"confirm"`              // 三态确认：省略保持/新建待确认，true 已确认，false 退回待确认
}

// GeoAnswerAnalyze 是自动识别建议的请求体。
type GeoAnswerAnalyze struct {
	QuestionId uint               `json:"question_id"` // 关联问题 ID
	AnswerText string             `json:"answer_text"` // 回答原文
	Citations  []GeoCitationInput `json:"citations"`   // 已有引用列表（可选），仅归一化不修改
}

// GeoSamplesConfirm 是批量确认样本的请求体。
type GeoSamplesConfirm struct {
	Ids []uint `json:"ids"` // 样本 ID 列表，最多 200 个
}

// GeoSampleStatus 是作废 / 恢复样本的请求体。
type GeoSampleStatus struct {
	Id     uint `json:"id"`     // 样本 ID
	Status int  `json:"status"` // 目标状态：0 作废 / 1 恢复
}

// GeoSourceSave 是新建 / 编辑信源的请求体（id=0 新建，id>0 部分更新）。
type GeoSourceSave struct {
	Id            uint   `json:"id"`             // 信源 ID；0 为新建
	Title         string `json:"title"`          // 标题，1-255 字符
	Url           string `json:"url"`            // URL，仅 http/https，最长 1000
	SourceType    string `json:"source_type"`    // 类型：official/media/directory/social/industry/own/other
	Publisher     string `json:"publisher"`      // 发布方 / 账号名，最长 128
	PublishedAt   int64  `json:"published_at"`   // 发布时间（Unix 秒），0 表示未填
	PublishStatus int    `json:"publish_status"` // 发布状态：0 准备中 / 1 已发布 / 2 已收录 / 3 已失效 / 4 待核验
	NextReviewAt  int64  `json:"next_review_at"` // 下次复查时间（Unix 秒），0 表示未设置
	OwnerAdminId  uint   `json:"owner_admin_id"` // 负责人管理员 ID
	Notes         string `json:"notes"`          // 备注，最长 1000
	QuestionIds   []uint `json:"question_ids"`   // 关联问题 ID 列表（省略保持、[] 清空，最多 100）
}

// GeoSourceStatus 是批量修改信源状态的请求体。
type GeoSourceStatus struct {
	Ids    []uint `json:"ids"`    // 信源 ID 列表，最多 500 个
	Status int    `json:"status"` // 目标状态：1 启用 / 2 归档
}

// GeoSourceVerify 是核验信源的请求体。
type GeoSourceVerify struct {
	Id            uint `json:"id"`                       // 信源 ID
	PublishStatus *int `json:"publish_status,omitempty"` // 发布状态；省略保持原值
}
