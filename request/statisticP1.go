package request

// StatGoalSaveRequest 是保存转化目标（新建或更新）的请求体。
type StatGoalSaveRequest struct {
	Id        uint   `json:"id"`         // 0 表示新建
	Name      string `json:"name"`       // 目标名称
	MatchType string `json:"match_type"` // event_match|url_match|pageview_event
	Pattern   string `json:"pattern"`    // 事件名或路径（url 前缀以 * 结尾）
	Value     int64  `json:"value"`      // 目标价值（可为 0）
	Active    bool   `json:"active"`     // 是否启用
}

// StatGoalDeleteRequest 是删除转化目标的请求体。
type StatGoalDeleteRequest struct {
	Id uint `json:"id"`
}

// StatVisitorRequest 是按访客导出或删除的请求体（§8 请求权）。
// 至少提供一个标识；phone 会映射到关联留言/订单，再反查其访问标识。
type StatVisitorRequest struct {
	VisitorId   string `json:"visitor_id"`
	VisitorHash string `json:"visitor_hash"`
	SessionId   string `json:"session_id"`
	Phone       string `json:"phone"`
}

// StatExportRequest 是运行时事件统计报表 CSV 导出的请求体。
type StatExportRequest struct {
	Type      string `json:"type"`       // overview|page|source|campaign|device|geo|event|goal|content
	StartDate string `json:"start_date"` // 起始日期（YYYY-MM-DD 或 YYYYMMDD）
	EndDate   string `json:"end_date"`   // 结束日期
	Keyword   string `json:"keyword"`    // 页面/内容报表关键词
}
