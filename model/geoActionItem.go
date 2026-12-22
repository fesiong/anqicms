package model

// GeoActionItem 是 GEO 整改任务 / 内容联动条目（规格 5.7 / 7.6，P1）。
//
// 来源入口全部是显式人工操作，不自动生成任务：审计失败项、问题详情、样本详情、
// 信源到期复查均可转成一条整改任务。source_type 落库 tinyint，API 层使用字符串
// 枚举并双向映射：1=audit, 2=question, 3=sample, 4=source, 5=manual。
//
// 来源 ID 允许为 0；但创建时非 manual 类型必须至少一个来源 ID 非 0（编辑合并后
// 同样校验），manual 任务可以不带任何来源。
type GeoActionItem struct {
	Id           uint   `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	CreatedTime  int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);not null;default:0;autoCreateTime"`
	UpdatedTime  int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);not null;default:0;autoUpdateTime"`
	SourceType   uint8  `json:"source_type" gorm:"column:source_type;type:tinyint(3) unsigned;not null;default:5"`
	AuditId      uint   `json:"audit_id" gorm:"column:audit_id;type:int(10) unsigned;not null;default:0;index:idx_geo_action_audit_check,priority:1"`
	CheckId      string `json:"check_id" gorm:"column:check_id;type:varchar(16);not null;default:'';index:idx_geo_action_audit_check,priority:2"`
	QuestionId   uint   `json:"question_id" gorm:"column:question_id;type:int(10) unsigned;not null;default:0;index:idx_geo_action_question"`
	SampleId     uint   `json:"sample_id" gorm:"column:sample_id;type:int(10) unsigned;not null;default:0"`
	SourceId     uint   `json:"source_id" gorm:"column:source_id;type:int(10) unsigned;not null;default:0;index:idx_geo_action_source"`
	Title        string `json:"title" gorm:"column:title;type:varchar(255);not null;default:''"`
	Detail       string `json:"detail" gorm:"column:detail;type:text"`
	Suggestion   string `json:"suggestion" gorm:"column:suggestion;type:varchar(1000);not null;default:''"`
	Priority     uint8  `json:"priority" gorm:"column:priority;type:tinyint(3) unsigned;not null;default:2"`
	Status       uint8  `json:"status" gorm:"column:status;type:tinyint(3) unsigned;not null;default:0;index:idx_geo_action_status_due,priority:1"`
	OwnerAdminId uint   `json:"owner_admin_id" gorm:"column:owner_admin_id;type:int(10) unsigned;not null;default:0;index:idx_geo_action_owner"`
	DueAt        int64  `json:"due_at" gorm:"column:due_at;type:bigint(20);not null;default:0;index:idx_geo_action_status_due,priority:2"`
	DoneAt       int64  `json:"done_at" gorm:"column:done_at;type:bigint(20);not null;default:0"`
	ResultNote   string `json:"result_note" gorm:"column:result_note;type:varchar(1000);not null;default:''"`
}

func (GeoActionItem) TableName() string {
	return "geo_action_items"
}
