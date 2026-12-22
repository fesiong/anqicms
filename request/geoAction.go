package request

// GeoActionSave 是新建 / 编辑 GEO 整改任务的请求体（id=0 新建，id>0 部分更新）。
type GeoActionSave struct {
	Id           uint   `json:"id"`             // 任务 ID；0 为新建
	SourceType   string `json:"source_type"`    // 来源类型：audit/question/sample/source/manual，新建默认 manual
	AuditId      uint   `json:"audit_id"`       // 关联审计报告 ID
	CheckId      string `json:"check_id"`       // 审计检查项标识，最长 16 字符
	QuestionId   uint   `json:"question_id"`    // 关联问题 ID
	SampleId     uint   `json:"sample_id"`      // 关联样本 ID
	SourceId     uint   `json:"source_id"`      // 关联信源 ID
	Title        string `json:"title"`          // 标题，1-255 字符
	Detail       string `json:"detail"`         // 任务说明（纯文本）
	Suggestion   string `json:"suggestion"`     // 处理建议，最长 1000 字符
	Priority     int    `json:"priority"`       // 优先级：1 低 / 2 普通 / 3 高，默认 2
	Status       int    `json:"status"`         // 状态：0 待办 / 1 进行中 / 2 完成 / 3 忽略，默认 0
	OwnerAdminId uint   `json:"owner_admin_id"` // 负责人管理员 ID
	DueAt        int64  `json:"due_at"`         // 截止时间（Unix 秒），0 表示未设置
	DoneAt       int64  `json:"done_at"`        // 完成时间（Unix 秒），0 表示未完成
	ResultNote   string `json:"result_note"`    // 结果备注，最长 1000 字符
}

// GeoActionStatus 是批量修改整改任务状态的请求体；支持单个 id 或 ids 列表。
type GeoActionStatus struct {
	Id     uint   `json:"id"`     // 单个任务 ID（与 ids 二选一，可同时传）
	Ids    []uint `json:"ids"`    // 任务 ID 列表，合并去重后最多 500 个
	Status int    `json:"status"` // 目标状态：0 待办 / 1 进行中 / 2 完成 / 3 忽略
}

// GeoQuestionBrief 是「基于问题生成内容片段」的请求体（只生成不保存）。
type GeoQuestionBrief struct {
	QuestionId uint   `json:"question_id"` // 关联问题 ID
	Kind       string `json:"kind"`        // 生成类型：answer_block/key_points/faq/sources
	Title      string `json:"title"`       // 覆盖标题，可空；空则用问题原文
	Content    string `json:"content"`     // 覆盖正文，可空；空则用关联有效已确认样本拼装
}
