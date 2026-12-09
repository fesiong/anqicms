package model

// OrderAftersales 是订单的退货/换货售后单（需求 #30）。
// 状态机由 provider/aftersales.go 统一推进，避免买家端和后台各改一份。
type OrderAftersales struct {
	Id             uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime    int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime    int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime"`
	OrderId        string `json:"order_id" gorm:"column:order_id;type:varchar(36) not null;default:'';index:idx_order_id"`
	DetailId       uint   `json:"detail_id" gorm:"column:detail_id;type:int(10) unsigned not null;default:0"`
	UserId         uint   `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index"`
	Type           string `json:"type" gorm:"column:type;type:varchar(20) not null;default:'return'"` // return=退货, exchange=换货
	Reason         string `json:"reason" gorm:"column:reason;type:varchar(1000) not null;default:''"`
	Media          string `json:"media" gorm:"column:media;type:text default null"` // 图/视频地址 JSON 数组
	Status         int    `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0;index"`
	Remark         string `json:"remark" gorm:"column:remark;type:varchar(500) not null;default:''"`                 // 后台审核备注
	ReturnAddress  string `json:"return_address" gorm:"column:return_address;type:varchar(500) not null;default:''"` // 审核同意时的地址快照
	ExpressCompany string `json:"express_company" gorm:"column:express_company;type:varchar(100) not null;default:''"`
	TrackingNumber string `json:"tracking_number" gorm:"column:tracking_number;type:varchar(100) not null;default:''"`
	ShippedTime    int64  `json:"shipped_time" gorm:"column:shipped_time;type:bigint(20) not null;default:0"`
	FinishedTime   int64  `json:"finished_time" gorm:"column:finished_time;type:bigint(20) not null;default:0"`
}
