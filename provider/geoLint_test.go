package provider

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider/geo"
)

// lintSite 构造一个不依赖数据库的站点：发布检查只读 PluginGeo 与 System.BaseUrl。
func lintSite(banned []string) *Website {
	return &Website{
		System: &config.SystemConfig{BaseUrl: "https://www.example.com"},
		PluginGeo: &config.PluginGeoConfig{
			BannedPhrases: banned,
		},
	}
}

func hasGeoWarning(list []GeoLintWarning, code string) bool {
	for _, w := range list {
		if w.Code == code {
			return true
		}
	}
	return false
}

func TestGeoAnswerBlock(t *testing.T) {
	w := lintSite(nil)

	// 20 字：能被 ParseOutline 当作段落（≥10 字），但不足以构成答案块。
	short := "<p>" + strings.Repeat("短", 20) + "</p><h2>什么是 GEO</h2><p>正文内容足够长用来占位的一段落文字。</p>"
	if list := w.LintArchiveGeo("标题", short, true); !hasGeoWarning(list, GeoLintAnswerBlockMissing) {
		t.Fatalf("首段不足 40 字应报答案块缺失，实际 %#v", list)
	}

	long := "<p>" + strings.Repeat("这", 260) + "</p><h2>小节</h2><p>正文内容足够长用来占位的一段落文字。</p>"
	if list := w.LintArchiveGeo("标题", long, true); !hasGeoWarning(list, GeoLintAnswerBlockTooLong) {
		t.Fatalf("首段超过 200 字应报答案块超长，实际 %#v", list)
	}

	ok := "<p>" + strings.Repeat("这", 80) + "</p><h2>小节</h2><p>正文内容足够长用来占位的一段落文字。</p>"
	list := w.LintArchiveGeo("标题", ok, true)
	if hasGeoWarning(list, GeoLintAnswerBlockMissing) || hasGeoWarning(list, GeoLintAnswerBlockTooLong) {
		t.Fatalf("80 字首段不应报答案块问题，实际 %#v", list)
	}
}

func TestGeoH2LeadBackground(t *testing.T) {
	w := lintSite(nil)
	html := "<p>" + strings.Repeat("导", 80) + "</p>" +
		"<h2>行业现状</h2><p>随着数字化转型推进，越来越多的企业开始关注生成式引擎优化。</p>" +
		"<h2>结论</h2><p>先补结构化数据，再补内容。</p>"
	list := w.LintArchiveGeo("标题", html, true)
	if !hasGeoWarning(list, GeoLintH2LeadBackground) {
		t.Fatalf("H2 下首段「随着…」应报背景铺陈，实际 %#v", list)
	}
	for _, item := range list {
		if item.Code == GeoLintH2LeadBackground && !strings.Contains(item.Message, "行业现状") {
			t.Fatalf("告警应指明是哪一节，实际：%s", item.Message)
		}
	}
}

func TestGeoQuestionHeadingRatio(t *testing.T) {
	w := lintSite(nil)
	html := "<p>" + strings.Repeat("导", 80) + "</p>" +
		"<h2>价格</h2><p>按年付费，具体见合同。</p>" +
		"<h2>服务</h2><p>包含部署与培训。</p>" +
		"<h2>案例</h2><p>覆盖制造与零售。</p>"
	list := w.LintArchiveGeo("标题", html, true)
	if !hasGeoWarning(list, GeoLintQuestionHeadingsLow) {
		t.Fatalf("3 个小标题都不是问句应报占比低，实际 %#v", list)
	}

	// 2/3 是问句，不应再报。
	html = "<p>" + strings.Repeat("导", 80) + "</p>" +
		"<h2>多少钱？</h2><p>按年付费，具体见合同。</p>" +
		"<h2>怎么选？</h2><p>看栏目数量与预算。</p>" +
		"<h2>案例</h2><p>覆盖制造与零售。</p>"
	list = w.LintArchiveGeo("标题", html, true)
	if hasGeoWarning(list, GeoLintQuestionHeadingsLow) {
		t.Fatalf("2/3 问句不应报占比低，实际 %#v", list)
	}
}

func TestGeoLongWithoutKeyPoints(t *testing.T) {
	w := lintSite(nil)
	var b strings.Builder
	b.WriteString("<p>" + strings.Repeat("导", 80) + "</p>")
	b.WriteString("<h2>说明</h2><p>" + strings.Repeat("正文没有列表也没有表格只是一段很长的说明文字", 40) + "</p>")
	list := w.LintArchiveGeo("标题", b.String(), true)
	if !hasGeoWarning(list, GeoLintLongWithoutKeyPoints) {
		t.Fatalf("长文无列表应报要点缺失，实际 %#v", list)
	}

	withList := strings.Replace(b.String(), "</p>", "</p><ul><li>要点一</li><li>要点二</li></ul>", 1)
	list = w.LintArchiveGeo("标题", withList, true)
	if hasGeoWarning(list, GeoLintLongWithoutKeyPoints) {
		t.Fatalf("有列表不应报要点缺失，实际 %#v", list)
	}
}

func TestGeoNoSourceExcludesOwnHost(t *testing.T) {
	w := lintSite(nil)
	lead := "<p>" + strings.Repeat("导", 80) + "</p>"

	// 只有站内绝对链接：不算来源。
	same := lead + `<h2>相关</h2><p>延伸阅读<a href="https://www.example.com/a/1.html">站内文章</a>。</p>`
	if list := w.LintArchiveGeo("标题", same, true); !hasGeoWarning(list, GeoLintNoSource) {
		t.Fatalf("只有站内绝对链接应报无来源，实际 %#v", list)
	}

	// 站外链接：不再报。
	ext := lead + `<h2>依据</h2><p>参考<a href="https://www.iso.org/standard/1.html">ISO 标准</a>。</p>`
	if list := w.LintArchiveGeo("标题", ext, true); hasGeoWarning(list, GeoLintNoSource) {
		t.Fatalf("有站外链接不应报无来源，实际 %#v", list)
	}
}

// 站点把外链「移除」时，只提示「请补来源」是死循环：补了也会在保存时被删。
func TestGeoNoSourcePointsAtFilterOutlink(t *testing.T) {
	w := lintSite(nil)
	w.Content = &config.ContentConfig{FilterOutlink: 1}
	list := w.LintArchiveGeo("标题", "<p>"+strings.Repeat("导", 80)+"</p>", true)
	for _, item := range list {
		if item.Code == GeoLintNoSource {
			if !strings.Contains(item.Suggestion, "过滤外链") {
				t.Fatalf("应指出过滤外链设置，实际：%s", item.Suggestion)
			}
			return
		}
	}
	t.Fatalf("应报无来源，实际 %#v", list)
}

func TestGeoNoAuthorAndFactDensity(t *testing.T) {
	w := lintSite(nil)
	lead := "<p>" + strings.Repeat("纯文字没有数字", 60) + "</p>"
	html := lead + "<h2>说明</h2><p>" + strings.Repeat("这里只有形容词没有可核验的事实", 20) + "</p>"

	list := w.LintArchiveGeo("标题", html, false)
	if !hasGeoWarning(list, GeoLintNoAuthor) {
		t.Fatalf("未署名应报无作者，实际 %#v", list)
	}
	if !hasGeoWarning(list, GeoLintLowFactDensity) {
		t.Fatalf("无数字长文应报事实密度不足，实际 %#v", list)
	}

	if list := w.LintArchiveGeo("标题", html, true); hasGeoWarning(list, GeoLintNoAuthor) {
		t.Fatalf("已署名不应报无作者，实际 %#v", list)
	}
}

func TestGeoBannedPhrasesAreIndependent(t *testing.T) {
	// 「第一|首选」是带替换词的写法：命中应是「第一」，不能把替换目标当成词。
	w := lintSite([]string{"最", "第一|首选", `{国家级}`})
	html := "<p>" + strings.Repeat("导", 80) + "这是最专业的方案，行业第一，国家级认证。</p>"

	list := w.LintArchiveGeo("标题", html, true)
	var hit *GeoLintWarning
	for i := range list {
		if list[i].Code == GeoLintBannedPhrase {
			hit = &list[i]
		}
	}
	if hit == nil {
		t.Fatalf("应报禁用表述，实际 %#v", list)
	}
	for _, want := range []string{"最", "第一", "国家级"} {
		if !strings.Contains(hit.Message, want) {
			t.Fatalf("告警应包含命中词 %q，实际：%s", want, hit.Message)
		}
	}
	if strings.Contains(hit.Message, "首选") {
		t.Fatalf("替换目标不该被当成命中词：%s", hit.Message)
	}

	// 空词表：即使正文有「最」也不报，证明与内容审核词库互不影响。
	if list := lintSite(nil).LintArchiveGeo("标题", html, true); hasGeoWarning(list, GeoLintBannedPhrase) {
		t.Fatalf("未配置 GEO 词表不应报禁用表述，实际 %#v", list)
	}
}

func TestParseOutlineKeepsOrder(t *testing.T) {
	out := geo.ParseOutline("<p>第一段导语，长度足够构成答案块的内容。</p><h2>甲</h2><p>甲下首段，长度也足够。</p><h2>乙</h2><p>乙下首段，长度也足够。</p>")
	if out.Lead == "" || !strings.HasPrefix(out.Lead, "第一段导语") {
		t.Fatalf("导语抽取错误：%#v", out)
	}
	if len(out.Sections) != 2 || out.Sections[0].Heading != "甲" || out.Sections[1].Heading != "乙" {
		t.Fatalf("H2 顺序错误：%#v", out.Sections)
	}
	if !strings.HasPrefix(out.Sections[0].Lead, "甲下首段") || !strings.HasPrefix(out.Sections[1].Lead, "乙下首段") {
		t.Fatalf("各 H2 首段错位：%#v", out.Sections)
	}
}

// 空结果必须是 []，不能是 null：保存响应的 geo_warnings 直接透传这个切片，
// nil 会序列化成 null，与草稿跳过时的 [] 变成两种空值。
func TestLintArchiveGeoAlwaysReturnsSlice(t *testing.T) {
	w := lintSite(nil)

	if list := w.LintArchiveGeo("标题", "", true); list == nil || len(list) != 0 {
		t.Fatalf("空正文应返回空切片而不是 nil，实际 %#v", list)
	}

	// 正文里含站外来源、有作者、首段 80 字、问句小标题——把已知告警全部避开，
	// 只留「无告警」这一种可能，用来锁死 nil 不会漏出来。
	html := "<p>" + strings.Repeat("这", 80) + "</p>" +
		"<h2>是什么</h2><p>结论先行：一套做法。</p>" +
		"<h2>多少钱</h2><p>参考 <a href=\"https://www.example.org/doc\">标准文档</a> 的说明。</p>"
	list := w.LintArchiveGeo("标题", html, true)
	if list == nil {
		t.Fatalf("无告警时也应返回空切片而不是 nil")
	}
	if len(list) != 0 {
		t.Fatalf("这段正文不应该有告警，实际 %#v", list)
	}
}

// markdownSite 是一个 markdown 编辑器站点：正文存 Markdown，渲染时才转 HTML。
func markdownSite(filterOutlink int) *Website {
	w := lintSite(nil)
	w.Content = &config.ContentConfig{Editor: "markdown", FilterOutlink: filterOutlink}
	return w
}

// 这条锁的是「Markdown 站点不能按 HTML 直接解析」：
// `## 多少钱` 不转换就是一段普通文字，问句小标题检查会静默给 0 分。
func TestGeoEditorMarkdownParsed(t *testing.T) {
	md := strings.Repeat("这", 80) + "\n\n" +
		"## 什么是 GEO 就绪度\n\n结论先行：一套可核验的结构。\n\n" +
		"## 多少钱\n\n参考 [标准文档](https://std.example.org/doc) 的说明。"

	list := markdownSite(0).LintArchiveGeoForEditor("标题", md, true)
	for _, code := range []string{GeoLintNoHeadings, GeoLintQuestionHeadingsLow, GeoLintNoSource, GeoLintH2LeadBackground} {
		if hasGeoWarning(list, code) {
			t.Fatalf("Markdown 站点不该报 %s（说明没做转换），实际 %#v", code, list)
		}
	}

	// 同一份正文按 HTML 直接解析会退化成「导语抽不出来 + 链接看不见」——
	// 这正是漏转换的症状，用它证明上面的断言确实依赖转换而不是碰巧通过。
	raw := lintSite(nil).LintArchiveGeo("标题", md, true)
	if !hasGeoWarning(raw, GeoLintAnswerBlockMissing) || !hasGeoWarning(raw, GeoLintNoSource) {
		t.Fatalf("对照组：Markdown 原文按 HTML 解析应丢掉导语与来源，实际 %#v", raw)
	}
}

// 围栏代码里的 `##` 不能被当成小标题：否则一段示例代码就能把问句占比与
// 「H2 下首段是不是背景铺陈」两项都带偏。
func TestGeoEditorMarkdownCodeFenceNotHeading(t *testing.T) {
	md := strings.Repeat("这", 80) + "\n\n## 示例\n\n```go\n## 这是代码里的井号\n```\n\n正文结尾。"

	list := markdownSite(0).LintArchiveGeoForEditor("标题", md, true)
	if hasGeoWarning(list, GeoLintNoHeadings) {
		t.Fatalf("代码块不该被当成小标题，实际 %#v", list)
	}
	// 只剩「示例」一个小标题，不是问句 → 这里应当确实报问句占比低，
	// 说明代码块里的井号没有被算进小标题总数。
	if !hasGeoWarning(list, GeoLintQuestionHeadingsLow) {
		t.Fatalf("只有 1 个非问句小标题时应收敛到 question_headings_low，实际 %#v", list)
	}
}

// Markdown 站点里存了 HTML（导入或粘贴）时仍要能解析：
// 转换后会被再包一层 <p>（渲染同样如此），但不能因此丢掉导语与小标题。
func TestGeoEditorMarkdownWithHtmlContent(t *testing.T) {
	html := "<p>" + strings.Repeat("这", 80) + "</p>\n<h2>多少钱</h2>\n<p>参考 <a href=\"https://std.example.org/x\">标准</a>。</p>"
	list := markdownSite(0).LintArchiveGeoForEditor("标题", html, true)
	if hasGeoWarning(list, GeoLintNoHeadings) || hasGeoWarning(list, GeoLintAnswerBlockMissing) || hasGeoWarning(list, GeoLintNoSource) {
		t.Fatalf("Markdown 站点里的 HTML 正文不应丢结构，实际 %#v", list)
	}
}

// 非 markdown 站点收到 Markdown 时检查结果与渲染一致：渲染也不转换，
// 页面显示的是字面井号，检查就该按「没有结构」处理，不做自动猜测。
func TestGeoEditorHtmlSiteKeepsMarkdownAsText(t *testing.T) {
	md := strings.Repeat("这", 80) + "\n\n## 多少钱\n\n参考 [标准文档](https://std.example.org/doc)。"
	w := lintSite(nil)
	w.Content = &config.ContentConfig{Editor: ""}
	list := w.LintArchiveGeoForEditor("标题", md, true)
	if !hasGeoWarning(list, GeoLintAnswerBlockMissing) {
		t.Fatalf("非 markdown 站点不做转换，应按「没有答案块」报警，实际 %#v", list)
	}
}
