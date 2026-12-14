package geo

import (
	"fmt"
	"testing"
)

func buildSeeds(counts map[string]int) []Seed {
	var seeds []Seed
	for kind, n := range counts {
		for i := 0; i < n; i++ {
			seeds = append(seeds, Seed{
				URL:  fmt.Sprintf("https://example.com/%s/%d", kind, i),
				Kind: kind,
			})
		}
	}
	return seeds
}

// TestBuildSamplePlanCoversKindsAndMinTotal 锁住「分层覆盖 + 总数 ≥30」。
//
// 反向对照：把 SampleQuota 里 article 配额从 12 改成 1，plan 会掉到 19 页、
// 触发样本不足告警，第二条断言变红。
func TestBuildSamplePlanCoversKindsAndMinTotal(t *testing.T) {
	seeds := buildSeeds(map[string]int{
		"about": 2, "contact": 1, "product": 8, "article": 20, "list": 10,
	})
	plan, warnings := BuildSamplePlan("https://example.com", seeds, 40)
	if len(plan) < SampleMinTotal {
		t.Fatalf("采样数 %d, 应 ≥ %d（warnings=%v）", len(plan), SampleMinTotal, warnings)
	}
	kinds := map[string]int{}
	for _, s := range plan {
		kinds[s.Kind]++
	}
	for _, kind := range []string{"home", "about", "contact", "product", "article", "list"} {
		if kinds[kind] == 0 {
			t.Fatalf("缺少 %s 类样本（plan=%v）", kind, kinds)
		}
	}
	if plan[0].Kind != "home" {
		t.Fatalf("首页必须在第一位，实际 %s", plan[0].Kind)
	}
}

// TestBuildSamplePlanWarnsWhenShort 验证样本不足时给出告警而不是假装够。
func TestBuildSamplePlanWarnsWhenShort(t *testing.T) {
	seeds := buildSeeds(map[string]int{"article": 5})
	plan, warnings := BuildSamplePlan("https://example.com", seeds, 40)
	if len(plan) >= SampleMinTotal {
		t.Fatalf("这个输入不该凑到 %d 页", SampleMinTotal)
	}
	found := false
	for _, w := range warnings {
		if len(w) > 0 {
			found = true
		}
	}
	if !found {
		t.Fatal("样本不足必须给出告警")
	}
}

// TestBuildSamplePlanDedupes 验证去重与上限。
func TestBuildSamplePlanDedupes(t *testing.T) {
	seeds := []Seed{
		{URL: "https://example.com/a", Kind: "article"},
		{URL: "https://example.com/a", Kind: "article"},
		{URL: "https://example.com/b", Kind: "article"},
	}
	plan, _ := BuildSamplePlan("https://example.com", seeds, 2)
	if len(plan) != 2 {
		t.Fatalf("上限 2 时计划长度应为 2，实际 %d", len(plan))
	}
	seen := map[string]bool{}
	for _, s := range plan {
		if seen[s.URL] {
			t.Fatalf("计划里出现重复 URL：%s", s.URL)
		}
		seen[s.URL] = true
	}
}

// TestDiscoverKindsFromLinks 验证从页脚链接识别关于/联系页。
//
// 反向对照：把规则从「路径精确/后缀匹配」放宽成「整串包含」，
// 第 3 个用例（文章标题含“关于”）会被误分类，断言变红。
func TestDiscoverKindsFromLinks(t *testing.T) {
	links := []string{
		"/about-us",
		"/contact",
		"/news/about-the-market", // 文章路径里含 about，不能判成关于页
		"/",
	}
	seeds := discoverKindsFromLinks("https://example.com", links)
	got := map[string]string{}
	for _, s := range seeds {
		got[s.URL] = s.Kind
	}
	if got["/about-us"] != "about" {
		t.Fatalf("/about-us 应识别为 about，实际 %q", got["/about-us"])
	}
	if got["/contact"] != "contact" {
		t.Fatalf("/contact 应识别为 contact，实际 %q", got["/contact"])
	}
	if _, ok := got["/news/about-the-market"]; ok {
		t.Fatal("文章路径不应被误判成关于页")
	}
}
