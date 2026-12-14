package provider

import (
	"regexp"
	"strings"

	"kandaoni.com/anqicms/library"
)

// parseWordPatterns 解析词表条目的三种写法：
//
//	关键词            固定词，进 Aho-Corasick
//	关键词|替换词      固定词 + 替换目标（只有内容审核会用到替换）
//	{正则}           按正则匹配
//
// 这是从 compileSensitiveWords 里抽出来的：GEO 发布检查要用同一套匹配能力，
// 但词表必须独立（见 config.PluginGeoConfig.BannedPhrases）。抽出来而不是复制，
// 是为了「{正则}」与「|替换」这两种格式以后只有一处解析逻辑 —— 复制一份的话，
// 一边改了另一边不会报错，只会静默少匹配几个词。
func parseWordPatterns(words []string) (fixed []string, regexes []*regexp.Regexp, replacements map[string]string) {
	replacements = make(map[string]string)

	for _, word := range words {
		if len(word) == 0 {
			continue
		}
		pattern := word
		replacement := ""
		if idx := strings.Index(word, "|"); idx >= 0 {
			pattern = word[:idx]
			replacement = word[idx+1:]
		}
		if len(pattern) == 0 {
			continue
		}
		if strings.HasPrefix(pattern, "{") && strings.HasSuffix(pattern, "}") && len(pattern) > 2 {
			newWord := pattern[1 : len(pattern)-1]
			re, err := regexp.Compile(newWord)
			if err == nil {
				regexes = append(regexes, re)
				if replacement != "" {
					replacements[newWord] = replacement
				}
			}
		} else {
			fixed = append(fixed, pattern)
			if replacement != "" {
				replacements[pattern] = replacement
			}
		}
	}
	return fixed, regexes, replacements
}

// phraseMatcher 是「只匹配、不替换」的词表匹配器。
//
// 敏感词那套带替换语义（把命中词换成另一个词），GEO 发布检查只需要知道
// 「命中了哪些」，拿替换表反而会误导调用方以为可以自动改写正文。
type phraseMatcher struct {
	ac      *library.AhoCorasick
	regexes []*regexp.Regexp
}

func newPhraseMatcher(words []string) *phraseMatcher {
	fixed, regexes, _ := parseWordPatterns(words)
	m := &phraseMatcher{regexes: regexes}
	if len(fixed) > 0 {
		m.ac = library.NewAhoCorasick(fixed)
	}
	return m
}

// Match 返回去重后的命中词，按首次出现顺序排列。
//
// 去重是必须的：同一个词在正文出现十次，前端弹窗里不该列十行；
// 而 Aho-Corasick 的 MultiMatch 会为每次出现各返回一条。
func (m *phraseMatcher) Match(text string) (matches []string) {
	if m == nil || text == "" {
		return nil
	}
	seen := make(map[string]struct{})
	add := func(hit string) {
		if hit == "" {
			return
		}
		if _, ok := seen[hit]; ok {
			return
		}
		seen[hit] = struct{}{}
		matches = append(matches, hit)
	}

	if m.ac != nil {
		for _, hit := range m.ac.MultiMatch([]byte(text)) {
			add(string(hit.Pattern))
		}
	}
	for _, re := range m.regexes {
		for _, hit := range re.FindAllString(text, -1) {
			add(hit)
		}
	}
	return matches
}
