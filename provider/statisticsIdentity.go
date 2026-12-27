package provider

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 身份关联（§5.3）与内容表现报表、隐私请求（§8）。
//
// 所有写入点（登录成功 / 留言提交 / 下单成功）都是业务主流程的副作用：
// 统计关闭、表不存在、DB 未初始化或任何 SQL 失败时一律安全 no-op / 只写日志，
// 绝不把错误返回给主流程，也不影响原有响应。
//
// visitor_id / session_id 来自请求 Cookie `_aq_id` / `_aq_ses`（tracker.js 写入的
// host-only cookie），服务端只把它们当关联键，不信任客户端提交的归因字段。

const (
	// statIdentityWindowDays 是身份关联回看窗口（固定 30 天）。
	// `_aq_id` cookie 生命周期约 390 天，但身份归因只关心近期触点：超过 30 天的
	// 旧事件不再代表当前访问来源，避免把当前表单/订单归到早已结束的活动；
	// 登录回填 stat_event.user_id 使用同一窗口。
	statIdentityWindowDays = 30

	statIdentityMaxExportRows = 5000
	statIdentityDeleteBatch   = 2000
	statIdentityDeleteBatches = 200
	statClearEventBatch       = 5000
	statClearEventBatches     = 1000
)

// statIdentityResolved 是从最近事件解析出的访问侧身份/归因信息。
// 只存在于服务端内存，用于回填 guestbook/order 列与写入 stat_identity / stat_event。
type statIdentityResolved struct {
	VisitorId    string
	VisitorHash  string
	SessionId    string
	PageId       uint
	Platform     string
	ClickId      string
	LandingUrl   string
	Referrer     string
	ReferrerHost string
	Channel      string
	UtmSource    string
	UtmMedium    string
	UtmCampaign  string
	UtmContent   string
	UtmTerm      string
	UtmJson      string
	ConsentState string
}

// statIdentityUtmJSON 把 UTM 五元序列化为 stat_identity.utm_json / guestbook.utm_json /
// order.utm_json 的固定格式；全空返回空串（不写 "{}" 噪声）。
func statIdentityUtmJSON(source, medium, campaign, content, term string) string {
	if source == "" && medium == "" && campaign == "" && content == "" && term == "" {
		return ""
	}
	payload := struct {
		Source   string `json:"utm_source"`
		Medium   string `json:"utm_medium"`
		Campaign string `json:"utm_campaign"`
		Content  string `json:"utm_content"`
		Term     string `json:"utm_term"`
	}{
		Source:   source,
		Medium:   medium,
		Campaign: campaign,
		Content:  content,
		Term:     term,
	}
	buf, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	return string(buf)
}

// statIdentityReady 是写入侧通用保护：w/DB 可用且统计开启。
func (w *Website) statIdentityReady() bool {
	if w == nil || w.DB == nil {
		return false
	}
	cfg := w.GetStatisticSetting()
	if cfg == nil || !cfg.Open {
		return false
	}
	return true
}

// statIdentityTables 返回 stat_event / stat_identity 两张表是否存在。
// 老站尚未跑完迁移时按表缺失处理，不让写入点报错。
func (w *Website) statIdentityTables() (hasEvent, hasIdentity bool) {
	if w == nil || w.DB == nil {
		return false, false
	}
	return w.DB.Migrator().HasTable(&model.StatEvent{}), w.DB.Migrator().HasTable(&model.StatIdentity{})
}

// statIdentityTrim64 统一裁剪访客/会话标识到列宽（varchar(64)）。
func statIdentityTrim64(v string) string {
	return statTruncateRunes(strings.TrimSpace(v), 64)
}

// statRecentIdentityEvent 查询 30 天窗口内最近一条事件：优先 session_id，找不到再按
// visitor_id 兜底（session cookie 可能刚轮换而新会话尚未上报事件）。
func (w *Website) statRecentIdentityEvent(visitorId, sessionId string, cutoff int64) *model.StatEvent {
	if w == nil || w.DB == nil {
		return nil
	}
	var ev model.StatEvent
	try := func(where string, args ...interface{}) *model.StatEvent {
		ev = model.StatEvent{}
		err := w.DB.Model(&model.StatEvent{}).Where(where, args...).
			Order(dialect.Q(w.DB, "`event_at` desc, `id` desc")).Take(&ev).Error
		if err == nil && ev.Id > 0 {
			return &ev
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("站点 %d 解析统计身份事件失败：%v", w.Id, err)
		}
		return nil
	}
	if sessionId != "" {
		if ev := try(dialect.Q(w.DB, "`session_id` = ? AND `event_at` >= ?"), sessionId, cutoff); ev != nil {
			return ev
		}
	}
	if visitorId != "" {
		if ev := try(dialect.Q(w.DB, "`visitor_id` = ? AND `event_at` >= ?"), visitorId, cutoff); ev != nil {
			return ev
		}
	}
	return nil
}

// statIdentityOrderedEvent 查询窗口内最早（asc=true）或最近一条事件：
// 优先 session_id，找不到再按 visitor_id 兜底。
func (w *Website) statIdentityOrderedEvent(visitorId, sessionId string, cutoff int64, asc bool) *model.StatEvent {
	if w == nil || w.DB == nil {
		return nil
	}
	order := dialect.Q(w.DB, "`event_at` desc, `id` desc")
	if asc {
		order = dialect.Q(w.DB, "`event_at` asc, `id` asc")
	}
	var ev model.StatEvent
	try := func(where string, args ...interface{}) *model.StatEvent {
		ev = model.StatEvent{}
		err := w.DB.Model(&model.StatEvent{}).Where(where, args...).
			Order(order).Take(&ev).Error
		if err == nil && ev.Id > 0 {
			return &ev
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("站点 %d 查询统计身份事件失败（asc=%v）：%v", w.Id, asc, err)
		}
		return nil
	}
	if sessionId != "" {
		if e := try(dialect.Q(w.DB, "`session_id` = ? AND `event_at` >= ?"), sessionId, cutoff); e != nil {
			return e
		}
	}
	if visitorId != "" {
		if e := try(dialect.Q(w.DB, "`visitor_id` = ? AND `event_at` >= ?"), visitorId, cutoff); e != nil {
			return e
		}
	}
	return nil
}

// statIdentityCampaignEvent 查询窗口内最早一条带归因参数（click_id / platform / UTM）的事件；
// 与活动 rollup 口径一致：转化归因到会话内最早的活动触点，而不是最后一次导航。
func (w *Website) statIdentityCampaignEvent(visitorId, sessionId string, cutoff int64) *model.StatEvent {
	if w == nil || w.DB == nil {
		return nil
	}
	attrCond := "(" + strings.Join([]string{
		dialect.Q(w.DB, "`click_id` <> ''"),
		dialect.Q(w.DB, "`platform` <> ''"),
		dialect.Q(w.DB, "`utm_source` <> ''"),
		dialect.Q(w.DB, "`utm_medium` <> ''"),
		dialect.Q(w.DB, "`utm_campaign` <> ''"),
		dialect.Q(w.DB, "`utm_content` <> ''"),
		dialect.Q(w.DB, "`utm_term` <> ''"),
	}, " OR ") + ")"
	order := dialect.Q(w.DB, "`event_at` asc, `id` asc")
	var ev model.StatEvent
	try := func(where string, args ...interface{}) *model.StatEvent {
		ev = model.StatEvent{}
		err := w.DB.Model(&model.StatEvent{}).
			Where(dialect.Q(w.DB, "`event_at` >= ?"), cutoff).
			Where(where, args...).Where(attrCond).
			Order(order).Take(&ev).Error
		if err == nil && ev.Id > 0 {
			return &ev
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("站点 %d 查询活动触点事件失败：%v", w.Id, err)
		}
		return nil
	}
	if sessionId != "" {
		if e := try(dialect.Q(w.DB, "`session_id` = ?"), sessionId); e != nil {
			return e
		}
	}
	if visitorId != "" {
		if e := try(dialect.Q(w.DB, "`visitor_id` = ?"), visitorId); e != nil {
			return e
		}
	}
	return nil
}

// resolveStatIdentity 从入参 cookie 标识解析访客/会话/落地页/来源归因。
// 入参 visitorId/sessionId 优先于事件里的值（cookie 是当前最新值）。
// 落地页、入口页与首触来源取窗口内最早事件；click_id/UTM/platform 取最早带归因的
// 事件（与 campaign rollup 的「会话最早活动触点」口径一致）。ConsentState 取最近事件。
// 无 DB / 无表 / 统计关闭时返回空结构（不 panic、不报错）。
func (w *Website) resolveStatIdentity(visitorId, sessionId string, now time.Time) statIdentityResolved {
	var res statIdentityResolved
	if !w.statIdentityReady() {
		return res
	}
	visitorId = statIdentityTrim64(visitorId)
	sessionId = statIdentityTrim64(sessionId)
	if visitorId == "" && sessionId == "" {
		return res
	}
	if !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return res
	}
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.Add(-time.Duration(statIdentityWindowDays) * 24 * time.Hour).Unix()
	latest := w.statRecentIdentityEvent(visitorId, sessionId, cutoff)
	if latest == nil {
		return res
	}
	res.VisitorId = latest.VisitorId
	res.VisitorHash = latest.VisitorHash
	res.SessionId = latest.SessionId
	res.ConsentState = latest.ConsentState
	// CDN 日志回填事件的 consent_state 是来源标记（cdn_log），不是同意决定，
	// 不得作为身份侧同意状态影响业务事件门控（见 statisticsCdnImport.go）。
	if strings.EqualFold(res.ConsentState, statCdnSourceTag) {
		res.ConsentState = ""
	}
	// cookie 标识优先（当前会话/访客）。
	if visitorId != "" {
		res.VisitorId = visitorId
	}
	if sessionId != "" {
		res.SessionId = sessionId
	}

	first := w.statIdentityOrderedEvent(res.VisitorId, res.SessionId, cutoff, true)
	if first == nil {
		first = latest
	}
	attrEv := w.statIdentityCampaignEvent(res.VisitorId, res.SessionId, cutoff)
	if attrEv == nil {
		attrEv = first
	}
	res.LandingUrl = first.Url
	res.Referrer = first.Referrer
	res.ReferrerHost = first.ReferrerHost
	res.PageId = first.PageId
	// 归因参数（click_id/UTM/platform/channel）取会话内最早带归因的事件。
	res.Channel = attrEv.Channel
	res.Platform = attrEv.Platform
	res.ClickId = attrEv.ClickId
	res.UtmSource = attrEv.UtmSource
	res.UtmMedium = attrEv.UtmMedium
	res.UtmCampaign = attrEv.UtmCampaign
	res.UtmContent = attrEv.UtmContent
	res.UtmTerm = attrEv.UtmTerm
	res.UtmJson = statIdentityUtmJSON(attrEv.UtmSource, attrEv.UtmMedium, attrEv.UtmCampaign, attrEv.UtmContent, attrEv.UtmTerm)
	// 入口事件不是 pageview 且未带 page_id（如 pageleave / 自定义事件）时，
	// 向前找同窗口最早一条 page_id>0 的事件，保留落地内容页。
	if res.PageId == 0 && first.EventName != StatEventPageView {
		var cond string
		var args []interface{}
		if res.SessionId != "" {
			cond = dialect.Q(w.DB, "`session_id` = ? AND `page_id` > ? AND `event_at` >= ?")
			args = []interface{}{res.SessionId, 0, cutoff}
		} else if res.VisitorId != "" {
			cond = dialect.Q(w.DB, "`visitor_id` = ? AND `page_id` > ? AND `event_at` >= ?")
			args = []interface{}{res.VisitorId, 0, cutoff}
		}
		if cond != "" {
			var row struct {
				PageId uint `gorm:"column:page_id"`
			}
			err := w.DB.Model(&model.StatEvent{}).Where(cond, args...).
				Select("page_id").
				Order(dialect.Q(w.DB, "`event_at` asc, `id` asc")).
				Limit(1).Scan(&row).Error
			if err == nil && row.PageId > 0 {
				res.PageId = row.PageId
			} else if err != nil {
				log.Printf("站点 %d 回查落地页失败：%v", w.Id, err)
			}
		}
	}
	return res
}

// statIdentityScopeCondition 生成 (session_id = ? OR visitor_id = ?) 条件（忽略空值）。
func statIdentityScopeCondition(db *gorm.DB, visitorId, sessionId string) (string, []interface{}) {
	var conds []string
	var args []interface{}
	if sessionId != "" {
		conds = append(conds, dialect.Q(db, "`session_id` = ?"))
		args = append(args, sessionId)
	}
	if visitorId != "" {
		conds = append(conds, dialect.Q(db, "`visitor_id` = ?"))
		args = append(args, visitorId)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return "(" + strings.Join(conds, " OR ") + ")", args
}

// insertStatIdentityRow 写入一条身份关联；失败只记日志。
func (w *Website) insertStatIdentityRow(identity statIdentityResolved, userId, leadId, orderId uint, now time.Time) {
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatIdentity{}) {
		return
	}
	rec := &model.StatIdentity{
		VisitorId:    identity.VisitorId,
		VisitorHash:  identity.VisitorHash,
		SessionId:    identity.SessionId,
		UserId:       userId,
		LeadId:       leadId,
		OrderId:      orderId,
		PageId:       identity.PageId,
		Platform:     identity.Platform,
		ClickId:      identity.ClickId,
		LandingUrl:   identity.LandingUrl,
		UtmJson:      identity.UtmJson,
		ConsentState: identity.ConsentState,
		CreatedTime:  now.Unix(),
		UpdatedTime:  now.Unix(),
	}
	if err := w.DB.Create(rec).Error; err != nil {
		log.Printf("站点 %d 写入统计身份关联失败：%v", w.Id, err)
	}
}

// RecordStatLogin 在登录成功后把当前匿名访问（cookie visitor/session）关联到登录用户：
//   - 最近 30 天内 user_id=0 且命中 session_id/visitor_id 的 stat_identity 行回填 user_id；
//     没有命中则新增一条身份关联；
//   - 回填最近 30 天相同标识的 stat_event.user_id（只更新 user_id=0 的事件）。
//
// 任何失败只记日志，不影响登录成功。
func (w *Website) RecordStatLogin(userId uint, visitorId, sessionId string) {
	if userId == 0 || w == nil || w.DB == nil {
		return
	}
	visitorId = statIdentityTrim64(visitorId)
	sessionId = statIdentityTrim64(sessionId)
	if visitorId == "" && sessionId == "" {
		return
	}
	if !w.statIdentityReady() {
		return
	}
	hasEvent, hasIdentity := w.statIdentityTables()
	if !hasEvent && !hasIdentity {
		return
	}
	now := time.Now()
	cutoff := now.Add(-time.Duration(statIdentityWindowDays) * 24 * time.Hour).Unix()
	// 服务端事件/身份写入同样遵守同意门控（§4.3）：
	// require_consent=true 时未显式 granted 一律不写；require_cookie_consent 下标注 cookie_free。
	cfg := w.GetStatisticSetting()
	resolved := w.resolveStatIdentity(visitorId, sessionId, now)
	rawConsent := strings.ToLower(strings.TrimSpace(resolved.ConsentState))
	identityConsent := "granted"
	if cfg != nil && cfg.RequireConsent {
		if rawConsent != "granted" {
			return
		}
	} else if cfg != nil && cfg.RequireCookieConsent && rawConsent != "granted" {
		identityConsent = "cookie_free"
	}
	cond, condArgs := statIdentityScopeCondition(w.DB, visitorId, sessionId)
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		if hasIdentity {
			where := dialect.Q(tx, "`user_id` = ? AND `updated_time` >= ?") + " AND " + cond
			args := append([]interface{}{0, cutoff}, condArgs...)
			res := tx.Model(&model.StatIdentity{}).Where(where, args...).Updates(map[string]interface{}{
				"user_id":      userId,
				"updated_time": now.Unix(),
			})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				rec := &model.StatIdentity{
					VisitorId:    visitorId,
					SessionId:    sessionId,
					UserId:       userId,
					ConsentState: identityConsent,
					CreatedTime:  now.Unix(),
					UpdatedTime:  now.Unix(),
				}
				if err := tx.Create(rec).Error; err != nil {
					return err
				}
			}
		}
		if hasEvent {
			where := dialect.Q(tx, "`user_id` = ? AND `event_at` >= ?") + " AND " + cond
			args := append([]interface{}{0, cutoff}, condArgs...)
			if err := tx.Model(&model.StatEvent{}).Where(where, args...).
				Updates(map[string]interface{}{"user_id": userId}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("站点 %d 登录身份关联失败：%v", w.Id, err)
	}
}

// statServerEventInput 是服务端生成业务事件（generate_lead / order_submit）的入参。
type statServerEventInput struct {
	EventName  string
	EventValue string
	PageType   string
	UserId     uint
	Ip         string
	UserAgent  string
	SiteHost   string
	Now        time.Time
	Identity   statIdentityResolved
}

// statServerEventID 生成服务端事件幂等键：`srv-<unixnano>-<8位随机hex>`（≤64 字符）。
// crypto/rand 失败时用时间戳尾数兜底。
func statServerEventID(now time.Time) string {
	if now.IsZero() {
		now = time.Now()
	}
	nanos := now.UnixNano()
	ts := strconv.FormatInt(nanos, 10)
	buf := make([]byte, 4)
	if _, err := cryptorand.Read(buf); err == nil {
		return fmt.Sprintf("srv-%s-%s", ts, hex.EncodeToString(buf))
	}
	suffix := nanos % 100000000
	if suffix < 0 {
		suffix = -suffix
	}
	return fmt.Sprintf("srv-%s-%08d", ts, suffix)
}

// buildStatServerEvent 构造服务端业务事件（纯构造，不写库；便于无 DB 单测）。
// 统计关闭、事件名非法、URL 无法归一化时返回 nil。
func buildStatServerEvent(w *Website, in statServerEventInput) *model.StatEvent {
	if w == nil {
		return nil
	}
	cfg := w.GetStatisticSetting()
	if cfg == nil || !cfg.Open {
		return nil
	}
	eventName := normalizeStatEventName(in.EventName)
	if eventName == "" {
		return nil
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	identity := in.Identity
	rawURL := strings.TrimSpace(identity.LandingUrl)
	if rawURL == "" && w.System != nil {
		if base := strings.TrimSpace(w.System.BaseUrl); base != "" {
			rawURL = strings.TrimRight(base, "/") + "/"
		}
	}
	if rawURL == "" {
		if host := strings.Trim(strings.TrimSpace(in.SiteHost), "/"); host != "" {
			rawURL = "https://" + host + "/"
		}
	}
	if rawURL == "" {
		return nil
	}
	full, urlPath, urlKey := NormalizeStatURL(rawURL)
	if urlKey == "" || full == "" {
		return nil
	}

	ip := strings.TrimSpace(in.Ip)
	secret := w.EnsureStatisticSecret()
	ipHash := ""
	if ip != "" {
		ipHash = statHMAC(secret, ip)
	}
	// 服务端事件遵守与 BuildStatEvent 相同的同意门控（§4.3）：
	// require_consent=true 时只接受显式 granted（空值/未知/denied 丢弃）；
	// require_cookie_consent=true 且未同意时按 cookie_free 落库（不采信客户端 visitor_id）。
	rawConsent := strings.ToLower(strings.TrimSpace(identity.ConsentState))
	var consent string
	switch {
	case cfg.RequireConsent:
		if rawConsent != "granted" {
			return nil
		}
		consent = "granted"
	case cfg.RequireCookieConsent:
		if rawConsent == "granted" {
			consent = "granted"
		} else {
			consent = "cookie_free"
		}
	default:
		consent = "granted"
	}
	dayKey := StatDayKey(now, w.statLocation())
	visitorID := statIdentityTrim64(identity.VisitorId)
	visitorHash := statIdentityTrim64(identity.VisitorHash)
	sessionID := statIdentityTrim64(identity.SessionId)
	if consent != "granted" {
		visitorID = ""
		if visitorHash == "" {
			visitorHash = statVisitorHash(secret, w.Id, ip, in.UserAgent, dayKey)
		}
	}
	device := library.GetDevice(in.UserAgent)
	browser, osName := statBrowserOS(in.UserAgent)
	eventAt := now.Unix()

	return &model.StatEvent{
		EventId:      statServerEventID(now),
		EventName:    eventName,
		EventValue:   statTruncateRunes(strings.TrimSpace(in.EventValue), statMaxField),
		VisitorId:    visitorID,
		VisitorHash:  visitorHash,
		SessionId:    sessionID,
		Url:          full,
		UrlKey:       urlKey,
		UrlPath:      urlPath,
		PageId:       identity.PageId,
		PageType:     statTruncateRunes(strings.ToLower(strings.TrimSpace(in.PageType)), 20),
		UserId:       in.UserId,
		Referrer:     statTruncateRunes(strings.TrimSpace(identity.Referrer), statMaxReferer),
		ReferrerHost: statTruncateRunes(strings.TrimSpace(identity.ReferrerHost), 120),
		Channel:      statTruncateRunes(strings.TrimSpace(identity.Channel), 16),
		UtmSource:    statTruncateRunes(identity.UtmSource, 120),
		UtmMedium:    statTruncateRunes(identity.UtmMedium, 120),
		UtmCampaign:  statTruncateRunes(identity.UtmCampaign, 120),
		UtmContent:   statTruncateRunes(identity.UtmContent, 120),
		UtmTerm:      statTruncateRunes(identity.UtmTerm, 120),
		Platform:     statTruncateRunes(identity.Platform, 20),
		ClickId:      statTruncateRunes(identity.ClickId, statMaxClickID),
		Device:       device,
		Browser:      browser,
		Os:           osName,
		Ip:           MaskStatIP(ip, cfg.IpMode),
		IpHash:       ipHash,
		UaHash:       statMD5(in.UserAgent),
		ConsentState: consent,
		EventAt:      eventAt,
		CreatedTime:  eventAt,
		DayKey:       dayKey,
	}
}

// insertStatServerEvent 校验并写入一条服务端业务事件；重复 event_id 或失败只记日志。
func (w *Website) insertStatServerEvent(in statServerEventInput) *model.StatEvent {
	if w == nil || w.DB == nil {
		return nil
	}
	rec := buildStatServerEvent(w, in)
	if rec == nil {
		return nil
	}
	if !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return nil
	}
	if err := w.DB.Create(rec).Error; err != nil {
		if !dialect.Of(w.DB).IsDuplicateKey(err) {
			log.Printf("站点 %d 写入服务端统计事件 %s 失败：%v", w.Id, rec.EventName, err)
		}
		return nil
	}
	return rec
}

// RecordStatGuestbook 在留言保存成功后写入访问归因：
//   - 回填 guestbook 的归因列（只更新这些列，不改 Status/UpdatedTime）；
//   - 插入 stat_identity（LeadId = guestbook.Id）；
//   - 生成服务端事件 generate_lead（page_type=guestbook）。
//
// 失败只记日志，不影响留言提交成功。注意 gb.Ip 是 controller 用 ctx.RemoteAddr()
// 存的值（可能带端口、不可信），服务端事件 IP 只用入参 in.Ip。
func (w *Website) RecordStatGuestbook(gb *model.Guestbook, userId uint, visitorId, sessionId string, in StatEventInput) {
	if gb == nil || w == nil || w.DB == nil {
		return
	}
	// 表单隐藏字段（P2）：统计关闭时仍允许仅凭表单隐藏字段回填留言归因列。
	form := conversionFormFields(in.Form)
	if !w.statIdentityReady() && len(form) == 0 {
		return
	}
	hasEvent, hasIdentity := w.statIdentityTables()
	if !hasEvent && !hasIdentity && len(form) == 0 {
		return
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	visitorId = statIdentityTrim64(visitorId)
	sessionId = statIdentityTrim64(sessionId)
	identity := w.resolveStatIdentity(visitorId, sessionId, now)
	applyConversionFormFields(&identity, form)
	if sessionId != "" {
		identity.SessionId = sessionId
	}
	gb.VisitorHash = identity.VisitorHash
	gb.SessionId = identity.SessionId
	gb.ClickId = identity.ClickId
	gb.LandingUrl = identity.LandingUrl
	gb.UtmJson = identity.UtmJson
	gb.ConsentState = identity.ConsentState
	gb.LeadStage = "lead"
	if gb.Id > 0 {
		err := w.DB.Model(&model.Guestbook{}).Where(dialect.Q(w.DB, "`id` = ?"), gb.Id).
			UpdateColumns(map[string]interface{}{
				"visitor_hash":  gb.VisitorHash,
				"session_id":    gb.SessionId,
				"click_id":      gb.ClickId,
				"landing_url":   gb.LandingUrl,
				"utm_json":      gb.UtmJson,
				"consent_state": gb.ConsentState,
				"lead_stage":    gb.LeadStage,
			}).Error
		if err != nil {
			log.Printf("站点 %d 回填留言归因列失败（guestbook=%d）：%v", w.Id, gb.Id, err)
		}
	}
	if hasIdentity {
		w.insertStatIdentityRow(identity, userId, gb.Id, 0, now)
	}
	if hasEvent {
		w.insertStatServerEvent(statServerEventInput{
			EventName:  "generate_lead",
			EventValue: "",
			PageType:   "guestbook",
			UserId:     userId,
			Ip:         in.Ip,
			UserAgent:  in.UserAgent,
			SiteHost:   in.SiteHost,
			Now:        now,
			Identity:   identity,
		})
	}
	// 转化归因（P2）：物化 generate_lead 并入队平台回传；失败只记日志。
	w.SyncConversionLead(gb, userId, now)
}

// RecordStatOrder 在下单成功后写入访问归因：
//   - 回填 order 的归因列（UpdateColumns 只写这些列，跳过 Order 钩子/自动时间）；
//   - 插入 stat_identity（OrderId = order.Id）；
//   - 生成服务端事件 order_submit（page_type=order，EventValue=订单金额）。
//
// 失败只记日志，不影响下单成功。
func (w *Website) RecordStatOrder(order *model.Order, userId uint, visitorId, sessionId string, in StatEventInput) {
	if order == nil || w == nil || w.DB == nil {
		return
	}
	form := conversionFormFields(in.Form)
	if !w.statIdentityReady() && len(form) == 0 {
		return
	}
	hasEvent, hasIdentity := w.statIdentityTables()
	if !hasEvent && !hasIdentity && len(form) == 0 {
		return
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	visitorId = statIdentityTrim64(visitorId)
	sessionId = statIdentityTrim64(sessionId)
	identity := w.resolveStatIdentity(visitorId, sessionId, now)
	applyConversionFormFields(&identity, form)
	if sessionId != "" {
		identity.SessionId = sessionId
	}
	order.VisitorHash = identity.VisitorHash
	order.SessionId = identity.SessionId
	order.ClickId = identity.ClickId
	order.LandingUrl = identity.LandingUrl
	order.UtmJson = identity.UtmJson
	order.ConsentState = identity.ConsentState
	if order.Id > 0 {
		err := w.DB.Model(&model.Order{}).Where(dialect.Q(w.DB, "`id` = ?"), order.Id).
			UpdateColumns(map[string]interface{}{
				"visitor_hash":  order.VisitorHash,
				"session_id":    order.SessionId,
				"click_id":      order.ClickId,
				"landing_url":   order.LandingUrl,
				"utm_json":      order.UtmJson,
				"consent_state": order.ConsentState,
			}).Error
		if err != nil {
			log.Printf("站点 %d 回填订单归因列失败（order=%d）：%v", w.Id, order.Id, err)
		}
	}
	if hasIdentity {
		w.insertStatIdentityRow(identity, userId, 0, order.Id, now)
	}
	if hasEvent {
		w.insertStatServerEvent(statServerEventInput{
			EventName:  "order_submit",
			EventValue: strconv.FormatInt(order.Amount, 10),
			PageType:   "order",
			UserId:     userId,
			Ip:         in.Ip,
			UserAgent:  in.UserAgent,
			SiteHost:   in.SiteHost,
			Now:        now,
			Identity:   identity,
		})
	}
	// 转化归因（P2）：物化 order_submit 并入队平台回传；失败只记日志。
	w.SyncConversionOrder(order, userId, now)
}

// ===== 内容表现（文章/产品 → 浏览、线索、订单） =====

// StatContentRow 是内容表现报表行：按 page_id（archives.id）聚合浏览与线索/订单数。
type StatContentRow struct {
	PageId   uint   `json:"page_id"`
	UrlPath  string `json:"url_path"`
	Title    string `json:"title"`
	Pv       int64  `json:"pv"`
	Visitors int64  `json:"visitors"`
	Leads    int64  `json:"leads"`
	Orders   int64  `json:"orders"`
}

type statContentAggRow struct {
	PageId   uint   `gorm:"column:page_id"`
	UrlPath  string `gorm:"column:url_path"`
	Pv       int64  `gorm:"column:pv"`
	Visitors int64  `gorm:"column:visitors"`
}

type statContentCountRow struct {
	PageId uint  `gorm:"column:page_id"`
	Cnt    int64 `gorm:"column:cnt"`
}

func statContentMetric(row StatContentRow, key string) int64 {
	switch key {
	case "visitors":
		return row.Visitors
	case "leads":
		return row.Leads
	case "orders":
		return row.Orders
	default:
		return row.Pv
	}
}

// GetStatContentReport 返回内容表现报表：读 stat_page_daily 聚合 PV/访客，再按
// stat_identity（created_time 落在日期范围内）统计每个 page_id 的去重线索/订单数。
// 支持关键词（url_path LIKE）、排序白名单 pv|visitors|leads|orders 与分页。
func (w *Website) GetStatContentReport(startDay, endDay uint, keyword, orderBy, order string, current, pageSize int) ([]StatContentRow, int64) {
	rows := []StatContentRow{}
	if !w.statIdentityReady() {
		return rows, 0
	}
	if !w.DB.Migrator().HasTable(&model.StatPageDaily{}) {
		return rows, 0
	}
	if current < 1 {
		current = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 200 {
		pageSize = 200
	}

	where := dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ? AND `page_id` > ?")
	args := []interface{}{startDay, endDay, 0}
	keyword = strings.TrimSpace(keyword)
	if keyword != "" {
		where += " AND " + dialect.Like(w.DB, "`url_path` LIKE ?")
		args = append(args, "%"+keyword+"%")
	}

	var aggs []statContentAggRow
	// stat_page_daily 是 (day_key, url_key) 粒度，同一 page_id 可能有多个路径（如带
	// 不同 query 的归一化路径），这里按 page_id 聚合，路径取 MIN(url_path) 代表。
	err := w.DB.Model(&model.StatPageDaily{}).Where(where, args...).
		Select("page_id, MIN(url_path) AS url_path, SUM(pv) AS pv, SUM(visitors) AS visitors").
		Group("page_id").Limit(5000).Scan(&aggs).Error
	if err != nil {
		log.Printf("站点 %d 查询内容表现聚合失败：%v", w.Id, err)
		return rows, 0
	}
	if len(aggs) == 0 {
		return rows, 0
	}

	ids := make([]uint, 0, len(aggs))
	rowIndex := make(map[uint]int, len(aggs))
	for _, a := range aggs {
		if a.PageId == 0 {
			continue
		}
		rowIndex[a.PageId] = len(rows)
		ids = append(ids, a.PageId)
		rows = append(rows, StatContentRow{
			PageId:   a.PageId,
			UrlPath:  a.UrlPath,
			Pv:       a.Pv,
			Visitors: a.Visitors,
		})
	}
	if len(rows) == 0 {
		return rows, 0
	}

	// 线索/订单来自 stat_identity，时间窗口按站点时区换算的 [startDay 00:00, endDay+1 00:00)。
	if w.DB.Migrator().HasTable(&model.StatIdentity{}) {
		loc := w.statLocation()
		startTime, okStart := StatDayTime(startDay, loc)
		endTime, okEnd := StatDayTime(endDay, loc)
		if okStart && okEnd {
			rangeWhere := dialect.Q(w.DB, "`page_id` IN ? AND `created_time` >= ? AND `created_time` < ?")
			rangeArgs := []interface{}{ids, startTime.Unix(), endTime.AddDate(0, 0, 1).Unix()}
			var leadRows []statContentCountRow
			if err := w.DB.Model(&model.StatIdentity{}).
				Where(dialect.Q(w.DB, "`lead_id` > ?"), 0).Where(rangeWhere, rangeArgs...).
				Select("page_id, COUNT(DISTINCT lead_id) AS cnt").Group("page_id").
				Scan(&leadRows).Error; err != nil {
				log.Printf("站点 %d 查询内容线索数失败：%v", w.Id, err)
			} else {
				for _, r := range leadRows {
					if idx, ok := rowIndex[r.PageId]; ok {
						rows[idx].Leads = r.Cnt
					}
				}
			}
			var orderRows []statContentCountRow
			if err := w.DB.Model(&model.StatIdentity{}).
				Where(dialect.Q(w.DB, "`order_id` > ?"), 0).Where(rangeWhere, rangeArgs...).
				Select("page_id, COUNT(DISTINCT order_id) AS cnt").Group("page_id").
				Scan(&orderRows).Error; err != nil {
				log.Printf("站点 %d 查询内容订单数失败：%v", w.Id, err)
			} else {
				for _, r := range orderRows {
					if idx, ok := rowIndex[r.PageId]; ok {
						rows[idx].Orders = r.Cnt
					}
				}
			}
		}
	}

	// 标题：archives.id → title（表不存在/查询失败忽略，标题留空）。
	if w.DB.Migrator().HasTable(&model.Archive{}) {
		var titles []struct {
			Id    uint   `gorm:"column:id"`
			Title string `gorm:"column:title"`
		}
		if err := w.DB.Model(&model.Archive{}).Where(dialect.Q(w.DB, "`id` IN ?"), ids).
			Select("id, title").Find(&titles).Error; err == nil {
			titleMap := make(map[uint]string, len(titles))
			for _, t := range titles {
				titleMap[t.Id] = t.Title
			}
			for i := range rows {
				rows[i].Title = titleMap[rows[i].PageId]
			}
		}
	}

	orderKey := strings.ToLower(strings.TrimSpace(orderBy))
	switch orderKey {
	case "pv", "visitors", "leads", "orders":
	default:
		orderKey = "pv"
	}
	asc := strings.EqualFold(strings.TrimSpace(order), "asc")
	sort.SliceStable(rows, func(i, j int) bool {
		a := statContentMetric(rows[i], orderKey)
		b := statContentMetric(rows[j], orderKey)
		if a != b {
			if asc {
				return a < b
			}
			return a > b
		}
		return rows[i].PageId < rows[j].PageId
	})

	total := int64(len(rows))
	start := (current - 1) * pageSize
	if start >= len(rows) {
		return []StatContentRow{}, total
	}
	end := start + pageSize
	if end > len(rows) {
		end = len(rows)
	}
	return rows[start:end], total
}

// ===== 隐私请求（§8：按访客导出/删除、清空原始事件） =====

// statAppendUnique 追加去重后的非空字符串（trim 后），保持首次出现顺序。
func statAppendUnique(list []string, values ...string) []string {
	seen := make(map[string]struct{}, len(list)+len(values))
	for _, v := range list {
		seen[v] = struct{}{}
	}
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		list = append(list, v)
	}
	return list
}

// statVisitorScope 统一解析隐私请求的访客标识范围。
// 至少需要一个标识（visitor_id / visitor_hash / session_id / phone），否则报错。
// phone 会映射到 guestbook.contact 关联的留言，再经其 session_id 与 stat_identity.lead_id
// 反查访问侧标识；不删除留言/订单本身。
func (w *Website) statVisitorScope(req request.StatVisitorRequest) (visitorIds, visitorHashes, sessionIds []string, err error) {
	visitorId := statIdentityTrim64(req.VisitorId)
	visitorHash := statIdentityTrim64(req.VisitorHash)
	sessionId := statIdentityTrim64(req.SessionId)
	phone := strings.TrimSpace(req.Phone)
	if visitorId == "" && visitorHash == "" && sessionId == "" && phone == "" {
		return nil, nil, nil, errors.New("请提供访客标识")
	}
	visitorIds = statAppendUnique(visitorIds, visitorId)
	visitorHashes = statAppendUnique(visitorHashes, visitorHash)
	sessionIds = statAppendUnique(sessionIds, sessionId)

	if phone != "" && w != nil && w.DB != nil && w.DB.Migrator().HasTable(&model.Guestbook{}) {
		type guestbookLeadRow struct {
			Id        uint   `gorm:"column:id"`
			SessionId string `gorm:"column:session_id"`
		}
		var rows []guestbookLeadRow
		err := w.DB.Model(&model.Guestbook{}).Where(dialect.Q(w.DB, "`contact` = ?"), phone).
			Select("id, session_id").Limit(statIdentityMaxExportRows).Scan(&rows).Error
		if err != nil && dialect.IsUnknownColumn(err) {
			// 迁移未补齐新列时退化为只取留言 id。
			rows = nil
			var idRows []guestbookLeadRow
			if err2 := w.DB.Model(&model.Guestbook{}).Where(dialect.Q(w.DB, "`contact` = ?"), phone).
				Select("id").Limit(statIdentityMaxExportRows).Scan(&idRows).Error; err2 == nil {
				rows = idRows
				err = nil
			}
		}
		if err != nil {
			log.Printf("站点 %d 按手机号查询留言失败：%v", w.Id, err)
		} else {
			leadIds := make([]uint, 0, len(rows))
			for _, r := range rows {
				if r.Id > 0 {
					leadIds = append(leadIds, r.Id)
				}
				sessionIds = statAppendUnique(sessionIds, statIdentityTrim64(r.SessionId))
			}
			if len(leadIds) > 0 && w.DB.Migrator().HasTable(&model.StatIdentity{}) {
				var idents []struct {
					VisitorId   string `gorm:"column:visitor_id"`
					VisitorHash string `gorm:"column:visitor_hash"`
					SessionId   string `gorm:"column:session_id"`
				}
				if err := w.DB.Model(&model.StatIdentity{}).Where(dialect.Q(w.DB, "`lead_id` IN ?"), leadIds).
					Select("visitor_id, visitor_hash, session_id").Limit(statIdentityMaxExportRows).Scan(&idents).Error; err != nil {
					log.Printf("站点 %d 按留言查询身份关联失败：%v", w.Id, err)
				} else {
					for _, r := range idents {
						visitorIds = statAppendUnique(visitorIds, statIdentityTrim64(r.VisitorId))
						visitorHashes = statAppendUnique(visitorHashes, statIdentityTrim64(r.VisitorHash))
						sessionIds = statAppendUnique(sessionIds, statIdentityTrim64(r.SessionId))
					}
				}
			}
		}
	}

	if len(visitorIds) == 0 && len(visitorHashes) == 0 && len(sessionIds) == 0 {
		return nil, nil, nil, errors.New("未找到匹配的访客记录")
	}
	return visitorIds, visitorHashes, sessionIds, nil
}

// statVisitorScopeWhere 构造 (visitor_id IN ? OR visitor_hash IN ? OR session_id IN ?)。
func statVisitorScopeWhere(db *gorm.DB, visitorIds, visitorHashes, sessionIds []string) (string, []interface{}) {
	var conds []string
	var args []interface{}
	if len(visitorIds) > 0 {
		conds = append(conds, dialect.Q(db, "`visitor_id` IN ?"))
		args = append(args, visitorIds)
	}
	if len(visitorHashes) > 0 {
		conds = append(conds, dialect.Q(db, "`visitor_hash` IN ?"))
		args = append(args, visitorHashes)
	}
	if len(sessionIds) > 0 {
		conds = append(conds, dialect.Q(db, "`session_id` IN ?"))
		args = append(args, sessionIds)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return "(" + strings.Join(conds, " OR ") + ")", args
}

// StatVisitorExport 是按访客导出的隐私请求结果（原始事件与身份关联均脱敏）。
type StatVisitorExport struct {
	Events          []model.StatEvent    `json:"events"`
	Identities      []model.StatIdentity `json:"identities"`
	TotalEvents     int                  `json:"total_events"`
	TotalIdentities int                  `json:"total_identities"`
}

// ExportStatVisitor 导出与指定访客标识匹配的原始事件与身份关联（最多 5000 条）。
// 导出的事件副本做 IP 掩码并清空 ip_hash；统计关闭或表缺失返回空结构（不是错误）。
func (w *Website) ExportStatVisitor(req request.StatVisitorRequest) (*StatVisitorExport, error) {
	exp := &StatVisitorExport{
		Events:     []model.StatEvent{},
		Identities: []model.StatIdentity{},
	}
	visitorIds, visitorHashes, sessionIds, err := w.statVisitorScope(req)
	if err != nil {
		return nil, err
	}
	if w == nil || w.DB == nil {
		return exp, nil
	}
	where, args := statVisitorScopeWhere(w.DB, visitorIds, visitorHashes, sessionIds)
	if where == "" {
		return exp, nil
	}
	if w.DB.Migrator().HasTable(&model.StatEvent{}) {
		var events []model.StatEvent
		if err := w.DB.Model(&model.StatEvent{}).Where(where, args...).
			Order(dialect.Q(w.DB, "`event_at` desc, `id` desc")).
			Limit(statIdentityMaxExportRows).Find(&events).Error; err != nil {
			log.Printf("站点 %d 导出访客事件失败：%v", w.Id, err)
		} else {
			for i := range events {
				events[i].Ip = MaskStatIP(events[i].Ip, config.StatisticIpModeMask)
				events[i].IpHash = ""
			}
			if events != nil {
				exp.Events = events
			}
		}
	}
	if w.DB.Migrator().HasTable(&model.StatIdentity{}) {
		var idents []model.StatIdentity
		if err := w.DB.Model(&model.StatIdentity{}).Where(where, args...).
			Order(dialect.Q(w.DB, "`updated_time` desc, `id` desc")).
			Limit(statIdentityMaxExportRows).Find(&idents).Error; err != nil {
			log.Printf("站点 %d 导出访客身份关联失败：%v", w.Id, err)
		} else if idents != nil {
			exp.Identities = idents
		}
	}
	exp.TotalEvents = len(exp.Events)
	exp.TotalIdentities = len(exp.Identities)
	return exp, nil
}

// deleteStatRowsInBatches 按 id 分批删除匹配行（双引擎兼容：PG 不支持 DELETE ... LIMIT，
// 因此先 SELECT id LIMIT N 再 DELETE WHERE id IN (...)）。最多 maxBatches 批，
// 超过上限时返回错误，提示调用方继续清理。
func (w *Website) deleteStatRowsInBatches(modelPtr interface{}, where string, args []interface{}, batchSize, maxBatches int) (int64, error) {
	if w == nil || w.DB == nil {
		return 0, nil
	}
	var deleted int64
	for i := 0; i < maxBatches; i++ {
		var ids []uint
		if err := w.DB.Model(modelPtr).Where(where, args...).
			Order(dialect.Q(w.DB, "`id` asc")).Limit(batchSize).Pluck("id", &ids).Error; err != nil {
			return deleted, err
		}
		if len(ids) == 0 {
			return deleted, nil
		}
		res := w.DB.Where(dialect.Q(w.DB, "`id` IN ?"), ids).Delete(modelPtr)
		if res.Error != nil {
			return deleted, res.Error
		}
		deleted += res.RowsAffected
		if len(ids) < batchSize {
			return deleted, nil
		}
	}
	return deleted, fmt.Errorf("待删除记录过多（已删除 %d 条），请稍后重试以继续清理", deleted)
}

// DeleteStatVisitor 删除与访客标识匹配的原始事件与身份关联（留言/订单本身不删除）。
// 返回准确删除条数；任何失败返回错误。
func (w *Website) DeleteStatVisitor(req request.StatVisitorRequest) (deletedEvents, deletedIdentities int64, err error) {
	visitorIds, visitorHashes, sessionIds, err := w.statVisitorScope(req)
	if err != nil {
		return 0, 0, err
	}
	if w == nil || w.DB == nil {
		return 0, 0, nil
	}
	where, args := statVisitorScopeWhere(w.DB, visitorIds, visitorHashes, sessionIds)
	if where == "" {
		return 0, 0, nil
	}
	if w.DB.Migrator().HasTable(&model.StatEvent{}) {
		deletedEvents, err = w.deleteStatRowsInBatches(&model.StatEvent{}, where, args, statIdentityDeleteBatch, statIdentityDeleteBatches)
		if err != nil {
			return deletedEvents, 0, err
		}
	}
	if w.DB.Migrator().HasTable(&model.StatIdentity{}) {
		deletedIdentities, err = w.deleteStatRowsInBatches(&model.StatIdentity{}, where, args, statIdentityDeleteBatch, statIdentityDeleteBatches)
		if err != nil {
			return deletedEvents, deletedIdentities, err
		}
	}
	return deletedEvents, deletedIdentities, nil
}

// ClearStatEvents 清空本站全部原始事件（stat_event）；聚合表（stat_daily 等）保留不动。
// 按 id 分批 5000 删除，最多 1000 批；超过上限返回错误说明。
func (w *Website) ClearStatEvents() (int64, error) {
	if w == nil || w.DB == nil {
		return 0, nil
	}
	if !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return 0, nil
	}
	deleted, err := w.deleteStatRowsInBatches(&model.StatEvent{}, dialect.Q(w.DB, "`id` > ?"), []interface{}{0}, statClearEventBatch, statClearEventBatches)
	if err != nil {
		return deleted, fmt.Errorf("清空原始统计事件未完成：%v", err)
	}
	return deleted, nil
}

// StatVisitorPreview 是自助请求权的只读预览结果（导出/删除前核对命中范围）。
type StatVisitorPreview struct {
	MatchedEvents     int64 `json:"matched_events"`
	MatchedIdentities int64 `json:"matched_identities"`
	MatchedGuestbooks int64 `json:"matched_guestbooks"`
	MatchedOrders     int64 `json:"matched_orders"`
}

// PreviewStatVisitor 是自助请求权的只读预览（P3）：
// 按访客标识统计将被导出/删除的数据量，供操作前核对范围。
// 不修改任何数据；表缺失按 0 计（不是错误）。
func (w *Website) PreviewStatVisitor(req request.StatVisitorRequest) (*StatVisitorPreview, error) {
	preview := &StatVisitorPreview{}
	visitorIds, visitorHashes, sessionIds, err := w.statVisitorScope(req)
	if err != nil {
		return nil, err
	}
	if w == nil || w.DB == nil {
		return preview, nil
	}
	where, args := statVisitorScopeWhere(w.DB, visitorIds, visitorHashes, sessionIds)
	if where == "" {
		return preview, nil
	}
	if w.DB.Migrator().HasTable(&model.StatEvent{}) {
		w.DB.Model(&model.StatEvent{}).Where(where, args...).Count(&preview.MatchedEvents)
	}
	if w.DB.Migrator().HasTable(&model.StatIdentity{}) {
		w.DB.Model(&model.StatIdentity{}).Where(where, args...).Count(&preview.MatchedIdentities)
	}
	// 留言/订单表只有 visitor_hash / session_id 列（没有 visitor_id）。
	// visitor_id 范围经 stat_identity 反查 lead_id/order_id 与 hash/session 后再计数；
	// 留言/订单本身不在删除范围，此处仅展示关联数量以便人工评估。
	gbHashes := visitorHashes
	gbSessions := sessionIds
	var leadIds, orderIds []uint
	if w.DB.Migrator().HasTable(&model.StatIdentity{}) {
		var idents []struct {
			VisitorHash string `gorm:"column:visitor_hash"`
			SessionId   string `gorm:"column:session_id"`
			LeadId      uint   `gorm:"column:lead_id"`
			OrderId     uint   `gorm:"column:order_id"`
		}
		if err := w.DB.Model(&model.StatIdentity{}).Where(where, args...).
			Select("visitor_hash, session_id, lead_id, order_id").
			Limit(statIdentityMaxExportRows).Scan(&idents).Error; err == nil {
			for _, r := range idents {
				gbHashes = statAppendUnique(gbHashes, r.VisitorHash)
				gbSessions = statAppendUnique(gbSessions, r.SessionId)
				if r.LeadId > 0 {
					leadIds = append(leadIds, r.LeadId)
				}
				if r.OrderId > 0 {
					orderIds = append(orderIds, r.OrderId)
				}
			}
		}
	}
	relWhere := func(ids []uint) (string, []interface{}) {
		var conds []string
		var relArgs []interface{}
		if len(gbHashes) > 0 {
			conds = append(conds, dialect.Q(w.DB, "`visitor_hash` IN ?"))
			relArgs = append(relArgs, gbHashes)
		}
		if len(gbSessions) > 0 {
			conds = append(conds, dialect.Q(w.DB, "`session_id` IN ?"))
			relArgs = append(relArgs, gbSessions)
		}
		if len(ids) > 0 {
			conds = append(conds, dialect.Q(w.DB, "`id` IN ?"))
			relArgs = append(relArgs, ids)
		}
		if len(conds) == 0 {
			return "", nil
		}
		return "(" + strings.Join(conds, " OR ") + ")", relArgs
	}
	if w.DB.Migrator().HasTable(&model.Guestbook{}) {
		if cond, condArgs := relWhere(leadIds); cond != "" {
			w.DB.Model(&model.Guestbook{}).Where(cond, condArgs...).Count(&preview.MatchedGuestbooks)
		}
	}
	if w.DB.Migrator().HasTable(&model.Order{}) {
		if cond, condArgs := relWhere(orderIds); cond != "" {
			w.DB.Model(&model.Order{}).Where(cond, condArgs...).Count(&preview.MatchedOrders)
		}
	}
	return preview, nil
}
