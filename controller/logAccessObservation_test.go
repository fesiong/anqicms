package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

// 访问日志里 Url 的语义历史上就是 referrer，旧详情/统计按它读。
// 新增字段必须各归各位：Referer 显式存来源、Path 存真正请求路径，
// 否则「谁在抓、抓了哪些路径」会显示成「从哪来」，而且旧统计口径也被动过。
func TestLogAccessKeepsLegacyUrlAndAddsObservationFields(t *testing.T) {
	body := readHandlerBody(t, "common.go", "func LogAccess(ctx iris.Context, req *request.LogStatisticRequest, writtenBytes ...int)")

	for _, fragment := range []string{
		"Url:           referer,",
		"Referer:       referer,",
		"Path:          path,",
		"SpiderKind:    spiderKind,",
		"RefererSource: library.GetAIReferrer(referer),",
		"Bytes:         bytesWritten,",
		// 命中页面缓存时 writer 会被换成 ResponseRecorder，只能用 Content-Length 兜底。
		`Header().Get("Content-Length")`,
	} {
		if !strings.Contains(body, fragment) {
			t.Errorf("LogAccess 缺少 %q：\n%s", fragment, body)
		}
	}
	// referrer 不能再写回 req.Path：那是真实路径的入口。
	if strings.Contains(body, "req.Path = refer") {
		t.Error("LogAccess 仍在用 referrer 覆盖 req.Path")
	}
	// 必须保留 ctx.FullRequestURI 兜底，否则前端上报没带 path 时路径会是空串。
	if !strings.Contains(body, "ctx.FullRequestURI()") {
		t.Error("LogAccess 缺少请求路径兜底")
	}
}

// /api/log 的 IP 必须统一走 provider.ClientIP（与短信限额、IP 封禁同口径）：
// 未配 Safe.TrustedProxies 时沿用原转发头解析并打告警，配了则严格按可信对端校验；
// 不能在 LogAccess 里另取 ctx.RemoteAddr() 绕开这套口径。
func TestLogAccessClientIPUsesTrustedProxyResolution(t *testing.T) {
	body := readHandlerBody(t, "common.go", "func LogAccess(ctx iris.Context, req *request.LogStatisticRequest, writtenBytes ...int)")
	// 剔除行注释，避免说明文字里提到旧写法导致误报。
	codeOnly := func(src string) string {
		lines := strings.Split(src, "\n")
		for i, line := range lines {
			if idx := strings.Index(line, "//"); idx >= 0 {
				lines[i] = line[:idx]
			}
		}
		return strings.Join(lines, "\n")
	}
	check := func(src string) string {
		code := codeOnly(src)
		if strings.Contains(code, "ctx.RemoteAddr()") {
			return "LogAccess 仍在直接取 ctx.RemoteAddr()"
		}
		if !strings.Contains(code, "provider.ClientIP(ctx, currentSite)") {
			return "LogAccess 未走 provider.ClientIP 可信代理解析"
		}
		return ""
	}
	if err := check(body); err != "" {
		t.Fatal(err)
	}
	// 反向对照：把 IP 取值换回 ctx.RemoteAddr() 后护栏必须变红。
	bad := strings.Replace(body, "provider.ClientIP(ctx, currentSite)", "ctx.RemoteAddr()", 1)
	if err := check(bad); err == "" {
		t.Fatal("反向对照失败：换回 ctx.RemoteAddr() 后护栏仍判绿")
	}
}

// TestApiLogStatisticClientIP 走真实 iris 上下文与真实 StatisticLog，
// 验证 /api/log 落盘的 IP：留空 trusted_proxies 时沿用转发头取真实客户端，
// 配了回源网段后按 XFF 最右取真实客户端、未登记公网对端则忽略伪造头。
func TestApiLogStatisticClientIP(t *testing.T) {
	cases := []struct {
		name    string
		peer    string
		trusted []string
		realIP  string
		xff     string
		wantIP  string
	}{
		{
			name:   "未配可信代理沿用转发头取真实客户端",
			peer:   "203.0.113.9:12345",
			realIP: "1.2.3.4",
			xff:    "6.6.6.6",
			wantIP: "1.2.3.4",
		},
		{
			name:    "已登记CDN回源取XFF最右",
			peer:    "203.0.113.9:12345",
			trusted: []string{"203.0.113.0/24"},
			xff:     "6.6.6.6, 198.51.100.7",
			wantIP:  "198.51.100.7",
		},
		{
			name:    "已配可信网段但对端未登记忽略伪造头",
			peer:    "203.0.113.9:12345",
			trusted: []string{"192.0.2.0/24"},
			realIP:  "1.2.3.4",
			xff:     "6.6.6.6",
			wantIP:  "203.0.113.9",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			statLog, err := provider.NewStatisticLog(dir)
			if err != nil {
				t.Fatalf("初始化 StatisticLog 失败：%v", err)
			}
			restore := provider.RegisterWebsiteForTest(&provider.Website{
				Id:           1,
				StatisticLog: statLog,
				Safe:         &config.SafeConfig{TrustedProxies: tc.trusted},
			})
			defer restore()

			app := iris.New()
			// CurrentSite(ctx) 里的 cloneWithContext 会读 ctx.GetLocale()，
			// 与 bootstrap 一致先加载 locales 再注入 provider。
			if err := app.I18n.Load("../locales/*/*.yml", config.LoadLocales()...); err != nil {
				t.Fatalf("加载 locales 失败：%v", err)
			}
			app.I18n.SetDefault("zh-CN")
			provider.SetI18n(app.I18n)
			t.Cleanup(func() { provider.SetI18n(nil) })
			app.Configure(iris.WithRemoteAddrHeader("X-Real-IP", "X-Forwarded-For", "CF-Connecting-IP"))
			app.Get("/api/log", ApiLogStatistic)
			if err := app.Build(); err != nil {
				t.Fatalf("构建测试应用失败：%v", err)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/log?action=views&path=/post/1.html", nil)
			req.RemoteAddr = tc.peer
			if tc.realIP != "" {
				req.Header.Set("X-Real-IP", tc.realIP)
			}
			if tc.xff != "" {
				req.Header.Set("X-Forwarded-For", tc.xff)
			}
			app.ServeHTTP(httptest.NewRecorder(), req)

			// LogAccess 在 goroutine 里写缓冲区，等待其入缓冲后 Close 同步刷盘。
			for i := 0; i < 20; i++ {
				runtime.Gosched()
				time.Sleep(5 * time.Millisecond)
			}
			statLog.Close()

			b, err := os.ReadFile(filepath.Join(dir, time.Now().Format("20060102")+".log"))
			if err != nil {
				t.Fatalf("读取访问日志失败：%v", err)
			}
			var got provider.Statistic
			if err := json.Unmarshal(bytes.TrimSpace(b), &got); err != nil {
				t.Fatalf("解析访问日志失败：%v，内容 %q", err, string(b))
			}
			if got.Ip != tc.wantIP {
				t.Fatalf("访问日志 IP = %q，期望 %q", got.Ip, tc.wantIP)
			}
		})
	}
}

// defer 阶段 Iris 还没 Flush，Written() 是 -1。必须在请求入口包计数写入器，
// 否则日志里的 bytes 永远缺失，后台只能看到 0。
func TestSpiderRequestsCountResponseBytes(t *testing.T) {
	body := readHandlerBody(t, "common.go", "func ReRouteContext(ctx iris.Context)")
	for _, fragment := range []string{
		"countedResponseWriter{ResponseWriter: ctx.ResponseWriter()}",
		"ctx.ResetResponseWriter(counter)",
		"LogAccess(ctx, &req, counter.bytes)",
	} {
		if !strings.Contains(body, fragment) {
			t.Errorf("ReRouteContext 缺少 %q", fragment)
		}
	}
}
