package geo

import (
	"reflect"
	"strings"
	"testing"
)

func TestUnverifiedFactsIgnoresFormatting(t *testing.T) {
	source := "温度要求 10 mm，2024-01-01 发布，详见 https://example.org/a。"
	output := "要求 10mm，2024 - 01 - 01 发布，详见 https://example.org/a。"
	if missing := UnverifiedFacts(source, output); len(missing) != 0 {
		t.Fatalf("同一事实的不同排版不应报编造：%#v", missing)
	}
}

func TestUnverifiedFactsFindsNewNumbersAndLinks(t *testing.T) {
	source := "文章只说效率提升，没有数字。"
	output := "效率提升 87%，参见 https://fake.example.com/report。"
	missing := UnverifiedFacts(source, output)
	if len(missing) != 2 {
		t.Fatalf("应报 2 个未核验事实，实际 %#v", missing)
	}
	joined := strings.Join(missing, "|")
	if !strings.Contains(joined, "87%") || !strings.Contains(joined, "https://fake.example.com/report") {
		t.Fatalf("未核验项错误：%s", joined)
	}
}

func TestUnverifiedFactsDedupes(t *testing.T) {
	missing := UnverifiedFacts("", "增长 30%，增长 30%，增长 30%。")
	if !reflect.DeepEqual(missing, []string{"30%"}) {
		t.Fatalf("重复事实应去重，实际 %#v", missing)
	}
}

func TestStripURLs(t *testing.T) {
	text, urls := StripURLs("- 标准 https://a.example/x，另见 http://b.example/y。")
	if len(urls) != 2 {
		t.Fatalf("应抽出 2 个链接，实际 %#v", urls)
	}
	if strings.Contains(text, "http") {
		t.Fatalf("链接未被移除：%s", text)
	}
}
