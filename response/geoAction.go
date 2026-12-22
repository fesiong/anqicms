package response

// GeoActionItemRow 是整改任务列表 / 详情返回的一行。
type GeoActionItemRow struct {
	Id           uint   `json:"id"`
	SourceType   string `json:"source_type"` // audit/question/sample/source/manual
	AuditId      uint   `json:"audit_id"`
	QuestionId   uint   `json:"question_id"`
	SampleId     uint   `json:"sample_id"`
	SourceId     uint   `json:"source_id"`
	CheckId      string `json:"check_id"`
	Title        string `json:"title"`
	Detail       string `json:"detail"`
	Suggestion   string `json:"suggestion"`
	Priority     int    `json:"priority"`
	Status       int    `json:"status"`
	OwnerAdminId uint   `json:"owner_admin_id"`
	DueAt        int64  `json:"due_at"`
	DoneAt       int64  `json:"done_at"`
	ResultNote   string `json:"result_note"`
	CreatedTime  int64  `json:"created_time"`
	UpdatedTime  int64  `json:"updated_time"`
}

// GeoBriefItem 是 brief 生成的结构化条目（FAQ 问答 / 要点 / 来源占位）。
type GeoBriefItem struct {
	Question string `json:"question,omitempty"`
	Answer   string `json:"answer,omitempty"`
	Text     string `json:"text,omitempty"`
	Status   string `json:"status,omitempty"`
}

// GeoQuestionBriefResult 是 POST /plugin/geo/question/brief 的返回结构。
//
// 只生成不保存：结果必须由人工核对后再使用；标题与内容会发送到站点配置的 AI 引擎，
// Warning 字段固定提示这一点。Verified 恒为 false：没有任何字段能证明人工已确认。
type GeoQuestionBriefResult struct {
	Kind     string         `json:"kind"`
	Text     string         `json:"text"`
	HTML     string         `json:"html"`
	Items    []GeoBriefItem `json:"items,omitempty"`
	Verified bool           `json:"verified"`
	Warnings []string       `json:"warnings,omitempty"`
	Warning  string         `json:"warning"`
}
