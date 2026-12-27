package model

import (
	"database/sql/driver"
	"encoding/json"
)

type Guestbook struct {
	Id          uint      `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime int64     `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime int64     `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	UserName    string    `json:"user_name" gorm:"column:user_name;type:varchar(250) not null;default:''"`
	Contact     string    `json:"contact" gorm:"column:contact;type:varchar(250) not null;default:''"`
	Content     string    `json:"content" gorm:"column:content;type:text default null"`
	Ip          string    `json:"ip" gorm:"column:ip;type:varchar(32) not null;default:''"`
	Status      int       `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0"` // 状态，0 未处理，1 正常，2 垃圾
	Refer       string    `json:"refer" gorm:"column:refer;type:varchar(250) not null;default:''"`
	SiteId      uint      `json:"site_id" gorm:"column:site_id;type:int(10) unsigned not null;default:0"` // 默认为0 表示本站，如果有ID，表示子站ID
	ExtraData   ExtraData `json:"extra_data" gorm:"column:extra_data;type:longtext default null"`
	// 访问归因（P1 §5.3）：留言提交时由服务端从 _aq_id/_aq_ses Cookie 对应的最近事件解析写入，
	// 不信任客户端提交的归因字段；全部可为空（统计关闭或无事件时）。
	VisitorHash  string `json:"visitor_hash" gorm:"column:visitor_hash;type:char(64) not null;default:''"`
	SessionId    string `json:"session_id" gorm:"column:session_id;type:varchar(64) not null;default:''"`
	ClickId      string `json:"click_id" gorm:"column:click_id;type:varchar(1024) not null;default:''"`
	LandingUrl   string `json:"landing_url" gorm:"column:landing_url;type:varchar(1000) not null;default:''"`
	UtmJson      string `json:"utm_json" gorm:"column:utm_json;type:text"`
	ConsentState string `json:"consent_state" gorm:"column:consent_state;type:varchar(16) not null;default:''"`
	LeadStage    string `json:"lead_stage" gorm:"column:lead_stage;type:varchar(20) not null;default:''"`
	// 人工线索判定（P2 §8 P1「后台留言审核有效/无效」）：lead_stage=qualified|disqualified 时写入，
	// 作为 qualify_lead / disqualify_lead 转化事件与负向回传的数据源；不改 Status 反垃圾语义。
	InvalidReason string `json:"invalid_reason" gorm:"column:invalid_reason;type:varchar(200) not null;default:''"`
	ValidatedAt   int64  `json:"validated_at" gorm:"column:validated_at;type:bigint(20) not null;default:0"`
}

type ExtraData map[string]interface{}

func (e ExtraData) Value() (driver.Value, error) {
	return json.Marshal(e)
}

// Scan 这里不报错
func (e *ExtraData) Scan(data interface{}) error {
	return scanJSON(data, e)
}
