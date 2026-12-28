package provider

import (
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/request"
)

// ===== P3 细分边界：只走白名单列名，LIKE 前缀转义通配符 =====

func TestStatSegmentWhereOnlyWhitelistedColumns(t *testing.T) {
	where, args := statSegmentWhere(request.StatSegmentFilter{
		Channel:   "search",
		Device:    "mobile",
		PageGroup: "/product/",
		UtmSource: "google",
		Country:   "CN",
	})
	if where == "" {
		t.Fatal("全条件应生成 WHERE")
	}
	// 反向对照：注入列名/表达式必须不会出现在 WHERE 里。
	if strings.Contains(where, ";") || strings.Contains(where, " OR ") {
		t.Fatalf("WHERE 出现非白名单片段：%s", where)
	}
	for _, col := range []string{"`channel` = ?", "`device` = ?", "`url_path` LIKE ?", "`utm_source` = ?", "`country` = ?"} {
		if !strings.Contains(where, col) {
			t.Errorf("缺少白名单条件 %s：%s", col, where)
		}
	}
	if len(args) != 5 {
		t.Fatalf("参数个数应为 5，实得 %d", len(args))
	}
	// 反向对照：过滤值里带 % 时必须被转义，不能变成通配。
	where2, args2 := statSegmentWhere(request.StatSegmentFilter{PageGroup: "/a%b_c"})
	if !strings.Contains(where2, "`url_path` LIKE ?") {
		t.Fatalf("页面组条件缺失：%s", where2)
	}
	like := args2[0].(string)
	if strings.Contains(like, "%b") && !strings.Contains(like, `\%`) {
		t.Fatalf("LIKE 通配符未转义：%s", like)
	}
}

func TestClampStatSegmentRangeCapsAtMaxDays(t *testing.T) {
	start, end, clamped := ClampStatSegmentRange(20260101, 20260110)
	if clamped || start != 20260101 || end != 20260110 {
		t.Fatalf("窗口内不应裁剪：%d-%d clamped=%v", start, end, clamped)
	}
	// 超窗：以 endDay 为基准回看 StatSegmentMaxRangeDays 天。
	start2, end2, clamped2 := ClampStatSegmentRange(20260101, 20260228)
	if !clamped2 || end2 != 20260228 {
		t.Fatalf("超窗应裁剪且保留 endDay：%d-%d clamped=%v", start2, end2, clamped2)
	}
	if end2-start2+1 > StatSegmentMaxRangeDays {
		t.Fatalf("裁剪后仍超上限：%d", end2-start2+1)
	}
}

func TestStatPageGroupOfTakesFirstSegment(t *testing.T) {
	cases := map[string]string{
		"/product/123": "/product/",
		"/blog":        "/blog",
		"/":            "/",
		"":             "",
	}
	for in, want := range cases {
		if got := statPageGroupOf(in); got != want {
			t.Errorf("statPageGroupOf(%q)=%q，期望 %q", in, got, want)
		}
	}
}

// ===== P3 跨域 linker token：签名/过期/篡改 =====

func TestStatLinkerTokenRoundTripAndTamper(t *testing.T) {
	secret := strings.Repeat("ab", 32)
	key := StatLinkerPublicKey(secret)
	if key == "" || key == secret {
		t.Fatalf("派生 key 异常：%q", key)
	}
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	token := BuildStatLinkerToken(key, "visitor-abc", now)
	if token == "" {
		t.Fatal("token 为空")
	}
	if got := ParseStatLinkerToken(key, token, now); got != "visitor-abc" {
		t.Fatalf("解析应返回 visitor-abc，实得 %q", got)
	}
	// 过期拒绝。
	if got := ParseStatLinkerToken(key, token, now.Add(10*time.Minute)); got != "" {
		t.Fatalf("过期 token 应拒绝，实得 %q", got)
	}
	// 篡改 visitor 拒绝。
	parts := strings.Split(token, ".")
	bad := parts[0] + ".tampered." + parts[2] + "." + parts[3]
	if got := ParseStatLinkerToken(key, bad, now); got != "" {
		t.Fatalf("篡改 token 应拒绝，实得 %q", got)
	}
	// 篡改签名拒绝。
	bad2 := parts[0] + "." + parts[1] + "." + parts[2] + ".deadbeef"
	if got := ParseStatLinkerToken(key, bad2, now); got != "" {
		t.Fatalf("坏签名应拒绝，实得 %q", got)
	}
	// 换 key（不同站点密钥）拒绝。
	otherKey := StatLinkerPublicKey(strings.Repeat("cd", 32))
	if got := ParseStatLinkerToken(otherKey, token, now); got != "" {
		t.Fatalf("异站 key 应拒绝，实得 %q", got)
	}
	// 反向对照：以上断言用的 token 确实带签名段（空 token 肯定被拒但不证明签名校验存在）。
	if len(parts) != 4 || parts[3] == "" {
		t.Fatal("反向对照失效：token 应含非空签名段")
	}
}

// ===== P3 横幅属性：开关与转义 =====

func TestBuildStatBannerAttrsRespectsSwitchAndEscapes(t *testing.T) {
	cfg := &config.PluginStatisticConfig{ConsentBanner: false, ConsentBannerTitle: `"><script>`}
	if got := BuildStatBannerAttrs(cfg); got != "" {
		t.Fatalf("横幅关闭时不应下发属性，实得 %q", got)
	}
	cfg.ConsentBanner = true
	cfg.Normalize()
	cfg.ConsentBannerTitle = `"><script>alert(1)</script>`
	cfg.ConsentBannerAcceptText = "OK"
	cfg.ConsentBannerDenyText = "NO"
	cfg.ConsentBannerPolicyUrl = "https://example.com/privacy"
	cfg.ConsentBannerPolicyText = "PP"
	cfg.ConsentBannerPosition = config.StatisticConsentBannerPositionTop
	got := BuildStatBannerAttrs(cfg)
	if !strings.Contains(got, `data-consent-banner-title="`) {
		t.Fatalf("缺少标题属性：%q", got)
	}
	// 反向对照：原始引号/尖括号必须被转义，不能闭合属性。
	if strings.Contains(got, `="\"><script>`) || strings.Contains(got, "<script>") {
		t.Fatalf("横幅属性未转义：%q", got)
	}
	if !strings.Contains(got, `data-consent-banner-position="top"`) {
		t.Fatalf("缺少位置属性：%q", got)
	}
	if !strings.Contains(got, `data-consent-banner-accept="OK"`) {
		t.Fatalf("缺少按钮属性：%q", got)
	}
}

func TestBuildStatLinkerAttrsRequiresDomains(t *testing.T) {
	w := &Website{}
	w.PluginStatistics = &config.PluginStatisticConfig{}
	w.PluginStatistics.Normalize()
	if got := BuildStatLinkerAttrs(w); got != "" {
		t.Fatalf("无 linker 域名时不应下发属性，实得 %q", got)
	}
	w.PluginStatistics.LinkerDomains = []string{"Shop.Example.com", "shop.example.com", ""}
	w.PluginStatistics.Normalize()
	got := BuildStatLinkerAttrs(w)
	if !strings.Contains(got, `data-linker-domains="shop.example.com"`) {
		t.Fatalf("域名未归一化/去重：%q", got)
	}
	if strings.Contains(got, "shop.example.com,") {
		t.Fatalf("域名未去重：%q", got)
	}
	if !strings.Contains(got, `data-cookie-domain=`) {
		// cookie_domain 默认空，这里只断言 linker 部分；补 cookie domain 后再断言。
		w.PluginStatistics.CookieDomain = ".example.com"
		got = BuildStatLinkerAttrs(w)
		if !strings.Contains(got, `data-cookie-domain=".example.com"`) {
			t.Fatalf("缺少 cookie domain 属性：%q", got)
		}
	}
}

// ===== P3 CDN 日志解析：JSON / combined / 缓存命中判定 =====

func TestParseStatCdnLogJSONAndCombined(t *testing.T) {
	jsonLog := `{"time_local":"27/Dec/2026:10:00:00 +0800","remote_addr":"1.2.3.4","request":"GET /product/1?utm_source=google HTTP/1.1","status":200,"upstream_cache_status":"HIT","http_user_agent":"Mozilla/5.0","http_referer":"https://google.com/"}`
	entries, skipped, _ := ParseStatCdnLog(jsonLog, "json")
	if len(entries) != 1 || skipped != 0 {
		t.Fatalf("JSON 行应解析 1 条，实得 %d（skipped=%d）", len(entries), skipped)
	}
	if entries[0].Url != "/product/1?utm_source=google" || entries[0].CacheStatus != "HIT" {
		t.Fatalf("JSON 解析结果异常：%+v", entries[0])
	}
	if entries[0].Time.Unix() <= 0 {
		t.Fatalf("JSON 时间解析失败：%+v", entries[0].Time)
	}

	combined := `1.2.3.4 - - [27/Dec/2026:10:00:00 +0800] "GET /a/b HTTP/1.1" 200 123 "https://ref.example/" "Mozilla/5.0" HIT`
	entries2, skipped2, _ := ParseStatCdnLog(combined, "combined")
	if len(entries2) != 1 || skipped2 != 0 {
		t.Fatalf("combined 行应解析 1 条，实得 %d（skipped=%d）", len(entries2), skipped2)
	}
	if entries2[0].Url != "/a/b" || entries2[0].Status != 200 || entries2[0].CacheStatus != "HIT" {
		t.Fatalf("combined 解析结果异常：%+v", entries2[0])
	}

	// 坏行计 skipped 且给样例，不 panic。
	bad := "not a log line at all"
	entries3, skipped3, samples := ParseStatCdnLog(bad, "json")
	if len(entries3) != 0 || skipped3 != 1 || len(samples) == 0 {
		t.Fatalf("坏行处理异常：%d/%d/%v", len(entries3), skipped3, samples)
	}
}

func TestStatCdnCacheHitAndHTMLPath(t *testing.T) {
	for _, s := range []string{"HIT", "hit", "TCP_HIT", "EXPIRED", "STALE", "REVALIDATED"} {
		if !statCdnCacheHit(s) {
			t.Errorf("%q 应判定为缓存命中", s)
		}
	}
	for _, s := range []string{"MISS", "", "-", "BYPASS", "DYNAMIC"} {
		if statCdnCacheHit(s) {
			t.Errorf("%q 不应判定为缓存命中", s)
		}
	}
	for _, p := range []string{"/a", "/a.html", "/index.php"} {
		if !statCdnHTMLPath(p) {
			t.Errorf("%q 应视为 HTML 页面", p)
		}
	}
	for _, p := range []string{"/a.js", "/style.css", "/img.png"} {
		if statCdnHTMLPath(p) {
			t.Errorf("%q 不应视为 HTML 页面", p)
		}
	}
}

func TestStatCdnEventIDIsDeterministicPerMinute(t *testing.T) {
	ts := time.Date(2026, 12, 27, 10, 0, 30, 0, time.UTC)
	e1 := StatCdnLogEntry{Ip: "1.2.3.4", UserAgent: "ua", Url: "/x", Time: ts}
	e2 := e1
	e2.Time = ts.Add(25 * time.Second) // 10:00:55，同一分钟桶
	if statCdnEventID(e1) != statCdnEventID(e2) {
		t.Fatal("同一分钟桶的同一条目应生成相同 event_id（幂等导入）")
	}
	// 跨分钟桶必须不同（否则不同请求会被误去重）。
	e2b := e1
	e2b.Time = ts.Add(31 * time.Second) // 10:01:01
	if statCdnEventID(e1) == statCdnEventID(e2b) {
		t.Fatal("跨分钟桶不应生成相同 event_id")
	}
	e3 := e1
	e3.Url = "/y"
	if statCdnEventID(e1) == statCdnEventID(e3) {
		t.Fatal("不同 URL 不应生成相同 event_id")
	}
	if !strings.HasPrefix(statCdnEventID(e1), "cdn-") {
		t.Fatalf("event_id 应带 cdn- 前缀：%s", statCdnEventID(e1))
	}
}

// ===== P3 邮件报表开关 =====

func TestSendStatisticsEventReportMailGating(t *testing.T) {
	w := &Website{}
	w.PluginStatistics = &config.PluginStatisticConfig{ReportMailEnable: false}
	w.PluginStatistics.Normalize()
	if w.SendStatisticsEventReportMail() {
		t.Fatal("未开启 ReportMailEnable 不应发送")
	}
	w.PluginStatistics.ReportMailEnable = true
	if w.SendStatisticsEventReportMail() {
		t.Fatal("无发件配置不应发送（且不应 panic）")
	}
}

// ===== P3 漏斗顺序前缀语义（反向对照：旧「全完成才计」口径必须变红） =====

func TestStatFunnelAdvancePrefixCountsReachedPrefix(t *testing.T) {
	// 全链顺序到达 → 前缀 = 末步。
	if got := statFunnelAdvancePrefix([]int64{100, 200, 300, 400, 500}); got != 4 {
		t.Fatalf("全链应到末步 4，实得 %d", got)
	}
	// 中途断链：1→2→（缺3）：seq 只应计到步 2（下标 1），不是 0 也不是整链。
	if got := statFunnelAdvancePrefix([]int64{100, 200, 0, 400, 500}); got != 1 {
		t.Fatalf("断链会话应计到已到达前缀 1，实得 %d", got)
	}
	// 时间倒序：步 2 早于步 1 → 只计到步 1。
	if got := statFunnelAdvancePrefix([]int64{100, 300, 200, 0, 0}); got != 1 {
		t.Fatalf("时间倒序应截断到 1，实得 %d", got)
	}
	// 同一时间戳允许（批量上报）。
	if got := statFunnelAdvancePrefix([]int64{100, 100, 100}); got != 2 {
		t.Fatalf("同刻多步应算顺序到达，实得 %d", got)
	}
	// 未达第 0 步 → -1。
	if got := statFunnelAdvancePrefix([]int64{0, 200}); got != -1 {
		t.Fatalf("未达首步应返回 -1，实得 %d", got)
	}
	if got := statFunnelAdvancePrefix(nil); got != -1 {
		t.Fatalf("空入参应返回 -1，实得 %d", got)
	}
}

// 漏斗 step_rate / conversion 与 bounce_rate、首步 StepRate=1 同样是 0..1 比例，
// 前端 formatRate 会再乘 100；若后端返回 0..100 百分比，首行总转化率会变成 10000.0%。
func TestStatRoundRateReturnsRatio(t *testing.T) {
	if got := statRoundRate(1, 1); got != 1 {
		t.Fatalf("100%% 转化率应返回比例 1，实得 %v（前端 ×100 会显示 %.1f%%）", got, got*100)
	}
	if got := statRoundRate(1, 2); got != 0.5 {
		t.Fatalf("50%% 转化率应返回比例 0.5，实得 %v", got)
	}
	if got := statRoundRate(1, 3); got != 0.3333 {
		t.Fatalf("1/3 应四舍五入保留 4 位得 0.3333，实得 %v", got)
	}
	if got := statRoundRate(5, 0); got != 0 {
		t.Fatalf("分母为 0 应返回 0，实得 %v", got)
	}
}

// ===== P3 跨域属性输出转义（XSS 反向对照） =====

func TestBuildStatLinkerAttrsEscapesHtml(t *testing.T) {
	w := &Website{}
	w.PluginStatistics = &config.PluginStatisticConfig{
		LinkerDomains: []string{`evil.com"><script>alert(1)</script>`},
		CookieDomain:  `.example.com"><img src=x onerror=alert(1)>`,
	}
	// 不经 Normalize（模拟存量脏配置直接进输出路径）也必须转义。
	got := BuildStatLinkerAttrs(w)
	if strings.Contains(got, "<script") || strings.Contains(got, "<img") {
		t.Fatalf("属性值未转义，可闭合属性形成 XSS：%q", got)
	}
	if !strings.Contains(got, "&#34;") {
		t.Fatalf("双引号未转义：%q", got)
	}
	// cookie domain 含非法字符时不得输出（分号/引号注入防线）。
	if strings.Contains(got, "data-cookie-domain") {
		t.Fatalf("非法 cookie domain 不应输出：%q", got)
	}
}

func TestStatisticConfigDropsInjectableDomains(t *testing.T) {
	cfg := &config.PluginStatisticConfig{
		LinkerDomains: []string{"shop.example.com", `evil.com; path=/`, `x.com"><script>`, "shop.example.com"},
		CookieDomain:  `.example.com; Max-Age=99999`,
	}
	cfg.Normalize()
	if len(cfg.LinkerDomains) != 1 || cfg.LinkerDomains[0] != "shop.example.com" {
		t.Fatalf("非法域名应被剔除且保留合法项，实得 %v", cfg.LinkerDomains)
	}
	if cfg.CookieDomain != "" {
		t.Fatalf("非法 cookie domain 应清空，实得 %q", cfg.CookieDomain)
	}
	cfg.CookieDomain = ".example.com"
	cfg.Normalize()
	if cfg.CookieDomain != ".example.com" {
		t.Fatalf("合法 cookie domain 不应被清：%q", cfg.CookieDomain)
	}
	// 政策链接 scheme 白名单：javascript:/data: 必须被清空，http(s)/站内路径保留。
	cfg2 := &config.PluginStatisticConfig{ConsentBannerPolicyUrl: "javascript:alert(1)"}
	cfg2.Normalize()
	if cfg2.ConsentBannerPolicyUrl != "" {
		t.Fatalf("javascript: scheme 应被清空，实得 %q", cfg2.ConsentBannerPolicyUrl)
	}
	cfg2.ConsentBannerPolicyUrl = "data:text/html,<script>alert(1)</script>"
	cfg2.Normalize()
	if cfg2.ConsentBannerPolicyUrl != "" {
		t.Fatalf("data: scheme 应被清空，实得 %q", cfg2.ConsentBannerPolicyUrl)
	}
	cfg2.ConsentBannerPolicyUrl = "https://example.com/privacy"
	cfg2.Normalize()
	if cfg2.ConsentBannerPolicyUrl != "https://example.com/privacy" {
		t.Fatalf("合法 https 链接不应被清：%q", cfg2.ConsentBannerPolicyUrl)
	}
	cfg2.ConsentBannerPolicyUrl = "/privacy.html"
	cfg2.Normalize()
	if cfg2.ConsentBannerPolicyUrl != "/privacy.html" {
		t.Fatalf("站内绝对路径不应被清：%q", cfg2.ConsentBannerPolicyUrl)
	}
	cfg2.ConsentBannerPolicyUrl = "//evil.example/privacy"
	cfg2.Normalize()
	if cfg2.ConsentBannerPolicyUrl != "" {
		t.Fatalf("协议相对地址应被清空，实得 %q", cfg2.ConsentBannerPolicyUrl)
	}
}

// ===== P3 CDN combined 解析：空 head 不 panic =====

func TestParseStatCdnCombinedEmptyHeadNoPanic(t *testing.T) {
	// 行以引号开头（head 为空）——旧实现 strings.Fields(head)[0] 会 panic。
	entries, skipped, _ := ParseStatCdnLog(`"GET /a HTTP/1.1" 200 1 "-" "ua"`, "combined")
	if len(entries) != 0 || skipped != 1 {
		t.Fatalf("空 head 行应计解析失败且不 panic，实得 entries=%d skipped=%d", len(entries), skipped)
	}
	// 正常行仍然解析。
	ok := `1.2.3.4 - - [27/Dec/2026:10:00:00 +0800] "GET /a HTTP/1.1" 200 1 "-" "ua" HIT`
	entries2, skipped2, _ := ParseStatCdnLog(ok, "combined")
	if len(entries2) != 1 || skipped2 != 0 {
		t.Fatalf("正常行应解析 1 条，实得 %d（skipped=%d）", len(entries2), skipped2)
	}
}

// ===== P3 statLinkerHash 与 JS 端 UTF-8 字节口径一致 =====

func TestStatLinkerHashUsesUTF8Bytes(t *testing.T) {
	// Go 端按 UTF-8 字节哈希；JS linkerUtf8Bytes 用 encodeURIComponent 对齐同一字节序列。
	// 这里断言非 ASCII 入参的哈希等于「其 UTF-8 字节逐字节哈希」，即与 JS 契约一致。
	payload := "访客-α"
	h := statLinkerHash("key", payload)
	if len(h) != 8 {
		t.Fatalf("哈希应为 8 位 hex，实得 %q", h)
	}
	// 手工按 UTF-8 字节重算，反向对照 UTF-16 码元口径（JS 旧实现）。
	var manual uint32 = 5381
	s := "key|" + payload
	for i := 0; i < len(s); i++ {
		manual = ((manual << 5) + manual + uint32(s[i])) & 0xffffffff
	}
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 8)
	v := manual
	for i := 7; i >= 0; i-- {
		out[i] = hexdigits[v&0xf]
		v >>= 4
	}
	if h != string(out) {
		t.Fatalf("哈希未按 UTF-8 字节计算：%s != %s", h, out)
	}
}
