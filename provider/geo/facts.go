package geo

import (
	"regexp"
	"sort"
	"strings"
)

// reURL 匹配正文里的链接。末尾标点先排除，避免把中文句号吃进 URL。
var reURL = regexp.MustCompile(`https?://[^\s<>"'）)】\]]+`)

// FactTokens 抽出文本里「可核验的事实点」：数字+单位、日期、链接。
//
// 只抽这三类，不抽所有数字：编号、页码、章节号（「第 3 节」）不是事实，
// 把它们纳入核对会让 AI 每次生成都被判「编造」，检查就没人看了。
func FactTokens(text string) []string {
	var tokens []string
	for _, m := range reFactUnit.FindAllString(text, -1) {
		tokens = append(tokens, m)
	}
	for _, m := range reDate.FindAllString(text, -1) {
		tokens = append(tokens, m)
	}
	for _, m := range reURL.FindAllString(text, -1) {
		tokens = append(tokens, m)
	}
	return tokens
}

// UnverifiedFacts 返回 output 里出现、但 source 里找不到的事实点。
//
// 用途是阻止 AI「顺手补一个数字」。比较前压掉空白并转小写：
// 「10 mm」与「10mm」、「2024-01-01」与「2024 - 01 - 01」应视为同一事实，
// 否则每次都会因为排版差异误报。
func UnverifiedFacts(source, output string) []string {
	src := normalizeForFactMatch(source)
	seen := make(map[string]struct{})
	var missing []string
	for _, token := range FactTokens(output) {
		key := normalizeForFactMatch(token)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		if !strings.Contains(src, key) {
			missing = append(missing, token)
		}
	}
	sort.Strings(missing)
	return missing
}

func normalizeForFactMatch(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), ""))
}

// StripURLs 移除文本里的链接，并返回去掉的那些。
//
// 「来源占位」是由人去找真实出处的，AI 给的链接基本是编的（或者指向
// 一个看起来很像的域名）。这里不赌它给对，直接全部剥离，由管理员填写。
func StripURLs(text string) (string, []string) {
	found := reURL.FindAllString(text, -1)
	if len(found) == 0 {
		return text, nil
	}
	return reURL.ReplaceAllString(text, ""), found
}
