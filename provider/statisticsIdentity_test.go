package provider

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// statIdentityBrokenDB 返回一个指向已关闭本地端口的 *gorm.DB：
// 任何查询（含 Migrator().HasTable）都会快速连接失败，用来模拟「表不存在 / DB 不可用」
// 的安全降级路径，不依赖本机真实 MySQL。
func statIdentityBrokenDB(t *testing.T) *gorm.DB {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen 127.0.0.1:0: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	dsn := fmt.Sprintf("unused:unused@tcp(%s)/unused", addr)
	db, err := gorm.Open(mysql.New(mysql.Config{DSN: dsn, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatalf("open unused mysql dialector: %v", err)
	}
	return db
}

func statIdentityTestWebsite(cfg *config.PluginStatisticConfig) *Website {
	if cfg == nil {
		cfg = &config.PluginStatisticConfig{Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90}
	}
	if cfg.SiteSecret == "" {
		cfg.SiteSecret = statTestSecret
	}
	return &Website{
		Id:               9,
		System:           &config.SystemConfig{BaseUrl: "https://example.com", Timezone: "Asia/Shanghai"},
		PluginStatistics: cfg,
	}
}

func TestStatIdentityUtmJSON(t *testing.T) {
	if got := statIdentityUtmJSON("", "", "", "", ""); got != "" {
		t.Fatalf("全空 UTM 应返回空串，实得 %q", got)
	}
	got := statIdentityUtmJSON("google", "cpc", "spring", "banner1", "cms")
	var m map[string]string
	if err := json.Unmarshal([]byte(got), &m); err != nil {
		t.Fatalf("utm_json 不是合法 JSON: %q (%v)", got, err)
	}
	want := map[string]string{
		"utm_source":   "google",
		"utm_medium":   "cpc",
		"utm_campaign": "spring",
		"utm_content":  "banner1",
		"utm_term":     "cms",
	}
	if len(m) != len(want) {
		t.Fatalf("utm_json 应固定包含 5 个键，实得 %v", m)
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("utm_json[%s] = %q, want %q", k, m[k], v)
		}
	}
	// 只有一个 UTM 非空时，其余键仍以空串出现（结构稳定，便于下游解析）。
	partial := statIdentityUtmJSON("newsletter", "", "", "", "")
	if err := json.Unmarshal([]byte(partial), &m); err != nil {
		t.Fatalf("partial utm_json 非法: %q", partial)
	}
	if m["utm_source"] != "newsletter" || m["utm_medium"] != "" {
		t.Fatalf("partial utm_json 内容错误: %v", m)
	}
}

func TestStatVisitorScopeValidation(t *testing.T) {
	w := &Website{}

	// 空输入必须报错（反向对照：去掉「至少一个标识」校验时这里会返回 nil err 而变红）。
	if _, _, _, err := w.statVisitorScope(request.StatVisitorRequest{}); err == nil {
		t.Fatal("空标识请求应返回错误")
	}
	if _, _, _, err := w.statVisitorScope(request.StatVisitorRequest{VisitorId: "   ", Phone: "  "}); err == nil {
		t.Fatal("全空白标识请求应返回错误")
	}

	// trim 与多标识返回（无 DB 也可用）。
	vids, hashes, sids, err := w.statVisitorScope(request.StatVisitorRequest{
		VisitorId:   "  v-1 ",
		VisitorHash: " h-1",
		SessionId:   "s-1 ",
	})
	if err != nil {
		t.Fatalf("有效标识不应报错: %v", err)
	}
	if len(vids) != 1 || vids[0] != "v-1" {
		t.Fatalf("visitorIds 未 trim: %v", vids)
	}
	if len(hashes) != 1 || hashes[0] != "h-1" {
		t.Fatalf("visitorHashes 未 trim: %v", hashes)
	}
	if len(sids) != 1 || sids[0] != "s-1" {
		t.Fatalf("sessionIds 未 trim: %v", sids)
	}

	// 只有 phone 且无 DB：无法反查到任何访问标识 → 报错（不是 panic）。
	if _, _, _, err := w.statVisitorScope(request.StatVisitorRequest{Phone: "13800000000"}); err == nil {
		t.Fatal("仅 phone 且无 DB 无法解析出 scope 应报错")
	}
	// phone + 显式标识：显式标识保留，不因无 DB 失败。
	vids, _, _, err = w.statVisitorScope(request.StatVisitorRequest{VisitorId: " v-2 ", Phone: "13800000000"})
	if err != nil || len(vids) != 1 || vids[0] != "v-2" {
		t.Fatalf("phone+visitor_id 应保留显式标识: %v err=%v", vids, err)
	}

	// 表不存在（DB 查询失败）时 phone 解析安全降级为报错，不 panic。
	broken := &Website{DB: statIdentityBrokenDB(t)}
	if _, _, _, err := broken.statVisitorScope(request.StatVisitorRequest{Phone: "13800000000"}); err == nil {
		t.Fatal("无表时仅 phone 应报错而不是返回空 scope")
	}

	// 去重 + trim（反向对照：把 statAppendUnique 的去重去掉后 len 会变成 3，测试变红）。
	deduped := statAppendUnique([]string{"a"}, " a ", "b", "", "  ", "b", "c")
	if len(deduped) != 3 || deduped[0] != "a" || deduped[1] != "b" || deduped[2] != "c" {
		t.Fatalf("statAppendUnique 去重/trim 错误: %v", deduped)
	}
}

func TestStatIdentityBuildServerEvent(t *testing.T) {
	ua := statTestNormalUA
	now := time.Date(2026, 12, 27, 10, 30, 0, 0, time.UTC)
	w := statIdentityTestWebsite(nil)
	identity := statIdentityResolved{
		VisitorId:    "vis-1",
		VisitorHash:  "vhash-1",
		SessionId:    "sess-1",
		PageId:       12,
		Platform:     "google",
		ClickId:      "G123",
		LandingUrl:   "https://example.com/landing?utm_source=google&gclid=G123",
		Referrer:     "https://www.google.com/search?q=cms",
		ReferrerHost: "google.com",
		Channel:      "campaign",
		UtmSource:    "google",
		UtmMedium:    "cpc",
		UtmCampaign:  "spring",
		UtmContent:   "banner",
		UtmTerm:      "cms",
		ConsentState: "cookie_free",
	}
	rec := buildStatServerEvent(w, statServerEventInput{
		EventName: "generate_lead",
		PageType:  "guestbook",
		UserId:    7,
		Ip:        "203.0.113.45",
		UserAgent: ua,
		SiteHost:  "example.com",
		Now:       now,
		Identity:  identity,
	})
	if rec == nil {
		t.Fatal("buildStatServerEvent 不应返回 nil")
	}
	if !strings.HasPrefix(rec.EventId, "srv-") || len(rec.EventId) > 64 {
		t.Fatalf("event_id 格式错误: %q", rec.EventId)
	}
	if rec.EventName != "generate_lead" || rec.PageType != "guestbook" || rec.PageId != 12 || rec.UserId != 7 {
		t.Fatalf("基本字段错误: %+v", rec)
	}
	if rec.EventValue != "" {
		t.Fatalf("generate_lead event_value 应为空，实得 %q", rec.EventValue)
	}
	if rec.Url != identity.LandingUrl {
		t.Fatalf("URL 应取落地页，实得 %q", rec.Url)
	}
	full, urlPath, urlKey := NormalizeStatURL(identity.LandingUrl)
	if rec.Url != full || rec.UrlPath != urlPath || rec.UrlKey != urlKey {
		t.Fatalf("URL 归一化不一致: %+v vs %s/%s/%s", rec, full, urlPath, urlKey)
	}
	if rec.VisitorId != "vis-1" || rec.VisitorHash != "vhash-1" || rec.SessionId != "sess-1" {
		t.Fatalf("访客标识错误: %+v", rec)
	}
	if rec.Platform != "google" || rec.ClickId != "G123" || rec.Channel != "campaign" {
		t.Fatalf("归因字段错误: %+v", rec)
	}
	if rec.Referrer != identity.Referrer || rec.ReferrerHost != "google.com" {
		t.Fatalf("来源字段错误: %+v", rec)
	}
	if rec.UtmSource != "google" || rec.UtmMedium != "cpc" || rec.UtmCampaign != "spring" || rec.UtmContent != "banner" || rec.UtmTerm != "cms" {
		t.Fatalf("UTM 字段错误: %+v", rec)
	}
	// IP 默认掩码 + 加盐哈希（先哈希再掩码）。
	if rec.Ip != "203.0.113.0" {
		t.Fatalf("IP 应掩码为 203.0.113.0，实得 %q", rec.Ip)
	}
	wantHash := statHMAC(w.PluginStatistics.SiteSecret, "203.0.113.45")
	if rec.IpHash != wantHash || len(rec.IpHash) != 64 {
		t.Fatalf("IpHash 应为加盐 HMAC，实得 %q want %q", rec.IpHash, wantHash)
	}
	if rec.UaHash != statMD5(ua) {
		t.Fatalf("UaHash 错误: %q", rec.UaHash)
	}
	if rec.Browser != "Chrome" || rec.Os != "macOS" || rec.Device == "" {
		t.Fatalf("设备解析错误: device=%q browser=%q os=%q", rec.Device, rec.Browser, rec.Os)
	}
	// 默认站点不要求同意（require_consent=false / require_cookie_consent=false）：
	// 服务端事件与 BuildStatEvent 一致归一化为 granted（§4.3），不再原样透传 cookie_free。
	if rec.ConsentState != "granted" {
		t.Fatalf("默认模式 consent_state 应归一化为 granted，实得 %q", rec.ConsentState)
	}
	if rec.EventAt != now.Unix() || rec.CreatedTime != now.Unix() {
		t.Fatalf("事件时间错误: event_at=%d created=%d", rec.EventAt, rec.CreatedTime)
	}
	if rec.DayKey != StatDayKey(now, w.statLocation()) {
		t.Fatalf("DayKey 错误: %d want %d", rec.DayKey, StatDayKey(now, w.statLocation()))
	}

	// order_submit：金额作为 event_value，page_type=order，ConsentState 空则默认 granted。
	orderRec := buildStatServerEvent(w, statServerEventInput{
		EventName:  "order_submit",
		EventValue: "19900",
		PageType:   "order",
		UserId:     3,
		Ip:         "198.51.100.9",
		UserAgent:  ua,
		Now:        now,
		Identity:   statIdentityResolved{LandingUrl: "https://example.com/product/1", SessionId: "s2"},
	})
	if orderRec == nil {
		t.Fatal("order_submit 不应为 nil")
	}
	if orderRec.EventName != "order_submit" || orderRec.EventValue != "19900" || orderRec.PageType != "order" {
		t.Fatalf("order_submit 字段错误: %+v", orderRec)
	}
	if orderRec.ConsentState != "granted" {
		t.Fatalf("空 consent 应回落 granted，实得 %q", orderRec.ConsentState)
	}

	// URL 兜底：LandingUrl 空 → System.BaseUrl + "/"；System 空 → https://<SiteHost>/。
	fallback := statIdentityTestWebsite(nil)
	rec = buildStatServerEvent(fallback, statServerEventInput{
		EventName: "order_submit",
		Now:       now,
		Identity:  statIdentityResolved{},
	})
	if rec == nil || rec.Url != "https://example.com/" || rec.UrlPath != "/" {
		t.Fatalf("BaseUrl 兜底错误: %+v", rec)
	}
	noBase := statIdentityTestWebsite(nil)
	noBase.System.BaseUrl = ""
	rec = buildStatServerEvent(noBase, statServerEventInput{
		EventName: "generate_lead",
		SiteHost:  "shop.example.com",
		Now:       now,
	})
	if rec == nil || rec.Url != "https://shop.example.com/" {
		t.Fatalf("SiteHost 兜底错误: %+v", rec)
	}
	noSystem := statIdentityTestWebsite(nil)
	noSystem.System = nil
	rec = buildStatServerEvent(noSystem, statServerEventInput{
		EventName: "generate_lead",
		SiteHost:  "shop.example.com",
		Now:       now,
	})
	if rec == nil || rec.Url != "https://shop.example.com/" {
		t.Fatalf("无 System 时 SiteHost 兜底错误: %+v", rec)
	}
	if got := buildStatServerEvent(noSystem, statServerEventInput{EventName: "generate_lead", Now: now}); got != nil {
		t.Fatalf("无任何 URL 来源时应跳过事件，实得 %+v", got)
	}
	// 非法事件名 / 统计关闭 → nil。
	if got := buildStatServerEvent(w, statServerEventInput{EventName: "bad name!", Identity: identity, Now: now}); got != nil {
		t.Fatalf("非法事件名应返回 nil，实得 %+v", got)
	}
	closed := statIdentityTestWebsite(&config.PluginStatisticConfig{Open: false, IpMode: config.StatisticIpModeMask, SiteSecret: statTestSecret})
	if got := buildStatServerEvent(closed, statServerEventInput{EventName: "generate_lead", Identity: identity, Now: now}); got != nil {
		t.Fatalf("统计关闭时应返回 nil，实得 %+v", got)
	}
	// hash_only 模式：不落明文 IP，但仍保留加盐哈希。
	hashOnly := statIdentityTestWebsite(&config.PluginStatisticConfig{Open: true, IpMode: config.StatisticIpModeHashOnly, SiteSecret: statTestSecret})
	rec = buildStatServerEvent(hashOnly, statServerEventInput{EventName: "generate_lead", Ip: "203.0.113.45", Identity: identity, Now: now})
	if rec == nil || rec.Ip != "" || rec.IpHash == "" {
		t.Fatalf("hash_only 应留空 IP 并保留 IpHash: %+v", rec)
	}
}

func TestStatIdentityResolveSafeNoops(t *testing.T) {
	var nilSite *Website
	if res := nilSite.resolveStatIdentity("v", "s", time.Now()); res != (statIdentityResolved{}) {
		t.Fatalf("nil site 应返回空解析结果: %+v", res)
	}
	// 主流程副作用在 nil/DB 缺失时全部安全 no-op，不 panic。
	nilSite.RecordStatLogin(1, "v", "s")
	gb := &model.Guestbook{Id: 1}
	nilSite.RecordStatGuestbook(gb, 0, "v", "s", StatEventInput{})
	if gb.LeadStage != "" {
		t.Fatalf("nil site 不应改留言字段: %+v", gb)
	}
	order := &model.Order{Id: 1}
	nilSite.RecordStatOrder(order, 0, "v", "s", StatEventInput{})
	if order.SessionId != "" {
		t.Fatalf("nil site 不应改订单字段: %+v", order)
	}
	rows, total := nilSite.GetStatContentReport(20260101, 20260107, "", "", "", 1, 20)
	if total != 0 || rows == nil || len(rows) != 0 {
		t.Fatalf("nil site 内容报表应为空切片: %v %d", rows, total)
	}
	exp, err := nilSite.ExportStatVisitor(request.StatVisitorRequest{VisitorId: "v"})
	if err != nil || exp == nil || exp.Events == nil || exp.Identities == nil || len(exp.Events) != 0 {
		t.Fatalf("nil site 导出应返回空结构: %+v err=%v", exp, err)
	}
	if _, err := nilSite.ExportStatVisitor(request.StatVisitorRequest{}); err == nil {
		t.Fatal("空标识导出应报错")
	}
	if de, di, err := nilSite.DeleteStatVisitor(request.StatVisitorRequest{VisitorId: "v"}); err != nil || de != 0 || di != 0 {
		t.Fatalf("nil site 删除应为 0,0,nil: %d %d %v", de, di, err)
	}
	if n, err := nilSite.ClearStatEvents(); err != nil || n != 0 {
		t.Fatalf("nil site 清空应为 0,nil: %d %v", n, err)
	}

	// DB == nil（Website{} 默认统计配置 Open=true）。
	noDB := &Website{}
	if res := noDB.resolveStatIdentity("v", "s", time.Now()); res != (statIdentityResolved{}) {
		t.Fatalf("无 DB 应返回空解析结果: %+v", res)
	}
	rows, total = noDB.GetStatContentReport(20260101, 20260107, "", "", "", 1, 20)
	if total != 0 || rows == nil {
		t.Fatalf("无 DB 内容报表应为空切片: %v %d", rows, total)
	}

	// 统计关闭（即使 DB 存在）：写入/查询全部 no-op。
	closed := &Website{
		Id:               9,
		DB:               statIdentityBrokenDB(t),
		PluginStatistics: &config.PluginStatisticConfig{Open: false, IpMode: config.StatisticIpModeMask, SiteSecret: statTestSecret},
	}
	if res := closed.resolveStatIdentity("v", "s", time.Now()); res != (statIdentityResolved{}) {
		t.Fatalf("统计关闭应返回空解析结果: %+v", res)
	}
	closed.RecordStatLogin(5, "v", "s")
	gb2 := &model.Guestbook{Id: 2}
	closed.RecordStatGuestbook(gb2, 0, "v", "s", StatEventInput{})
	if gb2.LeadStage != "" || gb2.SessionId != "" {
		t.Fatalf("统计关闭不应改留言: %+v", gb2)
	}
	order2 := &model.Order{Id: 2}
	closed.RecordStatOrder(order2, 0, "v", "s", StatEventInput{})
	if order2.SessionId != "" {
		t.Fatalf("统计关闭不应改订单: %+v", order2)
	}
	rows, total = closed.GetStatContentReport(20260101, 20260107, "", "", "", 1, 20)
	if total != 0 || rows == nil {
		t.Fatalf("统计关闭内容报表应为空切片: %v %d", rows, total)
	}
	exp, err = closed.ExportStatVisitor(request.StatVisitorRequest{VisitorId: "v"})
	if err != nil || exp == nil || len(exp.Events) != 0 || len(exp.Identities) != 0 {
		t.Fatalf("统计关闭导出应为空结构: %+v err=%v", exp, err)
	}

	// 统计开启但表不存在（DB 查询失败）：所有入口安全降级。
	noTable := &Website{
		Id:               9,
		DB:               statIdentityBrokenDB(t),
		PluginStatistics: &config.PluginStatisticConfig{Open: true, IpMode: config.StatisticIpModeMask, SiteSecret: statTestSecret},
	}
	if res := noTable.resolveStatIdentity("v", "s", time.Now()); res != (statIdentityResolved{}) {
		t.Fatalf("无表应返回空解析结果: %+v", res)
	}
	noTable.RecordStatLogin(5, "v", "s")
	gb3 := &model.Guestbook{Id: 3}
	noTable.RecordStatGuestbook(gb3, 0, "v", "s", StatEventInput{})
	if gb3.LeadStage != "" {
		t.Fatalf("无表不应改留言: %+v", gb3)
	}
	order3 := &model.Order{Id: 3}
	noTable.RecordStatOrder(order3, 0, "v", "s", StatEventInput{})
	if order3.SessionId != "" {
		t.Fatalf("无表不应改订单: %+v", order3)
	}
	rows, total = noTable.GetStatContentReport(20260101, 20260107, "abc", "leads", "asc", 1, 20)
	if total != 0 || rows == nil || len(rows) != 0 {
		t.Fatalf("无表内容报表应为空切片: %v %d", rows, total)
	}
	exp, err = noTable.ExportStatVisitor(request.StatVisitorRequest{SessionId: "s"})
	if err != nil || exp == nil || len(exp.Events) != 0 || len(exp.Identities) != 0 {
		t.Fatalf("无表导出应为空结构: %+v err=%v", exp, err)
	}
	if de, di, err := noTable.DeleteStatVisitor(request.StatVisitorRequest{VisitorId: "v"}); err != nil || de != 0 || di != 0 {
		t.Fatalf("无表删除应为 0,0,nil: %d %d %v", de, di, err)
	}
	if n, err := noTable.ClearStatEvents(); err != nil || n != 0 {
		t.Fatalf("无表清空应为 0,nil: %d %v", n, err)
	}
}

func TestStatContentMetricAndDefaults(t *testing.T) {
	row := StatContentRow{PageId: 1, Pv: 10, Visitors: 5, Leads: 2, Orders: 1}
	if statContentMetric(row, "pv") != 10 || statContentMetric(row, "visitors") != 5 ||
		statContentMetric(row, "leads") != 2 || statContentMetric(row, "orders") != 1 {
		t.Fatalf("排序指标取值错误: %+v", row)
	}
	// 未知排序键回落 pv（白名单）。
	if statContentMetric(row, "drop table") != 10 {
		t.Fatal("未知排序键应回落 pv")
	}
}

// TestStatServerEventConsentGate 守卫服务端业务事件（generate_lead / order_submit）
// 与 BuildStatEvent 相同的同意门控：require_consent=true 时未显式 granted 一律丢弃；
// require_cookie_consent=true 且未同意时落 cookie_free 并清空客户端 visitor_id。
func TestStatServerEventConsentGate(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	baseIdentity := func(consent string) statIdentityResolved {
		return statIdentityResolved{
			VisitorId:    "vis-consent",
			SessionId:    "sess-consent",
			LandingUrl:   "https://example.com/contact",
			ConsentState: consent,
		}
	}
	build := func(cfg *config.PluginStatisticConfig, consent string) *model.StatEvent {
		w := statIdentityTestWebsite(cfg)
		return buildStatServerEvent(w, statServerEventInput{
			EventName: "generate_lead",
			PageType:  "guestbook",
			Ip:        "203.0.113.7",
			UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/120.0",
			SiteHost:  "example.com",
			Now:       now,
			Identity:  baseIdentity(consent),
		})
	}

	// require_consent=true：只接受显式 granted。
	requireConsent := &config.PluginStatisticConfig{Open: true, RequireConsent: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90}
	for _, raw := range []string{"", "denied", "cookie_free", "unknown"} {
		if rec := build(requireConsent, raw); rec != nil {
			t.Fatalf("require_consent=true 且 consent_state=%q 应丢弃，实得事件 %+v", raw, rec)
		}
	}
	okRec := build(requireConsent, "granted")
	if okRec == nil || okRec.ConsentState != "granted" || okRec.VisitorId != "vis-consent" {
		t.Fatalf("require_consent=true 且 granted 应落库并保留访客标识：%+v", okRec)
	}

	// require_cookie_consent=true：未同意走 cookie_free，清空客户端 visitor_id，
	// 并由站点密钥+IP+UA+日键推导 visitor_hash（与 BuildStatEvent 一致）。
	cookieConsent := &config.PluginStatisticConfig{Open: true, RequireCookieConsent: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90}
	cfRec := build(cookieConsent, "")
	if cfRec == nil {
		t.Fatal("require_cookie_consent=true 未同意时不应丢弃事件")
	}
	if cfRec.ConsentState != "cookie_free" {
		t.Fatalf("require_cookie_consent=true 未同意应标 cookie_free，实得 %q", cfRec.ConsentState)
	}
	if cfRec.VisitorId != "" {
		t.Fatalf("cookie_free 不得采信客户端 visitor_id，实得 %q", cfRec.VisitorId)
	}
	if cfRec.VisitorHash == "" || len(cfRec.VisitorHash) != 64 {
		t.Fatalf("cookie_free 应推导 64 位加盐 visitor_hash，实得 %q", cfRec.VisitorHash)
	}
	if cfRec.Ip != "203.0.113.0" {
		t.Fatalf("cookie_free 下 IP 仍应掩码，实得 %q", cfRec.Ip)
	}
	grantedRec := build(cookieConsent, "granted")
	if grantedRec == nil || grantedRec.ConsentState != "granted" || grantedRec.VisitorId != "vis-consent" {
		t.Fatalf("require_cookie_consent=true 且已同意应保留 granted/visitor_id：%+v", grantedRec)
	}

	// 默认配置（都不开）：空 consent 归一化为 granted（不阻断）。
	defRec := build(nil, "")
	if defRec == nil || defRec.ConsentState != "granted" {
		t.Fatalf("默认模式空 consent 应为 granted：%+v", defRec)
	}
}
