package provider

import (
	"reflect"
	"sort"
	"testing"
)

// TestParseWordPatternsKeepsSensitiveSemantics 锁住从 compileSensitiveWords
// 抽出来的解析规则：抽出后若行为变了，内容审核会静默少匹配几个词。
func TestParseWordPatternsKeepsSensitiveSemantics(t *testing.T) {
	fixed, regexes, replacements := parseWordPatterns([]string{
		"第一|很好",
		"最",
		`{\d{3,}}`,
		"",
		"|只剩替换",
		"{[a-}",
	})
	sort.Strings(fixed)
	if !reflect.DeepEqual(fixed, []string{"最", "第一"}) {
		t.Fatalf("固定词解析错误：%#v", fixed)
	}
	if len(regexes) != 1 {
		t.Fatalf("应只有 1 条合法正则（非法正则丢弃），实际 %d 条", len(regexes))
	}
	if replacements["第一"] != "很好" {
		t.Fatalf("替换词丢失：%#v", replacements)
	}
	if _, ok := replacements["最"]; ok {
		t.Fatalf("无替换词的条目不该进替换表：%#v", replacements)
	}
}

func TestPhraseMatcherMatchesFixedAndRegex(t *testing.T) {
	m := newPhraseMatcher([]string{"最", "第一|首选", `{\d{3,}}`})
	got := m.Match("最专业，第一，1000 次，第一")
	sort.Strings(got)
	if !reflect.DeepEqual(got, []string{"1000", "最", "第一"}) {
		t.Fatalf("匹配结果错误：%#v", got)
	}
}

func TestPhraseMatcherNilSafe(t *testing.T) {
	var m *phraseMatcher
	if got := m.Match("随便"); got != nil {
		t.Fatalf("nil 匹配器不应 panic 或返回结果：%#v", got)
	}
	if got := newPhraseMatcher(nil).Match("随便"); got != nil {
		t.Fatalf("空词表不应返回结果：%#v", got)
	}
}
