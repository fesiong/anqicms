package response

// GeoCrawlPath 是某厂商在某天抓得最多的一条路径。
type GeoCrawlPath struct {
	Path     string         `json:"path"`
	Requests int            `json:"requests"`
	Bytes    int64          `json:"bytes"`
	Codes    map[string]int `json:"codes"`
}

// GeoCrawlDailyRow 是后台「AI 抓取观测」列表的一行。
type GeoCrawlDailyRow struct {
	StatisticDate string `json:"statistic_date"`
	Vendor        string `json:"vendor"`
	Kind          string `json:"kind"`
	// PlaceId 是归因到的分站 ID，0 表示主站/未归因（R-1103/R-329）。
	PlaceId uint `json:"place_id"`
	// PlaceTitle / PlaceLink 是查询时从分站缓存补的展示信息，不落库（R-1104）。
	PlaceTitle string         `json:"place_title,omitempty"`
	PlaceLink  string         `json:"place_link,omitempty"`
	Requests   int            `json:"requests"`
	Bytes      int64          `json:"bytes"`
	Codes      map[string]int `json:"codes"`
	Paths      []GeoCrawlPath `json:"paths"`
}

// GeoReferrerRow 是 AI 引荐来源的一行。Source 是稳定 key，
// Hosts 保留被归到该来源的具体域名，便于核对归类是否正确。
type GeoReferrerRow struct {
	Source   string         `json:"source"`
	Requests int            `json:"requests"`
	Bytes    int64          `json:"bytes"`
	Hosts    map[string]int `json:"hosts"`
}
