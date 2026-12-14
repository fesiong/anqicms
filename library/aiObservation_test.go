package library

import (
	"strings"
	"testing"
)

// 注册表与识别表必须同源：任何一条 AICrawlers 规则都要原样出现在 SpiderNames，
// 否则后台按 AICrawlers 统计时会漏掉实际被识别出来的抓取器。
func TestAICrawlersRegistryMatchesSpiderNames(t *testing.T) {
	if len(AICrawlers) == 0 {
		t.Fatal("AICrawlers 不能为空")
	}
	index := make(map[string]NameVal, len(SpiderNames))
	for _, v := range SpiderNames {
		index[v.Name] = v
	}
	for _, c := range AICrawlers {
		rule, ok := index[c.Token]
		if !ok {
			t.Errorf("AICrawlers 的 token %q 不在 SpiderNames 中", c.Token)
			continue
		}
		if rule.Val != c.Vendor || rule.Kind != c.Kind {
			t.Errorf("token %q 规则漂移: SpiderNames=%+v, AICrawlers=%+v", c.Token, rule, c)
		}
	}
	// 通用兜底必须仍在最后，否则 AI token 会被提前截成 other。
	n := len(SpiderNames)
	if n < 2 || SpiderNames[n-1].Name != "bot" || SpiderNames[n-2].Name != "spider" {
		t.Fatalf("兜底规则必须位于表尾，实际 %+v", SpiderNames[n-2:])
	}
}

// 同一厂商不同 token 的类别必须不同，这是「按类别决定抓取策略」的前提。
func TestGetAICrawlerKeepsTokenLevelKind(t *testing.T) {
	cases := []struct {
		ua     string
		vendor string
		kind   string
	}{
		{"GPTBot/1.2", "GPTBot", SpiderKindTrain},
		{"OAI-SearchBot/1.0", "GPTBot", SpiderKindSearch},
		{"ChatGPT-User/1.0", "GPTBot", SpiderKindUser},
		{"Doubaobot/1.0", "DoubaoBot", SpiderKindTrain},
		{"Doubao-User/1.0", "DoubaoBot", SpiderKindUser},
	}
	for _, tc := range cases {
		got, ok := GetAICrawler(tc.ua)
		if !ok || got.Vendor != tc.vendor || got.Kind != tc.kind {
			t.Errorf("GetAICrawler(%q) = %+v,%v，期望 %s/%s", tc.ua, got, ok, tc.vendor, tc.kind)
		}
	}
	if _, ok := GetAICrawler("Googlebot/2.1"); ok {
		t.Error("传统搜索引擎不能被算成 AI 抓取器")
	}
	if !IsAICrawlerVendor("DoubaoBot") || IsAICrawlerVendor("baidu") {
		t.Error("IsAICrawlerVendor 把搜索引擎和 AI 品牌弄混了")
	}
}

// referrer 归类要认完整 URL、裸 host、www 与子域；不能把相似域名误认成 AI。
func TestGetAIReferrer(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"https://chatgpt.com/", "chatgpt"},
		{"https://www.chatgpt.com/c/g-1", "chatgpt"},
		{"perplexity.ai/search?q=x", "perplexity"},
		{"https://www.perplexity.ai/search?q=x", "perplexity"},
		{"https://www.doubao.com/chat/123", "doubao"},
		{"https://chat.doubao.cn/", "doubao"},
		{"https://kimi.ai/", "kimi"},
		{"https://yuanbao.tencent.com/web", "yuanbao"},
		{"https://evil-chatgpt.com/", ""},
		{"https://chatgpt.com.evil.example/", ""},
		{"", ""},
		{"https://example.com/?q=chatgpt.com", ""},
		{"https://chatgpt.com:8443/a", "chatgpt"},
	}
	for _, tc := range cases {
		if got := GetAIReferrer(tc.raw); got != tc.want {
			t.Errorf("GetAIReferrer(%q) = %q，期望 %q", tc.raw, got, tc.want)
		}
	}
}

// 反向对照：把豆包域名拿掉后，上面的断言必须变红。
// 用真删整行而不是注释掉——注释里仍含原串，会让对照变成假绿。
func TestGetAIReferrerReverseControl(t *testing.T) {
	legacy := make([]AIReferrer, 0, len(AIReferrers))
	for _, r := range AIReferrers {
		if r.Source != "doubao" {
			legacy = append(legacy, r)
		}
	}
	original := AIReferrers
	AIReferrers = legacy
	defer func() { AIReferrers = original }()

	if got := GetAIReferrer("https://www.doubao.com/chat/1"); got != "" {
		t.Fatalf("去掉豆包规则后应归不出来，实际 %q", got)
	}
}

// 域名必须是「标签边界」匹配：包含子串不算命中。
func TestAIReferrerDomainsAreNormalized(t *testing.T) {
	for _, r := range AIReferrers {
		if r.Domain == "" || r.Source == "" {
			t.Errorf("空域名或空来源: %+v", r)
		}
		if strings.Contains(r.Domain, "://") || strings.Contains(r.Domain, "/") {
			t.Errorf("AIReferrers.Domain 应只存 host: %+v", r)
		}
	}
}
