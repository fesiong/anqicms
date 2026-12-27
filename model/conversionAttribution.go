package model

// 广告转化归因与回传（P2）数据模型，参照 doc/DEEP_RESEARCH_广告咨询转化归因.md §5.2。
//
// 与 stat_event 的关系（§5.4 合并定稿）：
//   - stat_event 是统一事件流水（客户端 pageview/自定义事件 + 服务端业务事件 generate_lead/order_submit 等），
//     已补 lead_id/order_id/currency/source 列；
//   - conversion_touch 只存带 click ID 或 UTM 的触点（首触/末触素材）；
//   - conversion_attribution 是每个转化（lead/order × 阶段）的物化归因结果，可确定性重放；
//   - conversion_postback 是每平台每事件的回传账本（重发复用同一 event_id 保证平台侧幂等）；
//   - conversion_consent 是同意记录账本（追加写，不覆盖历史）。

// ConversionTouch 是广告点击/UTM 触点。
//
// TouchKey 是幂等键（平台+click_id，或 UTM 组合+访客标识的哈希），重复上报只更新最近出现信息；
// ClickKey = sha256(platform|click_id) 用于按 click_id 回查（click_id 列宽 1024 以容纳 TikTok ttclid，
// 不建索引，避免 MySQL 5.7 utf8mb4 索引长度上限；PG/MySQL 都走 click_key 索引）。
type ConversionTouch struct {
	Id           uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	TouchKey     string `json:"-" gorm:"column:touch_key;type:char(32) not null;default:'';uniqueIndex:uk_conv_touch_key"`
	Platform     string `json:"platform" gorm:"column:platform;type:varchar(20) not null;default:'';index:idx_conv_touch_click,priority:1"`
	ClickKey     string `json:"-" gorm:"column:click_key;type:char(64) not null;default:'';index:idx_conv_touch_click,priority:2"`
	ClickId      string `json:"click_id" gorm:"column:click_id;type:varchar(1024) not null;default:''"`
	ClickParam   string `json:"click_param" gorm:"column:click_param;type:varchar(32) not null;default:''"`
	VisitorId    string `json:"visitor_id" gorm:"column:visitor_id;type:varchar(64) not null;default:''"`
	VisitorHash  string `json:"visitor_hash" gorm:"column:visitor_hash;type:char(64) not null;default:'';index:idx_conv_touch_visitor,priority:1"`
	SessionId    string `json:"session_id" gorm:"column:session_id;type:varchar(64) not null;default:'';index:idx_conv_touch_session,priority:1"`
	LandingUrl   string `json:"landing_url" gorm:"column:landing_url;type:varchar(1000) not null;default:''"`
	Referer      string `json:"referer" gorm:"column:referer;type:varchar(1000) not null;default:''"`
	UtmSource    string `json:"utm_source" gorm:"column:utm_source;type:varchar(120) not null;default:''"`
	UtmMedium    string `json:"utm_medium" gorm:"column:utm_medium;type:varchar(120) not null;default:''"`
	UtmCampaign  string `json:"utm_campaign" gorm:"column:utm_campaign;type:varchar(120) not null;default:''"`
	UtmContent   string `json:"utm_content" gorm:"column:utm_content;type:varchar(120) not null;default:''"`
	UtmTerm      string `json:"utm_term" gorm:"column:utm_term;type:varchar(120) not null;default:''"`
	UtmJson      string `json:"utm_json" gorm:"column:utm_json;type:text"`
	CountryCode  string `json:"country_code" gorm:"column:country_code;type:varchar(16) not null;default:''"`
	IpHash       string `json:"-" gorm:"column:ip_hash;type:char(64) not null;default:''"`
	UaHash       string `json:"ua_hash" gorm:"column:ua_hash;type:char(32) not null;default:''"`
	ConsentState string `json:"consent_state" gorm:"column:consent_state;type:varchar(16) not null;default:''"`
	ClickedAt    int64  `json:"clicked_at" gorm:"column:clicked_at;type:bigint(20) not null;default:0;index:idx_conv_touch_visitor,priority:2;index:idx_conv_touch_session,priority:2"`
	CreatedTime  int64  `json:"created_time" gorm:"column:created_time;type:bigint(20) not null;default:0"`
	UpdatedTime  int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (ConversionTouch) TableName() string {
	return "conversion_touch"
}

// ConversionAttribution 是转化归因结果（物化）。
//
// AttrKey 是幂等键（转化事件名 + 归属对象 id 的哈希），重复写入按 upsert 更新；
// EventId 是回传使用的确定性事件 id（conv-<转化名>-<lead|order>-<id>），
// 同一转化重放/重试复用同一个 event_id，与 platform 侧去重口径一致。
type ConversionAttribution struct {
	Id               uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	AttrKey          string `json:"-" gorm:"column:attr_key;type:char(32) not null;default:'';uniqueIndex:uk_conv_attr_key"`
	EventId          string `json:"event_id" gorm:"column:event_id;type:varchar(64) not null;default:'';index:idx_conv_attr_event"`
	ConversionName   string `json:"conversion_name" gorm:"column:conversion_name;type:varchar(32) not null;default:'';index:idx_conv_attr_name,priority:1"`
	LeadId           uint   `json:"lead_id" gorm:"column:lead_id;type:int(10) unsigned not null;default:0;index:idx_conv_attr_lead"`
	OrderId          uint   `json:"order_id" gorm:"column:order_id;type:int(10) unsigned not null;default:0;index:idx_conv_attr_order"`
	UserId           uint   `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index:idx_conv_attr_user"`
	VisitorHash      string `json:"visitor_hash" gorm:"column:visitor_hash;type:char(64) not null;default:''"`
	SessionId        string `json:"session_id" gorm:"column:session_id;type:varchar(64) not null;default:''"`
	Model            string `json:"model" gorm:"column:model;type:varchar(20) not null;default:''"`
	Platform         string `json:"platform" gorm:"column:platform;type:varchar(20) not null;default:'';index:idx_conv_attr_platform"`
	ClickId          string `json:"click_id" gorm:"column:click_id;type:varchar(1024) not null;default:''"`
	TouchId          uint   `json:"touch_id" gorm:"column:touch_id;type:int(10) unsigned not null;default:0"`
	TouchAt          int64  `json:"touch_at" gorm:"column:touch_at;type:bigint(20) not null;default:0"`
	LandingUrl       string `json:"landing_url" gorm:"column:landing_url;type:varchar(1000) not null;default:''"`
	UtmJson          string `json:"utm_json" gorm:"column:utm_json;type:text"`
	ConsentState     string `json:"consent_state" gorm:"column:consent_state;type:varchar(16) not null;default:''"`
	EventValueCents  int64  `json:"event_value_cents" gorm:"column:event_value_cents;type:bigint(20) not null;default:0"`
	Currency         string `json:"currency" gorm:"column:currency;type:varchar(8) not null;default:''"`
	EventAt          int64  `json:"event_at" gorm:"column:event_at;type:bigint(20) not null;default:0;index:idx_conv_attr_name,priority:2"`
	ReconciledStatus string `json:"reconciled_status" gorm:"column:reconciled_status;type:varchar(16) not null;default:''"`
	CreatedTime      int64  `json:"created_time" gorm:"column:created_time;type:bigint(20) not null;default:0"`
	UpdatedTime      int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (ConversionAttribution) TableName() string {
	return "conversion_attribution"
}

// ConversionPostback 是平台回传账本（每平台每事件一行）。
//
// Status 状态机：hold（等待反垃圾/人工复核）→ pending → sending → success / dead；
// cancelled（反垃圾拦截或撤回）、skipped（同意门控/平台规则跳过，保留审计）。
// NextRetryAt 是下次可尝试的 unix 秒（指数退避），AttemptCount 超过上限进 dead。
type ConversionPostback struct {
	Id             uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	Platform       string `json:"platform" gorm:"column:platform;type:varchar(20) not null;default:'';uniqueIndex:uk_conv_postback_platform_event,priority:1"`
	EventId        string `json:"event_id" gorm:"column:event_id;type:varchar(64) not null;default:'';uniqueIndex:uk_conv_postback_platform_event,priority:2;index:idx_conv_postback_event"`
	EventName      string `json:"event_name" gorm:"column:event_name;type:varchar(32) not null;default:''"`
	ConversionName string `json:"conversion_name" gorm:"column:conversion_name;type:varchar(32) not null;default:''"`
	LeadId         uint   `json:"lead_id" gorm:"column:lead_id;type:int(10) unsigned not null;default:0;index:idx_conv_postback_lead"`
	OrderId        uint   `json:"order_id" gorm:"column:order_id;type:int(10) unsigned not null;default:0;index:idx_conv_postback_order"`
	Status         string `json:"status" gorm:"column:status;type:varchar(16) not null;default:'';index:idx_conv_postback_due,priority:1"`
	AttemptCount   int    `json:"attempt_count" gorm:"column:attempt_count;type:int(10) not null;default:0"`
	NextRetryAt    int64  `json:"next_retry_at" gorm:"column:next_retry_at;type:bigint(20) not null;default:0;index:idx_conv_postback_due,priority:2"`
	Endpoint       string `json:"endpoint" gorm:"column:endpoint;type:varchar(500) not null;default:''"`
	RequestJson    string `json:"request_json" gorm:"column:request_json;type:text"`
	ResponseCode   string `json:"response_code" gorm:"column:response_code;type:varchar(64) not null;default:''"`
	ResponseBody   string `json:"response_body" gorm:"column:response_body;type:text"`
	LastError      string `json:"last_error" gorm:"column:last_error;type:varchar(500) not null;default:''"`
	CreatedTime    int64  `json:"created_time" gorm:"column:created_time;type:bigint(20) not null;default:0"`
	UpdatedTime    int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (ConversionPostback) TableName() string {
	return "conversion_postback"
}

// ConversionConsent 是同意记录账本（追加写，撤回追加新行，不覆盖历史）。
type ConversionConsent struct {
	Id           uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	VisitorHash  string `json:"visitor_hash" gorm:"column:visitor_hash;type:char(64) not null;default:'';index:idx_conv_consent_visitor,priority:1"`
	SessionId    string `json:"session_id" gorm:"column:session_id;type:varchar(64) not null;default:''"`
	ConsentState string `json:"consent_state" gorm:"column:consent_state;type:varchar(16) not null;default:''"`
	Region       string `json:"region" gorm:"column:region;type:varchar(32) not null;default:''"`
	GpcSignal    uint   `json:"gpc_signal" gorm:"column:gpc_signal;type:tinyint(1) unsigned not null;default:0"`
	PurposesJson string `json:"purposes_json" gorm:"column:purposes_json;type:text"`
	LegalBasis   string `json:"legal_basis" gorm:"column:legal_basis;type:varchar(32) not null;default:''"`
	TcString     string `json:"tc_string" gorm:"column:tc_string;type:varchar(500) not null;default:''"`
	ProofJson    string `json:"proof_json" gorm:"column:proof_json;type:text"`
	ConsentAt    int64  `json:"consent_at" gorm:"column:consent_at;type:bigint(20) not null;default:0;index:idx_conv_consent_visitor,priority:2"`
	WithdrawnAt  int64  `json:"withdrawn_at" gorm:"column:withdrawn_at;type:bigint(20) not null;default:0"`
	CreatedTime  int64  `json:"created_time" gorm:"column:created_time;type:bigint(20) not null;default:0"`
}

func (ConversionConsent) TableName() string {
	return "conversion_consent"
}
