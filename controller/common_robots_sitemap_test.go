package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

// sitemapDirective 取出 robots.txt 中第一条 Sitemap 指令的地址值。
func sitemapDirective(body string) (string, bool) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if len(line) >= len("Sitemap:") && strings.EqualFold(line[:len("Sitemap:")], "Sitemap:") {
			return strings.TrimSpace(line[len("Sitemap:"):]), true
		}
	}

	return "", false
}

// checkSitemapDirective 校验 body 里的 Sitemap 指令能否被爬虫直接使用。
// 三种失败形态（缺失 / 空地址 / 非绝对 URL）都要能被抓出来。
func checkSitemapDirective(body string) error {
	value, ok := sitemapDirective(body)
	if !ok {
		return fmt.Errorf("缺少 Sitemap 指令: %q", body)
	}
	if value == "" {
		return fmt.Errorf("Sitemap 指令后面没有地址（爬虫会直接忽略这条指令）: %q", body)
	}
	parsed, err := url.Parse(value)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" {
		return fmt.Errorf("Sitemap 地址不是绝对 URL: %q", value)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("Sitemap 地址协议不是 http(s): %q", value)
	}

	return nil
}

// TestFileServeAutoRobots 覆盖自动生成 robots.txt 的真实请求路径。
// 报告的问题（2026-12-12）：自动生成的 robots.txt 只有 "Sitemap: "，
// 后面没有地址，等于没声明 sitemap。
func TestFileServeAutoRobots(t *testing.T) {
	for _, tt := range []struct {
		name      string
		baseURI   string
		path      string
		baseUrl   string
		frontUrl  string
		kind      string
		robotsTxt string // 已存在的 robots.txt 内容（用户手写的必须原样返回）
		want      string // 期望的 Sitemap 地址；空串表示不该出现该指令
	}{
		{"xml 格式", "", "/robots.txt", "https://example.com", "", "xml", "", "https://example.com/sitemap.xml"},
		{"txt 格式", "", "/robots.txt", "https://example.com", "", "txt", "", "https://example.com/sitemap.txt"},
		{"前台网址优先", "", "/robots.txt", "https://example.com", "https://www.example.com", "xml", "", "https://www.example.com/sitemap.xml"},
		{"网址结尾斜杠不产生双斜杠", "", "/robots.txt", "https://example.com/", "", "xml", "", "https://example.com/sitemap.xml"},
		{"二级目录站点", "/cms/", "/cms/robots.txt", "https://example.com/cms", "", "xml", "", "https://example.com/cms/sitemap.xml"},
		{"网址未配置", "", "/robots.txt", "", "", "xml", "", ""},
		{"手写 robots.txt 原样返回", "", "/robots.txt", "https://example.com", "", "xml",
			"User-agent: *\nDisallow: /\nSitemap: https://example.com/my-sitemap.xml\n", "https://example.com/my-sitemap.xml"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			public := filepath.Join(dir, "public")
			if err := os.Mkdir(public, 0700); err != nil {
				t.Fatal(err)
			}
			if tt.robotsTxt != "" {
				if err := os.WriteFile(filepath.Join(public, "robots.txt"), []byte(tt.robotsTxt), 0600); err != nil {
					t.Fatal(err)
				}
			}
			site := &provider.Website{
				RootPath:      dir + string(os.PathSeparator),
				PublicPath:    public + string(os.PathSeparator),
				BaseURI:       tt.baseURI,
				System:        &config.SystemConfig{BaseUrl: tt.baseUrl, FrontUrl: tt.frontUrl},
				PluginSitemap: &config.PluginSitemapConfig{Type: tt.kind},
			}
			app := iris.New()
			app.Get("/{path:path}", func(ctx iris.Context) {
				if !fileServe(ctx, site) {
					ctx.StatusCode(http.StatusNotFound)
				}
			})
			if err := app.Build(); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200, body=%q", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()

			if tt.robotsTxt != "" {
				if body != tt.robotsTxt {
					t.Fatalf("手写 robots.txt 被改写: %q", body)
				}
				return
			}
			if !strings.Contains(body, "User-agent: *") ||
				!strings.Contains(body, "Disallow: /system") ||
				!strings.Contains(body, "Disallow: /static") {
				t.Fatalf("默认规则丢失: %q", body)
			}
			if tt.want == "" {
				if value, ok := sitemapDirective(body); ok {
					t.Fatalf("网址未配置时不应输出 Sitemap 指令（会指向无效地址），实际 %q", value)
				}
				return
			}
			if err := checkSitemapDirective(body); err != nil {
				t.Fatalf("自动生成的 robots.txt 不可用: %v", err)
			}
			if value, _ := sitemapDirective(body); value != tt.want {
				t.Fatalf("Sitemap 地址 = %q, want %q", value, tt.want)
			}
		})
	}
}

// TestCheckSitemapDirectiveCatchesLegacyOutput 是反向对照：
// 把修复前的那条字面量（结尾 "Sitemap: " 无地址）喂给同一个校验器，
// 必须报错。否则上面的用例只是空转 —— 校验器压根分不出好坏。
func TestCheckSitemapDirectiveCatchesLegacyOutput(t *testing.T) {
	legacy := "User-agent: *\nDisallow: /system\nDisallow: /static\nSitemap: "
	if err := checkSitemapDirective(legacy); err == nil {
		t.Fatal("校验器未拦住修复前的输出（Sitemap 地址为空），反向对照失效")
	}
	for _, bad := range []string{
		"User-agent: *\nDisallow: /system\n",              // 整条指令缺失
		"User-agent: *\nSitemap: /sitemap.xml\n",          // 相对路径
		"User-agent: *\nSitemap: example.com/sitemap.xml", // 缺协议
		"User-agent: *\nSitemap: ftp://a.com/sitemap.xml", // 协议不对
	} {
		if err := checkSitemapDirective(bad); err == nil {
			t.Errorf("校验器未拦住 %q", bad)
		}
	}
}

// TestFileServeBlankRobotsFallsBackToAuto 锁住「清空 robots 后线上不返回空」：
// 历史上清空保存会留下 0 字节/空白 robots.txt，静态分发必须跳过它，
// 否则自动生成分支永远走不到，前台 robots.txt 一直是空内容。
func TestFileServeBlankRobotsFallsBackToAuto(t *testing.T) {
	for _, blank := range []string{"", "  \n"} {
		dir := t.TempDir()
		public := filepath.Join(dir, "public")
		if err := os.Mkdir(public, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(public, "robots.txt"), []byte(blank), 0600); err != nil {
			t.Fatal(err)
		}
		site := &provider.Website{
			RootPath:      dir + string(os.PathSeparator),
			PublicPath:    public + string(os.PathSeparator),
			BaseURI:       "",
			System:        &config.SystemConfig{BaseUrl: "https://example.com"},
			PluginSitemap: &config.PluginSitemapConfig{Type: "xml"},
		}
		app := iris.New()
		app.Get("/{path:path}", func(ctx iris.Context) {
			if !fileServe(ctx, site) {
				ctx.StatusCode(http.StatusNotFound)
			}
		})
		if err := app.Build(); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("空白文件 %q 应回退到自动生成，status=%d", blank, rec.Code)
		}
		body := rec.Body.String()
		if want := provider.BuildAutoRobots(site); body != want {
			t.Fatalf("空白文件 %q 应返回默认生成内容，got %q want %q", blank, body, want)
		}
	}
}

// TestAutoRobotsSitemapAddressSkipsUnknownFormat 钉住"拿不到合法地址就不写"。
// PluginSitemap.Type 在 LoadSitemapSetting 里会被规整成 xml/txt，这里防的是
// 后续绕过该入口直接构造站点时输出 "sitemap." 这种半截文件名。
func TestAutoRobotsSitemapAddressSkipsUnknownFormat(t *testing.T) {
	site := &provider.Website{
		System:        &config.SystemConfig{BaseUrl: "https://example.com"},
		PluginSitemap: &config.PluginSitemapConfig{Type: ""},
	}
	body := provider.BuildAutoRobots(site)
	if _, ok := sitemapDirective(body); ok {
		t.Fatalf("未知格式不应输出 Sitemap 指令: %q", body)
	}

	// 未初始化站点：System/PluginSitemap 都可能为 nil，绝不能 panic。
	for _, nilSite := range []*provider.Website{
		nil,
		{},
		{System: &config.SystemConfig{BaseUrl: "https://example.com"}},
	} {
		if got := provider.BuildAutoRobots(nilSite); !strings.Contains(got, "Disallow: /system") {
			t.Fatalf("站点信息缺失时仍应输出默认规则: %q", got)
		}
	}
}
