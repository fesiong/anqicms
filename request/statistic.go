package request

// StatisticDetailExportRequest 后台导出访问详细记录的请求。
//
// 筛选语义与 GET /statistic/detail 保持一致：date 为空表示当天，
// type=spider 仅导出蜘蛛记录，其余类型按流量记录导出。
type StatisticDetailExportRequest struct {
	Date string `json:"date"` // 统计日期，格式 YYYYMMDD，空表示当天
	Type string `json:"type"` // 统计类型：spider=蜘蛛爬行情况，traffic=流量统计
}
