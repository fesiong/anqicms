// Package geo 实现 GEO 就绪度的检查、抓取、解析与评分。
//
// 分层约定：
//   - 本包只做「计算」，不知道 database、不知道 iris、不知道站点对象；
//   - 需要的外部事实（BaseUrl、超时、UA 池、人工判读结论）通过 Options/Input 注入；
//   - 持久化（geo_audits）、异步状态与端点都在 provider / controller 侧，
//     避免 provider 与 geo 相互 import。
package geo

// Status 是单条检查的结论。unknown 是一等公民：机器判不了、人工没确认时
// 必须是 unknown，不能默认 pass —— 那等于把「没检查」伪装成「通过」。
type Status string

const (
	Pass    Status = "pass"
	Partial Status = "partial"
	Fail    Status = "fail"
	Unknown Status = "unknown"
)

// ScoreFactor 返回该状态在评分里的系数。unknown 返回 -1，表示「不计入分母」。
func (s Status) ScoreFactor() float64 {
	switch s {
	case Pass:
		return 1
	case Partial:
		return 0.5
	case Fail:
		return 0
	default:
		return -1
	}
}

// Dimension 是维度，用于报告里的维度分。
type Dimension string

const (
	// DimAccess 可访问与可抓取：站点本身能不能被爬虫拿到。
	DimAccess Dimension = "access"
	// DimMachine 机器可读：robots/sitemap/llms/结构化数据。
	DimMachine Dimension = "machine"
	// DimSemantic 语义结构：标题层级、列表表格、答案块、可提取性。
	DimSemantic Dimension = "semantic"
	// DimTrust 可信度：作者、来源、引述、联系方式。
	DimTrust Dimension = "trust"
	// DimConsistency 一致性：实体在五处载体上的表述是否统一。
	DimConsistency Dimension = "consistency"
	// DimPerf 性能与安全。
	DimPerf Dimension = "perf"
)

// DimensionNames 是维度中文名，报告与前端共用，避免两边各写一份。
var DimensionNames = map[Dimension]string{
	DimAccess:      "可访问与可抓取",
	DimMachine:     "机器可读",
	DimSemantic:    "语义结构",
	DimTrust:       "可信度",
	DimConsistency: "一致性",
	DimPerf:        "性能与安全",
}

// DimensionOrder 固定维度输出顺序（前端按此渲染，不依赖 map 遍历）。
var DimensionOrder = []Dimension{
	DimAccess, DimMachine, DimSemantic, DimTrust, DimConsistency, DimPerf,
}

// CheckDef 是一条检查的定义。定义与实现分离：权重、否决项、是否需人工判读
// 集中在这里，改口径只动这张表，并同步提升 CheckVersion。
type CheckDef struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Dimension  Dimension `json:"dimension"`
	Weight     int       `json:"weight"`
	Veto       bool      `json:"veto"`
	Manual     bool      `json:"manual"`
	Suggestion string    `json:"suggestion"`
	// Basis 记录判定依据。标准条款号以 Q/SWKJ 001—2026 为准；
	// 标 generic 的是通用 GEO 实践，未与标准条款逐字对齐。
	Basis string `json:"basis"`
}

// CheckResult 是跑完一条检查的结果。
type CheckResult struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Dimension  Dimension `json:"dimension"`
	Status     Status    `json:"status"`
	Weight     int       `json:"weight"`
	Score      float64   `json:"score"`
	Veto       bool      `json:"veto"`
	Manual     bool      `json:"manual"`
	Evidence   []string  `json:"evidence"`   // 证据：命中的 URL、计数、失败样本
	Suggestion string    `json:"suggestion"` // 修复建议
	Basis      string    `json:"basis"`
	// Candidate 是给人工判读的候选说明；Manual=true 时机器只填这里，不填 Status。
	Candidate string `json:"candidate"`
}

// Sample 是一条采样记录，随报告留存，便于复现「当时抓的是哪一页」。
type Sample struct {
	URL    string `json:"url"`
	Kind   string `json:"kind"` // home/about/contact/product/article/list/robots/sitemap/llms
	Status int    `json:"status"`
	Title  string `json:"title"`
	Bytes  int    `json:"bytes"`
}

// DimensionScore 是维度分。
type DimensionScore struct {
	Key     Dimension `json:"key"`
	Name    string    `json:"name"`
	Score   float64   `json:"score"`
	Weight  int       `json:"weight"`
	Earned  float64   `json:"earned"`
	Pass    int       `json:"pass"`
	Partial int       `json:"partial"`
	Fail    int       `json:"fail"`
	Unknown int       `json:"unknown"`
}

// Report 是一次审计的完整结果。
type Report struct {
	Score        float64          `json:"score"`
	Grade        string           `json:"grade"`
	VetoFailed   int              `json:"veto_failed"`
	UnknownCount int              `json:"unknown_count"`
	Dimensions   []DimensionScore `json:"dimensions"`
	Results      []CheckResult    `json:"results"`
	Samples      []Sample         `json:"samples"`
	CheckVersion string           `json:"check_version"`
	HtmlHash     string           `json:"html_hash"`
	DurationMs   int64            `json:"duration_ms"`
	BaseURL      string           `json:"base_url"`
	// Warnings 是抓取/解析过程中的非致命问题（超时、跳过某页），
	// 与 FailReason（整次失败）区分开。
	Warnings []string `json:"warnings"`
}
