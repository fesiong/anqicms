package model

// StatEvent 是前端运行时信标上报的原始访问/事件流水。
//
// 与旧的访问日志文件（provider.StatisticLog）并存：旧日志只够看总量，
// 新链路把页面 URL、来源、UTM/click ID、访客/会话 ID 一起落库，
// 供来源归因与页面级报表使用。一个 event_id 唯一，客户端重试幂等。
type StatEvent struct {
	Id           uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	EventId      string `json:"event_id" gorm:"column:event_id;type:varchar(64) not null;default:'';uniqueIndex:uk_stat_event_event_id"`
	EventName    string `json:"event_name" gorm:"column:event_name;type:varchar(40) not null;default:'';index:idx_stat_event_day_event,priority:2"`
	EventValue   string `json:"event_value" gorm:"column:event_value;type:varchar(255) not null;default:''"`
	VisitorId    string `json:"visitor_id" gorm:"column:visitor_id;type:varchar(64) not null;default:'';index:idx_stat_event_visitor_at,priority:1"`
	VisitorHash  string `json:"visitor_hash" gorm:"column:visitor_hash;type:char(64) not null;default:''"`
	SessionId    string `json:"session_id" gorm:"column:session_id;type:varchar(64) not null;default:'';index:idx_stat_event_session_at,priority:1"`
	PvId         string `json:"pv_id" gorm:"column:pv_id;type:varchar(64) not null;default:''"`
	Url          string `json:"url" gorm:"column:url;type:varchar(1000) not null;default:''"`
	UrlKey       string `json:"url_key" gorm:"column:url_key;type:char(32) not null;default:'';index:idx_stat_event_url_day,priority:1"`
	UrlPath      string `json:"url_path" gorm:"column:url_path;type:varchar(500) not null;default:''"`
	PageId       uint   `json:"page_id" gorm:"column:page_id;type:int(10) unsigned not null;default:0"`
	PageType     string `json:"page_type" gorm:"column:page_type;type:varchar(20) not null;default:''"`
	CategoryId   uint   `json:"category_id" gorm:"column:category_id;type:int(10) unsigned not null;default:0"`
	ModuleId     uint   `json:"module_id" gorm:"column:module_id;type:int(10) unsigned not null;default:0"`
	UserId       uint   `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index:idx_stat_event_user"`
	LeadId       uint   `json:"lead_id" gorm:"column:lead_id;type:int(10) unsigned not null;default:0;index:idx_stat_event_lead"`
	OrderId      uint   `json:"order_id" gorm:"column:order_id;type:int(10) unsigned not null;default:0;index:idx_stat_event_order"`
	Source       string `json:"source" gorm:"column:source;type:varchar(16) not null;default:''"`
	Currency     string `json:"currency" gorm:"column:currency;type:varchar(8) not null;default:''"`
	Referrer     string `json:"referrer" gorm:"column:referrer;type:varchar(1000) not null;default:''"`
	ReferrerHost string `json:"referrer_host" gorm:"column:referrer_host;type:varchar(120) not null;default:''"`
	Channel      string `json:"channel" gorm:"column:channel;type:varchar(16) not null;default:''"`
	UtmSource    string `json:"utm_source" gorm:"column:utm_source;type:varchar(120) not null;default:''"`
	UtmMedium    string `json:"utm_medium" gorm:"column:utm_medium;type:varchar(120) not null;default:''"`
	UtmCampaign  string `json:"utm_campaign" gorm:"column:utm_campaign;type:varchar(120) not null;default:''"`
	UtmContent   string `json:"utm_content" gorm:"column:utm_content;type:varchar(120) not null;default:''"`
	UtmTerm      string `json:"utm_term" gorm:"column:utm_term;type:varchar(120) not null;default:''"`
	Platform     string `json:"platform" gorm:"column:platform;type:varchar(20) not null;default:''"`
	ClickId      string `json:"click_id" gorm:"column:click_id;type:varchar(1024) not null;default:''"`
	Device       string `json:"device" gorm:"column:device;type:varchar(24) not null;default:''"`
	Browser      string `json:"browser" gorm:"column:browser;type:varchar(32) not null;default:''"`
	Os           string `json:"os" gorm:"column:os;type:varchar(32) not null;default:''"`
	Viewport     string `json:"viewport" gorm:"column:viewport;type:varchar(24) not null;default:''"`
	Country      string `json:"country" gorm:"column:country;type:varchar(64) not null;default:''"`
	Region       string `json:"region" gorm:"column:region;type:varchar(64) not null;default:''"`
	City         string `json:"city" gorm:"column:city;type:varchar(64) not null;default:''"`
	Ip           string `json:"ip" gorm:"column:ip;type:varchar(64) not null;default:''"`
	IpHash       string `json:"-" gorm:"column:ip_hash;type:char(64) not null;default:''"`
	UaHash       string `json:"ua_hash" gorm:"column:ua_hash;type:char(32) not null;default:''"`
	ConsentState string `json:"consent_state" gorm:"column:consent_state;type:varchar(16) not null;default:''"`
	IsNewVisitor uint   `json:"is_new_visitor" gorm:"column:is_new_visitor;type:tinyint(1) unsigned not null;default:0"`
	EventAt      int64  `json:"event_at" gorm:"column:event_at;type:bigint(20) not null;default:0;index:idx_stat_event_visitor_at,priority:2;index:idx_stat_event_session_at,priority:2;index:idx_stat_event_event_at"`
	CreatedTime  int64  `json:"created_time" gorm:"column:created_time;type:bigint(20) not null;default:0"`
	DayKey       uint   `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;index:idx_stat_event_day_event,priority:1;index:idx_stat_event_url_day,priority:2"`
	ExtraJson    string `json:"extra_json" gorm:"column:extra_json;type:text"`
}

func (StatEvent) TableName() string {
	return "stat_event"
}

// StatDaily 是站点按日汇总的访问指标。
type StatDaily struct {
	Id          uint  `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	DayKey      uint  `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_daily_day"`
	Pv          int64 `json:"pv" gorm:"column:pv;type:bigint(20) not null;default:0"`
	Visitors    int64 `json:"visitors" gorm:"column:visitors;type:bigint(20) not null;default:0"`
	Sessions    int64 `json:"sessions" gorm:"column:sessions;type:bigint(20) not null;default:0"`
	Bounces     int64 `json:"bounces" gorm:"column:bounces;type:bigint(20) not null;default:0"`
	Events      int64 `json:"events" gorm:"column:events;type:bigint(20) not null;default:0"`
	DurationSum int64 `json:"duration_sum" gorm:"column:duration_sum;type:bigint(20) not null;default:0"`
	NewVisitors int64 `json:"new_visitors" gorm:"column:new_visitors;type:bigint(20) not null;default:0"`
	UpdatedTime int64 `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatDaily) TableName() string {
	return "stat_daily"
}

// StatPageDaily 是页面级按日聚合（按归一化路径 url_key 分组）。
type StatPageDaily struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	DayKey      uint   `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_page_day_url,priority:1"`
	UrlKey      string `json:"url_key" gorm:"column:url_key;type:char(32) not null;default:'';uniqueIndex:uk_stat_page_day_url,priority:2"`
	UrlPath     string `json:"url_path" gorm:"column:url_path;type:varchar(500) not null;default:''"`
	PageId      uint   `json:"page_id" gorm:"column:page_id;type:int(10) unsigned not null;default:0"`
	Pv          int64  `json:"pv" gorm:"column:pv;type:bigint(20) not null;default:0"`
	Visitors    int64  `json:"visitors" gorm:"column:visitors;type:bigint(20) not null;default:0"`
	Entries     int64  `json:"entries" gorm:"column:entries;type:bigint(20) not null;default:0"`
	Exits       int64  `json:"exits" gorm:"column:exits;type:bigint(20) not null;default:0"`
	Bounces     int64  `json:"bounces" gorm:"column:bounces;type:bigint(20) not null;default:0"`
	DurationSum int64  `json:"duration_sum" gorm:"column:duration_sum;type:bigint(20) not null;default:0"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatPageDaily) TableName() string {
	return "stat_page_daily"
}

// StatRefDaily 是来源归因按日聚合（渠道 + 引荐域名）。
type StatRefDaily struct {
	Id           uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	DayKey       uint   `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_ref_day_dim,priority:1"`
	Channel      string `json:"channel" gorm:"column:channel;type:varchar(16) not null;default:'';uniqueIndex:uk_stat_ref_day_dim,priority:2"`
	ReferrerHost string `json:"referrer_host" gorm:"column:referrer_host;type:varchar(120) not null;default:'';uniqueIndex:uk_stat_ref_day_dim,priority:3"`
	Pv           int64  `json:"pv" gorm:"column:pv;type:bigint(20) not null;default:0"`
	Visitors     int64  `json:"visitors" gorm:"column:visitors;type:bigint(20) not null;default:0"`
	Sessions     int64  `json:"sessions" gorm:"column:sessions;type:bigint(20) not null;default:0"`
	UpdatedTime  int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatRefDaily) TableName() string {
	return "stat_ref_daily"
}

// StatCampaignDaily 是活动/UTM/广告平台归因按日聚合。
type StatCampaignDaily struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	DayKey      uint   `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_campaign_day_key,priority:1"`
	CampaignKey string `json:"-" gorm:"column:campaign_key;type:char(32) not null;default:'';uniqueIndex:uk_stat_campaign_day_key,priority:2"`
	Platform    string `json:"platform" gorm:"column:platform;type:varchar(20) not null;default:''"`
	Source      string `json:"source" gorm:"column:source;type:varchar(120) not null;default:''"`
	Medium      string `json:"medium" gorm:"column:medium;type:varchar(120) not null;default:''"`
	Campaign    string `json:"campaign" gorm:"column:campaign;type:varchar(120) not null;default:''"`
	Content     string `json:"content" gorm:"column:content;type:varchar(120) not null;default:''"`
	Term        string `json:"term" gorm:"column:term;type:varchar(120) not null;default:''"`
	Pv          int64  `json:"pv" gorm:"column:pv;type:bigint(20) not null;default:0"`
	Visitors    int64  `json:"visitors" gorm:"column:visitors;type:bigint(20) not null;default:0"`
	Sessions    int64  `json:"sessions" gorm:"column:sessions;type:bigint(20) not null;default:0"`
	Conversions int64  `json:"conversions" gorm:"column:conversions;type:bigint(20) not null;default:0"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatCampaignDaily) TableName() string {
	return "stat_campaign_daily"
}

// StatDeviceDaily 是设备维度按日聚合（day_key + device/browser/os）。
// 维度列宽受控（device ≤24、browser/os ≤32），唯一键总宽 < 300 字节。
type StatDeviceDaily struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	DayKey      uint   `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_device_daily_dim,priority:1"`
	Device      string `json:"device" gorm:"column:device;type:varchar(24) not null;default:'';uniqueIndex:uk_stat_device_daily_dim,priority:2"`
	Browser     string `json:"browser" gorm:"column:browser;type:varchar(32) not null;default:'';uniqueIndex:uk_stat_device_daily_dim,priority:3"`
	Os          string `json:"os" gorm:"column:os;type:varchar(32) not null;default:'';uniqueIndex:uk_stat_device_daily_dim,priority:4"`
	Pv          int64  `json:"pv" gorm:"column:pv;type:bigint(20) not null;default:0"`
	Visitors    int64  `json:"visitors" gorm:"column:visitors;type:bigint(20) not null;default:0"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatDeviceDaily) TableName() string {
	return "stat_device_daily"
}

// StatGeoDaily 是国家/省/市维度按日聚合（GeoIP 缺失时维度为空串）。
type StatGeoDaily struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	DayKey      uint   `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_geo_daily_dim,priority:1"`
	Country     string `json:"country" gorm:"column:country;type:varchar(64) not null;default:'';uniqueIndex:uk_stat_geo_daily_dim,priority:2"`
	Region      string `json:"region" gorm:"column:region;type:varchar(64) not null;default:'';uniqueIndex:uk_stat_geo_daily_dim,priority:3"`
	City        string `json:"city" gorm:"column:city;type:varchar(64) not null;default:'';uniqueIndex:uk_stat_geo_daily_dim,priority:4"`
	Pv          int64  `json:"pv" gorm:"column:pv;type:bigint(20) not null;default:0"`
	Visitors    int64  `json:"visitors" gorm:"column:visitors;type:bigint(20) not null;default:0"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatGeoDaily) TableName() string {
	return "stat_geo_daily"
}

// StatEventDaily 是事件名 + 页面维度按日聚合（事件明细/自定义事件报表）。
type StatEventDaily struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	DayKey      uint   `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_event_daily_dim,priority:1"`
	EventName   string `json:"event_name" gorm:"column:event_name;type:varchar(40) not null;default:'';uniqueIndex:uk_stat_event_daily_dim,priority:2"`
	UrlKey      string `json:"url_key" gorm:"column:url_key;type:char(32) not null;default:'';uniqueIndex:uk_stat_event_daily_dim,priority:3"`
	Count       int64  `json:"count" gorm:"column:count;type:bigint(20) not null;default:0"`
	Visitors    int64  `json:"visitors" gorm:"column:visitors;type:bigint(20) not null;default:0"`
	ValueSum    int64  `json:"value_sum" gorm:"column:value_sum;type:bigint(20) not null;default:0"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatEventDaily) TableName() string {
	return "stat_event_daily"
}

// StatGoal 是站点级转化目标定义（rollup 时派生 stat_goal_daily，不新增写入路径）。
//
// match_type 语义：
//   - event_match：事件名等于 pattern（如 generate_lead）；
//   - url_match：事件归一化路径等于 pattern，或以 * 结尾时按前缀匹配（任意事件）；
//   - pageview_event：仅页面浏览（pageview）且路径命中 pattern（同 url_match 规则）。
type StatGoal struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	Name        string `json:"name" gorm:"column:name;type:varchar(120) not null;default:''"`
	MatchType   string `json:"match_type" gorm:"column:match_type;type:varchar(20) not null;default:''"`
	Pattern     string `json:"pattern" gorm:"column:pattern;type:varchar(500) not null;default:''"`
	Value       int64  `json:"value" gorm:"column:value;type:bigint(20) not null;default:0"`
	Active      bool   `json:"active" gorm:"column:active;type:tinyint(1) not null;default:1"`
	CreatedTime int64  `json:"created_time" gorm:"column:created_time;type:bigint(20) not null;default:0"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatGoal) TableName() string {
	return "stat_goal"
}

// StatGoalDaily 是目标达成按日聚合：conversions 是按会话去重的达成次数。
type StatGoalDaily struct {
	Id          uint  `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	DayKey      uint  `json:"day_key" gorm:"column:day_key;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_goal_daily_dim,priority:1"`
	GoalId      uint  `json:"goal_id" gorm:"column:goal_id;type:int(10) unsigned not null;default:0;uniqueIndex:uk_stat_goal_daily_dim,priority:2"`
	Conversions int64 `json:"conversions" gorm:"column:conversions;type:bigint(20) not null;default:0"`
	Visitors    int64 `json:"visitors" gorm:"column:visitors;type:bigint(20) not null;default:0"`
	ValueSum    int64 `json:"value_sum" gorm:"column:value_sum;type:bigint(20) not null;default:0"`
	UpdatedTime int64 `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0"`
}

func (StatGoalDaily) TableName() string {
	return "stat_goal_daily"
}

// StatIdentity 是访问侧（visitor/session）与业务实体（用户/留言/订单）的关联表（§5.3）。
//
// 全部由服务端写入（登录成功/留言提交/下单），用于「内容表现」与
// 「任一留言/订单反查落地页、渠道、UTM/click ID」。
type StatIdentity struct {
	Id           uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	VisitorId    string `json:"visitor_id" gorm:"column:visitor_id;type:varchar(64) not null;default:'';index:idx_stat_identity_visitor,priority:1;index:idx_stat_identity_visitor_time,priority:1"`
	VisitorHash  string `json:"visitor_hash" gorm:"column:visitor_hash;type:char(64) not null;default:'';index:idx_stat_identity_visitor_hash"`
	SessionId    string `json:"session_id" gorm:"column:session_id;type:varchar(64) not null;default:'';index:idx_stat_identity_session"`
	UserId       uint   `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index:idx_stat_identity_user"`
	LeadId       uint   `json:"lead_id" gorm:"column:lead_id;type:int(10) unsigned not null;default:0;index:idx_stat_identity_lead"`
	OrderId      uint   `json:"order_id" gorm:"column:order_id;type:int(10) unsigned not null;default:0;index:idx_stat_identity_order"`
	PageId       uint   `json:"page_id" gorm:"column:page_id;type:int(10) unsigned not null;default:0;index:idx_stat_identity_page"`
	Platform     string `json:"platform" gorm:"column:platform;type:varchar(20) not null;default:''"`
	ClickId      string `json:"click_id" gorm:"column:click_id;type:varchar(255) not null;default:'';index:idx_stat_identity_click"`
	LandingUrl   string `json:"landing_url" gorm:"column:landing_url;type:varchar(1000) not null;default:''"`
	UtmJson      string `json:"utm_json" gorm:"column:utm_json;type:text"`
	ConsentState string `json:"consent_state" gorm:"column:consent_state;type:varchar(16) not null;default:''"`
	CreatedTime  int64  `json:"created_time" gorm:"column:created_time;type:bigint(20) not null;default:0;index:idx_stat_identity_created,priority:1"`
	UpdatedTime  int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20) not null;default:0;index:idx_stat_identity_visitor_time,priority:2"`
}

func (StatIdentity) TableName() string {
	return "stat_identity"
}
