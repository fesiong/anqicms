package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// 广告转化归因与回传（P2）核心：触点捕获、同意记录、归因物化、回传入队、线索人工判定。
//
// 链路（doc/DEEP_RESEARCH_广告咨询转化归因.md §5.2/§5.3/§8 P1-P2）：
//
//	采集事件(pageview 带 click ID/UTM) → conversion_touch
//	登录/留言/下单成功 → stat_identity + stat_event → conversion_attribution
//	                                             ↘ conversion_postback（按平台一行，异步 worker 派发）
//	反垃圾两段式：Akismet 启用时回传先 hold，审核完成 ReleaseConversionLead 后放行或取消；
//	后台人工标记「有效/无效」→ qualify_lead / disqualify_lead + 负向回传（仅国内平台）。
//
// 所有写入点失败只记日志，不影响主业务流程（留言/下单/登录/采集响应）。

const (
	// conversionTouchPageSize 等分页默认值。
	conversionReportDefaultPageSize = 20
	conversionReportMaxPageSize     = 200
	// conversionAttrWindowTolerance 是事件时间相对触点时间的未来容差（时钟偏移）。
	conversionAttrWindowTolerance = 300
)

// conversionConvertInput 是一次转化事件（generate_lead / qualify_lead / disqualify_lead / order_submit）
// 物化归因所需的全部素材；字段来自 guestbook/order 的身份回填列（P1）或 admin 人工判定。
type conversionConvertInput struct {
	ConversionName string
	LeadId         uint
	OrderId        uint
	UserId         uint
	EventId        string // 为空时按 conversionEventID 生成确定性 id
	VisitorHash    string
	SessionId      string
	ClickId        string
	Platform       string
	ConsentState   string
	LandingUrl     string
	UtmJson        string
	ValueCents     int64
	Currency       string
	EventAt        time.Time
	EventValue     string // 写入 stat_event.event_value（如无效原因）
}

// conversionEventID 生成确定性的转化事件 id（≤64 字符，写入 stat_event.event_id 与回传去重键）：
// `conv-<conversion>-lead-<id>` 或 `conv-<conversion>-order-<id>`。重复物化/重试复用同一 id。
func conversionEventID(conversionName string, leadId, orderId uint) string {
	id := fmt.Sprintf("conv-%s-lead-%d", conversionName, leadId)
	if orderId > 0 {
		id = fmt.Sprintf("conv-%s-order-%d", conversionName, orderId)
	}
	return statTruncateRunes(id, 64)
}

// conversionClickKey 是 click_id 的索引键：md5(platform|click_id)（click_id 列宽 1024 不建索引）。
// clickId 为空返回空串。
func conversionClickKey(platform, clickId string) string {
	clickId = strings.TrimSpace(clickId)
	if clickId == "" {
		return ""
	}
	return statMD5(strings.TrimSpace(platform) + "|" + clickId)
}

// conversionFormFields 从留言表单原始字段中提取转化归因隐藏字段（_aq_ 前缀优先，
// 兼容无前缀的 click_id/utm_* 手工集成）。只接受已知键，避免污染自定义表单字段。
func conversionFormFields(form map[string]string) map[string]string {
	if len(form) == 0 {
		return nil
	}
	// 刻意不接受 consent_state：表单隐藏字段来自客户端，不能自报广告同意。
	names := []string{
		"click_id", "platform", "landing_url",
		"utm_source", "utm_medium", "utm_campaign", "utm_content", "utm_term",
		"visitor_id", "session_id", "event_id",
	}
	out := make(map[string]string, len(names))
	for _, name := range names {
		v := strings.TrimSpace(form["_aq_"+name])
		if v == "" {
			v = strings.TrimSpace(form[name])
		}
		if v != "" {
			out[name] = statTruncateRunes(v, 1024)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// applyConversionFormFields 把表单隐藏字段覆盖到服务端解析出的身份归因上。
// 隐藏字段来源不可信（仅用于运营归因，不作为合规举证），且只在服务端事件缺失时兜底：
// 服务端已解析出的 click_id/UTM 优先，避免客户端伪造覆盖真实第一方采集结果。
func applyConversionFormFields(res *statIdentityResolved, form map[string]string) {
	if res == nil || len(form) == 0 {
		return
	}
	if res.ClickId == "" {
		res.ClickId = statTruncateRunes(form["click_id"], statMaxClickID)
	}
	if res.Platform == "" {
		res.Platform = statTruncateRunes(strings.ToLower(form["platform"]), 20)
	}
	if res.LandingUrl == "" {
		res.LandingUrl = statTruncateRunes(form["landing_url"], 1000)
	}
	if res.UtmSource == "" {
		res.UtmSource = statTruncateRunes(form["utm_source"], 120)
	}
	if res.UtmMedium == "" {
		res.UtmMedium = statTruncateRunes(form["utm_medium"], 120)
	}
	if res.UtmCampaign == "" {
		res.UtmCampaign = statTruncateRunes(form["utm_campaign"], 120)
	}
	if res.UtmContent == "" {
		res.UtmContent = statTruncateRunes(form["utm_content"], 120)
	}
	if res.UtmTerm == "" {
		res.UtmTerm = statTruncateRunes(form["utm_term"], 120)
	}
	if res.UtmJson == "" {
		res.UtmJson = statIdentityUtmJSON(res.UtmSource, res.UtmMedium, res.UtmCampaign, res.UtmContent, res.UtmTerm)
	}
	if res.VisitorId == "" {
		res.VisitorId = statIdentityTrim64(form["visitor_id"])
	}
	if res.SessionId == "" {
		res.SessionId = statIdentityTrim64(form["session_id"])
	}
}

// buildConversionTouch 由一条 pageview 事件构造触点（纯函数，不写库）。
// 没有任何 click ID 或 UTM 时返回 nil（普通自然流量只进 stat_event，不入触点表）。
func buildConversionTouch(ev *model.StatEvent, now time.Time) *model.ConversionTouch {
	if ev == nil || ev.EventName != StatEventPageView {
		return nil
	}
	clickId := strings.TrimSpace(ev.ClickId)
	utm := strings.TrimSpace(ev.UtmSource) + "|" + strings.TrimSpace(ev.UtmMedium) + "|" +
		strings.TrimSpace(ev.UtmCampaign) + "|" + strings.TrimSpace(ev.UtmContent) + "|" + strings.TrimSpace(ev.UtmTerm)
	hasUtm := strings.Trim(utm, "|") != ""
	if clickId == "" && !hasUtm {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	platform := strings.TrimSpace(ev.Platform)
	clickKey := conversionClickKey(platform, clickId)
	visitorId := statIdentityTrim64(ev.VisitorId)
	visitorHash := strings.TrimSpace(ev.VisitorHash)
	sessionId := statIdentityTrim64(ev.SessionId)
	var touchKey string
	switch {
	case clickKey != "":
		touchKey = clickKey
	default:
		visitorKey := visitorHash
		if visitorKey == "" {
			visitorKey = visitorId
		}
		if visitorKey == "" {
			visitorKey = sessionId
		}
		// UTM 触点按「访客(或会话)+UTM+日键」去重：同一落地页重复刷新只算一个触点。
		touchKey = statMD5("utm|" + visitorKey + "|" + utm + "|" + strconv.FormatUint(uint64(ev.DayKey), 10))
	}
	clickedAt := ev.EventAt
	if clickedAt <= 0 {
		clickedAt = now.Unix()
	}
	return &model.ConversionTouch{
		TouchKey:     touchKey,
		Platform:     statTruncateRunes(platform, 20),
		ClickKey:     clickKey,
		ClickId:      statTruncateRunes(clickId, 1024),
		VisitorId:    visitorId,
		VisitorHash:  visitorHash,
		SessionId:    sessionId,
		LandingUrl:   statTruncateRunes(strings.TrimSpace(ev.Url), 1000),
		Referer:      statTruncateRunes(strings.TrimSpace(ev.Referrer), 1000),
		UtmSource:    statTruncateRunes(strings.TrimSpace(ev.UtmSource), 120),
		UtmMedium:    statTruncateRunes(strings.TrimSpace(ev.UtmMedium), 120),
		UtmCampaign:  statTruncateRunes(strings.TrimSpace(ev.UtmCampaign), 120),
		UtmContent:   statTruncateRunes(strings.TrimSpace(ev.UtmContent), 120),
		UtmTerm:      statTruncateRunes(strings.TrimSpace(ev.UtmTerm), 120),
		UtmJson:      statIdentityUtmJSON(ev.UtmSource, ev.UtmMedium, ev.UtmCampaign, ev.UtmContent, ev.UtmTerm),
		CountryCode:  statTruncateRunes(strings.TrimSpace(ev.Country), 16),
		IpHash:       ev.IpHash,
		UaHash:       ev.UaHash,
		ConsentState: statTruncateRunes(strings.TrimSpace(ev.ConsentState), 16),
		ClickedAt:    clickedAt,
		CreatedTime:  now.Unix(),
		UpdatedTime:  now.Unix(),
	}
}

// RecordConversionTouch 在 pageview 事件入库后捕获触点（click ID 或 UTM）。
// 只有转化总开关 Open=true 且表存在时才写入；失败只记日志。
func (w *Website) RecordConversionTouch(ev *model.StatEvent) {
	if w == nil || w.DB == nil || ev == nil {
		return
	}
	cfg := w.GetConversionSetting()
	if cfg == nil || !cfg.Open {
		return
	}
	if !w.DB.Migrator().HasTable(&model.ConversionTouch{}) {
		return
	}
	now := time.Unix(ev.CreatedTime, 0)
	if ev.CreatedTime <= 0 {
		now = time.Now()
	}
	touch := buildConversionTouch(ev, now)
	if touch == nil || touch.TouchKey == "" {
		return
	}
	var existing model.ConversionTouch
	err := w.DB.Where(dialect.Q(w.DB, "`touch_key` = ?"), touch.TouchKey).Take(&existing).Error
	if err == nil && existing.Id > 0 {
		// 同触点重复上报：刷新可变元数据，保留首次点击时间（首触/末触都以首次看到该 click 的时间为准）。
		updates := map[string]interface{}{
			"visitor_id":    touch.VisitorId,
			"visitor_hash":  touch.VisitorHash,
			"session_id":    touch.SessionId,
			"landing_url":   touch.LandingUrl,
			"referer":       touch.Referer,
			"utm_json":      touch.UtmJson,
			"consent_state": touch.ConsentState,
			"updated_time":  touch.UpdatedTime,
		}
		if existing.ClickedAt == 0 && touch.ClickedAt > 0 {
			updates["clicked_at"] = touch.ClickedAt
		}
		if err := w.DB.Model(&model.ConversionTouch{}).Where(dialect.Q(w.DB, "`id` = ?"), existing.Id).
			UpdateColumns(updates).Error; err != nil {
			log.Printf("站点 %d 更新转化触点失败（touch=%s）：%v", w.Id, touch.TouchKey, err)
		}
		return
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("站点 %d 查询转化触点失败：%v", w.Id, err)
		return
	}
	if err := w.DB.Create(touch).Error; err != nil && !dialect.Of(w.DB).IsDuplicateKey(err) {
		log.Printf("站点 %d 写入转化触点失败：%v", w.Id, err)
	}
}

// RecordConversionConsent 追加一条同意状态记录（conversion_consent）。
//
// 只有明确 granted / denied 才入账；同一访客（优先 visitor_hash，其次 session_id）状态未变化时不重复追加。
// 注意：这是客户端声明（_aq_consent cookie）的留痕，用作运营审计，不等同于合规举证材料（§4.3）。
func (w *Website) RecordConversionConsent(visitorHash, sessionId, state, region, tc string, gpc bool, now time.Time) {
	if w == nil || w.DB == nil {
		return
	}
	// 转化功能关闭时不入账（与 RecordConversionTouch 一致）：避免仅开启统计的站点
	// 被写入同意记录。
	if cfg := w.GetConversionSetting(); cfg == nil || !cfg.Open {
		return
	}
	state = strings.ToLower(strings.TrimSpace(state))
	if state != "granted" && state != "denied" {
		return
	}
	visitorHash = statTruncateRunes(strings.TrimSpace(visitorHash), 64)
	sessionId = statIdentityTrim64(sessionId)
	if visitorHash == "" && sessionId == "" {
		return
	}
	if !w.DB.Migrator().HasTable(&model.ConversionConsent{}) {
		return
	}
	if now.IsZero() {
		now = time.Now()
	}
	var last model.ConversionConsent
	query := w.DB.Model(&model.ConversionConsent{})
	if visitorHash != "" {
		query = query.Where(dialect.Q(w.DB, "`visitor_hash` = ?"), visitorHash)
	} else {
		query = query.Where(dialect.Q(w.DB, "`session_id` = ?"), sessionId)
	}
	err := query.Order(dialect.Q(w.DB, "`id` desc")).Take(&last).Error
	if err == nil && last.Id > 0 && last.ConsentState == state {
		return
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("站点 %d 查询同意记录失败：%v", w.Id, err)
		return
	}
	rec := &model.ConversionConsent{
		VisitorHash:  visitorHash,
		SessionId:    sessionId,
		ConsentState: state,
		Region:       statTruncateRunes(strings.TrimSpace(region), 32),
		PurposesJson: fmt.Sprintf(`{"analytics_storage":%q,"ad_storage":%q}`, state, state),
		LegalBasis:   "consent",
		TcString:     statTruncateRunes(strings.TrimSpace(tc), 500),
		ProofJson:    `{"source":"client-cookie"}`,
		ConsentAt:    now.Unix(),
		CreatedTime:  now.Unix(),
	}
	if gpc {
		rec.GpcSignal = 1
	}
	if state == "denied" {
		rec.WithdrawnAt = now.Unix()
	}
	if err := w.DB.Create(rec).Error; err != nil && !dialect.Of(w.DB).IsDuplicateKey(err) {
		log.Printf("站点 %d 写入同意记录失败：%v", w.Id, err)
	}
}

// conversionKnownPlatformsClickKeys 返回给定 click_id 在所有已知平台下的 click_key 列表
// （guestbook/order 没存 platform，按索引键逐个探测，最多 8 次索引查询）。
func conversionKnownPlatformsClickKeys(clickId string) []string {
	clickId = strings.TrimSpace(clickId)
	if clickId == "" {
		return nil
	}
	keys := make([]string, 0, len(config.ConversionPlatformNames))
	for _, p := range config.ConversionPlatformNames {
		keys = append(keys, conversionClickKey(p, clickId))
	}
	return keys
}

// findConversionTouch 在归因窗口内查找该转化对应的触点。
//
// 规则（§5.2/§2.2）：click ID 触点优先（按 click_key 探测），其次按 visitor_hash/session_id
// 找窗口内触点；模型 last_click 取最近、first_click 取最早。窗口 [eventAt - windowDays, eventAt + 5m]。
func (w *Website) findConversionTouch(in conversionConvertInput, cfg *config.PluginConversionConfig) *model.ConversionTouch {
	if w == nil || w.DB == nil || cfg == nil {
		return nil
	}
	eventAt := in.EventAt
	if eventAt.IsZero() {
		eventAt = time.Now()
	}
	windowStart := eventAt.Add(-time.Duration(cfg.AttributionWindowDays) * 24 * time.Hour).Unix()
	windowEnd := eventAt.Unix() + conversionAttrWindowTolerance
	order := "`clicked_at` desc, `id` desc"
	if cfg.AttributionModel == config.ConversionModelFirstClick {
		order = "`clicked_at` asc, `id` asc"
	}
	// 1) click ID 命中优先（同一 click 的多次回访只算一个触点）。
	if keys := conversionKnownPlatformsClickKeys(in.ClickId); len(keys) > 0 {
		var touch model.ConversionTouch
		err := w.DB.Model(&model.ConversionTouch{}).
			Where(dialect.Q(w.DB, "`click_key` IN ? AND `clicked_at` >= ? AND `clicked_at` <= ?"), keys, windowStart, windowEnd).
			Order(dialect.Q(w.DB, "`clicked_at` desc, `id` desc")).
			Take(&touch).Error
		if err == nil && touch.Id > 0 {
			return &touch
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("站点 %d 按 click_id 查询触点失败：%v", w.Id, err)
		}
	}
	// 2) 按访客/会话找窗口内触点（UTM 落地或 click 触点）。
	visitorHash := strings.TrimSpace(in.VisitorHash)
	sessionId := statIdentityTrim64(in.SessionId)
	var conds []string
	var args []interface{}
	if visitorHash != "" {
		conds = append(conds, dialect.Q(w.DB, "`visitor_hash` = ?"))
		args = append(args, visitorHash)
	}
	if sessionId != "" {
		conds = append(conds, dialect.Q(w.DB, "`session_id` = ?"))
		args = append(args, sessionId)
	}
	if len(conds) > 0 {
		where := "(" + strings.Join(conds, " OR ") + ") AND " +
			dialect.Q(w.DB, "`clicked_at` >= ? AND `clicked_at` <= ?")
		args = append(args, windowStart, windowEnd)
		var touch model.ConversionTouch
		err := w.DB.Model(&model.ConversionTouch{}).Where(where, args...).
			Order(dialect.Q(w.DB, order)).Take(&touch).Error
		if err == nil && touch.Id > 0 {
			return &touch
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("站点 %d 按访客查询触点失败：%v", w.Id, err)
		}
	}
	return nil
}

// conversionPlatformSupportsNegative 返回该平台是否支持无效线索负向回传
// （国内百度/巨量/腾讯有公开的无效/负反馈接口；海外平台不做通用负向回传，见研究文档 §8 P3/Q2）。
func conversionPlatformSupportsNegative(platform string) bool {
	switch platform {
	case config.ConversionPlatformBaidu, config.ConversionPlatformOcean, config.ConversionPlatformTencent:
		return true
	}
	return false
}

// conversionAdConsentGranted 是广告回传的同意权威判定：
// 除归因本身标记 granted 外，还必须在 conversion_consent 账本中存在该访客/会话的
// 最新一条 granted 且未撤回记录。客户端自报的 consent_state 只作筛选，不作合规举证（§4.3）。
func (w *Website) conversionAdConsentGranted(attr *model.ConversionAttribution) bool {
	if w == nil || w.DB == nil || attr == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(attr.ConsentState), "granted") {
		return false
	}
	if !w.DB.Migrator().HasTable(&model.ConversionConsent{}) {
		return false
	}
	query := w.DB.Model(&model.ConversionConsent{})
	if vh := strings.TrimSpace(attr.VisitorHash); vh != "" {
		query = query.Where(dialect.Q(w.DB, "`visitor_hash` = ?"), vh)
	} else if sid := statIdentityTrim64(attr.SessionId); sid != "" {
		query = query.Where(dialect.Q(w.DB, "`session_id` = ?"), sid)
	} else {
		return false
	}
	var last model.ConversionConsent
	if err := query.Order(dialect.Q(w.DB, "`id` desc")).Take(&last).Error; err != nil {
		return false
	}
	return last.ConsentState == "granted" && last.WithdrawnAt == 0
}

// summarizeConversionPostbackStatus 由回传记账本行汇总归因对外状态（纯函数）。
func summarizeConversionPostbackStatus(rows []model.ConversionPostback, cfg *config.PluginConversionConfig) string {
	if cfg == nil || !cfg.PostbackEnabled {
		return config.ConversionStatusSkipped
	}
	if len(rows) == 0 {
		return config.ConversionStatusSkipped
	}
	var active, dead, success, cancelled, skipped int
	for _, row := range rows {
		switch row.Status {
		case config.ConversionPostbackPending, config.ConversionPostbackHold, config.ConversionPostbackSending:
			active++
		case config.ConversionPostbackDead:
			dead++
		case config.ConversionPostbackSuccess:
			success++
		case config.ConversionPostbackCancelled:
			cancelled++
		case config.ConversionPostbackSkipped:
			skipped++
		}
	}
	switch {
	case active > 0:
		return config.ConversionStatusPending
	case dead > 0:
		return config.ConversionStatusFailed
	case success > 0:
		return config.ConversionStatusSent
	case cancelled > 0 && cancelled+skipped == len(rows):
		return config.ConversionStatusCancelled
	default:
		return config.ConversionStatusSkipped
	}
}

// enqueueConversionPostbacks 为一条归因结果按已启用平台入队回传（幂等：唯一键 platform+event_id）。
// hold=true 时先入 hold（等待反垃圾/审核）；同意门控不通过的入 skipped（仅审计，不派发）。
func (w *Website) enqueueConversionPostbacks(cfg *config.PluginConversionConfig, attr *model.ConversionAttribution, hold bool) {
	if w == nil || w.DB == nil || cfg == nil || attr == nil {
		return
	}
	if !cfg.PostbackEnabled {
		return
	}
	if !w.DB.Migrator().HasTable(&model.ConversionPostback{}) {
		return
	}
	now := time.Now().Unix()
	consentBlocked := cfg.RequireAdConsent && !w.conversionAdConsentGranted(attr)
	for _, platform := range config.ConversionPlatformNames {
		p := cfg.Platforms[platform]
		if !p.Enabled {
			continue
		}
		if attr.ConversionName == config.ConversionEventDisqualifyLead && !conversionPlatformSupportsNegative(platform) {
			continue
		}
		var exists int64
		if err := w.DB.Model(&model.ConversionPostback{}).
			Where(dialect.Q(w.DB, "`platform` = ? AND `event_id` = ?"), platform, attr.EventId).
			Count(&exists).Error; err == nil && exists > 0 {
			continue
		}
		row := &model.ConversionPostback{
			Platform:       platform,
			EventId:        attr.EventId,
			EventName:      attr.ConversionName,
			ConversionName: attr.ConversionName,
			LeadId:         attr.LeadId,
			OrderId:        attr.OrderId,
			Status:         config.ConversionPostbackPending,
			NextRetryAt:    0,
			CreatedTime:    now,
			UpdatedTime:    now,
		}
		if consentBlocked {
			row.Status = config.ConversionPostbackSkipped
			row.LastError = "consent_not_granted"
		} else if hold {
			row.Status = config.ConversionPostbackHold
		}
		if err := w.DB.Create(row).Error; err != nil && !dialect.Of(w.DB).IsDuplicateKey(err) {
			log.Printf("站点 %d 入队转化回传失败（%s/%s）：%v", w.Id, platform, attr.EventId, err)
		}
	}
}

// refreshConversionAttributionByEvent 根据回传账本重新汇总并写回归因结果的 reconciled_status。
func (w *Website) refreshConversionAttributionByEvent(eventID string, cfg *config.PluginConversionConfig) {
	if w == nil || w.DB == nil || strings.TrimSpace(eventID) == "" {
		return
	}
	if !w.DB.Migrator().HasTable(&model.ConversionAttribution{}) {
		return
	}
	var attr model.ConversionAttribution
	err := w.DB.Where(dialect.Q(w.DB, "`event_id` = ?"), eventID).Take(&attr).Error
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("站点 %d 查询归因结果失败：%v", w.Id, err)
		}
		return
	}
	// 人工判无效是终态，不因回传账本刷新被覆盖。
	if attr.ReconciledStatus == config.ConversionStatusDisqualified {
		return
	}
	var rows []model.ConversionPostback
	if w.DB.Migrator().HasTable(&model.ConversionPostback{}) {
		if err := w.DB.Where(dialect.Q(w.DB, "`event_id` = ?"), eventID).Find(&rows).Error; err != nil {
			log.Printf("站点 %d 查询回传账本失败：%v", w.Id, err)
			return
		}
	}
	status := summarizeConversionPostbackStatus(rows, cfg)
	if status == attr.ReconciledStatus {
		return
	}
	if err := w.DB.Model(&model.ConversionAttribution{}).
		Where(dialect.Q(w.DB, "`id` = ?"), attr.Id).
		UpdateColumns(map[string]interface{}{
			"reconciled_status": status,
			"updated_time":      time.Now().Unix(),
		}).Error; err != nil {
		log.Printf("站点 %d 更新归因状态失败：%v", w.Id, err)
	}
}

// materializeConversion 物化一条转化归因并（按配置）入队回传；返回归因记录（关闭/失败返回 nil）。
func (w *Website) materializeConversion(in conversionConvertInput, hold bool) *model.ConversionAttribution {
	if w == nil || w.DB == nil {
		return nil
	}
	cfg := w.GetConversionSetting()
	if cfg == nil || !cfg.Open {
		return nil
	}
	if !w.DB.Migrator().HasTable(&model.ConversionAttribution{}) {
		return nil
	}
	switch in.ConversionName {
	case config.ConversionEventGenerateLead, config.ConversionEventQualifyLead,
		config.ConversionEventDisqualifyLead, config.ConversionEventOrderSubmit:
	default:
		return nil
	}
	eventAt := in.EventAt
	if eventAt.IsZero() {
		eventAt = time.Now()
	}
	eventId := strings.TrimSpace(in.EventId)
	if eventId == "" {
		eventId = conversionEventID(in.ConversionName, in.LeadId, in.OrderId)
	}
	eventId = statTruncateRunes(eventId, 64)
	attrKey := statMD5(eventId)
	currency := strings.ToUpper(strings.TrimSpace(in.Currency))
	if currency == "" {
		currency = cfg.Currency
	}
	// 转化归因未取得明确同意时一律按 denied：绝不默认 granted 后派发平台回传。
	consent := strings.ToLower(strings.TrimSpace(in.ConsentState))
	if consent != "granted" {
		consent = "denied"
	}
	platform := strings.TrimSpace(in.Platform)
	clickId := strings.TrimSpace(in.ClickId)
	landingUrl := statTruncateRunes(strings.TrimSpace(in.LandingUrl), 1000)
	utmJson := strings.TrimSpace(in.UtmJson)
	var touchId uint
	var touchAt int64
	if w.DB.Migrator().HasTable(&model.ConversionTouch{}) {
		if touch := w.findConversionTouch(in, cfg); touch != nil {
			touchId = touch.Id
			touchAt = touch.ClickedAt
			if touch.Platform != "" {
				platform = touch.Platform
			}
			if touch.ClickId != "" {
				clickId = touch.ClickId
			}
			if touch.LandingUrl != "" {
				landingUrl = touch.LandingUrl
			}
			if touch.UtmJson != "" {
				utmJson = touch.UtmJson
			}
		}
	}
	nowUnix := time.Now().Unix()
	values := map[string]interface{}{
		"conversion_name":   in.ConversionName,
		"lead_id":           in.LeadId,
		"order_id":          in.OrderId,
		"user_id":           in.UserId,
		"visitor_hash":      statTruncateRunes(strings.TrimSpace(in.VisitorHash), 64),
		"session_id":        statIdentityTrim64(in.SessionId),
		"model":             cfg.AttributionModel,
		"platform":          statTruncateRunes(platform, 20),
		"click_id":          statTruncateRunes(clickId, 1024),
		"touch_id":          touchId,
		"touch_at":          touchAt,
		"landing_url":       landingUrl,
		"utm_json":          utmJson,
		"consent_state":     statTruncateRunes(consent, 16),
		"event_value_cents": in.ValueCents,
		"currency":          statTruncateRunes(currency, 8),
		"event_at":          eventAt.Unix(),
		"updated_time":      nowUnix,
	}
	var attr model.ConversionAttribution
	err := w.DB.Where(dialect.Q(w.DB, "`attr_key` = ?"), attrKey).Take(&attr).Error
	if err == nil && attr.Id > 0 {
		if err := w.DB.Model(&model.ConversionAttribution{}).Where(dialect.Q(w.DB, "`id` = ?"), attr.Id).
			UpdateColumns(values).Error; err != nil {
			log.Printf("站点 %d 更新归因结果失败（%s）：%v", w.Id, eventId, err)
			return nil
		}
		// 重新加载以带出最新字段（UpdateColumns 不回写结构体）。
		_ = w.DB.Where(dialect.Q(w.DB, "`id` = ?"), attr.Id).Take(&attr).Error
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("站点 %d 查询归因结果失败：%v", w.Id, err)
		return nil
	} else {
		attr = model.ConversionAttribution{
			AttrKey:          attrKey,
			EventId:          eventId,
			ConversionName:   in.ConversionName,
			LeadId:           in.LeadId,
			OrderId:          in.OrderId,
			UserId:           in.UserId,
			VisitorHash:      statTruncateRunes(strings.TrimSpace(in.VisitorHash), 64),
			SessionId:        statIdentityTrim64(in.SessionId),
			Model:            cfg.AttributionModel,
			Platform:         statTruncateRunes(platform, 20),
			ClickId:          statTruncateRunes(clickId, 1024),
			TouchId:          touchId,
			TouchAt:          touchAt,
			LandingUrl:       landingUrl,
			UtmJson:          utmJson,
			ConsentState:     statTruncateRunes(consent, 16),
			EventValueCents:  in.ValueCents,
			Currency:         statTruncateRunes(currency, 8),
			EventAt:          eventAt.Unix(),
			ReconciledStatus: config.ConversionStatusPending,
			CreatedTime:      nowUnix,
			UpdatedTime:      nowUnix,
		}
		if err := w.DB.Create(&attr).Error; err != nil {
			if dialect.Of(w.DB).IsDuplicateKey(err) {
				// 并发重复物化：按 attr_key 再取一次继续入队/刷新。
				if err2 := w.DB.Where(dialect.Q(w.DB, "`attr_key` = ?"), attrKey).Take(&attr).Error; err2 != nil {
					return nil
				}
			} else {
				log.Printf("站点 %d 写入归因结果失败（%s）：%v", w.Id, eventId, err)
				return nil
			}
		}
	}
	w.enqueueConversionPostbacks(cfg, &attr, hold)
	w.refreshConversionAttributionByEvent(attr.EventId, cfg)
	return &attr
}

// SyncConversionLead 在留言保存成功后物化 generate_lead 归因并入队回传。
//
// 反垃圾两段式：站点配置了 Akismet 留言检测时回传先入 hold，等待 controller 异步检测结果
// 调用 ReleaseConversionLead 放行或取消；未配置时直接 pending。失败只记日志。
func (w *Website) SyncConversionLead(lead *model.Guestbook, userId uint, eventAt time.Time) {
	if lead == nil || lead.Id == 0 || w == nil || w.DB == nil {
		return
	}
	cfg := w.GetConversionSetting()
	if cfg == nil || !cfg.Open {
		return
	}
	if eventAt.IsZero() {
		eventAt = time.Now()
	}
	hold := w.AkismetCheckEnabled(CheckTypeGuestbook)
	w.materializeConversion(conversionConvertInput{
		ConversionName: config.ConversionEventGenerateLead,
		LeadId:         lead.Id,
		UserId:         userId,
		VisitorHash:    lead.VisitorHash,
		SessionId:      lead.SessionId,
		ClickId:        lead.ClickId,
		ConsentState:   lead.ConsentState,
		LandingUrl:     lead.LandingUrl,
		UtmJson:        lead.UtmJson,
		EventAt:        eventAt,
	}, hold)
}

// SyncConversionOrder 在下单成功后物化 order_submit 归因并入队回传（value=订单金额，分）。
func (w *Website) SyncConversionOrder(order *model.Order, userId uint, eventAt time.Time) {
	if order == nil || order.Id == 0 || w == nil || w.DB == nil {
		return
	}
	cfg := w.GetConversionSetting()
	if cfg == nil || !cfg.Open {
		return
	}
	if eventAt.IsZero() {
		eventAt = time.Now()
	}
	w.materializeConversion(conversionConvertInput{
		ConversionName: config.ConversionEventOrderSubmit,
		OrderId:        order.Id,
		UserId:         userId,
		VisitorHash:    order.VisitorHash,
		SessionId:      order.SessionId,
		ClickId:        order.ClickId,
		ConsentState:   order.ConsentState,
		LandingUrl:     order.LandingUrl,
		UtmJson:        order.UtmJson,
		ValueCents:     order.Amount,
		EventAt:        eventAt,
	}, false)
}

// ReleaseConversionLead 是反垃圾两段式的第二阶段：Akismet 检测完成后调用。
//
//   - approved=true：把该线索 hold 的回传放行为 pending（立即可发）；
//   - approved=false：hold → cancelled，并把 generate_lead 归因标记为 cancelled（判垃圾不误报转化）。
//
// 未配置 Akismet（没有 hold 行）时为幂等空操作。失败只记日志。
func (w *Website) ReleaseConversionLead(leadId uint, approved bool) {
	if leadId == 0 || w == nil || w.DB == nil {
		return
	}
	cfg := w.GetConversionSetting()
	if cfg == nil || !cfg.Open {
		return
	}
	if !w.DB.Migrator().HasTable(&model.ConversionPostback{}) {
		return
	}
	now := time.Now().Unix()
	var eventIds []string
	_ = w.DB.Model(&model.ConversionPostback{}).
		Where(dialect.Q(w.DB, "`lead_id` = ? AND `conversion_name` = ?"), leadId, config.ConversionEventGenerateLead).
		Distinct().Pluck("event_id", &eventIds).Error
	if approved {
		if err := w.DB.Model(&model.ConversionPostback{}).
			Where(dialect.Q(w.DB, "`lead_id` = ? AND `conversion_name` = ? AND `status` = ?"), leadId, config.ConversionEventGenerateLead, config.ConversionPostbackHold).
			UpdateColumns(map[string]interface{}{
				"status":        config.ConversionPostbackPending,
				"next_retry_at": now,
				"updated_time":  now,
			}).Error; err != nil {
			log.Printf("站点 %d 放行线索回传失败（lead=%d）：%v", w.Id, leadId, err)
			return
		}
	} else {
		if err := w.DB.Model(&model.ConversionPostback{}).
			Where(dialect.Q(w.DB, "`lead_id` = ? AND `conversion_name` = ? AND `status` = ?"), leadId, config.ConversionEventGenerateLead, config.ConversionPostbackHold).
			UpdateColumns(map[string]interface{}{
				"status":       config.ConversionPostbackCancelled,
				"last_error":   "rejected_by_antispam",
				"updated_time": now,
			}).Error; err != nil {
			log.Printf("站点 %d 取消线索回传失败（lead=%d）：%v", w.Id, leadId, err)
			return
		}
		if w.DB.Migrator().HasTable(&model.ConversionAttribution{}) {
			if err := w.DB.Model(&model.ConversionAttribution{}).
				Where(dialect.Q(w.DB, "`lead_id` = ? AND `conversion_name` = ?"), leadId, config.ConversionEventGenerateLead).
				UpdateColumns(map[string]interface{}{
					"reconciled_status": config.ConversionStatusCancelled,
					"updated_time":      now,
				}).Error; err != nil {
				log.Printf("站点 %d 标记归因取消失败（lead=%d）：%v", w.Id, leadId, err)
			}
		}
		return
	}
	for _, eid := range eventIds {
		w.refreshConversionAttributionByEvent(eid, cfg)
	}
}

// insertConversionStatEvent 写入人工判定产生的转化服务端事件（qualify_lead / disqualify_lead）。
// 统计关闭、表缺失、事件已存在或 URL 无法归一化时静默跳过；失败只记日志。
func (w *Website) insertConversionStatEvent(gb *model.Guestbook, eventName, eventID, eventValue string, userId uint, now time.Time) {
	if w == nil || w.DB == nil || gb == nil {
		return
	}
	statCfg := w.GetStatisticSetting()
	if statCfg == nil || !statCfg.Open {
		return
	}
	if !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return
	}
	if eventName != config.ConversionEventQualifyLead && eventName != config.ConversionEventDisqualifyLead {
		return
	}
	rawURL := strings.TrimSpace(gb.LandingUrl)
	if rawURL == "" && w.System != nil {
		if base := strings.TrimSpace(w.System.BaseUrl); base != "" {
			rawURL = strings.TrimRight(base, "/") + "/"
		}
	}
	if rawURL == "" {
		return
	}
	full, urlPath, urlKey := NormalizeStatURL(rawURL)
	if full == "" || urlKey == "" {
		return
	}
	consent := strings.ToLower(strings.TrimSpace(gb.ConsentState))
	if consent == "" {
		consent = "granted"
	}
	if statCfg.RequireConsent {
		if consent != "granted" {
			return
		}
	} else if statCfg.RequireCookieConsent {
		if consent != "granted" {
			consent = "cookie_free"
		}
	} else {
		consent = "granted"
	}
	var utm struct {
		Source   string `json:"utm_source"`
		Medium   string `json:"utm_medium"`
		Campaign string `json:"utm_campaign"`
		Content  string `json:"utm_content"`
		Term     string `json:"utm_term"`
	}
	if strings.TrimSpace(gb.UtmJson) != "" {
		_ = json.Unmarshal([]byte(gb.UtmJson), &utm)
	}
	rec := &model.StatEvent{
		EventId:      statTruncateRunes(eventID, 64),
		EventName:    eventName,
		EventValue:   statTruncateRunes(strings.TrimSpace(eventValue), 255),
		VisitorHash:  strings.TrimSpace(gb.VisitorHash),
		SessionId:    statIdentityTrim64(gb.SessionId),
		Url:          full,
		UrlKey:       urlKey,
		UrlPath:      urlPath,
		LeadId:       gb.Id,
		UserId:       userId,
		Source:       "server",
		ClickId:      statTruncateRunes(strings.TrimSpace(gb.ClickId), 255),
		UtmSource:    statTruncateRunes(utm.Source, 120),
		UtmMedium:    statTruncateRunes(utm.Medium, 120),
		UtmCampaign:  statTruncateRunes(utm.Campaign, 120),
		UtmContent:   statTruncateRunes(utm.Content, 120),
		UtmTerm:      statTruncateRunes(utm.Term, 120),
		ConsentState: consent,
		EventAt:      now.Unix(),
		CreatedTime:  now.Unix(),
		DayKey:       StatDayKey(now, w.statLocation()),
	}
	if err := w.DB.Create(rec).Error; err != nil && !dialect.Of(w.DB).IsDuplicateKey(err) {
		log.Printf("站点 %d 写入转化统计事件 %s 失败：%v", w.Id, eventName, err)
	}
}

// MarkConversionLead 在后台人工判定线索有效/无效（§8 P1「有效/无效原因」）。
//
//   - 只更新 guestbook.lead_stage / invalid_reason / validated_at（不动 Status 反垃圾语义）；
//   - qualified → 物化 qualify_lead 归因与回传；
//   - disqualified → 取消该线索未发出的 generate_lead 回传、把其归因标为 disqualified，
//     并物化 disqualify_lead（仅国内支持负向回传的平台入队）；
//   - 均写一条服务端 stat_event（确定性 event_id 幂等）。
func (w *Website) MarkConversionLead(gb *model.Guestbook, stage, reason string, userId uint, now time.Time) error {
	if w == nil || w.DB == nil || gb == nil || gb.Id == 0 {
		return errors.New("留言不存在")
	}
	stage = strings.ToLower(strings.TrimSpace(stage))
	if stage != "qualified" && stage != "disqualified" {
		return errors.New("无效的线索判定")
	}
	reason = statTruncateRunes(strings.TrimSpace(reason), 200)
	if stage == "qualified" {
		reason = ""
	}
	if now.IsZero() {
		now = time.Now()
	}
	err := w.DB.Model(&model.Guestbook{}).Where(dialect.Q(w.DB, "`id` = ?"), gb.Id).
		UpdateColumns(map[string]interface{}{
			"lead_stage":     stage,
			"invalid_reason": reason,
			"validated_at":   now.Unix(),
		}).Error
	if err != nil {
		return err
	}
	gb.LeadStage = stage
	gb.InvalidReason = reason
	gb.ValidatedAt = now.Unix()

	cfg := w.GetConversionSetting()
	if cfg == nil || !cfg.Open {
		return nil
	}
	base := conversionConvertInput{
		LeadId:       gb.Id,
		UserId:       userId,
		VisitorHash:  gb.VisitorHash,
		SessionId:    gb.SessionId,
		ClickId:      gb.ClickId,
		ConsentState: gb.ConsentState,
		LandingUrl:   gb.LandingUrl,
		UtmJson:      gb.UtmJson,
		EventAt:      now,
	}
	if stage == "qualified" {
		in := base
		in.ConversionName = config.ConversionEventQualifyLead
		attr := w.materializeConversion(in, false)
		eventId := conversionEventID(in.ConversionName, in.LeadId, 0)
		if attr != nil {
			eventId = attr.EventId
		}
		w.insertConversionStatEvent(gb, in.ConversionName, eventId, "", userId, now)
		return nil
	}
	// disqualified：取消未发出的 generate_lead 回传并标记归因。
	nowUnix := now.Unix()
	if w.DB.Migrator().HasTable(&model.ConversionPostback{}) {
		if err := w.DB.Model(&model.ConversionPostback{}).
			Where(dialect.Q(w.DB, "`lead_id` = ? AND `conversion_name` = ? AND `status` IN ?"),
				gb.Id, config.ConversionEventGenerateLead,
				[]string{config.ConversionPostbackPending, config.ConversionPostbackHold, config.ConversionPostbackSending}).
			UpdateColumns(map[string]interface{}{
				"status":       config.ConversionPostbackCancelled,
				"last_error":   "lead_disqualified",
				"updated_time": nowUnix,
			}).Error; err != nil {
			log.Printf("站点 %d 取消无效线索回传失败（lead=%d）：%v", w.Id, gb.Id, err)
		}
	}
	if w.DB.Migrator().HasTable(&model.ConversionAttribution{}) {
		if err := w.DB.Model(&model.ConversionAttribution{}).
			Where(dialect.Q(w.DB, "`lead_id` = ? AND `conversion_name` = ?"), gb.Id, config.ConversionEventGenerateLead).
			UpdateColumns(map[string]interface{}{
				"reconciled_status": config.ConversionStatusDisqualified,
				"updated_time":      nowUnix,
			}).Error; err != nil {
			log.Printf("站点 %d 标记无效线索归因失败（lead=%d）：%v", w.Id, gb.Id, err)
		}
	}
	in := base
	in.ConversionName = config.ConversionEventDisqualifyLead
	in.EventValue = reason
	attr := w.materializeConversion(in, false)
	eventId := conversionEventID(in.ConversionName, in.LeadId, 0)
	if attr != nil {
		eventId = attr.EventId
	}
	w.insertConversionStatEvent(gb, in.ConversionName, eventId, reason, userId, now)
	return nil
}

// ===== 管理端查询 =====

// GetConversionAttributionList 分页查询归因结果（按 event_at 范围 + 平台/转化名/状态/关键词过滤）。
func (w *Website) GetConversionAttributionList(startDay, endDay uint, platform, conversionName, status, keyword string, current, pageSize int) ([]model.ConversionAttribution, int64) {
	rows := make([]model.ConversionAttribution, 0)
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.ConversionAttribution{}) {
		return rows, 0
	}
	if current <= 0 {
		current = 1
	}
	if pageSize <= 0 {
		pageSize = conversionReportDefaultPageSize
	}
	if pageSize > conversionReportMaxPageSize {
		pageSize = conversionReportMaxPageSize
	}
	loc := w.statLocation()
	query := w.DB.Model(&model.ConversionAttribution{})
	if startTime, ok := StatDayTime(startDay, loc); ok {
		query = query.Where(dialect.Q(w.DB, "`event_at` >= ?"), startTime.Unix())
	}
	if endTime, ok := StatDayTime(endDay, loc); ok {
		query = query.Where(dialect.Q(w.DB, "`event_at` < ?"), endTime.AddDate(0, 0, 1).Unix())
	}
	if platform = strings.TrimSpace(platform); platform != "" {
		query = query.Where(dialect.Q(w.DB, "`platform` = ?"), platform)
	}
	if conversionName = strings.TrimSpace(conversionName); conversionName != "" {
		query = query.Where(dialect.Q(w.DB, "`conversion_name` = ?"), conversionName)
	}
	if status = strings.TrimSpace(status); status != "" {
		query = query.Where(dialect.Q(w.DB, "`reconciled_status` = ?"), status)
	}
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		like := "%" + keyword + "%"
		query = query.Where(dialect.Q(w.DB, "(`click_id` LIKE ? OR `event_id` LIKE ? OR `landing_url` LIKE ?)"), like, like, like)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		log.Printf("站点 %d 查询归因结果总数失败：%v", w.Id, err)
		return rows, 0
	}
	if err := query.Order(dialect.Q(w.DB, "`event_at` desc, `id` desc")).
		Limit(pageSize).Offset((current - 1) * pageSize).Find(&rows).Error; err != nil {
		log.Printf("站点 %d 查询归因结果失败：%v", w.Id, err)
		return make([]model.ConversionAttribution, 0), 0
	}
	return rows, total
}

// GetConversionPostbackList 分页查询回传账本（status/platform/lead_id/order_id 过滤）。
func (w *Website) GetConversionPostbackList(status, platform string, leadId, orderId uint, current, pageSize int) ([]model.ConversionPostback, int64) {
	rows := make([]model.ConversionPostback, 0)
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.ConversionPostback{}) {
		return rows, 0
	}
	if current <= 0 {
		current = 1
	}
	if pageSize <= 0 {
		pageSize = conversionReportDefaultPageSize
	}
	if pageSize > conversionReportMaxPageSize {
		pageSize = conversionReportMaxPageSize
	}
	query := w.DB.Model(&model.ConversionPostback{})
	if status = strings.TrimSpace(status); status != "" {
		query = query.Where(dialect.Q(w.DB, "`status` = ?"), status)
	}
	if platform = strings.TrimSpace(platform); platform != "" {
		query = query.Where(dialect.Q(w.DB, "`platform` = ?"), platform)
	}
	if leadId > 0 {
		query = query.Where(dialect.Q(w.DB, "`lead_id` = ?"), leadId)
	}
	if orderId > 0 {
		query = query.Where(dialect.Q(w.DB, "`order_id` = ?"), orderId)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		log.Printf("站点 %d 查询回传账本总数失败：%v", w.Id, err)
		return rows, 0
	}
	if err := query.Order(dialect.Q(w.DB, "`id` desc")).Limit(pageSize).Offset((current - 1) * pageSize).
		Find(&rows).Error; err != nil {
		log.Printf("站点 %d 查询回传账本失败：%v", w.Id, err)
		return make([]model.ConversionPostback, 0), 0
	}
	return rows, total
}

// ConversionSummaryPlatform 是单平台回传状态计数。
type ConversionSummaryPlatform struct {
	Platform  string `json:"platform"`
	Enabled   bool   `json:"enabled"`
	Total     int64  `json:"total"`
	Success   int64  `json:"success"`
	Pending   int64  `json:"pending"`
	Hold      int64  `json:"hold"`
	Dead      int64  `json:"dead"`
	Skipped   int64  `json:"skipped"`
	Cancelled int64  `json:"cancelled"`
}

// ConversionSummaryReport 是转化归因「四数对账」摘要（线索/有效线索/订单/回传）。
type ConversionSummaryReport struct {
	Leads             int64                       `json:"leads"`
	QualifiedLeads    int64                       `json:"qualified_leads"`
	DisqualifiedLeads int64                       `json:"disqualified_leads"`
	LeadsWithClickId  int64                       `json:"leads_with_click_id"`
	LeadClickIdRate   float64                     `json:"lead_click_id_rate"`
	Orders            int64                       `json:"orders"`
	OrdersWithClickId int64                       `json:"orders_with_click_id"`
	Attributions      int64                       `json:"attributions"`
	PostbacksTotal    int64                       `json:"postbacks_total"`
	PostbacksSuccess  int64                       `json:"postbacks_success"`
	PostbacksPending  int64                       `json:"postbacks_pending"`
	PostbacksDead     int64                       `json:"postbacks_dead"`
	Platforms         []ConversionSummaryPlatform `json:"platforms"`
}

// GetConversionSummary 返回区间内的转化归因对账摘要（表缺失时对应计数为 0，不报错）。
func (w *Website) GetConversionSummary(startDay, endDay uint) *ConversionSummaryReport {
	report := &ConversionSummaryReport{Platforms: make([]ConversionSummaryPlatform, 0)}
	if w == nil || w.DB == nil {
		return report
	}
	loc := w.statLocation()
	var startUnix, endUnix int64
	if t, ok := StatDayTime(startDay, loc); ok {
		startUnix = t.Unix()
	}
	if t, ok := StatDayTime(endDay, loc); ok {
		endUnix = t.AddDate(0, 0, 1).Unix()
	}
	// 留言/订单真值计数（以业务表为准，平台回传数不参与「转化总数」）。
	rangeGuestbook := func() *gorm.DB {
		q := w.DB.Model(&model.Guestbook{})
		if startUnix > 0 {
			q = q.Where(dialect.Q(w.DB, "`created_time` >= ?"), startUnix)
		}
		if endUnix > 0 {
			q = q.Where(dialect.Q(w.DB, "`created_time` < ?"), endUnix)
		}
		return q
	}
	if w.DB.Migrator().HasTable(&model.Guestbook{}) {
		_ = rangeGuestbook().Count(&report.Leads).Error
		_ = rangeGuestbook().Where(dialect.Q(w.DB, "`lead_stage` = ?"), "qualified").Count(&report.QualifiedLeads).Error
		_ = rangeGuestbook().Where(dialect.Q(w.DB, "`lead_stage` = ?"), "disqualified").Count(&report.DisqualifiedLeads).Error
		_ = rangeGuestbook().Where(dialect.Q(w.DB, "`click_id` <> ?"), "").Count(&report.LeadsWithClickId).Error
		if report.Leads > 0 {
			report.LeadClickIdRate = float64(report.LeadsWithClickId*10000/report.Leads) / 100
		}
	}
	rangeOrder := func() *gorm.DB {
		q := w.DB.Model(&model.Order{})
		if startUnix > 0 {
			q = q.Where(dialect.Q(w.DB, "`created_time` >= ?"), startUnix)
		}
		if endUnix > 0 {
			q = q.Where(dialect.Q(w.DB, "`created_time` < ?"), endUnix)
		}
		return q
	}
	if w.DB.Migrator().HasTable(&model.Order{}) {
		_ = rangeOrder().Count(&report.Orders).Error
		_ = rangeOrder().Where(dialect.Q(w.DB, "`click_id` <> ?"), "").Count(&report.OrdersWithClickId).Error
	}
	if w.DB.Migrator().HasTable(&model.ConversionAttribution{}) {
		q := w.DB.Model(&model.ConversionAttribution{})
		if startUnix > 0 {
			q = q.Where(dialect.Q(w.DB, "`event_at` >= ?"), startUnix)
		}
		if endUnix > 0 {
			q = q.Where(dialect.Q(w.DB, "`event_at` < ?"), endUnix)
		}
		_ = q.Count(&report.Attributions).Error
	}
	cfg := w.GetConversionSetting()
	if w.DB.Migrator().HasTable(&model.ConversionPostback{}) {
		type aggRow struct {
			Platform string `gorm:"column:platform"`
			Status   string `gorm:"column:status"`
			Cnt      int64  `gorm:"column:cnt"`
		}
		var agg []aggRow
		q := w.DB.Model(&model.ConversionPostback{}).
			Select("platform, status, COUNT(*) AS cnt")
		if startUnix > 0 {
			q = q.Where(dialect.Q(w.DB, "`created_time` >= ?"), startUnix)
		}
		if endUnix > 0 {
			q = q.Where(dialect.Q(w.DB, "`created_time` < ?"), endUnix)
		}
		if err := q.Group("platform, status").Scan(&agg).Error; err != nil {
			log.Printf("站点 %d 汇总回传状态失败：%v", w.Id, err)
		} else {
			byPlatform := map[string]*ConversionSummaryPlatform{}
			for _, p := range config.ConversionPlatformNames {
				byPlatform[p] = &ConversionSummaryPlatform{
					Platform: p,
					Enabled:  cfg.Platforms[p].Enabled,
				}
			}
			for _, row := range agg {
				p, ok := byPlatform[row.Platform]
				if !ok {
					continue
				}
				p.Total += row.Cnt
				report.PostbacksTotal += row.Cnt
				switch row.Status {
				case config.ConversionPostbackSuccess:
					p.Success += row.Cnt
					report.PostbacksSuccess += row.Cnt
				case config.ConversionPostbackPending, config.ConversionPostbackSending:
					p.Pending += row.Cnt
					report.PostbacksPending += row.Cnt
				case config.ConversionPostbackHold:
					p.Hold += row.Cnt
					report.PostbacksPending += row.Cnt
				case config.ConversionPostbackDead:
					p.Dead += row.Cnt
					report.PostbacksDead += row.Cnt
				case config.ConversionPostbackSkipped:
					p.Skipped += row.Cnt
				case config.ConversionPostbackCancelled:
					p.Cancelled += row.Cnt
				}
			}
			for _, p := range config.ConversionPlatformNames {
				report.Platforms = append(report.Platforms, *byPlatform[p])
			}
		}
	}
	return report
}
