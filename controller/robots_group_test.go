package controller

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/provider"
)

func testRobotsSite(banSpider int, kinds ...string) *provider.Website {
	return &provider.Website{
		System:        &config.SystemConfig{BaseUrl: "https://example.com", BanSpider: banSpider, SpiderBanKinds: kinds},
		PluginSitemap: &config.PluginSitemapConfig{Type: "xml"},
	}
}

// parseRobotsGroups 把 robots.txt 解析成「User-agent → 该组规则行」。
// 只用字符串 Contains 断言分不清某条规则落在哪一组，而分组归属正是 robots
// 协议的核心语义：具体分组覆盖 *，同一行写错组等于策略完全相反。
func parseRobotsGroups(body string) map[string][]string {
	groups := make(map[string][]string)
	var current []string
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			current = nil
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "user-agent:") {
			ua := strings.TrimSpace(line[len("user-agent:"):])
			current = append(current, ua)
			if _, ok := groups[ua]; !ok {
				groups[ua] = nil
			}
			continue
		}
		for _, ua := range current {
			groups[ua] = append(groups[ua], line)
		}
	}

	return groups
}

func wantRules(t *testing.T, groups map[string][]string, ua string, want ...string) {
	t.Helper()
	got := groups[ua]
	if len(got) != len(want) {
		t.Fatalf("%s 组规则 = %v, want %v（全部组: %v）", ua, got, want, groups)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s 组第 %d 条 = %q, want %q", ua, i+1, got[i], want[i])
		}
	}
}

// TestBuildAutoRobotsExplicitSearchBots 钉住「默认逐个点名检索类、训练类不出现」。
// 训练类默认没有独立分组，靠 * 兜底（等价于允许），不能被写成 Disallow。
func TestBuildAutoRobotsExplicitSearchBots(t *testing.T) {
	body := provider.BuildAutoRobots(testRobotsSite(0))
	groups := parseRobotsGroups(body)

	for _, ua := range []string{"Googlebot", "bingbot", "Baiduspider", "OAI-SearchBot", "Claude-SearchBot", "PerplexityBot"} {
		wantRules(t, groups, ua, "Allow: /", "Disallow: /system", "Disallow: /static")
	}
	for _, ua := range []string{"GPTBot", "ClaudeBot", "CCBot", "Google-Extended", "ChatGPT-User", "Claude-User"} {
		if _, ok := groups[ua]; ok {
			t.Fatalf("默认配置不应出现 %s 独立分组（会改变默认抓取策略）: %q", ua, body)
		}
	}
	wantRules(t, groups, "*", "Disallow: /system", "Disallow: /static")

	if err := checkSitemapDirective(body); err != nil {
		t.Fatalf("自动生成的 robots.txt 仍不可用: %v", err)
	}
}

// TestBuildAutoRobotsBansTrainingOnly 是主场景：只拦训练类，检索类必须照常来。
// 若哪天把「拦训练」写成整站 Disallow: /，检索类那几条断言立刻红。
func TestBuildAutoRobotsBansTrainingOnly(t *testing.T) {
	body := provider.BuildAutoRobots(testRobotsSite(0, library.SpiderKindTrain))
	groups := parseRobotsGroups(body)

	for _, ua := range []string{"GPTBot", "ClaudeBot", "CCBot", "Google-Extended", "Applebot-Extended", "meta-externalagent", "Amazonbot"} {
		wantRules(t, groups, ua, "Disallow: /")
	}
	for _, ua := range []string{"Googlebot", "bingbot", "Baiduspider", "OAI-SearchBot", "Claude-SearchBot", "PerplexityBot"} {
		wantRules(t, groups, ua, "Allow: /", "Disallow: /system", "Disallow: /static")
	}
	if err := checkSitemapDirective(body); err != nil {
		t.Fatalf("拦训练类后 Sitemap 指令丢失: %v", err)
	}
}

// TestBuildAutoRobotsBansUserFetch 覆盖「拦用户触发抓取」与「拦未识别」，
// 以及 ban_spider=1 的兼容分支（旧配置仍表示拦全部）。
func TestBuildAutoRobotsBansUserFetch(t *testing.T) {
	groups := parseRobotsGroups(provider.BuildAutoRobots(testRobotsSite(0, library.SpiderKindUser)))
	for _, ua := range []string{"ChatGPT-User", "Claude-User", "Perplexity-User", "MistralAI-User", "DuckAssistBot"} {
		wantRules(t, groups, ua, "Disallow: /")
	}
	wantRules(t, groups, "Googlebot", "Allow: /", "Disallow: /system", "Disallow: /static")

	// 拦未识别：* 组整体 Disallow，已显式登记的检索组不受影响。
	groups = parseRobotsGroups(provider.BuildAutoRobots(testRobotsSite(0, library.SpiderKindOther)))
	wantRules(t, groups, "*", "Disallow: /")
	wantRules(t, groups, "Googlebot", "Allow: /", "Disallow: /system", "Disallow: /static")

	// 兼容旧配置：只有一条 Disallow: /，不再输出任何分组。
	body := provider.BuildAutoRobots(testRobotsSite(1))
	groups = parseRobotsGroups(body)
	if len(groups) != 1 {
		t.Fatalf("ban_spider=1 时不应再有独立分组: %v", groups)
	}
	wantRules(t, groups, "*", "Disallow: /")
	if _, ok := sitemapDirective(body); ok {
		t.Fatalf("全量拦截时不应再声明 Sitemap: %q", body)
	}
}
