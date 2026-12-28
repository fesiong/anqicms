package request

// StatSegmentFilter 是 P3 预设细分过滤条件（来源/设备/页面组 + 可选活动/地域扩展）。
//
// 边界声明（方案 §10 验收）：只提供预设维度过滤，**不提供任意 Segment SQL 构建器**。
// 所有条件由服务端白名单映射为固定列名，不接受用户传入列名/表达式。
type StatSegmentFilter struct {
	Channel   string `json:"channel"`    // direct|search|social|campaign|email|referral|ai
	Device    string `json:"device"`     // pc|mobile|tablet|...（与 stat_event.device 一致）
	PageGroup string `json:"page_group"` // 页面组：url_path 前缀（如 /product/）
	UtmSource string `json:"utm_source"` // 活动来源
	Country   string `json:"country"`    // 国家（GeoIP 缺失时为空，不命中任何行）
}

// StatSegmentReportRequest 是细分报表查询参数。
type StatSegmentReportRequest struct {
	StartDate string            `json:"start_date"`
	EndDate   string            `json:"end_date"`
	Filter    StatSegmentFilter `json:"filter"`
}

// StatFunnelRequest 是固定模板漏斗查询参数。
type StatFunnelRequest struct {
	Template  string `json:"template"` // lead|shop（固定模板，不接受自定义步骤）
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
}

// StatCdnImportRequest 是 CDN 日志导入请求（正文携带日志文本，服务端不落盘原始日志）。
type StatCdnImportRequest struct {
	// Format: json（nginx JSON 日志）| combined（nginx/CDN combined 格式），默认 json。
	Format string `json:"format"`
	// Preview 为 true 时只统计不入库。
	Preview bool `json:"preview"`
	// Content 是日志正文（多行）。单次上限由 handler 预读限制。
	Content string `json:"content"`
}

// StatGeoIPDownloadRequest 是 ip2region 数据下载请求。
type StatGeoIPDownloadRequest struct {
	// Force 为 true 时覆盖已有文件以更新到锁定版本；默认仅缺失时下载。
	Force bool `json:"force"`
}
