package model

// GeoSourceAsset 是站外信源台账的一条记录。
//
// url_hash 为归一化 URL 的 SHA-256，同一站点内唯一；归档不影响历史引用统计。
type GeoSourceAsset struct {
	Id            uint   `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	Title         string `json:"title" gorm:"column:title;type:varchar(255);not null;default:''"`
	Url           string `json:"url" gorm:"column:url;type:varchar(1000);not null;default:''"`
	UrlHash       string `json:"url_hash" gorm:"column:url_hash;type:char(64);not null;default:'';uniqueIndex:uk_geo_source_url"`
	SourceType    string `json:"source_type" gorm:"column:source_type;type:varchar(16);not null;default:'other';index:idx_geo_source_type"`
	Publisher     string `json:"publisher" gorm:"column:publisher;type:varchar(128);not null;default:''"`
	PublishedAt   int64  `json:"published_at" gorm:"column:published_at;type:bigint(20);not null;default:0"`
	PublishStatus uint   `json:"publish_status" gorm:"column:publish_status;type:tinyint(3) unsigned;not null;default:0;index:idx_geo_source_status,priority:2"`
	VerifiedAt    int64  `json:"verified_at" gorm:"column:verified_at;type:bigint(20);not null;default:0"`
	NextReviewAt  int64  `json:"next_review_at" gorm:"column:next_review_at;type:bigint(20);not null;default:0;index:idx_geo_source_review"`
	OwnerAdminId  uint   `json:"owner_admin_id" gorm:"column:owner_admin_id;type:int(10) unsigned;not null;default:0"`
	Notes         string `json:"notes" gorm:"column:notes;type:varchar(1000);not null;default:''"`
	Status        uint   `json:"status" gorm:"column:status;type:tinyint(3) unsigned;not null;default:1;index:idx_geo_source_status,priority:1"`
	CreatedTime   int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);not null;default:0;autoCreateTime"`
	UpdatedTime   int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);not null;default:0;autoUpdateTime"`
}

func (GeoSourceAsset) TableName() string {
	return "geo_source_assets"
}

// GeoSourceQuestion 是信源与问题库的多对多关联表。
type GeoSourceQuestion struct {
	Id         uint `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	SourceId   uint `json:"source_id" gorm:"column:source_id;type:int(10) unsigned;not null;default:0;uniqueIndex:uk_geo_source_question,priority:1"`
	QuestionId uint `json:"question_id" gorm:"column:question_id;type:int(10) unsigned;not null;default:0;uniqueIndex:uk_geo_source_question,priority:2;index:idx_geo_source_question_q"`
}

func (GeoSourceQuestion) TableName() string {
	return "geo_source_questions"
}
