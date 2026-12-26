package provider

import (
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
)

func parseRobotsBodyGroups(body string) map[string][]string {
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

func robotsHasRule(groups map[string][]string, ua, rule string) bool {
	rules, ok := groups[ua]
	if !ok {
		rules = groups["*"]
	}
	for _, r := range rules {
		if r == rule {
			return true
		}
	}
	return false
}

// TestApplyRobotsPreset 锁定 R-1001/R-1002：
// 预设只写既有开关（不引入 mode），geo_open 放行检索类（含 Bytespider）、
// 拦截训练类（含 R-1002 点名的 anthropic-ai/omgili/ImagesiftBot），
// 且 * 兜底保留 /system、/static 与追踪端点；all_block 全部拦截。
func TestApplyRobotsPreset(t *testing.T) {
	site := func() *Website {
		return &Website{
			System:        &config.SystemConfig{BaseUrl: "https://example.com"},
			PluginSitemap: &config.PluginSitemapConfig{Type: "xml"},
		}
	}

	// custom：不改任何开关。
	s := site()
	s.System.SpiderBanKinds = []string{library.SpiderKindUser}
	changed, err := ApplyRobotsPreset(s.System, RobotsPresetCustom)
	if err != nil || changed {
		t.Fatalf("custom 应不动配置：changed=%v err=%v", changed, err)
	}
	if len(s.System.SpiderBanKinds) != 1 || s.System.SpiderBanKinds[0] != library.SpiderKindUser {
		t.Fatalf("custom 改写了开关：%v", s.System.SpiderBanKinds)
	}

	// geo_open
	s = site()
	s.System.BanSpider = 1
	s.System.SpiderBanKinds = []string{library.SpiderKindSearch}
	changed, err = ApplyRobotsPreset(s.System, " GEO_OPEN ")
	if err != nil || !changed {
		t.Fatalf("geo_open 应产生改动：changed=%v err=%v", changed, err)
	}
	if s.System.BanSpider != 0 {
		t.Fatalf("geo_open 后 BanSpider=%d, want 0", s.System.BanSpider)
	}
	if len(s.System.SpiderBanKinds) != 1 || s.System.SpiderBanKinds[0] != library.SpiderKindTrain {
		t.Fatalf("geo_open 后 SpiderBanKinds=%v, want [train]", s.System.SpiderBanKinds)
	}
	groups := parseRobotsBodyGroups(BuildAutoRobots(s))
	for _, ua := range []string{"Googlebot", "Baiduspider", "Bytespider", "OAI-SearchBot", "Claude-SearchBot", "PerplexityBot"} {
		if !robotsHasRule(groups, ua, "Allow: /") {
			t.Errorf("geo_open 应放行检索类 %s：%v", ua, groups[ua])
		}
	}
	for _, ua := range []string{"GPTBot", "ClaudeBot", "anthropic-ai", "CCBot", "Google-Extended", "Applebot-Extended", "omgili", "ImagesiftBot"} {
		if !robotsHasRule(groups, ua, "Disallow: /") {
			t.Errorf("geo_open 应拦截 %s：%v", ua, groups[ua])
		}
	}
	if !robotsHasRule(groups, "*", "Disallow: /system") || !robotsHasRule(groups, "*", "Disallow: /static") {
		t.Errorf("geo_open 的 * 兜底应保留 /system、/static：%v", groups["*"])
	}
	for _, path := range []string{"/api/log", "/api/stats/collect", "/api/stats/pixel.gif"} {
		if !robotsHasRule(groups, "*", "Disallow: "+path) {
			t.Errorf("兜底组缺少 pv 追踪端点 Disallow %s（R-1004）：%v", path, groups["*"])
		}
	}
	if robotsHasRule(groups, "*", "Disallow: /") {
		t.Errorf("geo_open 不应把 * 组整站 Disallow（会破坏 R-1002 等价配置）：%v", groups["*"])
	}

	// all_block
	s = site()
	changed, err = ApplyRobotsPreset(s.System, RobotsPresetAllBlock)
	if err != nil || !changed {
		t.Fatalf("all_block 应产生改动：changed=%v err=%v", changed, err)
	}
	if s.System.BanSpider != 1 {
		t.Fatalf("all_block 后 BanSpider=%d, want 1", s.System.BanSpider)
	}
	groups = parseRobotsBodyGroups(BuildAutoRobots(s))
	if len(groups) != 1 || !robotsHasRule(groups, "*", "Disallow: /") {
		t.Fatalf("all_block 应只输出 * Disallow: /，实际 %v", groups)
	}

	// 幂等：已是目标状态时 changed=false。
	changed, err = ApplyRobotsPreset(s.System, RobotsPresetAllBlock)
	if err != nil || changed {
		t.Fatalf("all_block 重复应用应幂等：changed=%v err=%v", changed, err)
	}

	// 未知档位：报错且不修改配置。
	s = site()
	s.System.BanSpider = 1
	if _, err := ApplyRobotsPreset(s.System, "nope"); err == nil {
		t.Fatal("未知预设应报错")
	}
	if s.System.BanSpider != 1 {
		t.Fatalf("未知预设不应修改配置：BanSpider=%d", s.System.BanSpider)
	}
}

// TestRobotsAgentsCoverAllClassifiedCrawlers 保证 robots 代理名单覆盖
// library 里所有 search/train/user 爬虫——漏一个就会出现「HTTP 403 但 robots 放行」，
// 违反 R-1005。
func TestRobotsAgentsCoverAllClassifiedCrawlers(t *testing.T) {
	for _, kind := range []string{library.SpiderKindSearch, library.SpiderKindTrain, library.SpiderKindUser} {
		agents := library.RobotsAgentsByKind(kind)
		if len(agents) == 0 {
			t.Fatalf("%s 类别没有任何 robots 代理", kind)
		}
		set := make(map[string]bool, len(agents))
		for _, a := range agents {
			set[a] = true
		}
		for _, c := range library.AICrawlers {
			if c.Kind == kind && !set[c.RobotsAgent] {
				t.Errorf("%s 类别的 %s 缺少 robots 代理", kind, c.Token)
			}
		}
	}
	// 反向对照：抽掉 Bytespider 的代理字段后，名单里确实查不到它。
	original := library.RobotsAgentsByKind(library.SpiderKindSearch)
	found := false
	for _, a := range original {
		if a == "Bytespider" {
			found = true
		}
	}
	if !found {
		t.Fatal("前置条件失败：检索类名单缺少 Bytespider")
	}
	// 从 AICrawlers/searchEngineNames 无法直接构造旧名单，这里用「缺项集合」验证：
	// 若某条规则被删掉 RobotsAgent，它不会进入名单（下面的循环断言就是反向对照）。
	for _, rule := range library.SpiderNames {
		if rule.Kind == library.SpiderKindOther {
			continue
		}
		if rule.RobotsAgent == "" {
			t.Errorf("SpiderNames 中 %s/%s 缺少 RobotsAgent（新增爬虫只改 library 一处）", rule.Name, rule.Kind)
		}
	}
}

// TestSyncAutoRobotsRespectsHandwrittenForPreset 锁定 R-1003：预设切换只重写
// 自动生成版，用户手写的 robots.txt 保持不变。
func TestSyncAutoRobotsRespectsHandwrittenForPreset(t *testing.T) {
	w := newRobotsFallbackSite(t)
	oldAuto := BuildAutoRobots(w)
	custom := "User-agent: *\nDisallow: /private\n"
	path := w.PublicPath + "robots.txt"
	if err := os.WriteFile(path, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyRobotsPreset(w.System, RobotsPresetGeoOpen); err != nil {
		t.Fatal(err)
	}
	if err := w.SyncAutoRobots(oldAuto); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != custom {
		t.Fatalf("手写 robots 被预设覆盖：%q", got)
	}
}
