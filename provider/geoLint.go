package provider

import (
	"fmt"
	"net/url"
	"strings"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/provider/geo"
)

// GEO 发布检查（文章级）的告警码。与审计的 G-xx 分开编号：
// 审计判的是「整个站点对外可被抓取的结构」，这里是「这篇文章自身够不够
// 被 AI 引用」，两者阈值与样本都不同，共用编号会让人误以为改了审计标准。
const (
	GeoLintAnswerBlockMissing   = "answer_block_missing"
	GeoLintAnswerBlockTooLong   = "answer_block_too_long"
	GeoLintH2LeadBackground     = "h2_lead_background"
	GeoLintQuestionHeadingsLow  = "question_headings_low"
	GeoLintNoHeadings           = "no_headings"
	GeoLintLongWithoutKeyPoints = "long_without_key_points"
	GeoLintNoSource             = "no_source"
	GeoLintNoAuthor             = "no_author"
	GeoLintLowFactDensity       = "low_fact_density"
	GeoLintBannedPhrase         = "banned_phrase"
)

// 文章级阈值。集中放这里，方便按站点调；不散落在各检查里。
const (
	// 答案块（H2 之前的第一段）太短就不成立，太长会被摘要截断。
	geoLintAnswerMinRunes = 40
	geoLintAnswerMaxRunes = 200
	// 低于这个字数不值得要求「有来源/有事实」：公告、短讯本来就短。
	geoLintFactMinWords = 300
	// 事实密度阈值对齐审计 G-16 的 partial 下限（2‰）。
	geoLintFactDensityMin = 2.0
	// 长文才要求要点列表：几百字的短文用段落写清楚就够。
	geoLintKeyPointsMinWords = 800
	// 小标题少的判定门槛：没有小标题且超过这个字数才提示。
	geoLintNoHeadingsMinWords = 500
)

// GeoLintWarning 是一条发布检查告警。
//
// 只警告、不拦截：命中禁用表述的营销文仍然可以发，是否改由编辑判断。
// Level 目前只有 warn，保留字段是为了以后区分「建议」（如事实密度略低）
// 与「必改」（如虚构数据），前端不用改结构。
type GeoLintWarning struct {
	Code       string `json:"code"`
	Level      string `json:"level"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion"`
}

// 背景铺陈的开头词。命中只说明「这一段在铺垫」，不等于文章不合格，
// 所以只是提示编辑考虑把结论提到段首。
var geoLintBackgroundOpeners = []string{
	"随着", "近年来", "在当今", "众所周知", "一直以来", "伴随着",
	"如今", "当前", "在现代", "近几年", "在信息化", "在数字化",
	"近年来，", "长期以来",
}

// LintArchiveGeoForEditor 按站点编辑器类型把正文规整成 HTML，再做发布检查。
//
// 后台的正文有两种存储格式：markdown 编辑器存 Markdown，其余存 HTML。
// 检查必须解析 HTML（要用 h2/p/ul/a 这些结构），所以 Markdown 站点要先转换。
// 不转换不会报错，只会静默错判：Markdown 的段落与链接都不在标签里，
// 导语抽不出来（报「答案块缺失」）、站外来源看不见（报「没有来源」），
// 用户拿到的是一堆指错方向的告警，而不是「请补结构」。
//
// 转换判定与渲染共用同一份依据（Content.Editor == "markdown"）和同一个转换函数。
// 这条依据与模板取正文时的默认值同源：tags/archiveDetail.go 里
// render := currentSite.Content.Editor == "markdown"，即 markdown 站点才转换。
// 检查跟着渲染走，结果才等于访客真正拿到的那份 HTML。这里刻意不做
// 「正文里有没有 < 号」这类猜测：非 markdown 站点塞进来 Markdown 时渲染也不转换，
// 检查跟着报「没有结构」才是对得上页面的，否则检查说好、页面显示一堆井号。
func (w *Website) LintArchiveGeoForEditor(title, content string, hasAuthor bool) []GeoLintWarning {
	contentHTML := content
	if w.Content != nil && w.Content.Editor == "markdown" {
		contentHTML = library.MarkdownToHTML(content)
	}
	return w.LintArchiveGeo(title, contentHTML, hasAuthor)
}

// LintArchiveGeo 对一篇文章做 GEO 发布检查。
//
// contentHTML 必须是 HTML：后台入口请走 LintArchiveGeoForEditor（它会按编辑器
// 类型转换），只有调用方已经拿到 HTML 时才直接调这里。
//
// hasAuthor 由调用方按文档的 user_id 判定，不在正文里找「作者：」：
// 正文里写个「作者」二字不代表这篇有人负责，反而会让匿名文通过检查。
//
// 返回值恒为非 nil 切片：这条结果直接进保存响应的 geo_warnings，
// nil 会被序列化成 null，与「草稿跳过」时的 [] 形成两种空值，
// 前端和其它客户端都得写两套判断。没有问题时给 [] 更省事。
func (w *Website) LintArchiveGeo(title, contentHTML string, hasAuthor bool) []GeoLintWarning {
	warnings := make([]GeoLintWarning, 0)
	if strings.TrimSpace(contentHTML) == "" {
		return warnings
	}

	info := geo.ParseHTML(contentHTML)
	outline := geo.ParseOutline(contentHTML)

	// 1) 答案块：H2 之前的第一段。
	lead := outline.Lead
	leadRunes := len([]rune(lead))
	switch {
	case leadRunes == 0:
		warnings = append(warnings, GeoLintWarning{
			Code:       GeoLintAnswerBlockMissing,
			Level:      "warn",
			Message:    "正文开头（第一个 H2 之前）没有答案块：AI 抓取时拿不到可直接引用的结论",
			Suggestion: "在开头补一段 60–120 字的结论，直接回答文章标题里的问题，不要用「随着…」铺垫。",
		})
	case leadRunes < geoLintAnswerMinRunes:
		warnings = append(warnings, GeoLintWarning{
			Code:       GeoLintAnswerBlockMissing,
			Level:      "warn",
			Message:    fmt.Sprintf("开头首段只有 %d 字，不足以构成可独立引用的答案块", leadRunes),
			Suggestion: "把首段扩到 60–120 字，讲清「是什么/多少钱/多久」这类可直接回答的事实。",
		})
	case leadRunes > geoLintAnswerMaxRunes:
		warnings = append(warnings, GeoLintWarning{
			Code:       GeoLintAnswerBlockTooLong,
			Level:      "warn",
			Message:    fmt.Sprintf("答案块 %d 字，超过 %d 字后摘要容易被截断", leadRunes, geoLintAnswerMaxRunes),
			Suggestion: "压缩到 60–120 字，把细节移到下一个小标题里。",
		})
	}

	// 2) H2 下首段是背景铺陈。只报第一个命中的小节：一篇文章三五处
	// 都是「随着…」，报五行不如指出一处范例让编辑自己扫。
	for _, section := range outline.Sections {
		if section.Lead == "" {
			continue
		}
		if opener, hit := geoLintBackgroundPrefix(section.Lead); hit {
			warnings = append(warnings, GeoLintWarning{
				Code:       GeoLintH2LeadBackground,
				Level:      "warn",
				Message:    fmt.Sprintf("「%s」下的首段以「%s」开头，是背景铺陈而不是结论", truncateRunes(section.Heading, 30), opener),
				Suggestion: "把这一节的结论提到首句，背景信息放到段落后面或删掉。",
			})
			break
		}
	}

	// 3) 问句标题占比 / 没有小标题。
	if info.WordCount >= geoLintNoHeadingsMinWords && info.HeadingTotal == 0 {
		warnings = append(warnings, GeoLintWarning{
			Code:       GeoLintNoHeadings,
			Level:      "warn",
			Message:    fmt.Sprintf("正文约 %d 字，但没有 H2/H3 小标题", info.WordCount),
			Suggestion: "按用户会问的问题拆成 2–5 个小标题，便于 AI 抽取片段。",
		})
	} else if info.HeadingTotal > 0 {
		rate := float64(info.QuestionHeading) / float64(info.HeadingTotal)
		if rate < 0.2 {
			warnings = append(warnings, GeoLintWarning{
				Code:       GeoLintQuestionHeadingsLow,
				Level:      "warn",
				Message:    fmt.Sprintf("问句小标题 %d/%d（%.0f%%），低于 20%%", info.QuestionHeading, info.HeadingTotal, rate*100),
				Suggestion: "至少把一到两个小标题改成用户真实会问的问题（如「多少钱」「怎么选」）。",
			})
		}
	}

	// 4) 长文没有要点列表。
	if info.WordCount >= geoLintKeyPointsMinWords && info.ListCount+info.TableCount+info.DlCount == 0 {
		warnings = append(warnings, GeoLintWarning{
			Code:       GeoLintLongWithoutKeyPoints,
			Level:      "warn",
			Message:    fmt.Sprintf("正文约 %d 字，但没有列表、表格或定义列表", info.WordCount),
			Suggestion: "把并列的参数、步骤、对比项整理成 3 条要点或一张表，AI 更容易整段引用。",
		})
	}

	// 5) 没有站外来源。站内绝对链接不算来源：那只是自己引用自己。
	if len(w.externalSourceLinks(info.ExternalLinks)) == 0 {
		suggestion := "补充 1–2 条权威出处（标准、政府/协会公告、厂商文档），并在文中说明引用的是哪一句。"
		// 站点把外链「移除」时，编辑补了来源也存不下来（保存流程会删掉 <a>），
		// 这时只说「请补充来源」是死循环，必须点出真正的开关在哪。
		if w.Content != nil && w.Content.FilterOutlink == 1 {
			suggestion = "当前「内容设置 → 过滤外链」为「移除」，保存时站外链接会被删掉；要保留引用出处，请先把它改成「nofollow」或关闭过滤，再补来源。"
		}
		warnings = append(warnings, GeoLintWarning{
			Code:       GeoLintNoSource,
			Level:      "warn",
			Message:    "全文没有指向站外的来源链接",
			Suggestion: suggestion,
		})
	}

	// 6) 没有作者。
	if !hasAuthor {
		warnings = append(warnings, GeoLintWarning{
			Code:       GeoLintNoAuthor,
			Level:      "warn",
			Message:    "文档没有署名作者",
			Suggestion: "在右侧「作者」里选择真实作者；AI 判断内容可信度时会看这一项。",
		})
	}

	// 7) 事实密度。
	if info.WordCount >= geoLintFactMinWords {
		density := float64(info.NumberMentions) / float64(info.WordCount) * 1000
		if density < geoLintFactDensityMin {
			warnings = append(warnings, GeoLintWarning{
				Code:       GeoLintLowFactDensity,
				Level:      "warn",
				Message:    fmt.Sprintf("事实密度 %.1f‰（%d 个事实点 / %d 字），低于 %.0f‰", density, info.NumberMentions, info.WordCount, geoLintFactDensityMin),
				Suggestion: "补上具体数字、单位、时间或价格；纯形容词的段落很难被引用。",
			})
		}
	}

	// 8) 命中 GEO 禁用表述（独立于内容审核敏感词）。
	if hits := w.MatchGeoBannedPhrases(title + "\n" + info.Text); len(hits) > 0 {
		shown := hits
		if len(shown) > 5 {
			shown = shown[:5]
		}
		msg := "命中 GEO 禁用表述：" + strings.Join(shown, "、")
		if len(hits) > len(shown) {
			msg += fmt.Sprintf(" 等 %d 个", len(hits))
		}
		warnings = append(warnings, GeoLintWarning{
			Code:       GeoLintBannedPhrase,
			Level:      "warn",
			Message:    msg,
			Suggestion: "换成可核验的表述（如「浙江省内」「2025 年销量」），绝对化用语会被 AI 降权。",
		})
	}

	return warnings
}

// MatchGeoBannedPhrases 用站点自己的 geo_banned_phrases 词表匹配文本。
//
// 走与内容审核相同的解析器（支持「词|替换词」与「{正则}」），但词表独立：
// 审核词库命中会拦截发布，这里的词只用于提示。
func (w *Website) MatchGeoBannedPhrases(text string) []string {
	if w == nil {
		return nil
	}
	// 取副本：保存配置会整体替换 w.PluginGeo，直接读字段在并发保存时是数据竞争。
	words := w.GetGeoSetting().BannedPhrases
	if len(words) == 0 {
		return nil
	}
	return newPhraseMatcher(words).Match(text)
}

// externalSourceLinks 去掉指向本站的绝对链接，只留真正的站外来源。
//
// 为什么必须过滤：编辑器里插入「站内文章」经常写成完整地址
// （https://site.com/a/1.html），不过滤的话每篇文章都「有来源」，
// 这条检查等于永远通过。
func (w *Website) externalSourceLinks(links []string) []string {
	if len(links) == 0 {
		return nil
	}
	baseHost := ""
	if w != nil && w.System != nil {
		if u, err := url.Parse(strings.TrimSpace(w.System.BaseUrl)); err == nil {
			baseHost = strings.ToLower(u.Host)
		}
	}
	var out []string
	for _, link := range links {
		u, err := url.Parse(link)
		if err != nil || u.Host == "" {
			continue
		}
		if baseHost != "" && strings.EqualFold(u.Host, baseHost) {
			continue
		}
		out = append(out, link)
	}
	return out
}

// geoLintBackgroundPrefix 返回命中的开头词。
func geoLintBackgroundPrefix(paragraph string) (string, bool) {
	text := strings.TrimLeft(paragraph, " \t　\"“”'‘’")
	for _, opener := range geoLintBackgroundOpeners {
		if strings.HasPrefix(text, opener) {
			return strings.TrimSuffix(opener, "，"), true
		}
	}
	return "", false
}
