package request

// GeoAiRequest 是「AI 补结构」的请求体。
//
// Content 传编辑器里的当前正文（Markdown 或 HTML 均可），不是库里的旧版本：
// 用户可能刚写完还没保存就想补一段结构，从库里读会生成基于旧正文的内容。
type GeoAiRequest struct {
	// Kind 取值：answer_block | key_points | faq | sources
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Content string `json:"content"`
}
