package controller

import (
	"fmt"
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

// 放行分组固定规则：Allow + 两处禁区 + 追踪端点（R-1004，与 provider.robotsTrackPaths 同步）。
var robotsAllowedRules = []string{
	"Allow: /", "Disallow: /system", "Disallow: /static",
	"Disallow: /api/log", "Disallow: /api/stats/collect", "Disallow: /api/stats/pixel.gif",
}

// * 兜底分组（无 Allow）固定规则。
var robotsFallbackRules = []string{
	"Disallow: /system", "Disallow: /static",
	"Disallow: /api/log", "Disallow: /api/stats/collect", "Disallow: /api/stats/pixel.gif",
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
		wantRules(t, groups, ua, robotsAllowedRules...)
	}
	for _, ua := range []string{"GPTBot", "ClaudeBot", "CCBot", "Google-Extended", "ChatGPT-User", "Claude-User"} {
		if _, ok := groups[ua]; ok {
			t.Fatalf("默认配置不应出现 %s 独立分组（会改变默认抓取策略）: %q", ua, body)
		}
	}
	wantRules(t, groups, "*", robotsFallbackRules...)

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
		wantRules(t, groups, ua, robotsAllowedRules...)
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
	wantRules(t, groups, "Googlebot", robotsAllowedRules...)

	// 拦未识别：* 组整体 Disallow，已显式登记的检索组不受影响。
	groups = parseRobotsGroups(provider.BuildAutoRobots(testRobotsSite(0, library.SpiderKindOther)))
	wantRules(t, groups, "*", "Disallow: /")
	wantRules(t, groups, "Googlebot", robotsAllowedRules...)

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

// robotsBlocksAgent 判断某个 robots User-agent 分组（缺省回落 *）是否整站禁抓。
func robotsBlocksAgent(groups map[string][]string, agent string) bool {
	rules, ok := groups[agent]
	if !ok {
		rules = groups["*"]
	}
	for _, rule := range rules {
		if rule == "Disallow: /" {
			return true
		}
	}
	return false
}

// findRobotsHTTPMismatches 逐个已登记爬虫比对「robots 分组策略」与「HTTP 403 判定」，
// 返回不一致项。R-1005 要求两者对同一 UA 必须给出相同结论（抓 / 不抓）。
func findRobotsHTTPMismatches(groups map[string][]string, system *config.SystemConfig) []string {
	var mismatches []string
	for _, rule := range library.SpiderNames {
		// 表尾通用兜底规则没有独立 UA，跳过（其余规则逐个点名）。
		if rule.Name == "spider" || rule.Name == "bot" {
			continue
		}
		ua := "Mozilla/5.0 (compatible; " + rule.Name + "/1.0)"
		_, bannedByHTTP := spiderBanKind(system, ua)
		agent := rule.RobotsAgent
		if agent == "" {
			agent = "*"
		}
		blockedByRobots := robotsBlocksAgent(groups, agent)
		if blockedByRobots != bannedByHTTP {
			mismatches = append(mismatches, fmt.Sprintf(
				"%s（kind=%s, agent=%s）：robots=%v HTTP403=%v",
				rule.Name, rule.Kind, agent, blockedByRobots, bannedByHTTP))
		}
	}
	return mismatches
}

// TestRobotsPolicyMatchesHTTPBan 锁定 R-1005：同一份 SpiderBanKinds 下，
// 每个已登记爬虫的 robots 结论与 HTTP 403 结论必须一致。
func TestRobotsPolicyMatchesHTTPBan(t *testing.T) {
	systems := []struct {
		name   string
		system *config.SystemConfig
	}{
		{"默认", &config.SystemConfig{}},
		{"geo_open", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindTrain}}},
		{"拦检索", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindSearch}}},
		{"拦训练", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindTrain}}},
		{"拦用户", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindUser}}},
		{"拦未识别", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindOther}}},
		{"拦训练+未识别", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindTrain, library.SpiderKindOther}}},
		{"旧配置 ban_spider=1", &config.SystemConfig{BanSpider: 1}},
	}
	for _, tt := range systems {
		t.Run(tt.name, func(t *testing.T) {
			site := &provider.Website{
				System:        tt.system,
				PluginSitemap: &config.PluginSitemapConfig{Type: "xml"},
			}
			groups := parseRobotsGroups(provider.BuildAutoRobots(site))
			if mismatches := findRobotsHTTPMismatches(groups, tt.system); len(mismatches) > 0 {
				t.Fatalf("robots 与 HTTP 403 不一致（R-1005）：\n- %s", strings.Join(mismatches, "\n- "))
			}
		})
	}

	// 重点回归：拦未识别（* Disallow: /）但未拦训练类时，
	// 训练类必须显式放行且 HTTP 不 403 —— 否则就是「robots 拒抓但 HTTP 200」。
	otherOnly := &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindOther}}
	groups := parseRobotsGroups(provider.BuildAutoRobots(&provider.Website{
		System:        otherOnly,
		PluginSitemap: &config.PluginSitemapConfig{Type: "xml"},
	}))
	for _, ua := range []string{"GPTBot", "ClaudeBot", "ChatGPT-User", "Claude-User"} {
		if robotsBlocksAgent(groups, ua) {
			t.Errorf("拦未识别时 %s 应显式放行（robots 不能与 HTTP 403 冲突）：%v", ua, groups[ua])
		}
	}

	// 反向对照：把训练类的 robots 分组改回 Allow 后，校验器必须能抓到不一致。
	trainBanned := &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindTrain}}
	groups = parseRobotsGroups(provider.BuildAutoRobots(&provider.Website{
		System:        trainBanned,
		PluginSitemap: &config.PluginSitemapConfig{Type: "xml"},
	}))
	if len(findRobotsHTTPMismatches(groups, trainBanned)) != 0 {
		t.Fatal("前置条件失败：拦训练类的 robots 与 HTTP 本应一致")
	}
	groups["GPTBot"] = []string{"Allow: /"}
	if len(findRobotsHTTPMismatches(groups, trainBanned)) == 0 {
		t.Fatal("反向对照失效：robots 放行但 HTTP 403 时仍判定一致")
	}
}
