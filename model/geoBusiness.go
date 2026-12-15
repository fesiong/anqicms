package model

// GeoBusiness 是业务线（一条业务关键词 + 一套 TDK 模板）。
//
// 站群的基本单位是「区域 × 业务线」：同一个业务线在每个区县各建一个分站，
// 因此 TDK 模板挂在业务线上，而不是逐个分站重复维护。
type GeoBusiness struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	CreatedTime int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime"`
	Name        string `json:"name" gorm:"column:name;type:varchar(100);not null;default:''"`
	PinyinCode  string `json:"pinyin_code" gorm:"column:pinyin_code;type:varchar(32);not null;default:'';uniqueIndex:uk_geo_business_pinyin"`
	Keyword     string `json:"keyword" gorm:"column:keyword;type:varchar(100);not null;default:''"`
	TitleTpl    string `json:"title_tpl" gorm:"column:title_tpl;type:varchar(500);not null;default:''"`
	KeywordsTpl string `json:"keywords_tpl" gorm:"column:keywords_tpl;type:varchar(500);not null;default:''"`
	DescTpl     string `json:"desc_tpl" gorm:"column:desc_tpl;type:varchar(1000);not null;default:''"`
	Status      uint   `json:"status" gorm:"column:status;type:tinyint(1) unsigned;not null;default:1"`
}

func (GeoBusiness) TableName() string {
	return "geo_businesses"
}
