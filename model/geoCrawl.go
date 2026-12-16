package model

// GeoCrawlDaily 是 AI 抓取的日聚合行。
//
// 为什么单独建表而不是继续往 statistic_logs.spider_count 里塞：
// 那个列是固定宽度 JSON，只够放「蜘蛛名 → 次数」，放不下路径、返回码和字节数，
// 加宽会改变既有列的语义与写入失败面。日聚合表按 (日期,厂商,类别) 一行，
// 明细路径与返回码存 JSON：它们随产品迭代变化，不参与 SQL 过滤。
//
// 日志是事实源，本表是可重建的派生数据：StatisticLog.Calc 每 10 分钟重算当天，
// 所以这里可以按唯一键安全 upsert，不需要人工修正。
type GeoCrawlDaily struct {
	Id            uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	StatisticDate string `json:"statistic_date" gorm:"column:statistic_date;type:varchar(10) not null;default:'';uniqueIndex:idx_geo_crawl_day_vendor_kind"`
	Vendor        string `json:"vendor" gorm:"column:vendor;type:varchar(64) not null;default:'';uniqueIndex:idx_geo_crawl_day_vendor_kind"`
	Kind          string `json:"kind" gorm:"column:kind;type:varchar(16) not null;default:'';uniqueIndex:idx_geo_crawl_day_vendor_kind"`
	// PlaceId 是归因到的分站 ID，0 表示主站/未归因（R-1103）。
	// 与日期、厂商、类别一起构成唯一键，同一厂商同一类别可按分站分行。
	PlaceId  uint  `json:"place_id" gorm:"column:place_id;type:int(10) unsigned;not null;default:0;uniqueIndex:idx_geo_crawl_day_vendor_kind"`
	Requests int   `json:"requests" gorm:"column:requests;type:int(10) unsigned not null;default:0"`
	Bytes    int64 `json:"bytes" gorm:"column:bytes;type:bigint(20) not null;default:0"`
	// Codes 是 HTTP 状态码计数 JSON，如 {"200":12,"404":1}。
	Codes string `json:"codes" gorm:"column:codes;type:text;comment:状态码计数JSON"`
	// Paths 是 Top 路径明细 JSON：[{"path":"/p.html","requests":3,"bytes":9000,"codes":{"200":3}}]。
	Paths       string `json:"paths" gorm:"column:paths;type:text;comment:路径明细JSON"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_geo_crawl_updated"`
}

// TableName 必须显式指定：GORM 默认会把 Daily 复数化成 dailies，
// 于是表建成 geo_crawl_dailies，而需求与后台查询都用 geo_crawl_daily。
func (GeoCrawlDaily) TableName() string {
	return "geo_crawl_daily"
}
