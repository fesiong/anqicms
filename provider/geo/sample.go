package geo

import (
	"fmt"
	"net/url"
	"strings"
)

// SampleQuota 是分层采样的目标配额（合计 30，正好是标准要求的样本下限）。
//
// 为什么要分层而不是「抓最新 30 篇」：只抓文章会把「关于/联系/产品/列表」
// 这几类最容易出问题的页面漏掉 —— 而 G-24（五处载体一致性）、G-23（联系方式）
// 恰恰只能在这几类页面上核。分层后每类都有样本，结论才有覆盖面。
var SampleQuota = map[string]int{
	"home":    1,
	"about":   2,
	"contact": 1,
	"product": 6,
	"article": 12,
	"list":    8,
}

// SampleMinTotal 是标准要求的最小样本数。
const SampleMinTotal = 30

// BuildSamplePlan 按栏目分层挑选采样页面。
//
// 返回的 warnings 是「样本不足」之类的问题：不阻断审计，但必须随报告留存，
// 否则一份基于 12 个样本的报告会被误读成全站结论。
func BuildSamplePlan(baseURL string, seeds []Seed, maxSamples int) ([]Seed, []string) {
	if maxSamples <= 0 {
		maxSamples = 40
	}
	var warnings []string

	seen := map[string]bool{}
	buckets := map[string][]Seed{}
	home := ""
	for _, s := range seeds {
		u := strings.TrimSpace(s.URL)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		kind := strings.TrimSpace(s.Kind)
		if kind == "" {
			kind = "article"
		}
		if kind == "home" {
			if home == "" {
				home = u
			}
			continue
		}
		buckets[kind] = append(buckets[kind], Seed{URL: u, Kind: kind})
	}
	if home == "" {
		home = strings.TrimRight(baseURL, "/") + "/"
	}

	plan := []Seed{{URL: home, Kind: "home"}}
	// 先按配额取，顺序固定（产品/文章/列表/关于/联系），保证报告可复现。
	for _, kind := range []string{"product", "article", "list", "about", "contact"} {
		want := SampleQuota[kind]
		got := buckets[kind]
		if want > len(got) {
			want = len(got)
		}
		if len(got) < SampleQuota[kind] {
			warnings = append(warnings, fmt.Sprintf("「%s」类样本不足：需要 %d，仅有 %d", kind, SampleQuota[kind], len(got)))
		}
		plan = append(plan, got[:want]...)
	}

	// 未满 maxSamples 时，把各类剩余候选按原顺序补进来（不突破上限）。
	if len(plan) < maxSamples {
		used := map[string]bool{}
		for _, s := range plan {
			used[s.URL] = true
		}
		for _, kind := range []string{"article", "product", "list", "about", "contact"} {
			for _, s := range buckets[kind] {
				if len(plan) >= maxSamples {
					break
				}
				if used[s.URL] {
					continue
				}
				used[s.URL] = true
				plan = append(plan, s)
			}
		}
	}
	if len(plan) > maxSamples {
		plan = plan[:maxSamples]
	}
	if len(plan) < SampleMinTotal {
		warnings = append(warnings, fmt.Sprintf("采样总数 %d，低于标准要求的 %d 页；结论覆盖度有限", len(plan), SampleMinTotal))
	}
	return plan, warnings
}

// classifySampleKind 按 sitemap 条目路径猜页面类型。
//
// sitemap 只有 URL，没有栏目信息；猜错只影响分层配额的取样比例，
// 不影响任何一条检查的判据（检查是按页面特征判的，不按 kind）。
func classifySampleKind(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "article"
	}
	path := strings.ToLower(strings.Trim(u.Path, "/"))
	if path == "" {
		return "home"
	}
	for _, kw := range []string{"about", "关于", "company", "jianjie"} {
		if strings.Contains(path, kw) {
			return "about"
		}
	}
	for _, kw := range []string{"contact", "联系", "lianxi"} {
		if strings.Contains(path, kw) {
			return "contact"
		}
	}
	for _, kw := range []string{"product", "chanpin", "goods", "shop"} {
		if strings.Contains(path, kw) {
			return "product"
		}
	}
	// 首页下只有一层目录、且没有扩展名的，按列表页处理（典型是 /news、/case）。
	if !strings.Contains(path, "/") && !strings.Contains(path, ".") {
		return "list"
	}
	return "article"
}

// discoverKindsFromLinks 从首页链接里补出「关于/联系」等静态页。
//
// 站点未必在栏目表里登记「关于我们」，这类页面常常只出现在页脚链接里；
// 不补就会漏掉 G-23/G-24 的关键样本。
func discoverKindsFromLinks(baseURL string, links []string) []Seed {
	var out []Seed
	seen := map[string]bool{}
	rules := []struct {
		kind     string
		keywords []string
	}{
		{"about", []string{"about", "about-us", "aboutus", "关于", "公司介绍", "简介"}},
		{"contact", []string{"contact", "contact-us", "contactus", "联系", "联系方式"}},
	}
	for _, link := range links {
		u, err := url.Parse(link)
		if err != nil {
			continue
		}
		// 只认「路径本身」像关于/联系页的链接：文章标题里带「关于」很常见，
		// 按整串包含匹配会把一堆文章误分类。
		path := strings.ToLower(strings.Trim(u.Path, "/"))
		if path == "" {
			continue
		}
		for _, rule := range rules {
			for _, kw := range rule.keywords {
				if path == kw || strings.HasSuffix(path, "/"+kw) || strings.Contains(path, kw+".") {
					if !seen[link] {
						seen[link] = true
						out = append(out, Seed{URL: link, Kind: rule.kind})
					}
					break
				}
			}
		}
	}
	return out
}
