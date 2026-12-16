package model

// PlacePublishTask 是「定量发布任务」（R-810）：按业务线定时把已生成未发布的
// 草稿绑定到分站发布，LastPlaceId 是分站轮转游标。
//
// QualityChecked / QualityRejected / RejectReasons 是 R-821 的质检失败率与原因
// 分布存储；RejectRate / ReasonDistribution 是只读展示字段（gorm:"-"）。
type PlacePublishTask struct {
	Id              uint   `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	Name            string `json:"name" gorm:"column:name;type:varchar(100);not null;default:''"`
	BizId           uint   `json:"biz_id" gorm:"column:biz_id;type:int(10) unsigned;not null;default:0;index:idx_pub_task_biz"`
	PublishTime     string `json:"publish_time" gorm:"column:publish_time;type:varchar(5);not null;default:'09:00'"`
	DailyCount      uint   `json:"daily_count" gorm:"column:daily_count;type:int(10) unsigned;not null;default:2"`
	TotalPublished  uint   `json:"total_published" gorm:"column:total_published;type:int(10) unsigned;not null;default:0"`
	LastPlaceId     uint   `json:"last_place_id" gorm:"column:last_place_id;type:int(10) unsigned;not null;default:0"` // 轮转游标
	LastPublishTime int64  `json:"last_publish_time" gorm:"column:last_publish_time;type:bigint(20);not null;default:0"`
	ErrorCount      uint   `json:"error_count" gorm:"column:error_count;type:int(10) unsigned;not null;default:0"`
	Status          uint   `json:"status" gorm:"column:status;type:tinyint(1) unsigned;not null;default:1"` // 1启用 0暂停

	// 质检统计（R-821）：QualityChecked/QualityRejected 为最近一次执行的候选数与拒收数。
	QualityChecked  uint   `json:"quality_checked" gorm:"column:quality_checked;type:int(10) unsigned;not null;default:0"`
	QualityRejected uint   `json:"quality_rejected" gorm:"column:quality_rejected;type:int(10) unsigned;not null;default:0"`
	RejectReasons   string `json:"reject_reasons" gorm:"column:reject_reasons;type:text;default:null"`

	RejectRate         float64         `json:"reject_rate" gorm:"-"`
	ReasonDistribution map[string]uint `json:"reason_distribution" gorm:"-"`
}

func (PlacePublishTask) TableName() string {
	return "place_publish_tasks"
}
