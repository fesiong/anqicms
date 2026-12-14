package geo

import "testing"

// TestRobotsGroupingAndLongestMatch 锁住 RFC 9309 的两个核心语义：
// 分组归属（取 UA 最长匹配组）与路径最长匹配（Allow 优先）。
//
// 反向对照：把 Allowed 里的「长度相同 Allow 优先」判断去掉，第 3 组断言变红；
// 把 groupFor 的 bestLen 比较改成「首个匹配即返回」，第 2 组断言变红。
func TestRobotsGroupingAndLongestMatch(t *testing.T) {
	body := `
# 注释行
User-agent: *
Disallow: /admin
Allow: /admin/public

User-agent: GPTBot
Disallow: /

User-agent: OAI-SearchBot
Allow: /
Disallow: /private

Sitemap: https://example.com/sitemap.xml
`
	r := ParseRobots(body)
	if len(r.Groups) != 3 {
		t.Fatalf("应解析出 3 组，实际 %d", len(r.Groups))
	}
	if len(r.Sitemaps) != 1 || r.Sitemaps[0] != "https://example.com/sitemap.xml" {
		t.Fatalf("Sitemap 解析异常：%v", r.Sitemaps)
	}

	// 1) 同长度 Allow 优先：/admin/public 同时命中 /admin 与 /admin/public，
	//    后者更长因此允许。
	if !r.Allowed("SomeBot", "/admin/public/x") {
		t.Fatal("/admin/public 应命中更长的 Allow 规则")
	}
	// 未被更长规则覆盖的 /admin 仍然禁止。
	if r.Allowed("SomeBot", "/admin/secret") {
		t.Fatal("/admin 应被 Disallow 挡住")
	}

	// 2) 具体 UA 组优先于 `*` 组：GPTBot 全站禁止。
	if r.Allowed("GPTBot", "/news/1") {
		t.Fatal("GPTBot 应命中自己的 Disallow: /")
	}

	// 3) 检索类组内 Allow: / 与 Disallow: /private，
	//    /private 更长因此被禁止，其它路径允许。
	if r.Allowed("OAI-SearchBot", "/private/x") {
		t.Fatal("/private 应被更长的 Disallow 挡住")
	}
	if !r.Allowed("OAI-SearchBot", "/news/1") {
		t.Fatal("/news 应命中 Allow: /")
	}
}

// TestRobotsWildcardAndAnchor 验证 * 与 $ 的匹配。
func TestRobotsWildcardAndAnchor(t *testing.T) {
	r := ParseRobots(`
User-agent: *
Disallow: /*.pdf$
Disallow: /tmp/*
Allow: /tmp/keep
`)
	cases := []struct {
		path string
		want bool
	}{
		{"/a/b/c.pdf", false},    // 命中 /*.pdf$
		{"/a/b/c.pdf?x=1", true}, // $ 锚定后带 query 不匹配
		{"/tmp/x/y", false},      // /tmp/* 兜底
		{"/tmp/keep/a", true},    // 更长的 Allow 优先
		{"/news/1", true},
	}
	for _, tc := range cases {
		if got := r.Allowed("AnyBot", tc.path); got != tc.want {
			t.Errorf("Allowed(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

// TestRobotsEmptyMeansAllow 空 robots 视为允许（RFC：无规则即无限制）。
func TestRobotsEmptyMeansAllow(t *testing.T) {
	r := ParseRobots("")
	if !r.Allowed("GPTBot", "/anything") {
		t.Fatal("空 robots.txt 不应禁止任何路径")
	}
}

// TestCrawlAgentsCoverBothKinds 确保 UA 清单里检索类与训练类都有，
// 否则 G-02 只会测一种，站点「只拦 AI」也看不出来。
func TestCrawlAgentsCoverBothKinds(t *testing.T) {
	kinds := map[string]int{}
	for _, a := range CrawlAgents {
		kinds[a.Kind]++
	}
	for _, kind := range []string{"search", "train", "user"} {
		if kinds[kind] == 0 {
			t.Fatalf("UA 清单缺少 %s 类", kind)
		}
	}
}
