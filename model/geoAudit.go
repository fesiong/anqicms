package model

// GeoAudit 是一次 GEO 就绪度审计的不可变报告。
//
// 为什么「不可变」：报告是给客户/审核方看的证据，允许就地改分就等于允许
// 事后修饰结论。规则是只插入不更新：一次审计（含失败的）落一行终态记录，
// 复测再插新行。最新报告按 created_time 倒序取第一条。
//
// 为什么把逐条结果、维度分、样本都存成 JSON 文本而不是拆表：
// 这些结构随 check_version 变化，拆表后每加一个字段都要迁移；报告本身
// 只被整体读取渲染，不参与 SQL 过滤。需要按分数筛选时用 score 列。
type GeoAudit struct {
	Id          uint    `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime int64   `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_geo_audit_created"`
	Score       float64 `json:"score" gorm:"column:score;type:decimal(5,2) not null;default:0;comment:总分 0-100"`
	// Grade 是等级：A/B/C/D，命中否决项时为 F。
	Grade string `json:"grade" gorm:"column:grade;type:varchar(4) not null;default:''"`
	// VetoFailed 是失败的否决项条数。>0 时等级强制为 F，不看总分。
	VetoFailed int `json:"veto_failed" gorm:"column:veto_failed;type:int(10) not null;default:0"`
	// DimensionScores 是维度分 JSON：[{"key":"machine","name":"机器可读","score":88,"weight":30,"total":2}]
	DimensionScores string `json:"dimension_scores" gorm:"column:dimension_scores;type:mediumtext;comment:维度分JSON"`
	// Results 是逐条检查结果 JSON（status/evidence/suggestion/score/def 快照）。
	Results string `json:"results" gorm:"column:results;type:longtext;comment:逐条结果JSON"`
	// Samples 是本次抓取的样本清单 JSON，随报告留存以便复现。
	Samples string `json:"samples" gorm:"column:samples;type:mediumtext;comment:采样清单JSON"`
	// CheckVersion 是检查项定义的版本号。复测换版本后分数不可直接比较，
	// 前端要提示「检查口径已变」。
	CheckVersion string `json:"check_version" gorm:"column:check_version;type:varchar(32) not null;default:''"`
	// HtmlHash 是首页 HTML 的 sha256 前 16 位，用来判断两次审计是否面对同一份内容。
	HtmlHash   string `json:"html_hash" gorm:"column:html_hash;type:varchar(32) not null;default:''"`
	DurationMs int64  `json:"duration_ms" gorm:"column:duration_ms;type:bigint(20) not null;default:0"`
	BaseUrl    string `json:"base_url" gorm:"column:base_url;type:varchar(255) not null;default:''"`
	// Status 只记终态：2=完成，-1=失败。进行中不落库（进度走内存状态），
	// 否则崩溃会留下永远 status=1 的僵尸报告。
	Status     int    `json:"status" gorm:"column:status;type:tinyint(4) not null;default:0"`
	FailReason string `json:"fail_reason" gorm:"column:fail_reason;type:varchar(1000) not null;default:''"`
}
