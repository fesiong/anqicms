package geo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// fakeSite 是一个最小可审站点：六类页面齐全、robots/sitemap/llms 都有、
// 首页带 Organization 结构化数据。用于端到端验证 Run 的编排。
func fakeSite(t *testing.T) *httptest.Server {
	t.Helper()
	body := strings.Repeat("这是一段用于事实密度检查的正文，包含 2026 年 12 月与 10mm 规格。", 12)
	page := func(title, extra string) string {
		return fmt.Sprintf(`<!doctype html><html lang="zh-CN"><head>
<title>%s</title>
<script type="application/ld+json">{"@context":"https://schema.org","@type":"Organization","name":"示例公司","url":"https://example.com","logo":"https://example.com/l.png","sameAs":["https://baike.example.com/x"],"telephone":"0571-88888888","address":{"@type":"PostalAddress","streetAddress":"人民路 1 号","addressLocality":"杭州"}}</script>
</head><body><header>导航</header><main><article><h1>%s</h1><p>%s</p><p>%s</p>
<time datetime="2026-12-01">2026-12-01</time><span class="author">张三</span></article>
<table><tr><td>规格</td><td>10mm</td></tr></table>
<ol><li>第一步</li><li>第二步</li></ol>
<h2>如何选择？</h2><p>%s</p>%s
</main><footer>电话 0571-88888888</footer></body></html>`, title, title, body, body, body, extra)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "User-agent: *\nAllow: /\nSitemap: "+"http://"+r.Host+"/sitemap.xml\n")
	})
	mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		var b strings.Builder
		b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
		for i := 1; i <= 20; i++ {
			fmt.Fprintf(&b, "<url><loc>http://%s/article/%d</loc></url>", r.Host, i)
		}
		b.WriteString("</urlset>")
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprint(w, b.String())
	})
	mux.HandleFunc("/llms.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "# 示例公司\n\n- [文章1](http://%[1]s/article/1)\n- [文章2](http://%[1]s/article/2)\n- [文章3](http://%[1]s/article/3)\n", r.Host)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case path == "/":
			fmt.Fprint(w, page("首页", `<a href="/about-us">关于我们</a><a href="/contact">联系我们</a><a href="/article/1">文章</a>`))
		case path == "/about-us" || path == "/about":
			fmt.Fprint(w, page("关于我们", "示例公司成立于 2010 年。"))
		case path == "/contact":
			fmt.Fprint(w, page("联系我们", "电话 0571-88888888，地址 人民路 1 号。"))
		case strings.HasPrefix(path, "/article/"), strings.HasPrefix(path, "/product/"), strings.HasPrefix(path, "/list/"):
			fmt.Fprint(w, page("内容页 "+path, `<a href="/article/1">相关</a><a href="/article/2">相关</a><a href="/article/3">相关</a>`))
		default:
			http.NotFound(w, r)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// TestRunEndToEnd 端到端跑一次审计。
//
// 锁住的是「编排正确」：30 条结果都有、robots/sitemap/llms 能被发现并判定、
// 样本数达到标准下限。反向对照：把 Run 里 loadSitemap 调用删掉，G-03 会变 fail，
// 下面的 G-03 断言立即变红。
func TestRunEndToEnd(t *testing.T) {
	server := fakeSite(t)

	var seeds []Seed
	for i := 1; i <= 12; i++ {
		seeds = append(seeds, Seed{URL: fmt.Sprintf("%s/article/%d", server.URL, i), Kind: "article"})
	}
	for i := 1; i <= 6; i++ {
		seeds = append(seeds, Seed{URL: fmt.Sprintf("%s/product/%d", server.URL, i), Kind: "product"})
	}
	for i := 1; i <= 8; i++ {
		seeds = append(seeds, Seed{URL: fmt.Sprintf("%s/list/%d", server.URL, i), Kind: "list"})
	}
	seeds = append(seeds,
		Seed{URL: server.URL + "/about-us", Kind: "about"},
		Seed{URL: server.URL + "/contact", Kind: "contact"},
	)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	report, err := Run(ctx, Options{
		BaseURL:     server.URL,
		Timeout:     2 * time.Second,
		Concurrency: 2,
		MaxSamples:  40,
		Seeds:       seeds,
		Entity: EntitySnapshot{
			Name:          "示例公司",
			LegalName:     "示例科技有限公司",
			Telephone:     "0571-88888888",
			Email:         "hi@example.com",
			StreetAddress: "人民路 1 号",
		},
	})
	if err != nil {
		t.Fatalf("审计失败：%v", err)
	}
	if len(report.Results) != len(CheckDefs) {
		t.Fatalf("结果条数 = %d, want %d", len(report.Results), len(CheckDefs))
	}
	if len(report.Samples) < SampleMinTotal {
		t.Fatalf("样本数 = %d, 应 ≥ %d", len(report.Samples), SampleMinTotal)
	}

	byID := map[string]CheckResult{}
	for _, r := range report.Results {
		byID[r.ID] = r
	}
	for _, id := range []string{"G-02", "G-03", "G-04", "G-11"} {
		if byID[id].Status != Pass {
			t.Errorf("%s 应为 pass，实际 %s（证据 %v）", id, byID[id].Status, byID[id].Evidence)
		}
	}
	// 人工项在没给 Manual 时必须 unknown。
	for _, id := range []string{"G-12", "G-19", "G-22", "G-24"} {
		if byID[id].Status != Unknown {
			t.Errorf("%s 未人工确认时应为 unknown，实际 %s", id, byID[id].Status)
		}
	}
	if report.CheckVersion != CheckVersion {
		t.Errorf("报告里的 check_version = %q", report.CheckVersion)
	}
	if report.HtmlHash == "" {
		t.Error("首页指纹不能为空")
	}
	if report.Score <= 0 {
		t.Errorf("总分应大于 0，实际 %v", report.Score)
	}

	// 给了 Manual 时人工项按结论走。
	report2, err := Run(ctx, Options{
		BaseURL: server.URL, Timeout: 2 * time.Second, Concurrency: 2, MaxSamples: 40,
		Seeds:  seeds,
		Manual: map[string]string{"G-12": "pass", "G-24": "fail"},
	})
	if err != nil {
		t.Fatalf("第二次审计失败：%v", err)
	}
	m2 := map[string]CheckResult{}
	for _, r := range report2.Results {
		m2[r.ID] = r
	}
	if m2["G-12"].Status != Pass || m2["G-24"].Status != Fail {
		t.Fatalf("人工结论未生效：G-12=%s G-24=%s", m2["G-12"].Status, m2["G-24"].Status)
	}
}

// TestRunRejectsBadBaseURL 验证非法地址直接在入口失败，
// 而不是抓一堆空响应后给出一份「0 分报告」。
func TestRunRejectsBadBaseURL(t *testing.T) {
	if _, err := Run(context.Background(), Options{BaseURL: "file:///etc/passwd"}); err == nil {
		t.Fatal("非 http(s) 地址必须被拒绝")
	}
}

// TestFetcherStaysOnSite 验证抓取层不会跟随站外地址（SSRF 面）。
func TestFetcherStaysOnSite(t *testing.T) {
	f, err := NewFetcher("https://example.com", 2*time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Resolve("http://127.0.0.1:6379/"); got != "" {
		t.Fatalf("站外地址必须返回空，实际 %q", got)
	}
	if got := f.Resolve("/about"); got != "https://example.com/about" {
		t.Fatalf("站内相对地址应补全，实际 %q", got)
	}
}
