package provider

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
)

func smsTestPrefixes(t *testing.T, items ...string) []netip.Prefix {
	t.Helper()
	return smsParseTrustedProxies(items)
}

// TestSmsResolveClientIP 覆盖「已配置 trusted_proxies」时的严格内核（ClientIP 只在
// 非空 trusted_proxies 下调用它；留空走兼容分支，见 TestSmsClientIPEndToEnd）。
//
// ①「直连公网」—— 对端公网且不在 trusted：必须忽略一切转发头（否则换个头就能无限发付费短信）。
// ②「本机/内网反代」—— 对端私有或环回：采信转发头，且从 XFF 最右往左剥离。
// ③「CDN」—— 对端是 CDN 回源节点，必须先在 trusted_proxies 里登记才会被采信；
// 配了但漏掉当前回源节点时按 TCP 对端算（warn 码用于提示站长补登记）。
// ⑤「CDN → 本机 nginx → 源站」—— 对端是 127.0.0.1（天然可信），但 nginx append 的是
// CDN 节点而不是真实客户端；只有配了 CDN 回源段、或 nginx 用 realip 模块归一化后才对。
//
// 反向对照（人工）：把 smsResolveClientIP 里 `if !peerTrusted { ... }` 这一支改成
// 「无条件取 XFF」，用例① 必红（会返回 1.2.3.4）。
func TestSmsResolveClientIP(t *testing.T) {
	cases := []struct {
		name    string
		peer    string
		xff     string
		xRealIP string
		cfIP    string
		trusted []string
		want    string
		warn    string
	}{
		{
			// ① 直连：客户端自己塞 X-Real-IP，不能被采信。
			name: "① 公网对端+伪造X-Real-IP取对端", peer: "203.0.113.9:12345",
			xRealIP: "1.2.3.4", want: "203.0.113.9", warn: smsIPWarnUntrustedPeer,
		},
		{
			name: "① 公网对端+伪造XFF取对端", peer: "203.0.113.9:12345",
			xff: "1.2.3.4, 5.6.7.8", want: "203.0.113.9", warn: smsIPWarnUntrustedPeer,
		},
		{
			name: "① 公网对端无头取对端", peer: "203.0.113.9:12345", want: "203.0.113.9",
		},
		{
			// ② 本机反代：nginx 覆盖 X-Real-IP。
			name: "② 私有对端+X-Real-IP取头", peer: "10.0.0.5:12345",
			xRealIP: "1.2.3.4", want: "1.2.3.4",
		},
		{
			name: "② 私有对端+XFF取最右公网", peer: "10.0.0.5:12345",
			xff: "1.2.3.4, 198.51.100.7", want: "198.51.100.7", warn: smsIPWarnMultiHop,
		},
		{
			name: "② 环回对端无头取对端", peer: "127.0.0.1:12345", want: "127.0.0.1",
		},
		{
			// ③ CDN 已登记：客户端在左边追加伪造值，最右才是 CDN 追加的真实地址。
			// 取值必须落在最右；左侧残留的伪造公网地址会触发 multi-hop 诊断（见下条注释）。
			name: "③ CDN已配置+左侧伪造值不影响结果", peer: "203.0.113.9:12345",
			xff: "1.1.1.1, 2.2.2.2, 198.51.100.7", trusted: []string{"203.0.113.0/24"},
			want: "198.51.100.7", warn: smsIPWarnMultiHop,
		},
		{
			name: "③ CDN已配置+单跳XFF", peer: "203.0.113.9:12345",
			xff: "198.51.100.7", trusted: []string{"203.0.113.0/24"}, want: "198.51.100.7",
		},
		{
			// CDN 自己也会出现在 XFF 右侧（多级 CDN），要一并跳过。
			name: "③ CDN已配置+XFF含另一CDN节点", peer: "203.0.113.9:12345",
			xff: "198.51.100.7, 203.0.113.20", trusted: []string{"203.0.113.0/24"},
			want: "198.51.100.7",
		},
		{
			name: "③ CDN已配置+XFF空回落X-Real-IP", peer: "203.0.113.9:12345",
			xRealIP: "198.51.100.7", trusted: []string{"203.0.113.0/24"}, want: "198.51.100.7",
		},
		{
			name: "③ CDN已配置+XFF全私有回落CF头", peer: "203.0.113.9:12345",
			xff: "10.0.0.9, 127.0.0.1", cfIP: "198.51.100.7",
			trusted: []string{"203.0.113.0/24"}, want: "198.51.100.7",
		},
		{
			// 精确单 IP 也要能当 trusted（站长只知道一个回源出口时最常用）。
			name: "③ trusted用单IP精确匹配", peer: "203.0.113.9:12345",
			xff: "198.51.100.7", trusted: []string{"203.0.113.9"}, want: "198.51.100.7",
		},
		{
			name: "③ IPv6 CDN+CIDR", peer: "[2001:db8::9]:443",
			xff: "2001:4860:4860::8888", trusted: []string{"2001:db8::/32"},
			want: "2001:4860:4860::8888",
		},
		{
			// 关键回归：已配 trusted_proxies 但对端公网且不在其中（= 漏登记该 CDN 回源段
			// 或客户端绕过 CDN 直连）→ 取对端并置 warn。绝不能因为「像 CDN」就采信头。
			name: "③ 已配可信网段但未含该CDN回源节点仍取对端并告警", peer: "203.0.113.9:12345",
			xff: "198.51.100.7", trusted: []string{"192.0.2.0/24"},
			want: "203.0.113.9", warn: smsIPWarnUntrustedPeer,
		},
		{
			// ⑤ 两层且 nginx 未归一化、也没配 CDN 段：最右一跳是 CDN 节点，
			// 取它是错的（按节点计限额），warn 提示去配 trusted_proxies 或 nginx realip。
			name: "⑤ CDN+本机nginx未归一化+未配CDN段", peer: "127.0.0.1:12345",
			xff: "198.51.100.7, 203.0.113.9", want: "203.0.113.9", warn: smsIPWarnMultiHop,
		},
		{
			// ⑤ 同一链路，但把 CDN 回源段登记进 trusted_proxies → 正确取到真实客户端。
			name: "⑤ CDN+本机nginx未归一化+已配CDN段", peer: "127.0.0.1:12345",
			xff: "198.51.100.7, 203.0.113.9", trusted: []string{"203.0.113.0/24"},
			want: "198.51.100.7",
		},
		{
			// ⑤ nginx 配了 realip 模块（$remote_addr 已是真实客户端）→ XFF 单值即真实地址，
			// 不需要 trusted_proxies 也能取对。这是推荐部署。
			name: "⑤ CDN+nginx已realip归一化", peer: "127.0.0.1:12345",
			xff: "198.51.100.7", want: "198.51.100.7",
		},
		{
			// ⑤ nginx realip + $proxy_add_x_forwarded_for：左侧保留客户端伪造值，
			// 最右是真实地址；左边还有公网跳所以仍会告警（这时是「有人在塞头」）。
			name: "⑤ CDN+nginx realip+客户端伪造左侧", peer: "127.0.0.1:12345",
			xff: "6.6.6.6, 198.51.100.7", want: "198.51.100.7", warn: smsIPWarnMultiHop,
		},
		{
			name: "④ XFF含非法串不panic", peer: "10.0.0.5:12345",
			xff: "unknown, , 198.51.100.7", want: "198.51.100.7",
		},
		{
			name: "④ 公网IPv6无端口不panic", peer: "2001:4860:4860::8888", want: "2001:4860:4860::8888",
		},
		{
			name: "④ 空RemoteAddr不panic", peer: "", want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, warn := smsResolveClientIP(
				tc.peer, tc.xff, tc.xRealIP, tc.cfIP, smsTestPrefixes(t, tc.trusted...))
			if got != tc.want {
				t.Fatalf("clientIP = %q，期望 %q", got, tc.want)
			}
			if warn != tc.warn {
				t.Fatalf("warn = %q，期望 %q", warn, tc.warn)
			}
		})
	}
}

// TestSmsParseTrustedProxies 保证脏配置不会让发码打挂：非法项跳过、合法项照常生效。
func TestSmsParseTrustedProxies(t *testing.T) {
	got := smsParseTrustedProxies([]string{"  203.0.113.0/24 ", "", "not-an-ip", "203.0.113.9", "2001:db8::/32"})
	if len(got) != 3 {
		t.Fatalf("解析出 %d 条，期望 3 条（跳过空串与非法项）：%v", len(got), got)
	}
	if !smsInPrefixes(netip.MustParseAddr("203.0.113.77"), got) {
		t.Fatalf("203.0.113.77 应命中 203.0.113.0/24")
	}
	if !smsInPrefixes(netip.MustParseAddr("203.0.113.9"), got) {
		t.Fatalf("203.0.113.9 应命中单 IP 形式")
	}
	if smsInPrefixes(netip.MustParseAddr("198.51.100.7"), got) {
		t.Fatalf("198.51.100.7 不应命中任何网段")
	}
}

// TestSmsClientIPEndToEnd 走真实 iris 上下文，验证：
//   - 未配置 trusted_proxies 时保持原有行为：沿用 iris.WithRemoteAddrHeader 解析出的
//     真实客户端 IP（确保 CDN 下 IP 封禁/统计/限额不落到回源节点），并区别于严格内核；
//   - 配置了 trusted_proxies 时启用严格校验：可信回源取 XFF 最右，未登记公网对端忽略转发头；
//   - SmsClientIP 与 ClientIP 始终同口径。
//
// 反向对照（人工）：把 ClientIP 的 `if len(trusted) == 0` 兼容分支删掉后，
// 第一条断言会拿到 203.0.113.9（回源节点）而不是 1.2.3.4，本用例必红。
func TestSmsClientIPEndToEnd(t *testing.T) {
	newApp := func() *iris.Application {
		return iris.New().Configure(iris.WithRemoteAddrHeader("X-Real-IP"))
	}

	t.Run("未配置 trusted_proxies 时沿用转发头取真实客户端", func(t *testing.T) {
		var got, general, proxyOnly, strict string
		app := newApp()
		app.Get("/x", func(ctx iris.Context) {
			got = SmsClientIP(ctx, &Website{})
			general = ClientIP(ctx, &Website{})
			proxyOnly = ctx.RemoteAddr()
			strict, _ = smsResolveClientIP(ctx.Request().RemoteAddr,
				ctx.GetHeader("X-Forwarded-For"), ctx.GetHeader("X-Real-IP"),
				ctx.GetHeader("CF-Connecting-IP"), nil)
		})
		if err := app.Build(); err != nil {
			t.Fatalf("构建测试应用失败：%v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = "203.0.113.9:12345"
		req.Header.Set("X-Real-IP", "1.2.3.4")
		app.ServeHTTP(httptest.NewRecorder(), req)

		if got != "1.2.3.4" || general != got || proxyOnly != got {
			t.Fatalf("SmsClientIP=%q ClientIP=%q ctx.RemoteAddr()=%q，期望全部为转发头 1.2.3.4（保持原行为）", got, general, proxyOnly)
		}
		if strict != "203.0.113.9" {
			t.Fatalf("反向对照失效：严格内核 = %q，期望回源节点 203.0.113.9（否则本用例无法区分兼容与严格两支）", strict)
		}
	})

	t.Run("未配置 trusted_proxies 且无转发头时取 TCP 对端", func(t *testing.T) {
		var got string
		app := newApp()
		app.Get("/x", func(ctx iris.Context) { got = ClientIP(ctx, &Website{}) })
		if err := app.Build(); err != nil {
			t.Fatalf("构建测试应用失败：%v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = "203.0.113.9:12345"
		app.ServeHTTP(httptest.NewRecorder(), req)
		if got != "203.0.113.9" {
			t.Fatalf("ClientIP = %q，期望 TCP 对端 203.0.113.9", got)
		}
	})

	t.Run("配置了 CDN 网段时取 XFF 最右", func(t *testing.T) {
		var got, general string
		app := newApp()
		app.Get("/x", func(ctx iris.Context) {
			got = SmsClientIP(ctx, &Website{Safe: &config.SafeConfig{
				TrustedProxies: []string{"203.0.113.0/24"},
			}})
			general = ClientIP(ctx, &Website{Safe: &config.SafeConfig{
				TrustedProxies: []string{"203.0.113.0/24"},
			}})
		})
		if err := app.Build(); err != nil {
			t.Fatalf("构建测试应用失败：%v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = "203.0.113.9:12345"
		// 左侧是客户端伪造值，最右是 CDN 追加的真实地址。
		req.Header.Set("X-Forwarded-For", "6.6.6.6, 198.51.100.7")
		req.Header.Set("X-Real-IP", "7.7.7.7")
		app.ServeHTTP(httptest.NewRecorder(), req)

		if got != "198.51.100.7" {
			t.Fatalf("SmsClientIP = %q，期望 198.51.100.7（XFF 最右的真实客户端）", got)
		}
		if general != got {
			t.Fatalf("ClientIP = %q，SmsClientIP = %q（两者必须同口径）", general, got)
		}
	})

	t.Run("已配可信网段但公网对端未登记时忽略伪造头", func(t *testing.T) {
		var got string
		app := newApp()
		app.Get("/x", func(ctx iris.Context) {
			got = ClientIP(ctx, &Website{Safe: &config.SafeConfig{
				TrustedProxies: []string{"192.0.2.0/24"},
			}})
		})
		if err := app.Build(); err != nil {
			t.Fatalf("构建测试应用失败：%v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = "203.0.113.9:12345"
		req.Header.Set("X-Real-IP", "1.2.3.4")
		app.ServeHTTP(httptest.NewRecorder(), req)
		if got != "203.0.113.9" {
			t.Fatalf("ClientIP = %q，期望对端 203.0.113.9（已配可信网段后未登记对端不得采信转发头）", got)
		}
	})
}

// TestClientIPWarnsWhenNoTrustedProxies 验证留空 trusted_proxies 采信转发头时会打警告日志，
// 且按站点每小时限频；纯 TCP 对端请求不产生多余告警。
func TestClientIPWarnsWhenNoTrustedProxies(t *testing.T) {
	const siteId uint = 4242
	resetWarn := func() {
		smsProxyWarnMu.Lock()
		delete(smsProxyWarnLast, siteId)
		smsProxyWarnMu.Unlock()
	}
	resetWarn()
	defer resetWarn()

	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(orig)

	var got string
	app := iris.New().Configure(iris.WithRemoteAddrHeader("X-Real-IP"))
	app.Get("/x", func(ctx iris.Context) {
		got = ClientIP(ctx, &Website{Id: siteId})
	})
	if err := app.Build(); err != nil {
		t.Fatalf("构建测试应用失败：%v", err)
	}
	call := func(realIP string) {
		buf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/x", nil)
		req.RemoteAddr = "203.0.113.9:12345"
		if realIP != "" {
			req.Header.Set("X-Real-IP", realIP)
		}
		app.ServeHTTP(httptest.NewRecorder(), req)
	}

	call("1.2.3.4")
	if got != "1.2.3.4" {
		t.Fatalf("ClientIP = %q，期望 1.2.3.4", got)
	}
	logged := buf.String()
	for _, want := range []string{"客户端 IP 取值", "未配置可信代理网段", "1.2.3.4"} {
		if !strings.Contains(logged, want) {
			t.Fatalf("警告日志缺少 %q：%q", want, logged)
		}
	}
	// 同一站点一小时内只打一条。
	call("5.6.7.8")
	if buf.Len() != 0 {
		t.Fatalf("警告日志未按站点限频，重复输出：%q", buf.String())
	}

	// 纯 TCP 对端、没有转发头时不该告警。
	resetWarn()
	call("")
	if buf.Len() != 0 {
		t.Fatalf("无转发头时不应告警，实际输出：%q", buf.String())
	}
}

// TestExtractLegacySmsTrustedProxies 验证旧的短信 trusted_proxies 迁到内容安全设置时，
// 只删旧键、其余字段（含短信凭据）按原始字节保留；无该键时不做任何迁移。
func TestExtractLegacySmsTrustedProxies(t *testing.T) {
	legacy := `{"provider":"aliyun","trusted_proxies":["203.0.113.0/24"],"aliyun":{"domestic":{"access_key_secret":"real-secret"}}}`
	proxies, stripped := extractLegacySmsTrustedProxies(legacy)
	if len(proxies) != 1 || proxies[0] != "203.0.113.0/24" {
		t.Fatalf("迁出的可信代理 = %v，期望 [203.0.113.0/24]", proxies)
	}
	if strings.Contains(stripped, "trusted_proxies") {
		t.Fatalf("旧键未从 sms 配置中移除：%s", stripped)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stripped), &raw); err != nil {
		t.Fatalf("剥离后的 sms 配置不是合法 JSON：%v", err)
	}
	if string(raw["provider"]) != `"aliyun"` || !strings.Contains(stripped, `"real-secret"`) {
		t.Fatalf("剥离旧键时破坏了其它字段：%s", stripped)
	}
	for _, s := range []string{`{"provider":"aliyun"}`, `{"trusted_proxies":[]}`, `not json`, ""} {
		p, st := extractLegacySmsTrustedProxies(s)
		if len(p) != 0 || st != "" {
			t.Errorf("输入 %q 不应触发迁移，得到 %v / %q", s, p, st)
		}
	}
}

// TestInitSettingMigratesTrustedProxies 护栏：InitSetting 必须调用迁移，
// 否则存量 CDN 站点升级到「内容安全设置」后可信代理会静默丢失。
func TestInitSettingMigratesTrustedProxies(t *testing.T) {
	b, err := os.ReadFile("setting.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	start := strings.Index(src, "func (w *Website) InitSetting() {")
	if start < 0 {
		t.Fatal("找不到 InitSetting")
	}
	body := src[start:]
	if end := strings.Index(body[1:], "\nfunc "); end > 0 {
		body = body[:end+1]
	}
	const anchor = "w.migrateSmsTrustedProxies(settingMap[SmsSettingKey])"
	check := func(s string) bool { return strings.Contains(s, anchor) }
	if !check(body) {
		t.Fatal("InitSetting 未调用 migrateSmsTrustedProxies，存量站点的可信代理配置会丢失")
	}
	// 反向对照：删掉调用后护栏必须变红。
	if check(strings.Replace(body, anchor, "", 1)) {
		t.Fatal("反向对照失败：删掉迁移调用后护栏仍判绿")
	}
}
