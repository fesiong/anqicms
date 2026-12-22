package model

// GeoQuestion 是 GEO 问题库中的一条监测问题。
//
// 唯一作用域为 (question_hash, locale, place_id, business_id)：同一问题在不同
// 分站 / 业务线 / 语言可以各建一条；归档（status=2）问题仍占用唯一作用域。
type GeoQuestion struct {
	Id           uint   `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	Question     string `json:"question" gorm:"column:question;type:varchar(500);not null;default:''"`
	QuestionHash string `json:"question_hash" gorm:"column:question_hash;type:char(64);not null;default:'';uniqueIndex:uk_geo_question_scope,priority:1"`
	IntentType   string `json:"intent_type" gorm:"column:intent_type;type:varchar(16);not null;default:'other'"`
	FunnelStage  string `json:"funnel_stage" gorm:"column:funnel_stage;type:varchar(16);not null;default:'awareness'"`
	Locale       string `json:"locale" gorm:"column:locale;type:varchar(16);not null;default:'zh-CN';uniqueIndex:uk_geo_question_scope,priority:2"`
	RegionCode   string `json:"region_code" gorm:"column:region_code;type:varchar(32);not null;default:''"`
	PlaceId      uint   `json:"place_id" gorm:"column:place_id;type:int(10) unsigned;not null;default:0;uniqueIndex:uk_geo_question_scope,priority:3;index:idx_geo_question_filter,priority:1"`
	BusinessId   uint   `json:"business_id" gorm:"column:business_id;type:int(10) unsigned;not null;default:0;uniqueIndex:uk_geo_question_scope,priority:4;index:idx_geo_question_filter,priority:2"`
	Priority     uint   `json:"priority" gorm:"column:priority;type:tinyint(3) unsigned;not null;default:2"`
	Status       uint   `json:"status" gorm:"column:status;type:tinyint(3) unsigned;not null;default:1;index:idx_geo_question_status,priority:1;index:idx_geo_question_filter,priority:4"`
	Tags         string `json:"tags" gorm:"column:tags;type:text"`
	TargetUrls   string `json:"target_urls" gorm:"column:target_urls;type:text"`
	OwnerAdminId uint   `json:"owner_admin_id" gorm:"column:owner_admin_id;type:int(10) unsigned;not null;default:0"`
	Notes        string `json:"notes" gorm:"column:notes;type:varchar(1000);not null;default:''"`
	CreatedTime  int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);not null;default:0;autoCreateTime"`
	UpdatedTime  int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);not null;default:0;autoUpdateTime;index:idx_geo_question_status,priority:2"`
}

func (GeoQuestion) TableName() string {
	return "geo_questions"
}
