package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/pkg/ai/eino"
	"kandaoni.com/anqicms/provider/geo"
)

// AI 补结构的四种产出。
const (
	GeoAiAnswerBlock = "answer_block"
	GeoAiKeyPoints   = "key_points"
	GeoAiFAQ         = "faq"
	GeoAiSources     = "sources"
)

// geoAiKinds 是允许的 kind 白名单：kind 直接决定 prompt，不能让调用方
// 传任意字符串进来拼进提示词。
var geoAiKinds = map[string]struct{}{
	GeoAiAnswerBlock: {},
	GeoAiKeyPoints:   {},
	GeoAiFAQ:         {},
	GeoAiSources:     {},
}

// geoAiTimeout 是单次调用超时。生成的是几百字片段，不是整篇长文，
// 90s 足够；再长说明上游已经卡住，不该让编辑器一直转圈。
const geoAiTimeout = 90 * time.Second

// geoAiMaxInputRunes 限制送进 prompt 的正文长度。
//
// 截断从尾部截：标题与开头才是「这篇文章讲什么」的依据，
// 尾部通常是相关推荐/免责声明，对生成帮助最小。
const geoAiMaxInputRunes = 8000

// GeoAiItem 是结构化产出的条目（FAQ 的问答、来源占位的每一行）。
type GeoAiItem struct {
	Question string `json:"question,omitempty"`
	Answer   string `json:"answer,omitempty"`
	Text     string `json:"text,omitempty"`
	// Status 固定为「待核验」：AI 给的来源与问答未经人工核对，
	// 前端据此打标签，不允许直接当成已核实内容发出去。
	Status string `json:"status,omitempty"`
}

// GeoAiResult 是一次「AI 补结构」的结果。
//
// Verified 恒为 false：这个结构里没有任何字段能证明人工已确认，
// 前端必须在用户勾选「我已核对」后才允许插入正文。把「已确认」
// 放在后端返回里等于自欺 —— 请求方根本没提交过确认动作。
type GeoAiResult struct {
	Kind     string      `json:"kind"`
	Text     string      `json:"text"` // Markdown，供 markdown 编辑器插入
	HTML     string      `json:"html"` // 同一内容的 HTML，供富文本编辑器插入
	Items    []GeoAiItem `json:"items,omitempty"`
	Verified bool        `json:"verified"`
	Warnings []string    `json:"warnings,omitempty"`
}

// geoAiCompleteFn 允许测试替换 AI 调用；生产恒为 (*Website).geoAiComplete。
//
// 必须留这个缝：事实校验的核心行为是「第一次编了数字 → 重试 → 仍编就拒绝」，
// 没有缝就只能拿真 key 去撞运气，线上出问题也没法复现。
var geoAiCompleteFn = (*Website).geoAiComplete

// GenerateGeoStructure 生成可直接插入正文的结构片段。
//
// 三条硬约束：
//  1. 只产出片段，不写库 —— 落库由用户确认后走正常的文档保存流程；
//  2. 输出里出现原文没有的数字/日期/链接时先重试一次，仍出现就报错，
//     绝不把编造的数据交给编辑器（哪怕标了「待核验」）；
//  3. 来源类产出剥离所有链接：链接是最容易被编造、也最容易被误信的一项。
func (w *Website) GenerateGeoStructure(kind, title, content string) (*GeoAiResult, error) {
	if _, ok := geoAiKinds[kind]; !ok {
		return nil, errors.New("不支持的生成类型")
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, errors.New("正文为空，无法生成结构")
	}
	sourceText := geoAiPlainText(content)
	if utf8.RuneCountInString(sourceText) > geoAiMaxInputRunes {
		sourceText = string([]rune(sourceText)[:geoAiMaxInputRunes])
	}

	prompt := geoAiPrompt(kind, title, sourceText, w.System != nil && strings.HasPrefix(w.System.Language, "en"))
	output, err := geoAiCompleteFn(w, prompt)
	if err != nil {
		return nil, err
	}
	output = stripCodeFence(output)
	if strings.TrimSpace(output) == "" {
		return nil, errors.New("AI 返回为空，请重试")
	}

	result := &GeoAiResult{Kind: kind, Verified: false}

	if kind == GeoAiSources {
		text, urls := geo.StripURLs(output)
		if len(urls) > 0 {
			result.Warnings = append(result.Warnings,
				fmt.Sprintf("已移除 AI 给出的 %d 个链接：来源必须由人工核验后填写", len(urls)))
		}
		text = normalizeSourcePlaceholders(text)
		result.Items = parseSourceItems(text)
		if len(result.Items) == 0 {
			return nil, errors.New("AI 没有给出可用的来源占位，请重试或手动补充")
		}
		result.Text = text
		result.HTML = library.MarkdownToHTML(text)
		return result, nil
	}

	// 事实校验：原文里没有的数字/日期/链接，一律不允许出现在产出里。
	missing := geo.UnverifiedFacts(sourceText, output)
	if len(missing) > 0 {
		retryPrompt := geoAiRetryPrompt(kind, title, sourceText, missing)
		retried, retryErr := geoAiCompleteFn(w, retryPrompt)
		if retryErr == nil {
			retried = stripCodeFence(retried)
			if leftover := geo.UnverifiedFacts(sourceText, retried); len(leftover) == 0 && strings.TrimSpace(retried) != "" {
				output = retried
				missing = nil
			} else if len(leftover) > 0 {
				missing = leftover
			}
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("AI 输出含原文没有的数据（%s），已拒绝；请补充事实后重试", strings.Join(missing, "、"))
	}

	result.Text = output
	result.HTML = library.MarkdownToHTML(output)
	if kind == GeoAiFAQ {
		result.Items = parseFaqItems(output)
	} else if kind == GeoAiKeyPoints {
		result.Items = parseKeyPointItems(output)
	}
	return result, nil
}

// geoAiUserCompleteFn / geoAiOfficialCompleteFn 是两个可注入的调用缝。
//
// 分两支是为了让「走哪条引擎」这件事可被测试：生产分别指向用户自配引擎
// 与安企官方 AI，测试替换后只验证路由与错误传播，不碰真实网络与全局状态。
var (
	geoAiUserCompleteFn     = (*Website).geoAiCompleteByUserConfig
	geoAiOfficialCompleteFn = geoAiCompleteByOfficial
)

// geoAiComplete 调用 AI 引擎补全 prompt，有两个分支：
//
//   - AiEngine != AiEngineDefault：站点「AI 生成设置」里用户自配的引擎
//     （OpenAI / DeepSeek / Spark），走用户自己的 key；
//   - AiEngine == AiEngineDefault（含空值）：安企官方 AI，与 /anqi/ai/chat
//     的「官方模型 + purePromptMode」同源，走官方网关与官方凭证。
//
// 与翻译共用引擎选择逻辑，但超时独立：翻译 60s，这里 90s。
// 不复用 SelfAiTranslate 是因为它会在 prompt 外包一层「翻译成 xx 语言」。
func (w *Website) geoAiComplete(prompt string) (string, error) {
	if w == nil || w.AiGenerateConfig == nil {
		// 空配置等同 AiEngineDefault：官方 AI 不需要站点自配 key，
		// 只依赖绑定的安企账号，因此仍可走官方分支。
		return geoAiOfficialCompleteFn(prompt)
	}
	cfg := *w.AiGenerateConfig
	if cfg.AiEngine != config.AiEngineDefault {
		return geoAiUserCompleteFn(w, cfg, prompt)
	}
	return geoAiOfficialCompleteFn(prompt)
}

// geoAiCompleteByUserConfig 走站点自配的 OpenAI / DeepSeek / Spark 引擎。
func (w *Website) geoAiCompleteByUserConfig(cfg config.AiGenerateConfig, prompt string) (string, error) {
	switch cfg.AiEngine {
	case config.AiEngineOpenAI, config.AiEngineDeepSeek:
		if cfg.AiEngine == config.AiEngineOpenAI && !cfg.ApiValid {
			return "", errors.New("AI 接口不可用，请先在 AI 设置里检查")
		}
		key := w.GetOpenAIKey()
		if key == "" {
			return "", errors.New("没有可用的 API Key")
		}
		res, err := openAIChatCompletion(cfg, key, prompt, geoAiTimeout)
		if err != nil {
			if res != nil && (res.Code == 401 || res.Code == 429) {
				w.SetOpenAIKeyInvalid(key)
			}
			return "", err
		}
		if res == nil || strings.TrimSpace(res.Content) == "" {
			return "", errors.New("AI 返回为空，请重试")
		}
		return res.Content, nil
	case config.AiEngineSpark:
		return GetSparkResponse(cfg.Spark, prompt)
	default:
		return "", errors.New("未启用 AI 生成，请先在 AI 设置里选择引擎")
	}
}

// geoAiCompleteByOfficial 走安企官方 AI。
//
// 用局部 eino client 而非全局 SetOfficialConfig，避免把 AI 助手正在使用的
// 模型配置切走；超时用独立 context 而非全局 eino 的 120s 配置。
func geoAiCompleteByOfficial(prompt string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), geoAiTimeout)
	defer cancel()
	output, err := eino.GenerateTextOfficial(ctx, "anqi-flash", prompt, 4096)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(output) == "" {
		return "", errors.New("AI 返回为空，请重试")
	}
	return output, nil
}

// geoAiPlainText 把正文转成纯文本给模型与事实校验用。
//
// HTML 走 StripTags，Markdown 直接保留：Markdown 的 # 与 - 对模型是有效
// 结构信息，剥掉反而让「三个要点」这类指令理解变差。
func geoAiPlainText(content string) string {
	if strings.HasPrefix(strings.TrimSpace(content), "<") {
		return library.StripTags(content)
	}
	return content
}

func stripCodeFence(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "```") {
		return s
	}
	s = strings.TrimPrefix(s, "```")
	// 去掉第一行的语言名（```markdown）
	if idx := strings.Index(s, "\n"); idx >= 0 {
		s = s[idx+1:]
	}
	s = strings.TrimSuffix(strings.TrimSpace(s), "```")
	return strings.TrimSpace(s)
}

// normalizeSourcePlaceholders 保证每一行来源都带「待核验」标记。
//
// 不依赖模型本身是否照做：模型偶尔会直接输出「- 国家标准 GB/T xxx」，
// 少了标记，编辑滚动时就会把它当成已核实来源。
func normalizeSourcePlaceholders(text string) string {
	lines := strings.Split(text, "\n")
	var out []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "- ") && !strings.HasPrefix(line, "* ") {
			line = "- " + line
		}
		if !strings.Contains(line, "待核验") {
			line = strings.Replace(line, "- ", "- [待核验] ", 1)
			line = strings.Replace(line, "* ", "- [待核验] ", 1)
		}
		out = append(out, line)
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n")
}

func parseSourceItems(text string) []GeoAiItem {
	var items []GeoAiItem
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimPrefix(line, "- ")
		line = strings.TrimPrefix(line, "* ")
		line = strings.TrimSpace(strings.TrimPrefix(line, "[待核验]"))
		if line == "" {
			continue
		}
		items = append(items, GeoAiItem{Text: line, Status: "待核验"})
	}
	return items
}

// parseKeyPointItems 把要点列表拆成结构化条目。
//
// 去掉每行开头的 `-`、`*` 与空白，忽略空行；`GeoAiItem.Text` 保存单条要点。
// Text / HTML 保持完整 Markdown，兼容现有正文降级路径。
func parseKeyPointItems(text string) []GeoAiItem {
	var items []GeoAiItem
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimLeft(line, "-* ")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		items = append(items, GeoAiItem{Text: line})
	}
	return items
}

// parseFaqItems 从「Q: / A:」文本里拆出问答对。
//
// 解析失败不报错：结果本来就是给人工确认的，前端会显示可编辑原文；
// 报错反而会让用户连已经生成的内容都看不到。
func parseFaqItems(text string) []GeoAiItem {
	var items []GeoAiItem
	var current *GeoAiItem
	flush := func() {
		if current != nil && strings.TrimSpace(current.Question) != "" {
			items = append(items, *current)
		}
		current = nil
	}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		line = strings.TrimLeft(line, "*# ")
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "q:") || strings.HasPrefix(lower, "q：") ||
			strings.HasPrefix(line, "问题：") || strings.HasPrefix(line, "问："):
			flush()
			current = &GeoAiItem{Question: trimQaPrefix(line), Status: "待核验"}
		case strings.HasPrefix(lower, "a:") || strings.HasPrefix(lower, "a：") ||
			strings.HasPrefix(line, "答："):
			if current != nil {
				current.Answer = trimQaPrefix(line)
			}
		default:
			// 续行并入答案，模型有时把答案写成两行。
			if current != nil && current.Answer != "" {
				current.Answer += " " + line
			}
		}
	}
	flush()
	return items
}

func trimQaPrefix(line string) string {
	line = strings.TrimLeft(line, "*# ")
	for _, prefix := range []string{"问题：", "问：", "Q:", "Q：", "q:", "q：", "答：", "A:", "A：", "a:", "a："} {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	return strings.TrimSpace(line)
}

func geoAiPrompt(kind, title, content string, english bool) string {
	if english {
		return geoAiPromptEN(kind, title, content)
	}
	head := "你是中文内容编辑。请只根据下面这篇文章生成指定片段。\n" +
		"硬性约束：\n" +
		"1. 只能使用文章中已经出现的事实、数字、单位、日期、机构名；\n" +
		"2. 不得新增文章里没有的任何数字、日期、链接、人名或机构；\n" +
		"3. 不要写「本文」「小编」「以上就是」这类套话；\n" +
		"4. 直接输出结果，不要解释，不要用代码块包裹。\n\n" +
		"文章标题：" + title + "\n\n文章正文：\n" + content + "\n\n"
	switch kind {
	case GeoAiAnswerBlock:
		return head + "任务：写一段 60–120 字的答案块，直接回答标题里的问题，放在文章开头。只输出这一段。"
	case GeoAiKeyPoints:
		return head + "任务：提炼 3 条要点，每条单独一行，以「- 」开头，每条不超过 40 字。只输出这 3 行。"
	case GeoAiFAQ:
		return head + "任务：生成 5 组问答，格式严格为：\nQ: 问题\nA: 答案\n答案只能使用文章里的事实；文章回答不了的问题不要生成。"
	case GeoAiSources:
		return head + "任务：为这篇文章列出 2–3 条「待核验来源占位」，每条一行，格式：\n" +
			"- [待核验] 来源标题｜发布机构｜日期（不确定就写「待补充」）\n" +
			"禁止输出任何 URL、域名、链接；禁止编造具体报告名与日期。"
	}
	return head
}

func geoAiPromptEN(kind, title, content string) string {
	head := "You are a content editor. Use ONLY the article below.\n" +
		"Hard rules:\n" +
		"1. Use only facts, numbers, units, dates and organizations already present in the article;\n" +
		"2. Never invent numbers, dates, links, names or organizations;\n" +
		"3. No filler such as \"this article\";\n" +
		"4. Output the result only, no explanation, no code fences.\n\n" +
		"Title: " + title + "\n\nArticle:\n" + content + "\n\n"
	switch kind {
	case GeoAiAnswerBlock:
		return head + "Task: write a 60-120 word answer block that directly answers the question in the title. Output the paragraph only."
	case GeoAiKeyPoints:
		return head + "Task: extract 3 key points, one per line, starting with \"- \", max 40 words each. Output only these 3 lines."
	case GeoAiFAQ:
		return head + "Task: produce 5 Q&A pairs in this exact format:\nQ: question\nA: answer\nAnswers must use only facts from the article. Skip questions the article cannot answer."
	case GeoAiSources:
		return head + "Task: list 2-3 source placeholders, one per line, in this format:\n" +
			"- [待核验] source title | publisher | date (write \"TBD\" if unknown)\n" +
			"Do NOT output any URL, domain or link. Do not invent report names or dates."
	}
	return head
}

func geoAiRetryPrompt(kind, title, content string, missing []string) string {
	base := geoAiPrompt(kind, title, content, false)
	return base + "\n\n上一次输出里出现了原文没有的数据：" + strings.Join(missing, "、") +
		"。请重写，删掉这些数据或改成原文已有的表述；不要新增任何原文没有的数字、日期或链接。"
}
