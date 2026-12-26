package request

// StatisticDetailExportRequest 后台导出访问详细记录的请求。
//
// 筛选语义与 GET /statistic/detail 保持一致：date 为空表示当天，
// type=spider 仅导出蜘蛛记录，其余类型按流量记录导出。
type StatisticDetailExportRequest struct {
	Date string `json:"date"` // 统计日期，格式 YYYYMMDD，空表示当天
	Type string `json:"type"` // 统计类型：spider=蜘蛛爬行情况，traffic=流量统计
}

// StatCollectEvent 是前端 tracker 上报的单条事件。
//
// 字段全部是页面运行时在浏览器侧读取的：url/referrer 由 tracker 从
// location/document 读取，不再依赖服务端渲染时写入 HTML 的值（CDN 缓存安全）。
type StatCollectEvent struct {
	EventId      string                 `json:"event_id"`
	EventName    string                 `json:"event_name"`
	EventValue   string                 `json:"event_value"`
	Url          string                 `json:"url"`
	Referrer     string                 `json:"referrer"`
	VisitorId    string                 `json:"visitor_id"`
	VisitorHash  string                 `json:"visitor_hash"`
	SessionId    string                 `json:"session_id"`
	PvId         string                 `json:"pv_id"`
	PageId       uint                   `json:"page_id"`
	PageType     string                 `json:"page_type"`
	CategoryId   uint                   `json:"category_id"`
	ModuleId     uint                   `json:"module_id"`
	EventAt      int64                  `json:"event_at"`
	Duration     int64                  `json:"duration"` // 毫秒，pageleave 等事件可选
	ConsentState string                 `json:"consent_state"`
	IsNewVisitor bool                   `json:"is_new_visitor"`
	Device       string                 `json:"device"`
	Browser      string                 `json:"browser"`
	Os           string                 `json:"os"`
	Viewport     string                 `json:"viewport"`
	UtmSource    string                 `json:"utm_source"`
	UtmMedium    string                 `json:"utm_medium"`
	UtmCampaign  string                 `json:"utm_campaign"`
	UtmContent   string                 `json:"utm_content"`
	UtmTerm      string                 `json:"utm_term"`
	Platform     string                 `json:"platform"`
	ClickId      string                 `json:"click_id"`
	Extra        map[string]interface{} `json:"extra"`
}

// StatCollectRequest 兼容单条、数组与 {"events": [...]} 两种批量形态。
type StatCollectRequest struct {
	Events []StatCollectEvent `json:"events"`
}

// StatisticStatsRequest 是新统计报表的通用查询参数。
type StatisticStatsRequest struct {
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"`
	Page      int    `json:"current"`
	PageSize  int    `json:"pageSize"`
	Keyword   string `json:"keyword"`
	OrderBy   string `json:"order_by"`
	Order     string `json:"order"`
}
