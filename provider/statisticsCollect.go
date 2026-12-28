package provider

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 运行时事件统计（替代渲染期烘 path 的 /api/log 信标）。
//
// 浏览器 tracker 在运行时读取 location.href / document.referrer，
// 服务端只做校验、归一化、归因与入库；CDN 缓存命中页不会再出现
// 「不同访客共用首次回源 URL」。旧的 LogAccess/StatisticLog 链路保留，
// 每一条 pageview 事件仍会写一份旧的访问日志以兼容既有流量报表。

const (
	StatEventPageView   = "pageview"
	StatEventPageLeave  = "pageleave"
	StatEventNameCustom = "event"

	statMaxURL          = 1000
	statMaxPath         = 500
	statMaxReferer      = 1000
	statMaxField        = 255
	statMaxClickID      = 1024 // TikTok ttclid 最长 1000 字符，不可截断
	statMaxExtra        = 1024
	statClockSkewAhead  = 5 * time.Minute
	statClockSkewBehind = 24 * time.Hour
)

// 广告平台 click ID 白名单：param -> 平台标识。
// 顺序固定，避免同链接带多个参数时归因漂移。
var statClickIDParams = []struct {
	Param    string
	Platform string
}{
	{"gclid", "google"},
	{"gbraid", "google"},
	{"wbraid", "google"},
	{"gclsrc", "google"},
	{"fbclid", "meta"},
	{"ttclid", "tiktok"},
	{"msclkid", "microsoft"},
	{"li_fat_id", "linkedin"},
	{"yclid", "yandex"},
	{"bd_vid", "baidu"},
	{"qz_gdt", "tencent"},
	{"gdt_vid", "tencent"},
	{"clickid", "other"},
}

var statSearchHosts = []string{
	"google.com", "google.com.hk", "google.co.jp", "google.co.uk",
	"bing.com", "cn.bing.com", "baidu.com", "sogou.com", "so.com",
	"360.cn", "sm.cn", "yandex.com", "yandex.ru", "duckduckgo.com",
	"search.yahoo.com", "ecosia.org", "search.brave.com",
}

var statSocialHosts = []string{
	"facebook.com", "m.facebook.com", "instagram.com", "twitter.com",
	"x.com", "t.co", "weibo.com", "weibo.cn", "mp.weixin.qq.com",
	"weixin.qq.com", "zhihu.com", "douyin.com", "xiaohongshu.com",
	"linkedin.com", "reddit.com", "pinterest.com", "tiktok.com",
	"telegram.org", "t.me", "whatsapp.com",
}

// StatAttribution 是单条事件的来源归因结果。
type StatAttribution struct {
	Referrer     string
	ReferrerHost string
	Channel      string
	UtmSource    string
	UtmMedium    string
	UtmCampaign  string
	UtmContent   string
	UtmTerm      string
	Platform     string
	ClickId      string
}

// ParseStatDayKey 接受 YYYYMMDD / YYYY-MM-DD / 空串（当天），返回 int 日键。
func ParseStatDayKey(raw string, loc *time.Location) (uint, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if loc == nil {
			return 0, false
		}
		return StatDayKey(time.Now(), loc), true
	}
	for _, layout := range []string{"20060102", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return StatDayKey(t, loc), true
		}
	}
	return 0, false
}

// StatDayKey 把时间按站点时区换算成 YYYYMMDD 整数日键。
func StatDayKey(t time.Time, loc *time.Location) uint {
	if loc == nil {
		loc = time.Local
	}
	t = t.In(loc)
	return uint(t.Year()*10000 + int(t.Month())*100 + t.Day())
}

// StatDayTime 把 YYYYMMDD 日键还原成该时区当日 00:00:00。
func StatDayTime(dayKey uint, loc *time.Location) (time.Time, bool) {
	if loc == nil {
		loc = time.Local
	}
	year := int(dayKey / 10000)
	month := int(dayKey/100) % 100
	day := int(dayKey % 100)
	if year < 1970 || month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, 0, 0, 0, 0, loc)
	if t.Year() != year || int(t.Month()) != month || t.Day() != day {
		return time.Time{}, false
	}
	return t, true
}

// NormalizeStatURL 去掉 fragment，返回存库 URL、归一化路径与 md5(url_path) 分组键。
func NormalizeStatURL(rawURL string) (full, urlPath, urlKey string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", "", ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", "", ""
	}
	parsed.Fragment = ""
	full = parsed.String()
	if full == "" {
		full = rawURL
	}
	urlPath = parsed.Path
	if urlPath == "" {
		urlPath = "/"
	} else {
		// 统一多余斜杠，避免同一页面因 /a//b 与 /a/b 拆成两行报表。
		if cleaned := path.Clean(urlPath); cleaned != "." {
			urlPath = cleaned
		}
		if !strings.HasPrefix(urlPath, "/") {
			urlPath = "/" + urlPath
		}
	}
	sum := md5.Sum([]byte(urlPath))
	urlKey = hex.EncodeToString(sum[:])
	full = statTruncateRunes(full, statMaxURL)
	urlPath = statTruncateRunes(urlPath, statMaxPath)
	return full, urlPath, urlKey
}

// StatHostOf 提取 URL/域名的归一化 host（去端口、去 www.、小写）。
func StatHostOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	candidate := raw
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	host = strings.TrimPrefix(host, "www.")
	if strings.Contains(host, ":") {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = strings.TrimPrefix(strings.ToLower(h), "www.")
		}
	}
	return host
}

// ResolveStatAttribution 按「click ID / UTM（运行时 URL 优先） > 外部 referrer」归因。
//
// URL 参数优先于事件显式字段：tracker 报的 url 就是当前落地页完整地址，
// 服务端不依赖渲染期 HTML（CDN 缓存下也准确）。
func ResolveStatAttribution(rawURL, rawReferrer string, explicit request.StatCollectEvent, siteHost string) StatAttribution {
	attr := StatAttribution{}
	var query url.Values
	if parsed, err := url.Parse(strings.TrimSpace(rawURL)); err == nil {
		query = parsed.Query()
	}
	if query != nil {
		attr.UtmSource = statTruncateRunes(strings.TrimSpace(query.Get("utm_source")), 120)
		attr.UtmMedium = statTruncateRunes(strings.TrimSpace(query.Get("utm_medium")), 120)
		attr.UtmCampaign = statTruncateRunes(strings.TrimSpace(query.Get("utm_campaign")), 120)
		attr.UtmContent = statTruncateRunes(strings.TrimSpace(query.Get("utm_content")), 120)
		attr.UtmTerm = statTruncateRunes(strings.TrimSpace(query.Get("utm_term")), 120)
		for _, item := range statClickIDParams {
			if v := strings.TrimSpace(query.Get(item.Param)); v != "" {
				attr.ClickId = statTruncateRunes(v, statMaxClickID)
				attr.Platform = item.Platform
				break
			}
		}
	}
	if attr.UtmSource == "" {
		attr.UtmSource = statTruncateRunes(strings.TrimSpace(explicit.UtmSource), 120)
	}
	if attr.UtmMedium == "" {
		attr.UtmMedium = statTruncateRunes(strings.TrimSpace(explicit.UtmMedium), 120)
	}
	if attr.UtmCampaign == "" {
		attr.UtmCampaign = statTruncateRunes(strings.TrimSpace(explicit.UtmCampaign), 120)
	}
	if attr.UtmContent == "" {
		attr.UtmContent = statTruncateRunes(strings.TrimSpace(explicit.UtmContent), 120)
	}
	if attr.UtmTerm == "" {
		attr.UtmTerm = statTruncateRunes(strings.TrimSpace(explicit.UtmTerm), 120)
	}
	if attr.ClickId == "" && strings.TrimSpace(explicit.ClickId) != "" {
		attr.ClickId = statTruncateRunes(strings.TrimSpace(explicit.ClickId), statMaxClickID)
		attr.Platform = statTruncateRunes(strings.TrimSpace(explicit.Platform), 20)
	}
	if attr.Platform == "" {
		attr.Platform = statTruncateRunes(strings.TrimSpace(explicit.Platform), 20)
	}

	// 同站页内跳转不算外链来源；统一归为 direct。
	referrer := strings.TrimSpace(rawReferrer)
	referrerHost := StatHostOf(referrer)
	siteHost = StatHostOf(siteHost)
	if siteHost != "" && referrerHost == siteHost {
		referrer = ""
		referrerHost = ""
	}
	attr.Referrer = statTruncateRunes(referrer, statMaxReferer)
	attr.ReferrerHost = statTruncateRunes(referrerHost, 120)
	attr.Channel = ClassifyStatChannel(attr.Referrer, attr.ReferrerHost, attr.UtmSource, attr.UtmMedium, attr.Platform, attr.ClickId)
	return attr
}

// ClassifyStatChannel 把来源归类为稳定渠道枚举。
func ClassifyStatChannel(rawReferrer, referrerHost, utmSource, utmMedium, platform, clickID string) string {
	if strings.TrimSpace(platform) != "" || strings.TrimSpace(clickID) != "" {
		return "campaign"
	}
	medium := strings.ToLower(strings.TrimSpace(utmMedium))
	source := strings.ToLower(strings.TrimSpace(utmSource))
	switch medium {
	case "email", "newsletter":
		return "email"
	case "social", "social-media":
		return "social"
	case "cpc", "ppc", "paid", "paidsearch", "display", "banner", "retargeting", "ad":
		return "campaign"
	}
	if source != "" {
		if source == "email" || source == "newsletter" {
			return "email"
		}
		if source == "direct" {
			return "direct"
		}
		return "campaign"
	}
	host := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(referrerHost), "www."))
	if host == "" {
		if strings.TrimSpace(rawReferrer) != "" {
			host = strings.ToLower(strings.TrimPrefix(StatHostOf(rawReferrer), "www."))
		}
	}
	if host == "" {
		return "direct"
	}
	if strings.TrimSpace(library.GetAIReferrer(rawReferrer)) != "" || strings.TrimSpace(library.GetAIReferrer(host)) != "" {
		return "ai"
	}
	if hostMatchesSuffix(host, statSearchHosts) {
		return "search"
	}
	if hostMatchesSuffix(host, statSocialHosts) {
		return "social"
	}
	return "referral"
}

func hostMatchesSuffix(host string, suffixes []string) bool {
	for _, s := range suffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return true
		}
	}
	return false
}

// MaskStatIP 按站点策略处理 IP：full 原样、mask 掩码末段、hash_only 仅存哈希。
func MaskStatIP(ip, mode string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ""
	}
	switch mode {
	case config.StatisticIpModeMask:
		addr := net.ParseIP(ip)
		if addr == nil {
			return ip
		}
		if v4 := addr.To4(); v4 != nil {
			return fmt.Sprintf("%d.%d.%d.0", v4[0], v4[1], v4[2])
		}
		return addr.Mask(net.CIDRMask(64, 128)).String()
	case config.StatisticIpModeHashOnly:
		return ""
	default:
		return ip
	}
}

func statHash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func statMD5(value string) string {
	sum := md5.Sum([]byte(value))
	return hex.EncodeToString(sum[:])
}

func statTruncateRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		if max > 0 && utf8.RuneCountInString(s) <= max {
			return s
		}
	}
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}

func normalizeStatEventName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return ""
	}
	if len(name) > 40 {
		name = name[:40]
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return ""
	}
	return name
}

func statBrowserOS(ua string) (browser, osName string) {
	lower := strings.ToLower(ua)
	switch {
	case strings.Contains(lower, "edg/"):
		browser = "Edge"
	case strings.Contains(lower, "opr/") || strings.Contains(lower, "opera"):
		browser = "Opera"
	case strings.Contains(lower, "chrome/") && !strings.Contains(lower, "chromium"):
		browser = "Chrome"
	case strings.Contains(lower, "firefox/"):
		browser = "Firefox"
	case strings.Contains(lower, "safari/"):
		browser = "Safari"
	case strings.Contains(lower, "micromessenger"):
		browser = "WeChat"
	}
	switch {
	case strings.Contains(lower, "windows"):
		osName = "Windows"
	case strings.Contains(lower, "iphone") || strings.Contains(lower, "ipad") || strings.Contains(lower, "ios"):
		osName = "iOS"
	case strings.Contains(lower, "android"):
		osName = "Android"
	case strings.Contains(lower, "mac os x") || strings.Contains(lower, "macintosh"):
		osName = "macOS"
	case strings.Contains(lower, "linux"):
		osName = "Linux"
	}
	return browser, osName
}

// StatEventInput 是采集入口传给入库逻辑的服务端可信上下文。
type StatEventInput struct {
	Ip        string
	UserAgent string
	SiteHost  string
	Now       time.Time
	UserId    uint
	// Form 是表单提交时的原始字段（模板留言/API 留言共用），
	// 供隐藏字段透传 click_id/UTM/落地页/同意状态到归因列；不参与统计事件本身。
	Form map[string]string
}

// BuildStatEvent 校验并归一化一条事件；返回 nil 表示该事件应被静默丢弃（合法但不可计）。
func (w *Website) BuildStatEvent(ev *request.StatCollectEvent, in StatEventInput) *model.StatEvent {
	if w == nil || ev == nil {
		return nil
	}
	cfg := w.GetStatisticSetting()
	if cfg == nil || !cfg.Open {
		return nil
	}
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	loc := w.statLocation()

	eventName := normalizeStatEventName(ev.EventName)
	if eventName == "" {
		return nil
	}
	eventID := statTruncateRunes(strings.TrimSpace(ev.EventId), 64)
	if eventID == "" {
		return nil
	}
	if cfg.BotFilter && strings.TrimSpace(in.UserAgent) != "" && library.GetSpider(in.UserAgent) != "" {
		return nil
	}
	rawConsent := strings.ToLower(strings.TrimSpace(ev.ConsentState))
	var consent string
	if cfg.RequireConsent {
		// 开启同意门控（EEA/UK opt-in）时只接受显式 granted：
		// 空值 / denied / cookie_free / 未知值一律丢弃，require_cookie_consent 不再放行。
		if rawConsent != "granted" {
			return nil
		}
		consent = "granted"
	} else if cfg.RequireCookieConsent {
		// 未同意（空/denied/cookie_free/未知）统一按无 Cookie 口径处理。
		if rawConsent == "granted" {
			consent = "granted"
		} else {
			consent = "cookie_free"
		}
	} else {
		// 默认不阻断：入站统一归一化为 granted。
		consent = "granted"
	}

	eventAt := ev.EventAt
	if eventAt > 1_000_000_000_000 { // 毫秒时间戳
		eventAt /= 1000
	}
	if eventAt == 0 {
		eventAt = in.Now.Unix()
	}
	if eventAt > in.Now.Unix()+int64(statClockSkewAhead/time.Second) ||
		eventAt < in.Now.Unix()-int64(statClockSkewBehind/time.Second) {
		return nil
	}

	full, urlPath, urlKey := NormalizeStatURL(ev.Url)
	if urlKey == "" {
		return nil
	}
	attr := ResolveStatAttribution(ev.Url, ev.Referrer, *ev, in.SiteHost)

	secret := w.EnsureStatisticSecret()
	visitorID := statTruncateRunes(strings.TrimSpace(ev.VisitorId), 64)
	sessionID := statTruncateRunes(strings.TrimSpace(ev.SessionId), 64)
	pvID := statTruncateRunes(strings.TrimSpace(ev.PvId), 64)
	ip := strings.TrimSpace(in.Ip)
	// 地域解析：用完整 IP 查离线库（在 IP 掩码之前）；后端关闭/文件缺失时为空，不影响其它字段。
	geoCountry, geoRegion, geoCity := w.lookupStatGeo(ip)
	ipHash := ""
	if ip != "" {
		// 加盐哈希：先对完整 IP 算 HMAC，再按站点策略掩码落库。
		ipHash = statHMAC(secret, ip)
	}
	ipStored := MaskStatIP(ip, cfg.IpMode)
	visitorHash := statTruncateRunes(strings.TrimSpace(ev.VisitorHash), 64)
	dayKey := StatDayKey(time.Unix(eventAt, 0), loc)
	if consent != "granted" {
		// 未取得同意（cookie_free）时不落库任何客户端声明的标识，
		// 统一退化为按站点密钥加盐推导的匿名访客哈希，保留计数能力。
		visitorID = ""
		sessionID = ""
		visitorHash = ""
	}
	if visitorID == "" && visitorHash == "" {
		// 无 Cookie 口径：HMAC(site_secret, siteId|IP|UA|dayKey)，按天轮换。
		visitorHash = statVisitorHash(secret, w.Id, ip, in.UserAgent, dayKey)
	}
	if sessionID == "" {
		if consent != "granted" {
			// 无 Cookie 会话：服务端 last-seen，30 分钟窗口内复用 session_id。
			sessionID = statCookieFreeSessions.Resolve(w.Id, visitorHash, eventAt)
		}
		if sessionID == "" {
			if visitorID != "" {
				sessionID = visitorID
			} else {
				sessionID = visitorHash
			}
		}
	}

	device := statTruncateRunes(strings.TrimSpace(ev.Device), 24)
	if device == "" {
		device = library.GetDevice(in.UserAgent)
	}
	browser := statTruncateRunes(strings.TrimSpace(ev.Browser), 32)
	osName := statTruncateRunes(strings.TrimSpace(ev.Os), 32)
	if browser == "" || osName == "" {
		b, o := statBrowserOS(in.UserAgent)
		if browser == "" {
			browser = b
		}
		if osName == "" {
			osName = o
		}
	}

	extra := ""
	if len(ev.Extra) > 0 {
		if buf, err := json.Marshal(ev.Extra); err == nil {
			if len(buf) <= statMaxExtra {
				extra = string(buf)
			}
		}
	}
	if eventName == StatEventPageLeave && ev.Duration > 0 && extra == "" {
		// pageleave 的停留时长（毫秒）写入 extra_json，已有额外字段时不覆盖。
		if buf, err := json.Marshal(map[string]int64{"duration_ms": ev.Duration}); err == nil && len(buf) <= statMaxExtra {
			extra = string(buf)
		}
	}

	return &model.StatEvent{
		EventId:      eventID,
		EventName:    eventName,
		EventValue:   statTruncateRunes(strings.TrimSpace(ev.EventValue), statMaxField),
		VisitorId:    visitorID,
		VisitorHash:  visitorHash,
		SessionId:    sessionID,
		PvId:         pvID,
		Url:          full,
		UrlKey:       urlKey,
		UrlPath:      urlPath,
		PageId:       ev.PageId,
		PageType:     statTruncateRunes(strings.ToLower(strings.TrimSpace(ev.PageType)), 20),
		CategoryId:   ev.CategoryId,
		ModuleId:     ev.ModuleId,
		UserId:       in.UserId,
		Referrer:     attr.Referrer,
		ReferrerHost: attr.ReferrerHost,
		Channel:      attr.Channel,
		UtmSource:    attr.UtmSource,
		UtmMedium:    attr.UtmMedium,
		UtmCampaign:  attr.UtmCampaign,
		UtmContent:   attr.UtmContent,
		UtmTerm:      attr.UtmTerm,
		Platform:     attr.Platform,
		ClickId:      attr.ClickId,
		Device:       device,
		Browser:      browser,
		Os:           osName,
		Viewport:     statTruncateRunes(strings.TrimSpace(ev.Viewport), 24),
		Country:      geoCountry,
		Region:       geoRegion,
		City:         geoCity,
		Ip:           ipStored,
		IpHash:       ipHash,
		UaHash:       statMD5(in.UserAgent),
		ConsentState: consent,
		IsNewVisitor: statBoolToUint(ev.IsNewVisitor),
		EventAt:      eventAt,
		CreatedTime:  in.Now.Unix(),
		DayKey:       dayKey,
		ExtraJson:    extra,
	}
}

func statBoolToUint(b bool) uint {
	if b {
		return 1
	}
	return 0
}

func (w *Website) statLocation() *time.Location {
	if w != nil && w.System != nil {
		if tz := strings.TrimSpace(w.System.Timezone); tz != "" {
			if _, loc, err := ResolveTimezone(tz); err == nil && loc != nil {
				return loc
			}
		}
	}
	return CurrentLocation()
}

// CollectStatEvents 接收一批事件：校验、幂等入库、写旧链路兼容日志与内容侧副作用。
// 返回实际新入库的条数（重复 event_id 不计）。
func (w *Website) CollectStatEvents(events []request.StatCollectEvent, in StatEventInput) int {
	inserted, _ := w.CollectStatEventsWithResult(events, in)
	return inserted
}

// CollectStatEventsWithResult 与 CollectStatEvents 相同，但额外返回写入失败的条数。
// 仅重复键（客户端重试/并发重复）静默跳过；其余 DB 错误记日志并计数，
// 避免故障期间采集数据无声丢失（HTTP 语义由调用方保持 204/GIF）。
func (w *Website) CollectStatEventsWithResult(events []request.StatCollectEvent, in StatEventInput) (inserted, failed int) {
	if w == nil || w.DB == nil || len(events) == 0 {
		return 0, 0
	}
	cfg := w.GetStatisticSetting()
	if cfg == nil || !cfg.Open {
		return 0, 0
	}
	// 老站尚未完成迁移时表可能不存在：按未启用处理，不让采集端点 500。
	if !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return 0, 0
	}
	loc := w.statLocation()
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	todayKey := StatDayKey(now, loc)
	for i := range events {
		rec := w.BuildStatEvent(&events[i], in)
		if rec == nil {
			continue
		}
		// 应用层先查一次，配合唯一索引兜住客户端重试/并发重复。
		var exists int64
		if err := w.DB.Model(&model.StatEvent{}).Where(dialect.Q(w.DB, "`event_id` = ?"), rec.EventId).Count(&exists).Error; err == nil && exists > 0 {
			continue
		}
		if err := w.DB.Create(rec).Error; err != nil {
			if dialect.Of(w.DB).IsDuplicateKey(err) {
				continue
			}
			log.Printf("站点 %d 写入统计事件 %s 失败：%v", w.Id, rec.EventId, err)
			failed++
			continue
		}
		inserted++
		if rec.DayKey != todayKey {
			// 迟到事件（如跨天 pageleave）落在历史日期：触发该日补算。
			w.MarkStatLateDay(rec.DayKey)
		}
		w.applyStatEventSideEffects(rec, events[i], in)
	}
	return inserted, failed
}

// statExplicitConsentForLedger 返回可写入同意记录账本的「显式同意声明」。
// 仅当站点开启同意门控（require_consent / require_cookie_consent）且客户端明确上报
// granted / denied 时才入账；默认模式（未要求同意）的归一化 granted 不是同意证据，
// 不得制造 legal_basis=consent 的记录，也不得据此放行 RequireAdConsent 回传。
func statExplicitConsentForLedger(cfg *config.PluginStatisticConfig, rawConsent string) string {
	if cfg == nil || (!cfg.RequireConsent && !cfg.RequireCookieConsent) {
		return ""
	}
	state := strings.ToLower(strings.TrimSpace(rawConsent))
	if state != "granted" && state != "denied" {
		return ""
	}
	return state
}

// applyStatEventSideEffects 在事件首次入库后同步兼容旧链路：
//   - 写一条旧访问日志（保持旧 traffic PV/UV 报表持续有数）；
//   - pageview(archive) 增加文章/产品浏览量并按模型记 ShopCount；
//   - pageview(checkout/confirm) 记商城漏斗计数。
func (w *Website) applyStatEventSideEffects(rec *model.StatEvent, raw request.StatCollectEvent, in StatEventInput) {
	if rec.EventName != StatEventPageView {
		return
	}
	// 转化归因（P2）：带 click ID/UTM 的 pageview 捕获触点；同意状态变化追加留痕。
	// 两个 helper 均在转化总开关关闭/表缺失时安全 no-op，失败只记日志。
	w.RecordConversionTouch(rec)
	// 同意账本只记「站点开启同意门控时客户端显式声明的 granted/denied」：
	// 默认模式的归一化 granted 不是同意证据，未声明（空/cookie_free）也不入账。
	if explicit := statExplicitConsentForLedger(w.GetStatisticSetting(), raw.ConsentState); explicit != "" {
		w.RecordConversionConsent(rec.VisitorHash, rec.SessionId, explicit,
			rec.Country, "", false, time.Unix(rec.CreatedTime, 0))
	}
	if w.StatisticLog != nil {
		legacy := &Statistic{
			CreatedTime:   rec.EventAt,
			Spider:        "",
			Host:          StatHostOf(rec.Url),
			Url:           rec.Referrer,
			Referer:       rec.Referrer,
			RefererSource: library.GetAIReferrer(rec.Referrer),
			Path:          rec.UrlPath,
			Ip:            rec.Ip,
			Device:        rec.Device,
			HttpCode:      200,
			UserAgent:     statTruncateRunes(in.UserAgent, 250),
		}
		if legacy.Host == "" {
			legacy.Host = StatHostOf(in.SiteHost)
		}
		_ = w.StatisticLog.Write(legacy)
	}
	pageType := strings.ToLower(strings.TrimSpace(rec.PageType))
	switch pageType {
	case "archive", "article", "product":
		if rec.PageId == 0 {
			return
		}
		var archive *model.Archive
		if w.Cache != nil {
			archive = w.GetArchiveByIdFromCache(int64(rec.PageId))
		} else {
			archive, _ = w.GetArchiveById(int64(rec.PageId))
		}
		if archive == nil {
			return
		}
		_ = archive.AddViews(w.DB)
		logType := request.LogTypeArticleView
		if w.IsProductModule(archive.ModuleId) {
			logType = request.LogTypeProductView
			// 恢复旧 ApiLogStatistic 的 Brevo 产品浏览事件（登录用户才推送）。
			if in.UserId > 0 && w.PluginSendmail != nil && w.PluginSendmail.UseBrevo {
				w.CreateEvent(EventProductViewd, map[string]interface{}{
					"id":    archive.Id,
					"title": archive.Title,
					"link":  archive.Link,
					"logo":  archive.Logo,
					"price": archive.Price / 100,
				}, &model.User{Id: in.UserId})
			}
		}
		if w.ShopCountLog != nil {
			_ = w.ShopCountLog.Write(&request.LogStatisticRequest{
				Action: request.LogActionViews,
				Type:   logType,
				Id:     int64(archive.Id),
			})
		}
	case request.LogTypeCheckout, request.LogTypeConfirm:
		if w.ShopCountLog != nil {
			_ = w.ShopCountLog.Write(&request.LogStatisticRequest{
				Action: request.LogActionViews,
				Type:   pageType,
			})
		}
	}
}

// StatReportRange 解析报表日期范围参数，默认最近 7 天（含今天）。
func (w *Website) StatReportRange(startRaw, endRaw string, defaultDays int) (startDay, endDay uint, startTime, endTime time.Time) {
	loc := w.statLocation()
	nowInLoc := time.Now().In(loc)
	today := time.Date(nowInLoc.Year(), nowInLoc.Month(), nowInLoc.Day(), 0, 0, 0, 0, loc)
	if defaultDays < 1 {
		defaultDays = 7
	}
	todayKey := StatDayKey(today, loc)
	endDay = todayKey
	startDay = StatDayKey(today.AddDate(0, 0, -(defaultDays-1)), loc)
	if d, ok := ParseStatDayKey(endRaw, loc); ok {
		endDay = d
	}
	if d, ok := ParseStatDayKey(startRaw, loc); ok {
		startDay = d
	}
	if startDay > endDay {
		startDay, endDay = endDay, startDay
	}
	startTime, _ = StatDayTime(startDay, loc)
	endTime, _ = StatDayTime(endDay, loc)
	endTime = endTime.Add(24*time.Hour - time.Second)
	return
}
