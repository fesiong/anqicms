package request

// 广告转化归因与回传（P2）接口请求体。
//
// 设置保存接口直接使用 config.PluginConversionConfig 作为 ReadJSON 目标（供 apicatalog 生成参数结构），
// 本文件只放操作类请求体。

// ConversionPostbackRetryRequest 是重试单条回传记录的请求体。
type ConversionPostbackRetryRequest struct {
	Id uint `json:"id"` // 回传账本记录 id
}

// ConversionLeadMarkRequest 是后台人工标记线索有效/无效的请求体。
type ConversionLeadMarkRequest struct {
	Id     uint   `json:"id"`     // 留言（guestbook）id
	Stage  string `json:"stage"`  // qualified（有效）| disqualified（无效）
	Reason string `json:"reason"` // 无效原因（disqualified 时填写，≤200 字符）
}
