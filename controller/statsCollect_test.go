package controller

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestStatRequestOriginAllowed(t *testing.T) {
	siteHosts := []string{"example.com", "https://www.Example.com:443"}
	cases := []struct {
		name         string
		origin       string
		secFetchSite string
		want         bool
	}{
		{"同站 Origin 通过", "https://example.com", "", true},
		{"同站带 www 与端口通过", "https://www.example.com:8443", "same-origin", true},
		{"跨站 Origin 拒绝", "https://evil.example.org", "", false},
		{"子域伪造成同站拒绝", "https://evil.example.com.evil.org", "", false},
		{"同域名不同前缀拒绝", "https://notexample.com", "", false},
		{"Origin 为 null 拒绝", "null", "", false},
		{"Sec-Fetch-Site cross-site 拒绝", "https://example.com", "cross-site", false},
		{"Sec-Fetch-Site cross-site 大小写不敏感", "https://example.com", "Cross-Site", false},
		{"无 Origin 通过", "", "", true},
		{"无 Origin 且 same-site 通过", "", "same-site", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statRequestOriginAllowed(tc.origin, tc.secFetchSite, siteHosts); got != tc.want {
				t.Fatalf("statRequestOriginAllowed(%q, %q) = %v, want %v", tc.origin, tc.secFetchSite, got, tc.want)
			}
		})
	}
	// 反向对照：host 集合为空时，任何带 Origin 的请求都必须被拒绝，
	// 证明放行来自 host 匹配而不是无条件通过。
	if statRequestOriginAllowed("https://example.com", "", nil) {
		t.Fatal("反向对照失败：空 host 集合不应放行带 Origin 的请求")
	}
}

func TestStatCookieOptOut(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   bool
	}{
		{"仅有排除 cookie", "_aq_ignore=1", true},
		{"多 cookie 中命中", "foo=bar; _aq_ignore=1; _aq_id=abc", true},
		{"带空格的 cookie", " foo=bar;  _aq_ignore = 1 ", true},
		{"值为 0 不排除", "_aq_ignore=0", false},
		{"其他值不排除", "_aq_ignore=true", false},
		{"相似 cookie 名不误判", "_aq_ignore_extra=1; x_aq_ignore=1", false},
		{"空 Cookie 头", "", false},
		{"其它 cookie", "_aq_consent=granted; _aq_ses=abc", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statCookieOptOut(tc.header); got != tc.want {
				t.Fatalf("statCookieOptOut(%q) = %v, want %v", tc.header, got, tc.want)
			}
		})
	}
	// 反向对照：带排除 cookie 的上报必须被识别，证明不是恒 false。
	if !statCookieOptOut("_aq_ignore=1") {
		t.Fatal("反向对照失败：_aq_ignore=1 必须被识别为已排除")
	}
}

func TestStatPixelEventName(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"pageview", ""},
		{" PageView ", ""},
		{"pageleave", ""},
		{" PAGELEAVE ", ""},
		{"signup", "signup"},
		{" Download ", "download"},
		{"custom_event-1", "custom_event-1"},
	}
	for _, tc := range cases {
		if got := statPixelEventName(tc.raw); got != tc.want {
			t.Errorf("statPixelEventName(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestStatPixelEventID(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 123456789, time.UTC)
	id := statPixelEventID(now)
	if !strings.HasPrefix(id, "srv-") {
		t.Fatalf("event_id 应以 srv- 开头: %q", id)
	}
	if strings.Contains(id, "example.") || strings.Contains(id, "/") {
		t.Fatalf("event_id 不应拼入 host/URL: %q", id)
	}
	if len(id) > 64 {
		t.Fatalf("event_id 超过 64 字符: %q (%d)", id, len(id))
	}
	if strings.HasSuffix(id, "-") {
		t.Fatalf("event_id 缺少随机尾巴: %q", id)
	}
	// 格式 srv-<unixnano>-<8 位 hex>
	parts := strings.SplitN(strings.TrimPrefix(id, "srv-"), "-", 2)
	if len(parts) != 2 || len(parts[1]) != 8 {
		t.Fatalf("event_id 随机尾巴应为 8 hex: %q", id)
	}
	for _, c := range parts[1] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			t.Fatalf("event_id 随机尾巴不是 hex: %q", id)
		}
	}
}

// 护栏：采集端点体积上限 64KB 且读体前生效；pixel 默认不计 pageview；
// tracker 提供 _aq.push/_aq.consent 与批量队列（ES5）。
func TestStatsCollectGuards(t *testing.T) {
	src, err := os.ReadFile("statsCollect.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)

	handler := readHandlerBody(t, "statsCollect.go", "func ApiStatsCollect(ctx iris.Context)")
	for _, fragment := range []string{
		"ctx.Request().ContentLength > maxStatCollectBody",
		"ctx.SetMaxRequestBodySize(maxStatCollectBody)",
		"errors.As(err, &maxBytesErr)",
		"statRequestOriginAllowed(",
		"ctx.GetHeader(\"Sec-Fetch-Site\")",
		"ctx.GetHeader(\"Origin\")",
		"statRequestOptedOut(ctx)",
	} {
		if !strings.Contains(handler, fragment) {
			t.Errorf("ApiStatsCollect 缺少读体前/同源防护 %q", fragment)
		}
	}
	// 顺序护栏：排除自己的访问（_aq_ignore=1）必须在限速计数与读体之前直接丢弃。
	optOutIdx := strings.Index(handler, "statRequestOptedOut(ctx)")
	rateLimitIdx := strings.Index(handler, "AllowStatCollect(")
	if optOutIdx < 0 || rateLimitIdx < 0 {
		t.Fatal("排除自我访问/限速护栏锚点缺失")
	}
	if optOutIdx > rateLimitIdx {
		t.Error("statRequestOptedOut 必须在 AllowStatCollect 之前，排除访问不应消耗限速额度")
	}
	// 顺序护栏：体积上限与同源校验必须在 GetBody 之前。
	getBodyIdx := strings.Index(handler, "ctx.GetBody()")
	sizeIdx := strings.Index(handler, "ctx.Request().ContentLength > maxStatCollectBody")
	originIdx := strings.Index(handler, "statRequestOriginAllowed(")
	if getBodyIdx < 0 || sizeIdx < 0 || originIdx < 0 {
		t.Fatal("护栏锚点缺失")
	}
	if sizeIdx > getBodyIdx {
		t.Error("体积上限检查必须在 GetBody 之前")
	}
	if originIdx > getBodyIdx {
		t.Error("同源校验必须在 GetBody 之前")
	}
	if !strings.Contains(text, "const maxStatCollectBody = 64 << 10") {
		t.Error("maxStatCollectBody 应为总量 64KB")
	}

	pixel := readHandlerBody(t, "statsCollect.go", "func ApiStatsPixel(ctx iris.Context)")
	if strings.Contains(pixel, "provider.StatEventPageView") {
		t.Error("pixel 不应再默认计 pageview")
	}
	if !strings.Contains(pixel, "statPixelEventName(") {
		t.Error("pixel 缺少事件名归一化")
	}
	if !strings.Contains(pixel, "!statRequestOptedOut(ctx)") {
		t.Error("pixel 应丢弃带 _aq_ignore=1 的请求")
	}

	for _, fragment := range []string{
		"window._aq.push",
		"window._aq.consent",
		"flushInterval",
		"visibilitychange",
		"pagehide",
		"sendBeacon",
		"keepalive: true",
		"data-consent-banner",
		"data-consent-banner-text",
		"window._aq.optout",
		"readCookie('_aq_ignore')",
		"writeCookie('_aq_ignore'",
		// P3 护栏：linker 解码失败保护 / UTF-8 哈希口径 / cookie Domain 字符集校验。
		"function safeDecode(",
		"function linkerUtf8Bytes(",
		"/^[a-zA-Z0-9.-]+$/.test(cookieDomain)",
		"safeDecode(kv[0]) === '_aq_link'",
	} {
		if !strings.Contains(text, fragment) {
			t.Errorf("tracker.js 缺少 %q", fragment)
		}
	}
	// ES5 校验：脚本里不能出现箭头函数 / let / const / 模板字符串。
	const trackerOpen = "const statTrackerJS = `"
	trackerStart := strings.Index(text, trackerOpen)
	if trackerStart < 0 {
		t.Fatal("找不到 tracker 脚本起点")
	}
	rest := text[trackerStart+len(trackerOpen):]
	trackerEnd := strings.Index(rest, "`")
	if trackerEnd < 0 {
		t.Fatal("找不到 tracker 脚本终点")
	}
	js := rest[:trackerEnd]
	for _, bad := range []string{"=>", "let ", "const ", "${"} {
		if strings.Contains(js, bad) {
			t.Errorf("tracker.js 出现非 ES5 片段 %q", bad)
		}
	}
}
