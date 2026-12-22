package response

import "kandaoni.com/anqicms/config"

// GeoMetric 是 GEO 可见度指标的统一结构。
// rate 为 0-1（保留 4 位小数）；分母为 0 时 rate=null；delta_pp 单位为百分点。
type GeoMetric struct {
	Numerator    int      `json:"numerator"`
	Denominator  int      `json:"denominator"`
	Rate         *float64 `json:"rate"`
	DeltaPP      *float64 `json:"delta_pp"`
	Insufficient bool     `json:"insufficient"`
}

// GeoCountMetric 是计数型指标（带样本不足标识）。
type GeoCountMetric struct {
	Value        int  `json:"value"`
	Insufficient bool `json:"insufficient"`
}

// GeoFilterOption 是 GEO 页面筛选下拉（分站/业务线）的选项。
type GeoFilterOption struct {
	Id    uint   `json:"id"`
	Label string `json:"label"`
}

// GeoMonitorSetting 是 GET /plugin/geo/monitor/setting 的返回结构：
// 配置本体 + 运行期只读的 effective_* 字段 + 前端筛选/时区所需的运行期元信息。
type GeoMonitorSetting struct {
	config.GeoMonitorConfig
	EffectiveBrandNames   []string          `json:"effective_brand_names"`
	EffectiveOwnedDomains []string          `json:"effective_owned_domains"`
	Timezone              string            `json:"timezone"`
	Now                   int64             `json:"now"`
	Places                []GeoFilterOption `json:"places"`
	Businesses            []GeoFilterOption `json:"businesses"`
	Locales               []string          `json:"locales"`
}

// GeoImportError 是 CSV 导入的单行错误。
type GeoImportError struct {
	Row     int    `json:"row"`
	Field   string `json:"field"`
	Message string `json:"message"`
}

// GeoImportResult 是问题 / 样本 CSV 导入的统一统计结构。
type GeoImportResult struct {
	Total     int              `json:"total"`
	Created   int              `json:"created"`
	Duplicate int              `json:"duplicate"`
	Invalid   int              `json:"invalid"`
	Committed int              `json:"committed"`
	Errors    []GeoImportError `json:"errors"`
}

// GeoQuestionRow 是问题列表的一行（含列表聚合字段）。
type GeoQuestionRow struct {
	Id                 uint       `json:"id"`
	Question           string     `json:"question"`
	IntentType         string     `json:"intent_type"`
	FunnelStage        string     `json:"funnel_stage"`
	Locale             string     `json:"locale"`
	RegionCode         string     `json:"region_code"`
	PlaceId            uint       `json:"place_id"`
	BusinessId         uint       `json:"business_id"`
	Priority           int        `json:"priority"`
	Status             int        `json:"status"`
	Tags               []string   `json:"tags"`
	TargetUrls         []string   `json:"target_urls"`
	OwnerAdminId       uint       `json:"owner_admin_id"`
	Notes              string     `json:"notes"`
	CreatedTime        int64      `json:"created_time"`
	UpdatedTime        int64      `json:"updated_time"`
	ValidSampleCount   int        `json:"valid_sample_count"`
	PendingSampleCount int        `json:"pending_sample_count"`
	Platforms          []string   `json:"platforms"`
	LastSampledAt      int64      `json:"last_sampled_at"`
	RecentMentionRate  *GeoMetric `json:"recent_mention_rate"`
}

// GeoAnalyzeCitation 是自动识别返回的一条引用归一化结果。
type GeoAnalyzeCitation struct {
	Url           string `json:"url"`
	NormalizedUrl string `json:"normalized_url"`
	Domain        string `json:"domain"`
	IsOwn         bool   `json:"is_own"`
}

// GeoAnswerAnalyzeResult 是 POST /plugin/geo/sample/analyze 的返回结构（只给建议，不写库）。
type GeoAnswerAnalyzeResult struct {
	SuggestedBrandMentioned bool                 `json:"suggested_brand_mentioned"`
	SuggestedCompetitors    []string             `json:"suggested_competitors"`
	SuggestedCitations      []GeoAnalyzeCitation `json:"suggested_citations"`
	ExistingCitations       []GeoAnalyzeCitation `json:"existing_citations"`
}

// GeoSampleCitationView 是样本详情中的一条引用。
type GeoSampleCitationView struct {
	Id          uint   `json:"id"`
	Url         string `json:"url"`
	Title       string `json:"title"`
	Domain      string `json:"domain"`
	IsOwn       bool   `json:"is_own"`
	SourceId    uint   `json:"source_id"`
	SourceTitle string `json:"source_title"`
}

// GeoSampleScreenshot 是样本详情中的一张截图。
type GeoSampleScreenshot struct {
	Id       uint   `json:"id"`
	FileName string `json:"file_name"`
	Url      string `json:"url"`
}

// GeoAnswerSampleRow 是样本列表的一行（不含完整 answer_text）。
type GeoAnswerSampleRow struct {
	Id                  uint   `json:"id"`
	QuestionId          uint   `json:"question_id"`
	QuestionText        string `json:"question_text"`
	Platform            string `json:"platform"`
	PlatformLabel       string `json:"platform_label"`
	SampleMode          string `json:"sample_mode"`
	SampledAt           int64  `json:"sampled_at"`
	SampledDate         string `json:"sampled_date"`
	RecommendationLevel int    `json:"recommendation_level"`
	BrandMentioned      int    `json:"brand_mentioned"`
	CitationObservable  bool   `json:"citation_observable"`
	HasOwnCitation      bool   `json:"has_own_citation"`
	AccuracyStatus      int    `json:"accuracy_status"`
	AnalysisStatus      int    `json:"analysis_status"`
	Status              int    `json:"status"`
	ScreenshotCount     int    `json:"screenshot_count"`
	CreatedTime         int64  `json:"created_time"`
	UpdatedTime         int64  `json:"updated_time"`
}

// GeoAnswerSampleDetail 是样本详情（含完整答案文本、引用、截图与全部分析字段）。
type GeoAnswerSampleDetail struct {
	GeoAnswerSampleRow
	ModelName        string                  `json:"model_name"`
	SearchMode       string                  `json:"search_mode"`
	Locale           string                  `json:"locale"`
	Region           string                  `json:"region"`
	QueryVariant     string                  `json:"query_variant"`
	AnswerText       string                  `json:"answer_text"`
	ScreenshotIds    []uint                  `json:"screenshot_ids"`
	Screenshots      []GeoSampleScreenshot   `json:"screenshots"`
	Citations        []GeoSampleCitationView `json:"citations"`
	Sentiment        int                     `json:"sentiment"`
	Competitors      []string                `json:"competitors"`
	CollectorAdminId uint                    `json:"collector_admin_id"`
	Notes            string                  `json:"notes"`
}

// GeoSourceAssetRow 是信源列表的一行（含引用与关联问题聚合）。
type GeoSourceAssetRow struct {
	Id                  uint   `json:"id"`
	Title               string `json:"title"`
	Url                 string `json:"url"`
	UrlHash             string `json:"url_hash"`
	SourceType          string `json:"source_type"`
	Publisher           string `json:"publisher"`
	PublishedAt         int64  `json:"published_at"`
	PublishStatus       int    `json:"publish_status"`
	VerifiedAt          int64  `json:"verified_at"`
	NextReviewAt        int64  `json:"next_review_at"`
	OwnerAdminId        uint   `json:"owner_admin_id"`
	Notes               string `json:"notes"`
	Status              int    `json:"status"`
	CreatedTime         int64  `json:"created_time"`
	UpdatedTime         int64  `json:"updated_time"`
	LinkedQuestionCount int64  `json:"linked_question_count"`
	CitedSampleCount    int64  `json:"cited_sample_count"`
	CitedQuestionCount  int64  `json:"cited_question_count"`
	LastCitedAt         int64  `json:"last_cited_at"`
	QuestionIds         []uint `json:"question_ids,omitempty"`
}

// GeoOverviewRange 是看板实际查询的日期范围与对比周期。
type GeoOverviewRange struct {
	DateFrom    string `json:"date_from"`
	DateTo      string `json:"date_to"`
	CompareFrom string `json:"compare_from"`
	CompareTo   string `json:"compare_to"`
}

// GeoOverviewSummary 是看板顶部汇总指标。
type GeoOverviewSummary struct {
	ValidSamples              GeoCountMetric `json:"valid_samples"`
	PendingSamples            GeoCountMetric `json:"pending_samples"`
	MentionRate               GeoMetric      `json:"mention_rate"`
	CandidateRate             GeoMetric      `json:"candidate_rate"`
	RecommendationRate        GeoMetric      `json:"recommendation_rate"`
	OwnCitationRate           GeoMetric      `json:"own_citation_rate"`
	CitationObservableSamples GeoCountMetric `json:"citation_observable_samples"`
	AccuracyRate              GeoMetric      `json:"accuracy_rate"`
	FactErrorSamples          GeoCountMetric `json:"fact_error_samples"`
}

// GeoPlatformMetricRow 是看板按平台拆分的指标行。
type GeoPlatformMetricRow struct {
	Platform           string    `json:"platform"`
	Label              string    `json:"label"`
	Enabled            bool      `json:"enabled"`
	ValidSamples       int       `json:"valid_samples"`
	MentionRate        GeoMetric `json:"mention_rate"`
	CandidateRate      GeoMetric `json:"candidate_rate"`
	RecommendationRate GeoMetric `json:"recommendation_rate"`
	OwnCitationRate    GeoMetric `json:"own_citation_rate"`
	AccuracyRate       GeoMetric `json:"accuracy_rate"`
}

// GeoIntentMetricRow 是看板按意图类型拆分的指标行。
type GeoIntentMetricRow struct {
	IntentType         string    `json:"intent_type"`
	ValidSamples       int       `json:"valid_samples"`
	MentionRate        GeoMetric `json:"mention_rate"`
	CandidateRate      GeoMetric `json:"candidate_rate"`
	RecommendationRate GeoMetric `json:"recommendation_rate"`
}

// GeoTrendPoint 是趋势图的一个日 / 周数据点。
type GeoTrendPoint struct {
	Date               string    `json:"date"`
	ValidSamples       int       `json:"valid_samples"`
	MentionRate        GeoMetric `json:"mention_rate"`
	RecommendationRate GeoMetric `json:"recommendation_rate"`
}

// GeoCoverage 是问题覆盖与待确认样本统计。
type GeoCoverage struct {
	ActiveQuestions    int64 `json:"active_questions"`
	SampledQuestions   int64 `json:"sampled_questions"`
	UnsampledQuestions int64 `json:"unsampled_questions"`
	PendingSamples     int64 `json:"pending_samples"`
}

// GeoLatestAudit 是看板展示的最新一次 GEO 就绪度审计摘要。
type GeoLatestAudit struct {
	Id           uint    `json:"id"`
	Score        float64 `json:"score"`
	Grade        string  `json:"grade"`
	VetoFailed   int     `json:"veto_failed"`
	Status       int     `json:"status"`
	FailReason   string  `json:"fail_reason"`
	CheckVersion string  `json:"check_version"`
	CreatedTime  int64   `json:"created_time"`
}

// GeoCrawlVendorSummary 是 AI 抓取 7 日汇总的一行。
type GeoCrawlVendorSummary struct {
	Vendor   string `json:"vendor"`
	Kind     string `json:"kind"`
	Requests int64  `json:"requests"`
}

// GeoCrawl7d 是最近 7 个自然日 AI 抓取汇总（仅作现状参考）。
type GeoCrawl7d struct {
	Requests int64                   `json:"requests"`
	ByVendor []GeoCrawlVendorSummary `json:"by_vendor"`
}

// GeoOverview 是 GET /plugin/geo/overview 的完整响应。
type GeoOverview struct {
	Range       GeoOverviewRange       `json:"range"`
	Summary     GeoOverviewSummary     `json:"summary"`
	ByPlatform  []GeoPlatformMetricRow `json:"by_platform"`
	ByIntent    []GeoIntentMetricRow   `json:"by_intent"`
	Trend       []GeoTrendPoint        `json:"trend"`
	Coverage    GeoCoverage            `json:"coverage"`
	LatestAudit *GeoLatestAudit        `json:"latest_audit"`
	Crawl7d     GeoCrawl7d             `json:"crawl_7d"`
}
