package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/request"
)

func TestNormalizeStatURLGroupsByPathAndDropsFragment(t *testing.T) {
	full, path, key := NormalizeStatURL("https://example.com/news//1.html?utm_source=a#section")
	if strings.Contains(full, "#") {
		t.Fatalf("fragment 未去掉: %q", full)
	}
	if path != "/news/1.html" {
		t.Fatalf("path 归一化错误: %q", path)
	}
	if key == "" {
		t.Fatal("url_key 为空")
	}
	// 反向对照：不同 query 的同路径必须落到同一个分组键。
	_, path2, key2 := NormalizeStatURL("https://example.com/news/1.html?utm_source=b")
	if path2 != path || key2 != key {
		t.Fatalf("同路径不同 query 应同组: %q/%q vs %q/%q", path, key, path2, key2)
	}
}

func TestResolveStatAttributionClickIdPriorityAndChannels(t *testing.T) {
	// click ID > UTM > Referer；平台从白名单参数识别。
	attr := ResolveStatAttribution(
		"https://example.com/landing?utm_source=newsletter&utm_medium=email&gclid=G123",
		"https://www.google.com/search?q=cms",
		request.StatCollectEvent{},
		"example.com",
	)
	if attr.Platform != "google" || attr.ClickId != "G123" {
		t.Fatalf("click ID 归因错误: %+v", attr)
	}
	if attr.UtmSource != "newsletter" || attr.UtmMedium != "email" {
		t.Fatalf("UTM 解析错误: %+v", attr)
	}
	if attr.Channel != "campaign" {
		t.Fatalf("带 click ID 应归为 campaign，实得 %q", attr.Channel)
	}
	if attr.ReferrerHost != "google.com" {
		t.Fatalf("来源域名应为 google.com，实得 %q", attr.ReferrerHost)
	}

	cases := []struct {
		name       string
		referrer   string
		wantHost   string
		wantChan   string
		wantSource string
	}{
		{"直接访问", "", "", "direct", ""},
		{"搜索引擎", "https://www.baidu.com/s?wd=x", "baidu.com", "search", ""},
		{"社交", "https://weibo.com/u/1", "weibo.com", "social", ""},
		{"外链", "https://partner.example.org/a", "partner.example.org", "referral", ""},
		{"AI 引荐", "https://chatgpt.com/c/1", "chatgpt.com", "ai", ""},
		{"同站跳转按直接访问", "https://example.com/post/1", "", "direct", ""},
		{"UTM medium social", "", "", "social", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawURL := "https://example.com/a"
			if tc.name == "UTM medium social" {
				rawURL = "https://example.com/a?utm_source=weixin&utm_medium=social"
			}
			got := ResolveStatAttribution(rawURL, tc.referrer, request.StatCollectEvent{}, "example.com")
			if got.ReferrerHost != tc.wantHost {
				t.Errorf("referrer host = %q, want %q", got.ReferrerHost, tc.wantHost)
			}
			if got.Channel != tc.wantChan {
				t.Errorf("channel = %q, want %q", got.Channel, tc.wantChan)
			}
			if tc.wantSource != "" && got.UtmSource != tc.wantSource {
				t.Errorf("utm_source = %q, want %q", got.UtmSource, tc.wantSource)
			}
		})
	}
}

func TestMaskStatIPModes(t *testing.T) {
	if got := MaskStatIP("203.0.113.45", "full"); got != "203.0.113.45" {
		t.Fatalf("full 模式不应改 IP: %q", got)
	}
	if got := MaskStatIP("203.0.113.45", "mask"); got != "203.0.113.0" {
		t.Fatalf("mask 模式 IPv4 末段应为 0: %q", got)
	}
	if got := MaskStatIP("203.0.113.45", "hash_only"); got != "" {
		t.Fatalf("hash_only 不应保留明文 IP: %q", got)
	}
	if got := MaskStatIP("2001:db8:1:2:3:4:5:6", "mask"); !strings.HasSuffix(got, "::") {
		t.Fatalf("mask 模式 IPv6 应按 /64 掩码: %q", got)
	}
}

func TestStatReportRangeDefaultsAndSwaps(t *testing.T) {
	w := &Website{}
	start, end, _, _ := w.StatReportRange("", "", 7)
	if start == 0 || end == 0 || start > end {
		t.Fatalf("默认范围非法: %d-%d", start, end)
	}
	start2, end2, _, _ := w.StatReportRange("2026-01-10", "2026-01-01", 7)
	if start2 != 20260101 || end2 != 20260110 {
		t.Fatalf("范围反序应自动交换，实得 %d-%d", start2, end2)
	}
	if _, ok := ParseStatDayKey("2026-02-30", time.Local); ok {
		t.Fatal("非法日期不应解析成功")
	}
}

const (
	statTestNormalUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	statTestBotUA    = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	statTestSecret   = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func newStatTestWebsite(cfg *config.PluginStatisticConfig) *Website {
	if cfg == nil {
		cfg = &config.PluginStatisticConfig{Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90, BotFilter: true}
	}
	if cfg.SiteSecret == "" {
		cfg.SiteSecret = statTestSecret
	}
	return &Website{
		Id:               7,
		System:           &config.SystemConfig{Timezone: "Asia/Shanghai"},
		PluginStatistics: cfg,
	}
}

func statTestEvent(now time.Time) *request.StatCollectEvent {
	return &request.StatCollectEvent{
		EventId:   "evt-0001",
		EventName: "pageview",
		Url:       "https://example.com/news/1.html",
		EventAt:   now.Unix(),
	}
}

func statTestInput(now time.Time) StatEventInput {
	return StatEventInput{
		Ip:        "203.0.113.45",
		UserAgent: statTestNormalUA,
		SiteHost:  "example.com",
		Now:       now,
	}
}

func TestBuildStatEventBotFilter(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	botCfg := &config.PluginStatisticConfig{Open: true, IpMode: config.StatisticIpModeFull, BotFilter: true}
	in := statTestInput(now)
	in.UserAgent = statTestBotUA

	if got := newStatTestWebsite(botCfg).BuildStatEvent(statTestEvent(now), in); got != nil {
		t.Fatalf("BotFilter=true 时蜘蛛 UA 应被丢弃，实得 %+v", got)
	}
	// 反向对照：关闭 BotFilter 后同一 UA 必须入库，证明不是 UA 本身导致丢弃。
	keepCfg := &config.PluginStatisticConfig{Open: true, IpMode: config.StatisticIpModeFull, BotFilter: false}
	if got := newStatTestWebsite(keepCfg).BuildStatEvent(statTestEvent(now), in); got == nil {
		t.Fatal("BotFilter=false 时蜘蛛 UA 不应被丢弃")
	}
	// 反向对照：开启过滤时正常 UA 仍应入库。
	in.UserAgent = statTestNormalUA
	if got := newStatTestWebsite(botCfg).BuildStatEvent(statTestEvent(now), in); got == nil {
		t.Fatal("BotFilter=true 时正常 UA 不应被丢弃")
	}
}

func TestBuildStatEventRequiresEventID(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	w := newStatTestWebsite(nil)
	for _, id := range []string{"", "   "} {
		ev := statTestEvent(now)
		ev.EventId = id
		if got := w.BuildStatEvent(ev, statTestInput(now)); got != nil {
			t.Fatalf("空 event_id 应被丢弃: %q -> %+v", id, got)
		}
	}
	if got := w.BuildStatEvent(statTestEvent(now), statTestInput(now)); got == nil {
		t.Fatal("合法 event_id 不应被丢弃")
	}
}

func TestBuildStatEventClockSkew(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	w := newStatTestWebsite(nil)
	cases := []struct {
		name string
		at   int64
		keep bool
	}{
		{"超前 4 分钟保留", now.Add(4 * time.Minute).Unix(), true},
		{"超前 6 分钟丢弃", now.Add(6 * time.Minute).Unix(), false},
		{"落后 23 小时保留", now.Add(-23 * time.Hour).Unix(), true},
		{"落后 25 小时丢弃", now.Add(-25 * time.Hour).Unix(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := statTestEvent(now)
			ev.EventAt = tc.at
			got := w.BuildStatEvent(ev, statTestInput(now))
			if (got != nil) != tc.keep {
				t.Fatalf("event_at=%d keep=%v want %v", tc.at, got != nil, tc.keep)
			}
		})
	}
}

func TestBuildStatEventNormalizesMillisecondEventAt(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	w := newStatTestWebsite(nil)

	ev := statTestEvent(now)
	ev.EventAt = now.UnixMilli()
	got := w.BuildStatEvent(ev, statTestInput(now))
	if got == nil {
		t.Fatal("毫秒时间戳应归一化后保留")
	}
	if got.EventAt != now.Unix() {
		t.Fatalf("EventAt=%d want %d", got.EventAt, now.Unix())
	}
	// 反向对照：秒级时间戳保持不变。
	ev2 := statTestEvent(now)
	got2 := w.BuildStatEvent(ev2, statTestInput(now))
	if got2 == nil || got2.EventAt != now.Unix() {
		t.Fatalf("秒级时间戳不应被改写: %+v", got2)
	}
}

func TestBuildStatEventIPModes(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	const ip = "203.0.113.45"
	cases := []struct {
		mode   string
		wantIP string
	}{
		{config.StatisticIpModeFull, ip},
		{config.StatisticIpModeMask, "203.0.113.0"},
		{config.StatisticIpModeHashOnly, ""},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			w := newStatTestWebsite(&config.PluginStatisticConfig{Open: true, IpMode: tc.mode, RetentionDays: 90})
			in := statTestInput(now)
			in.Ip = ip
			got := w.BuildStatEvent(statTestEvent(now), in)
			if got == nil {
				t.Fatalf("%s 模式事件不应被丢弃", tc.mode)
			}
			if got.Ip != tc.wantIP {
				t.Fatalf("ip=%q want %q", got.Ip, tc.wantIP)
			}
			if got.IpHash == "" || got.IpHash == ip {
				t.Fatalf("ip_hash 应为哈希而非空/明文: %q", got.IpHash)
			}
		})
	}
	w := newStatTestWebsite(nil)
	in2 := statTestInput(now)
	in2.Ip = "198.51.100.9"
	a := w.BuildStatEvent(statTestEvent(now), statTestInput(now))
	b := w.BuildStatEvent(statTestEvent(now), in2)
	if a == nil || b == nil || a.IpHash == b.IpHash {
		t.Fatal("不同 IP 的 ip_hash 应不同")
	}
}

func TestBuildStatEventAttributionPrecedence(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	w := newStatTestWebsite(nil)

	ev := statTestEvent(now)
	ev.Url = "https://example.com/landing?utm_source=urlsrc&utm_medium=email&fbclid=FB1"
	ev.UtmSource = "explicitsrc"
	ev.UtmCampaign = "explicitcamp"
	ev.ClickId = "EXPLICIT"
	ev.Platform = "manual"
	ev.Referrer = "https://www.google.com/search?q=anqi"
	got := w.BuildStatEvent(ev, statTestInput(now))
	if got == nil {
		t.Fatal("合法归因事件不应被丢弃")
	}
	if got.UtmSource != "urlsrc" {
		t.Fatalf("URL 的 utm_source 应优先于显式字段: %q", got.UtmSource)
	}
	if got.UtmMedium != "email" {
		t.Fatalf("URL 的 utm_medium 解析错误: %q", got.UtmMedium)
	}
	if got.UtmCampaign != "explicitcamp" {
		t.Fatalf("URL 无 utm_campaign 时应回退显式字段: %q", got.UtmCampaign)
	}
	if got.Platform != "meta" || got.ClickId != "FB1" {
		t.Fatalf("URL click ID 应优先于显式 click_id: platform=%q click=%q", got.Platform, got.ClickId)
	}
	if got.Channel != "campaign" {
		t.Fatalf("带 click ID 应归为 campaign: %q", got.Channel)
	}
	if got.ReferrerHost != "google.com" {
		t.Fatalf("referrer host=%q want google.com", got.ReferrerHost)
	}

	// URL 无参数时回退显式 UTM；channel 由 UTM medium 决定。
	ev2 := statTestEvent(now)
	ev2.Url = "https://example.com/landing"
	ev2.UtmSource = "newsletter"
	ev2.UtmMedium = "email"
	ev2.Referrer = "https://www.google.com/search?q=x"
	got2 := w.BuildStatEvent(ev2, statTestInput(now))
	if got2 == nil || got2.UtmSource != "newsletter" || got2.UtmMedium != "email" || got2.Channel != "email" {
		t.Fatalf("显式 UTM 回退归因错误: %+v", got2)
	}

	// 同站 referrer 不保留且按 direct 计。
	ev3 := statTestEvent(now)
	ev3.Referrer = "https://example.com/other"
	got3 := w.BuildStatEvent(ev3, statTestInput(now))
	if got3 == nil || got3.Referrer != "" || got3.Channel != "direct" {
		t.Fatalf("同站 referrer 应按 direct: %+v", got3)
	}
}

func TestBuildStatEventEventNameNormalization(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	w := newStatTestWebsite(nil)
	longName := strings.Repeat("a", 45)
	cases := []struct {
		in   string
		want string
		keep bool
	}{
		{"PageView", "pageview", true},
		{" Custom_Event-1 ", "custom_event-1", true},
		{"", "", false},
		{"   ", "", false},
		{"bad name", "", false},
		{"bad/name", "", false},
		{"中文事件", "", false},
		{longName, strings.Repeat("a", 40), true},
	}
	for _, tc := range cases {
		ev := statTestEvent(now)
		ev.EventName = tc.in
		got := w.BuildStatEvent(ev, statTestInput(now))
		if (got != nil) != tc.keep {
			t.Fatalf("event_name=%q keep=%v want %v", tc.in, got != nil, tc.keep)
		}
		if tc.keep && got.EventName != tc.want {
			t.Fatalf("event_name=%q normalized=%q want %q", tc.in, got.EventName, tc.want)
		}
	}
}

func TestStatisticConfigDefaultsAndNormalize(t *testing.T) {
	w := &Website{}
	if got := w.GetStatisticSetting().IpMode; got != config.StatisticIpModeMask {
		t.Fatalf("GetStatisticSetting 默认 ip_mode=%q want mask", got)
	}
	w.LoadStatisticSetting("")
	if w.PluginStatistics == nil || w.PluginStatistics.IpMode != config.StatisticIpModeMask {
		t.Fatalf("LoadStatisticSetting 默认 ip_mode=%q want mask", w.PluginStatistics.IpMode)
	}
	if w.PluginStatistics.ConsentBanner || w.PluginStatistics.ConsentBannerText != "" {
		t.Fatalf("同意横幅默认应关闭且文案为空: %+v", w.PluginStatistics)
	}

	for _, mode := range []string{"", "bogus", "FULL"} {
		c := &config.PluginStatisticConfig{IpMode: mode}
		c.Normalize()
		if c.IpMode != config.StatisticIpModeMask {
			t.Fatalf("Normalize ip_mode=%q -> %q want mask", mode, c.IpMode)
		}
	}
	c := &config.PluginStatisticConfig{
		IpMode:            config.StatisticIpModeFull,
		RetentionDays:     999,
		ConsentBannerText: "  " + strings.Repeat("长", 260) + "  ",
	}
	c.Normalize()
	if c.IpMode != config.StatisticIpModeFull {
		t.Fatalf("合法 ip_mode 不应被改写: %q", c.IpMode)
	}
	if c.RetentionDays != 365 {
		t.Fatalf("retention_days 上限应为 365，实得 %d", c.RetentionDays)
	}
	if got := len([]rune(c.ConsentBannerText)); got != 200 {
		t.Fatalf("横幅文案应截断到 200 字符，实得 %d", got)
	}
	if strings.TrimSpace(c.ConsentBannerText) != c.ConsentBannerText {
		t.Fatal("横幅文案应去首尾空白")
	}
	c2 := &config.PluginStatisticConfig{}
	c2.Normalize()
	if c2.RetentionDays != 90 {
		t.Fatalf("retention_days 默认应为 90，实得 %d", c2.RetentionDays)
	}
}

func TestEnsureStatisticSecretGeneratesStableKey(t *testing.T) {
	w := &Website{Id: 99, System: &config.SystemConfig{Timezone: "UTC"}}
	secret := w.EnsureStatisticSecret()
	if len(secret) != 64 {
		t.Fatalf("site secret 应为 hex 64 字符，实得 %d", len(secret))
	}
	if _, err := hex.DecodeString(secret); err != nil {
		t.Fatalf("site secret 不是合法 hex: %v", err)
	}
	if got := w.EnsureStatisticSecret(); got != secret {
		t.Fatalf("二次调用应返回同一密钥: %q vs %q", got, secret)
	}
	if w.PluginStatistics == nil || w.PluginStatistics.SiteSecret != secret {
		t.Fatalf("新密钥应写回站点配置: %+v", w.PluginStatistics)
	}

	// 已有密钥保持不变。
	w2 := &Website{Id: 100, PluginStatistics: &config.PluginStatisticConfig{SiteSecret: statTestSecret}}
	if got := w2.EnsureStatisticSecret(); got != statTestSecret {
		t.Fatalf("已有密钥不应被改写: %q", got)
	}

	// 并发同站点只生成一个密钥。
	w3 := &Website{Id: 101}
	var wg sync.WaitGroup
	results := make([]string, 8)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = w3.EnsureStatisticSecret()
		}(i)
	}
	wg.Wait()
	for i, r := range results {
		if r != results[0] || len(r) != 64 {
			t.Fatalf("并发生成密钥不一致: [%d]=%q vs [0]=%q", i, r, results[0])
		}
	}
}

func TestStatHMACSecretChangesIPHashAndVisitorHash(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	in := statTestInput(now)

	wA := newStatTestWebsite(&config.PluginStatisticConfig{
		Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90, SiteSecret: statTestSecret,
	})
	gotA := wA.BuildStatEvent(statTestEvent(now), in)
	if gotA == nil {
		t.Fatal("合法事件不应被丢弃")
	}
	if gotA.Ip != "203.0.113.0" {
		t.Fatalf("mask 模式 ip=%q want 203.0.113.0", gotA.Ip)
	}
	wantHash := statHMAC(statTestSecret, in.Ip)
	if gotA.IpHash != wantHash {
		t.Fatalf("ip_hash=%q want HMAC(secret, ip)=%q", gotA.IpHash, wantHash)
	}
	// 反向对照：绝不能是无盐 sha256(ip)（IPv4 可枚举）。
	bare := sha256.Sum256([]byte(in.Ip))
	bareHex := hex.EncodeToString(bare[:])
	if gotA.IpHash == bareHex || gotA.IpHash == statHash(in.Ip) {
		t.Fatalf("ip_hash 不能是无盐哈希: %q", gotA.IpHash)
	}
	// 同 secret 稳定。
	gotA2 := wA.BuildStatEvent(statTestEvent(now), in)
	if gotA2 == nil || gotA2.IpHash != gotA.IpHash {
		t.Fatalf("同 secret 的 ip_hash 应稳定: %q vs %q", gotA.IpHash, gotA2.IpHash)
	}

	// 不同 secret 的 ip_hash 必须不同（同 IP 同站点）。
	const otherSecret = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"
	wB := newStatTestWebsite(&config.PluginStatisticConfig{
		Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90, SiteSecret: otherSecret,
	})
	gotB := wB.BuildStatEvent(statTestEvent(now), in)
	if gotB == nil || gotB.IpHash == gotA.IpHash {
		t.Fatalf("不同 secret 的 ip_hash 应不同: %q vs %q", gotA.IpHash, gotB.IpHash)
	}
	if gotB.IpHash != statHMAC(otherSecret, in.Ip) {
		t.Fatalf("ip_hash 未使用站点密钥: %q", gotB.IpHash)
	}

	// 无 Cookie visitor_hash 同样由 secret 决定。
	statCookieFreeSessions.clear()
	t.Cleanup(statCookieFreeSessions.clear)
	buildCookieFree := func(secret string) *modelStatEventView {
		w := newStatTestWebsite(&config.PluginStatisticConfig{
			Open: true, RequireCookieConsent: true, IpMode: config.StatisticIpModeFull, RetentionDays: 90, SiteSecret: secret,
		})
		ev := statTestEvent(now)
		ev.ConsentState = ""
		ev.VisitorHash = "client-h"
		got := w.BuildStatEvent(ev, in)
		if got == nil {
			t.Fatal("cookie_free 事件不应被丢弃")
		}
		return &modelStatEventView{VisitorHash: got.VisitorHash, SessionId: got.SessionId, ConsentState: got.ConsentState}
	}
	dayKey := StatDayKey(now, wA.statLocation())
	vA := buildCookieFree(statTestSecret)
	vB := buildCookieFree(otherSecret)
	wantVisitorA := statVisitorHash(statTestSecret, 7, in.Ip, in.UserAgent, dayKey)
	if vA.VisitorHash != wantVisitorA {
		t.Fatalf("visitor_hash=%q want HMAC(secret, site|ip|ua|day)=%q", vA.VisitorHash, wantVisitorA)
	}
	if vA.VisitorHash == vB.VisitorHash {
		t.Fatalf("不同 secret 的 visitor_hash 应不同: %q", vA.VisitorHash)
	}
	if vA.ConsentState != "cookie_free" {
		t.Fatalf("consent_state=%q want cookie_free", vA.ConsentState)
	}
}

type modelStatEventView struct {
	VisitorHash  string
	SessionId    string
	ConsentState string
}

func TestBuildStatEventConsentFailClosed(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	const ip = "203.0.113.45"
	ua := statTestNormalUA
	dayKey := StatDayKey(now, newStatTestWebsite(nil).statLocation())
	derived := statVisitorHash(statTestSecret, 7, ip, ua, dayKey)
	statCookieFreeSessions.clear()
	t.Cleanup(statCookieFreeSessions.clear)

	t.Run("require consent drops all non granted even with cookie consent", func(t *testing.T) {
		w := newStatTestWebsite(&config.PluginStatisticConfig{
			Open: true, RequireConsent: true, RequireCookieConsent: true, IpMode: config.StatisticIpModeFull,
		})
		for _, state := range []string{"", "   ", "bogus", "denied", "cookie_free"} {
			ev := statTestEvent(now)
			ev.ConsentState = state
			ev.VisitorId = "client-v"
			ev.SessionId = "client-s"
			if got := w.BuildStatEvent(ev, statTestInput(now)); got != nil {
				t.Fatalf("RequireConsent=true 时 consent_state=%q 必须丢弃，实得 %+v", state, got)
			}
		}
	})

	t.Run("require consent granted keeps client identifiers", func(t *testing.T) {
		w := newStatTestWebsite(&config.PluginStatisticConfig{
			Open: true, RequireConsent: true, IpMode: config.StatisticIpModeFull,
		})
		ev := statTestEvent(now)
		ev.ConsentState = "granted"
		ev.VisitorId = "client-v"
		ev.SessionId = "client-s"
		ev.VisitorHash = "client-h"
		got := w.BuildStatEvent(ev, statTestInput(now))
		if got == nil {
			t.Fatal("granted 事件不应被丢弃")
		}
		if got.ConsentState != "granted" {
			t.Fatalf("consent_state=%q want granted", got.ConsentState)
		}
		if got.VisitorId != "client-v" || got.SessionId != "client-s" || got.VisitorHash != "client-h" {
			t.Fatalf("granted 应保留客户端标识: visitor=%q session=%q hash=%q", got.VisitorId, got.SessionId, got.VisitorHash)
		}
	})

	t.Run("default mode normalizes to granted", func(t *testing.T) {
		w := newStatTestWebsite(&config.PluginStatisticConfig{Open: true, IpMode: config.StatisticIpModeFull})
		for _, state := range []string{"", "   ", "denied", "cookie_free", "bogus"} {
			ev := statTestEvent(now)
			ev.ConsentState = state
			ev.VisitorId = "client-v"
			ev.SessionId = "client-s"
			got := w.BuildStatEvent(ev, statTestInput(now))
			if got == nil {
				t.Fatalf("默认模式 consent_state=%q 不应被丢弃", state)
			}
			if got.ConsentState != "granted" {
				t.Fatalf("默认模式 consent_state=%q 应归一化为 granted，实得 %q", state, got.ConsentState)
			}
			if got.VisitorId != "client-v" || got.SessionId != "client-s" {
				t.Fatalf("默认模式应保留客户端标识: visitor=%q session=%q", got.VisitorId, got.SessionId)
			}
		}
	})

	t.Run("cookie consent only: non granted falls back to cookie_free", func(t *testing.T) {
		w := newStatTestWebsite(&config.PluginStatisticConfig{
			Open: true, RequireCookieConsent: true, IpMode: config.StatisticIpModeFull,
		})
		for _, state := range []string{"", "   ", "denied", "cookie_free", "bogus"} {
			ev := statTestEvent(now)
			ev.ConsentState = state
			ev.VisitorId = "client-v"
			ev.SessionId = "client-s"
			ev.VisitorHash = "client-h"
			got := w.BuildStatEvent(ev, statTestInput(now))
			if got == nil {
				t.Fatalf("RequireCookieConsent 模式 consent_state=%q 应按 cookie_free 保留", state)
			}
			if got.ConsentState != "cookie_free" {
				t.Fatalf("consent_state=%q 应归一化为 cookie_free，实得 %q", state, got.ConsentState)
			}
			if got.VisitorId != "" {
				t.Fatalf("cookie_free 不得保留客户端 visitor_id: %q", got.VisitorId)
			}
			if got.VisitorHash != derived {
				t.Fatalf("VisitorHash=%q want 加盐派生哈希 %q", got.VisitorHash, derived)
			}
			if got.SessionId == "" || got.SessionId == "client-s" || got.SessionId == "client-h" {
				t.Fatalf("cookie_free 会话必须由服务端推导: %q", got.SessionId)
			}
		}
		// granted 入站保持 Cookie 模式。
		ev := statTestEvent(now)
		ev.ConsentState = "granted"
		ev.VisitorId = "client-v"
		ev.SessionId = "client-s"
		got := w.BuildStatEvent(ev, statTestInput(now))
		if got == nil || got.ConsentState != "granted" || got.VisitorId != "client-v" || got.SessionId != "client-s" {
			t.Fatalf("granted 入站应保持 Cookie 模式: %+v", got)
		}
	})

	t.Run("cookie_free session reused within 30min window", func(t *testing.T) {
		statCookieFreeSessions.clear()
		w := newStatTestWebsite(&config.PluginStatisticConfig{
			Open: true, RequireCookieConsent: true, IpMode: config.StatisticIpModeFull,
		})
		build := func(at time.Time, id string) string {
			ev := statTestEvent(at)
			ev.EventId = id
			ev.ConsentState = ""
			got := w.BuildStatEvent(ev, statStatInputAt(at))
			if got == nil {
				t.Fatalf("事件 %s 不应被丢弃", id)
			}
			return got.SessionId
		}
		s1 := build(now, "cf-1")
		s2 := build(now.Add(10*time.Minute), "cf-2")
		if s1 == "" || s1 != s2 {
			t.Fatalf("30 分钟窗口内应复用同一会话: %q vs %q", s1, s2)
		}
		s3 := build(now.Add(45*time.Minute), "cf-3")
		if s3 == "" || s3 == s1 {
			t.Fatalf("超过 30 分钟窗口应生成新会话: %q vs %q", s1, s3)
		}
	})
}

func statStatInputAt(at time.Time) StatEventInput {
	in := statTestInput(at)
	in.Now = at
	return in
}

func TestBuildStatEventUserIdAndPageLeaveDuration(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	w := newStatTestWebsite(nil)

	in := statTestInput(now)
	in.UserId = 42
	ev := statTestEvent(now)
	ev.EventName = "pageleave"
	ev.Duration = 1234
	got := w.BuildStatEvent(ev, in)
	if got == nil {
		t.Fatal("pageleave 事件不应被丢弃")
	}
	if got.UserId != 42 {
		t.Fatalf("UserId=%d want 42", got.UserId)
	}
	if got.ExtraJson != `{"duration_ms":1234}` {
		t.Fatalf("pageleave duration 应写入 extra_json: %q", got.ExtraJson)
	}

	// 已有 extra 时不覆盖。
	ev2 := statTestEvent(now)
	ev2.EventName = "pageleave"
	ev2.Duration = 500
	ev2.Extra = map[string]interface{}{"k": "v"}
	got2 := w.BuildStatEvent(ev2, in)
	if got2 == nil || got2.ExtraJson != `{"k":"v"}` {
		t.Fatalf("已有 extra 不应被 duration 覆盖: %+v", got2)
	}

	// 非 pageleave 事件不写 duration_ms。
	ev3 := statTestEvent(now)
	ev3.Duration = 500
	got3 := w.BuildStatEvent(ev3, in)
	if got3 == nil || got3.ExtraJson != "" {
		t.Fatalf("pageview 不应写 duration_ms: %+v", got3)
	}

	// 未登录取值 0。
	in.UserId = 0
	got4 := w.BuildStatEvent(statTestEvent(now), in)
	if got4 == nil || got4.UserId != 0 {
		t.Fatalf("UserId 默认应为 0: %+v", got4)
	}
}

// 同意记录账本只认「开启同意门控时客户端显式声明的 granted/denied」：
// 默认模式（未要求同意）的归一化 granted 不得写账本（反向对照：去掉门控条件会变红）。
func TestStatExplicitConsentForLedgerOnlyWhenConsentGated(t *testing.T) {
	if got := statExplicitConsentForLedger(nil, "granted"); got != "" {
		t.Fatalf("nil 配置不应入账，得到 %q", got)
	}
	defaultCfg := &config.PluginStatisticConfig{Open: true}
	if got := statExplicitConsentForLedger(defaultCfg, "granted"); got != "" {
		t.Fatalf("默认模式 granted 不是同意证据，得到 %q", got)
	}
	if got := statExplicitConsentForLedger(defaultCfg, "denied"); got != "" {
		t.Fatalf("默认模式 denied 不应写同意账本，得到 %q", got)
	}
	gated := &config.PluginStatisticConfig{Open: true, RequireConsent: true}
	if got := statExplicitConsentForLedger(gated, "granted"); got != "granted" {
		t.Fatalf("require_consent + granted 应入账，得到 %q", got)
	}
	if got := statExplicitConsentForLedger(gated, "denied"); got != "denied" {
		t.Fatalf("require_consent + denied 应入账，得到 %q", got)
	}
	if got := statExplicitConsentForLedger(gated, "cookie_free"); got != "" {
		t.Fatalf("cookie_free 不是显式同意声明，得到 %q", got)
	}
	if got := statExplicitConsentForLedger(gated, ""); got != "" {
		t.Fatalf("空值不是显式同意声明，得到 %q", got)
	}
	cookieCfg := &config.PluginStatisticConfig{Open: true, RequireCookieConsent: true}
	if got := statExplicitConsentForLedger(cookieCfg, "denied"); got != "denied" {
		t.Fatalf("require_cookie_consent + denied 应入账，得到 %q", got)
	}
	if got := statExplicitConsentForLedger(cookieCfg, "cookie_free"); got != "" {
		t.Fatalf("cookie_free 不应入账，得到 %q", got)
	}
}
