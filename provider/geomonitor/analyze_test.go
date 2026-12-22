package geomonitor

import (
	"reflect"
	"testing"
)

func TestAnalyzeBrandMention(t *testing.T) {
	in := AnalyzeInput{
		BrandNames: []string{"DeepSeek", "豆包"},
		AnswerText: "DeepSeek 在推理任务上表现不错，豆包也支持联网。",
	}
	res := Analyze(in)
	if !res.BrandMentioned {
		t.Error("应识别到品牌提及")
	}
}

// 反向对照：ASCII 别名必须按 token / 词边界匹配，不能在字母数字串内部误命中。
func TestAnalyzeBrandBoundaryMatch(t *testing.T) {
	brand := []string{"doubao"}
	negative := AnalyzeInput{BrandNames: brand, AnswerText: "xdoubao 是另一个产品，doubaox 也是。"}
	if Analyze(negative).BrandMentioned {
		t.Error("ASCII 别名在字母数字串内部不应命中（边界匹配被破坏）")
	}

	positive := AnalyzeInput{BrandNames: brand, AnswerText: "你可以用 doubao 提问。"}
	if !Analyze(positive).BrandMentioned {
		t.Error("独立 token 位置应命中")
	}
}

// 字母 + 中文混排别名：整体作为边界匹配单元，不截断到英文片段；token 内部不误命中。
func TestAnalyzeMixedAliasBoundary(t *testing.T) {
	alias := []string{"Kimi智能助手"}
	hit := Analyze(AnalyzeInput{BrandNames: alias, AnswerText: "Kimi智能助手 支持联网查询。"})
	if !hit.BrandMentioned {
		t.Error("混排别名整体应命中")
	}

	miss := Analyze(AnalyzeInput{BrandNames: alias, AnswerText: "xKimi智能助手 与 Kimi智能助手y 是其他名称。"})
	if miss.BrandMentioned {
		t.Error("混排别名在字母数字串内部不应命中（边界匹配被破坏）")
	}
}

// 中文别名直接包含匹配。
func TestAnalyzeChineseAliasSubstring(t *testing.T) {
	in := AnalyzeInput{
		BrandNames: []string{"豆包"},
		AnswerText: "豆包支持多模态对话。",
	}
	if !Analyze(in).BrandMentioned {
		t.Error("中文别名应包含命中")
	}
}

func TestAnalyzeCompetitorsDedupeOrder(t *testing.T) {
	in := AnalyzeInput{
		CompetitorNames: []string{"", "Kimi", "DeepSeek", "kimi", "  "},
		AnswerText:      "Kimi 和 DeepSeek 都可对比，kimi 再次出现。",
	}
	res := Analyze(in)
	want := []string{"Kimi", "DeepSeek"}
	if !reflect.DeepEqual(res.Competitors, want) {
		t.Errorf("Competitors = %#v, want %#v", res.Competitors, want)
	}
}

func TestAnalyzeCompetitorBoundary(t *testing.T) {
	in := AnalyzeInput{
		CompetitorNames: []string{"kimi"},
		AnswerText:      "mkimi 与 kimix 不属于该竞品。",
	}
	if got := Analyze(in).Competitors; len(got) != 0 {
		t.Errorf("竞品在 token 内部不应命中，got %#v", got)
	}
}

func TestAnalyzeCitationsExtractAndNormalize(t *testing.T) {
	owned := BuildOwnedDomainSet("https://example.com", nil, nil)
	in := AnalyzeInput{
		OwnedHosts: owned,
		AnswerText: `参考 https://example.com/blog/post/，以及 https://third-party.org/a?x=1#frag。
重复出现：https://example.com/blog/post/。非法链接：ftp://nope.com/ 与 https://`,
	}
	res := Analyze(in)

	if len(res.Citations) != 2 {
		t.Fatalf("引用条数 = %d, want 2（按 urlHash 去重）；%#v", len(res.Citations), res.Citations)
	}

	first := res.Citations[0]
	if first.URL != "https://example.com/blog/post/" {
		t.Errorf("原始 URL = %q", first.URL)
	}
	if first.NormalizedURL != "https://example.com/blog/post" {
		t.Errorf("归一化 URL = %q", first.NormalizedURL)
	}
	if first.Host != "example.com" || !first.IsOwn {
		t.Errorf("首条引用归属错误：%+v", first)
	}

	second := res.Citations[1]
	if second.Host != "third-party.org" || second.IsOwn {
		t.Errorf("第二条引用归属错误：%+v", second)
	}
	if second.NormalizedURL != "https://third-party.org/a?x=1" {
		t.Errorf("第二条归一化 = %q（fragment 应去除、query 原样保留）", second.NormalizedURL)
	}
}

// 尾部标点剥离：ASCII 与中文 / 全角标点都要处理，连续尾部标点逐个剥掉。
func TestAnalyzeCitationsTrimTrailingPunct(t *testing.T) {
	cases := []struct {
		in  string
		raw string
	}{
		{"链接 https://a.com/。", "https://a.com/"},
		{"链接 https://a.com/page，下一段", "https://a.com/page"},
		{"见 https://a.com/x).", "https://a.com/x"},
		{"见 https://a.com/x》", "https://a.com/x"},
	}
	for _, c := range cases {
		res := Analyze(AnalyzeInput{AnswerText: c.in})
		if len(res.Citations) != 1 {
			t.Errorf("%q: 引用条数 = %d, want 1", c.in, len(res.Citations))
			continue
		}
		if res.Citations[0].URL != c.raw {
			t.Errorf("%q: 尾部标点剥离后 URL = %q, want %q", c.in, res.Citations[0].URL, c.raw)
		}
	}
}

func TestAnalyzeEmptyInput(t *testing.T) {
	res := Analyze(AnalyzeInput{})
	if res.BrandMentioned || len(res.Competitors) != 0 || len(res.Citations) != 0 {
		t.Errorf("空输入不应有命中：%+v", res)
	}
}
