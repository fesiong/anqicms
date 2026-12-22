package geomonitor

import (
	"regexp"
	"strings"
)

// AnalyzeInput 自动识别建议的输入。
type AnalyzeInput struct {
	BrandNames      []string
	CompetitorNames []string
	AnswerText      string
	OwnedHosts      map[string]struct{}
}

// AnalyzeCitation 单条引用的归一化与归属建议。
type AnalyzeCitation struct {
	URL           string // 从文本提取并去尾部标点后的原始 URL
	NormalizedURL string
	URLHash       string
	Host          string
	IsOwn         bool
}

// AnalyzeResult 确定性规则给出的识别建议（不写库、不判定推荐层级 / 情感 / 准确率）。
type AnalyzeResult struct {
	BrandMentioned bool
	Competitors    []string
	Citations      []AnalyzeCitation
}

// urlExtractRe 匹配正文中的 http(s):// 链接；占位与括号类字符不纳入 URL。
var urlExtractRe = regexp.MustCompile(`https?://[^\s"'<>\[\]()，。；：！？、]+`)

// trailingPunctuation 为 URL 尾部应剥离的标点（ASCII 与中文 / 全角）。
var trailingPunctuation = strings.Split(`.,;:!?)]}>。，；：！？）》】」』”’`, "")

// Analyze 按确定性规则返回品牌提及、竞品命中、引用建议。
func Analyze(in AnalyzeInput) AnalyzeResult {
	result := AnalyzeResult{Competitors: []string{}, Citations: []AnalyzeCitation{}}

	for _, name := range in.BrandNames {
		if aliasMatches(name, in.AnswerText) {
			result.BrandMentioned = true
			break
		}
	}

	seenCompetitor := make(map[string]struct{})
	for _, name := range in.CompetitorNames {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, ok := seenCompetitor[key]; ok {
			continue
		}
		if aliasMatches(trimmed, in.AnswerText) {
			seenCompetitor[key] = struct{}{}
			result.Competitors = append(result.Competitors, trimmed)
		}
	}

	seenURL := make(map[string]struct{})
	for _, match := range urlExtractRe.FindAllString(in.AnswerText, -1) {
		raw := strings.TrimRightFunc(match, func(r rune) bool {
			for _, p := range trailingPunctuation {
				if p == string(r) {
					return true
				}
			}
			return false
		})
		if raw == "" {
			continue
		}
		normalized, hash, host, err := NormalizeURL(raw)
		if err != nil {
			continue
		}
		if _, ok := seenURL[hash]; ok {
			continue
		}
		seenURL[hash] = struct{}{}
		result.Citations = append(result.Citations, AnalyzeCitation{
			URL:           raw,
			NormalizedURL: normalized,
			URLHash:       hash,
			Host:          host,
			IsOwn:         IsOwnDomain(host, in.OwnedHosts),
		})
	}

	return result
}

// aliasMatches 判断别名是否在文本中命中。
// 规则：别名含 ASCII 字母时按词边界 / token 大小写不敏感匹配（别名中的正则元字符先转义，
// 别名整体作为一个匹配单元，正则不截断别名内部；字母与中文混排的别名按整体边界判断，
// 不会只匹配到其中的英文片段）；不含 ASCII 字母的别名（纯中文 / 纯数字等）直接做包含匹配；
// 空别名不命中。
func aliasMatches(alias, text string) bool {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return false
	}
	if text == "" {
		return false
	}
	if hasASCIILetter(alias) {
		escaped := aliasMetaRe.ReplaceAllString(alias, `\$0`)
		// 边界：别名两侧不能紧邻 ASCII 字母 / 数字 / 下划线，避免 "xdoubao"、"豆包x" 一类误匹配。
		re := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_])` + escaped + `($|[^A-Za-z0-9_])`)
		return re.MatchString(text)
	}
	return strings.Contains(text, alias)
}

func hasASCIILetter(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return true
		}
	}
	return false
}
