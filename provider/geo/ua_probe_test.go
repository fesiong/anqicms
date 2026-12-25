package geo

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestRunWithGeoOpenPolicy 锁住「geo_open 拦训练类爬虫时仍可出报告，且 403 作为证据」。
//
// 场景：robots.txt 与 HTTP 403 都只拦 GPTBot/ClaudeBot（train），检索类与浏览器放行。
// 反向对照：若首页内容抓取仍用 UAPool[0]（GPTBot），Run 会在第一步直接返回 403 错误；
// 若 probeCrawlerUAs 被删掉，G-02 的证据里不会出现 GPTBot(403)。
func TestRunWithGeoOpenPolicy(t *testing.T) {
	base := fakeSite(t)
	orig := base.Config.Handler
	var mu sync.Mutex
	var homeUAs []string
	blockTrain := func(ua string) bool {
		return strings.Contains(ua, "GPTBot/") || strings.Contains(ua, "ClaudeBot/")
	}
	base.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			mu.Lock()
			homeUAs = append(homeUAs, r.UserAgent())
			mu.Unlock()
		}
		if r.URL.Path == "/robots.txt" {
			fmt.Fprintf(w, "User-agent: GPTBot\nDisallow: /\nUser-agent: ClaudeBot\nDisallow: /\nUser-agent: *\nAllow: /\nSitemap: http://%s/sitemap.xml\n", r.Host)
			return
		}
		if blockTrain(r.UserAgent()) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		orig.ServeHTTP(w, r)
	})

	report, err := Run(context.Background(), Options{BaseURL: base.URL, Timeout: 2 * time.Second, Concurrency: 2})
	if err != nil {
		t.Fatalf("geo_open 策略下审计不应失败：%v", err)
	}
	byID := map[string]CheckResult{}
	for _, r := range report.Results {
		byID[r.ID] = r
	}
	if got := byID["G-02"].Status; got != Partial {
		t.Fatalf("G-02 应为 partial（训练类被拦属允许），实际 %s，证据 %v", got, byID["G-02"].Evidence)
	}
	joined := strings.Join(byID["G-02"].Evidence, " | ")
	for _, want := range []string{"GPTBot(403)", "ClaudeBot(403)", "HTTP 首页爬虫探测"} {
		if !strings.Contains(joined, want) {
			t.Errorf("G-02 证据缺少 %q，实际 %q", want, joined)
		}
	}
	if strings.Contains(joined, "HTTP 层拦截检索类爬虫") {
		t.Errorf("检索类未被拦，不应误报：%q", joined)
	}
	if len(report.Samples) == 0 || report.Samples[0].Status != 200 {
		t.Fatalf("首页样本应抓到 200，实际 %+v", report.Samples)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(homeUAs) < 1+len(ProbeUAs) {
		t.Fatalf("首页请求数 = %d，应至少含 1 次内容抓取 + %d 次爬虫探测", len(homeUAs), len(ProbeUAs))
	}
	if homeUAs[0] != ContentUA {
		t.Fatalf("首个首页请求 UA = %q，应为 ContentUA %q", homeUAs[0], ContentUA)
	}
	seen := map[string]bool{}
	for _, ua := range homeUAs {
		seen[ua] = true
	}
	for _, def := range ProbeUAs {
		if !seen[def.UA] {
			t.Errorf("缺少爬虫探测 UA %s", def.Name)
		}
	}
}

// TestRunSearchBotBlockedFailsG02 检索类被 HTTP 403 拦时，审计仍能出报告但 G-02 判 Fail。
//
// 反向对照：若 checkG02 只看 robots.txt 文本而不看 HTTP 探测，本测试会失败。
func TestRunSearchBotBlockedFailsG02(t *testing.T) {
	base := fakeSite(t)
	orig := base.Config.Handler
	base.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.UserAgent(), "OAI-SearchBot") {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		orig.ServeHTTP(w, r)
	})

	report, err := Run(context.Background(), Options{BaseURL: base.URL, Timeout: 2 * time.Second, Concurrency: 2})
	if err != nil {
		t.Fatalf("检索类被拦不应让整次审计失败：%v", err)
	}
	byID := map[string]CheckResult{}
	for _, r := range report.Results {
		byID[r.ID] = r
	}
	if got := byID["G-02"].Status; got != Fail {
		t.Fatalf("G-02 应为 fail，实际 %s，证据 %v", got, byID["G-02"].Evidence)
	}
	joined := strings.Join(byID["G-02"].Evidence, " | ")
	if !strings.Contains(joined, "OAI-SearchBot(403)") {
		t.Errorf("G-02 证据缺少 OAI-SearchBot(403)，实际 %q", joined)
	}
}
