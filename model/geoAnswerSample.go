package model

// GeoAnswerSample 是一条 AI 答案样本（人工录入或 CSV 导入）。
//
// question_text 是保存时的当前问题原文快照，防止问题后续修改导致历史不可解释。
// external_key_hash 仅在用户提供 external_key 时写入，NULL 可重复（MySQL 唯一索引语义）。
type GeoAnswerSample struct {
	Id                  uint    `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	QuestionId          uint    `json:"question_id" gorm:"column:question_id;type:int(10) unsigned;not null;default:0;index:idx_geo_sample_question_time,priority:1"`
	QuestionText        string  `json:"question_text" gorm:"column:question_text;type:varchar(500);not null;default:''"`
	Platform            string  `json:"platform" gorm:"column:platform;type:varchar(32);not null;default:'';index:idx_geo_sample_platform,priority:1"`
	ModelName           string  `json:"model_name" gorm:"column:model_name;type:varchar(64);not null;default:''"`
	SearchMode          string  `json:"search_mode" gorm:"column:search_mode;type:varchar(16);not null;default:'unknown'"`
	SampleMode          string  `json:"sample_mode" gorm:"column:sample_mode;type:varchar(16);not null;default:'manual'"`
	Locale              string  `json:"locale" gorm:"column:locale;type:varchar(16);not null;default:''"`
	Region              string  `json:"region" gorm:"column:region;type:varchar(64);not null;default:''"`
	SampledAt           int64   `json:"sampled_at" gorm:"column:sampled_at;type:bigint(20);not null;default:0;index:idx_geo_sample_question_time,priority:2"`
	SampledDate         string  `json:"sampled_date" gorm:"column:sampled_date;type:varchar(10);not null;default:'';index:idx_geo_sample_status,priority:3;index:idx_geo_sample_platform,priority:2"`
	QueryVariant        string  `json:"query_variant" gorm:"column:query_variant;type:varchar(500);not null;default:''"`
	AnswerText          string  `json:"answer_text" gorm:"column:answer_text;type:longtext;not null"`
	ScreenshotIds       string  `json:"screenshot_ids" gorm:"column:screenshot_ids;type:text"`
	CitationObservable  uint    `json:"citation_observable" gorm:"column:citation_observable;type:tinyint(1);not null;default:0"`
	BrandMentioned      uint    `json:"brand_mentioned" gorm:"column:brand_mentioned;type:tinyint(3) unsigned;not null;default:2"`
	RecommendationLevel uint    `json:"recommendation_level" gorm:"column:recommendation_level;type:tinyint(3) unsigned;not null;default:9"`
	Sentiment           uint    `json:"sentiment" gorm:"column:sentiment;type:tinyint(3) unsigned;not null;default:9"`
	AccuracyStatus      uint    `json:"accuracy_status" gorm:"column:accuracy_status;type:tinyint(3) unsigned;not null;default:0"`
	Competitors         string  `json:"competitors" gorm:"column:competitors;type:text"`
	ExternalKeyHash     *string `json:"external_key_hash" gorm:"column:external_key_hash;type:char(64);uniqueIndex:uk_geo_sample_external"`
	Status              uint    `json:"status" gorm:"column:status;type:tinyint(3) unsigned;not null;default:1;index:idx_geo_sample_status,priority:1"`
	AnalysisStatus      uint    `json:"analysis_status" gorm:"column:analysis_status;type:tinyint(3) unsigned;not null;default:0;index:idx_geo_sample_status,priority:2"`
	CollectorAdminId    uint    `json:"collector_admin_id" gorm:"column:collector_admin_id;type:int(10) unsigned;not null;default:0"`
	Notes               string  `json:"notes" gorm:"column:notes;type:varchar(1000);not null;default:''"`
	CreatedTime         int64   `json:"created_time" gorm:"column:created_time;type:bigint(20);not null;default:0;autoCreateTime"`
	UpdatedTime         int64   `json:"updated_time" gorm:"column:updated_time;type:bigint(20);not null;default:0;autoUpdateTime"`
}

func (GeoAnswerSample) TableName() string {
	return "geo_answer_samples"
}

// GeoCitation 是某条样本的一条回答引用 URL。
//
// 同一 sample_id 内按 url_hash 去重；is_own 由服务端按自有域名集合精确匹配计算，
// 不接收客户端传值。
type GeoCitation struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	SampleId    uint   `json:"sample_id" gorm:"column:sample_id;type:int(10) unsigned;not null;default:0;uniqueIndex:uk_geo_citation_sample_url,priority:1;index:idx_geo_citation_sample_own,priority:1"`
	Url         string `json:"url" gorm:"column:url;type:varchar(1000);not null;default:''"`
	UrlHash     string `json:"url_hash" gorm:"column:url_hash;type:char(64);not null;default:'';uniqueIndex:uk_geo_citation_sample_url,priority:2;index:idx_geo_citation_url_hash"`
	Domain      string `json:"domain" gorm:"column:domain;type:varchar(255);not null;default:''"`
	Title       string `json:"title" gorm:"column:title;type:varchar(500);not null;default:''"`
	IsOwn       uint   `json:"is_own" gorm:"column:is_own;type:tinyint(1);not null;default:0;index:idx_geo_citation_sample_own,priority:2"`
	CreatedTime int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);not null;default:0;autoCreateTime"`
}

func (GeoCitation) TableName() string {
	return "geo_citations"
}
