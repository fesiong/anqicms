package model

// GeoRegion 是区域库（省 / 市 / 区县）。
//
// 数据来源：内置种子（config/region/cn.json，GB/T 2260 行政区划代码），
// 站点初始化时幂等导入一次；用户可在后台新增自定义区域、停用不需要的层级。
//
// 注意：分站（Place）只引用 RegionId，不复制区域信息 —— 区域改名后，
// 所有引用它的分站立即跟着变，这是"单一事实源"的收益。
type GeoRegion struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey"`
	ParentId    uint   `json:"parent_id" gorm:"column:parent_id;type:int(10) unsigned;not null;default:0;index:idx_geo_region_parent"`
	Name        string `json:"name" gorm:"column:name;type:varchar(64);not null;default:''"`
	Code        string `json:"code" gorm:"column:code;type:varchar(16);not null;default:'';index:idx_geo_region_code"`
	Pinyin      string `json:"pinyin" gorm:"column:pinyin;type:varchar(64);not null;default:''"`
	PinyinAbbr  string `json:"pinyin_abbr" gorm:"column:pinyin_abbr;type:varchar(16);not null;default:''"`
	Level       uint   `json:"level" gorm:"column:level;type:tinyint(1) unsigned;not null;default:1"`
	IsCity      uint   `json:"is_city" gorm:"column:is_city;type:tinyint(1) unsigned;not null;default:0"`
	MergerName  string `json:"merger_name" gorm:"column:merger_name;type:varchar(255);not null;default:''"`
	CountryCode string `json:"country_code" gorm:"column:country_code;type:varchar(8);not null;default:''"`
	// 市级节点的中心坐标（区县留空时由分站沿父链向上继承）；0,0 表示未设置。
	Latitude    float64 `json:"latitude" gorm:"column:latitude;type:decimal(10,6);not null;default:0"`
	Longitude   float64 `json:"longitude" gorm:"column:longitude;type:decimal(10,6);not null;default:0"`
	Timezone    string  `json:"timezone" gorm:"column:timezone;type:varchar(100);not null;default:''"`
	Sort        uint    `json:"sort" gorm:"column:sort;type:int(10) unsigned;not null;default:99"`
	Status      uint    `json:"status" gorm:"column:status;type:tinyint(1) unsigned;not null;default:1"`
	CreatedTime int64   `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime"`
	UpdatedTime int64   `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime"`
}

func (GeoRegion) TableName() string {
	return "geo_regions"
}
