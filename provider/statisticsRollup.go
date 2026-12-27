package provider

import (
	"crypto/md5"
	"encoding/hex"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// 报表读取路径只查按日聚合表（stat_daily / stat_page_daily / ...），
// 不扫原始事件表；原始事件由 10 分钟定时任务按 §5.4 的策略重算：
//   - 常态只重算「今天」；
//   - 进程首次运行 / 跨日后首次任务补算「昨天 + 前 3 天」一次（吸收迟到事件）；
//   - 迟到事件（event.day_key != 今天）通过 MarkStatLateDay 标记，下一次任务/报表刷新补算该日；
//   - 更早日期冻结，后台手动重建走 RollupStatRange（跨度上限 370 天）。
//
// 报表读取路径只做「节流 + 只算今天 + 迟到标记日期」，不再每次请求都重算多天。

const (
	statDurationCapSeconds = int64(1800)

	// statRollupLargeDayThreshold 是单日事件数告警阈值：超过后仍用同一套列裁剪
	// 聚合逻辑（只取聚合需要的列，不加载 url/referrer/extra_json/ua_hash 等大字段），
	// 但会打印告警日志；超过百万行/日时应改为 SQL GROUP BY 聚合或接归档/ClickHouse
	// （聚合表结构不变）。
	statRollupLargeDayThreshold = 200000

	// statLateDayCap 是单站点待补算迟到日键的容量上限（保留最近标记的 N 个）。
	statLateDayCap = 64
)

// statDayResult 是某日纯聚合结果（尚未写入 DB，UpdatedTime 由写库前统一填充）。
type statDayResult struct {
	daily      *model.StatDaily
	pageRows   []model.StatPageDaily
	refRows    []model.StatRefDaily
	campRows   []model.StatCampaignDaily
	deviceRows []model.StatDeviceDaily
	geoRows    []model.StatGeoDaily
	eventRows  []model.StatEventDaily
	goalRows   []model.StatGoalDaily
}

type statDayAgg struct {
	dayKey      uint
	pv          int64
	events      int64
	bounces     int64
	durationSum int64
	newVisitors map[string]struct{}
	visitors    map[string]struct{}
	sessions    map[string]struct{}
}

type statPageAgg struct {
	urlKey      string
	urlPath     string
	pageId      uint
	pv          int64
	entries     int64
	exits       int64
	bounces     int64
	durationSum int64
	visitors    map[string]struct{}
}

type statRefKey struct {
	channel      string
	referrerHost string
}

type statRefAgg struct {
	pv       int64
	visitors map[string]struct{}
	sessions map[string]struct{}
}

type statCampKey struct {
	platform string
	source   string
	medium   string
	campaign string
	content  string
	term     string
}

type statCampAgg struct {
	pv                 int64
	visitors           map[string]struct{}
	sessions           map[string]struct{}
	conversionSessions map[string]struct{}
}

// statDeviceKey 是 stat_device_daily 的维度键（device + browser + os），空串照实保留。
type statDeviceKey struct {
	device  string
	browser string
	os      string
}

type statDeviceAgg struct {
	pv       int64
	visitors map[string]struct{}
}

// statGeoKey 是 stat_geo_daily 的维度键（country + region + city），GeoIP 关闭时全为空串。
type statGeoKey struct {
	country string
	region  string
	city    string
}

type statGeoAgg struct {
	pv       int64
	visitors map[string]struct{}
}

// statEventDimKey 是 stat_event_daily 的维度键（event_name + url_key）。
type statEventDimKey struct {
	eventName string
	urlKey    string
}

type statEventDimAgg struct {
	count    int64
	valueSum int64
	visitors map[string]struct{}
}

// statGoalAgg 是单个目标的当日达成聚合（conversions 与 visitors 均去重）
type statGoalAgg struct {
	conversions map[string]struct{}
	visitors    map[string]struct{}
}

func statVisitorKey(ev *model.StatEvent) string {
	if ev.VisitorId != "" {
		return "v:" + ev.VisitorId
	}
	if ev.VisitorHash != "" {
		return "h:" + ev.VisitorHash
	}
	if ev.Ip != "" {
		return "i:" + ev.Ip
	}
	return "s:" + ev.SessionId
}

func statSessionKey(ev *model.StatEvent) string {
	if ev.SessionId != "" {
		return ev.SessionId
	}
	return statVisitorKey(ev)
}

func statCampaignKeyString(k statCampKey) string {
	sum := md5.Sum([]byte(strings.Join([]string{k.platform, k.source, k.medium, k.campaign, k.content, k.term}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func statHasCampaign(ev *model.StatEvent) bool {
	return ev.Platform != "" || ev.UtmSource != "" || ev.UtmMedium != "" || ev.UtmCampaign != "" || ev.UtmContent != "" || ev.UtmTerm != "" || ev.ClickId != ""
}

func statCampaignKeyOf(ev *model.StatEvent) statCampKey {
	return statCampKey{
		platform: ev.Platform,
		source:   ev.UtmSource,
		medium:   ev.UtmMedium,
		campaign: ev.UtmCampaign,
		content:  ev.UtmContent,
		term:     ev.UtmTerm,
	}
}

func statIsConversionEvent(ev *model.StatEvent) bool {
	return ev.EventName == "generate_lead" || ev.EventName == "form_submit"
}

// ===== 迟到日标记 / 站点互斥 / 调度（§5.4 / §6） =====

var (
	statLateDayMu sync.Mutex
	// statLateDays 按站点记录待补算的迟到日键（按标记顺序去重，容量上限 statLateDayCap）。
	statLateDays = map[uint][]uint{}

	statRollupLocks sync.Map // siteId -> *sync.Mutex
	statRollupLast  sync.Map // siteId -> uint（上次成功任务的站点今天日键）
)

// statRollupLockFor 返回站点级互斥锁：定时任务与迟到补算、同站并发请求串行重算。
func statRollupLockFor(siteID uint) *sync.Mutex {
	if v, ok := statRollupLocks.Load(siteID); ok {
		if mu, ok := v.(*sync.Mutex); ok && mu != nil {
			return mu
		}
	}
	mu := &sync.Mutex{}
	actual, _ := statRollupLocks.LoadOrStore(siteID, mu)
	if m, ok := actual.(*sync.Mutex); ok && m != nil {
		return m
	}
	return mu
}

// MarkStatLateDay 标记某站点某日键有迟到事件需要补算；采集入库发现
// event.day_key != 今天时调用。同一站点最多保留最近 statLateDayCap 个日键。
func (w *Website) MarkStatLateDay(dayKey uint) {
	if w == nil || dayKey == 0 {
		return
	}
	siteID := w.Id
	statLateDayMu.Lock()
	defer statLateDayMu.Unlock()
	list := statLateDays[siteID]
	for i, existing := range list {
		if existing == dayKey {
			// 重复标记：挪到队尾，表示最近被标记，避免被容量淘汰。
			list = append(list[:i], list[i+1:]...)
			list = append(list, dayKey)
			statLateDays[siteID] = list
			return
		}
	}
	list = append(list, dayKey)
	if len(list) > statLateDayCap {
		list = list[len(list)-statLateDayCap:]
	}
	statLateDays[siteID] = list
}

func statLateDaysSnapshot(siteID uint) []uint {
	statLateDayMu.Lock()
	defer statLateDayMu.Unlock()
	list := statLateDays[siteID]
	if len(list) == 0 {
		return nil
	}
	out := make([]uint, len(list))
	copy(out, list)
	return out
}

// clearStatLateDay 仅清除成功重算的日键；未成功的标记保留到下一次刷新/任务。
func clearStatLateDay(siteID, dayKey uint) {
	statLateDayMu.Lock()
	defer statLateDayMu.Unlock()
	list := statLateDays[siteID]
	for i, d := range list {
		if d == dayKey {
			list = append(list[:i], list[i+1:]...)
			break
		}
	}
	if len(list) == 0 {
		delete(statLateDays, siteID)
		return
	}
	statLateDays[siteID] = list
}

// statRollupScheduleDays 计算一次定时任务应重算的日键（升序、去重）：
//   - 每次必算 today；
//   - lastRunDay == 0（进程首次运行）或 lastRunDay != today（跨日后首次任务）时，
//     额外补算 today-1 .. today-4 共 4 个过去日；
//   - 加上 lateDays 中所有 >0、非法日键除外且不等于 today 的日期。
func statRollupScheduleDays(now time.Time, loc *time.Location, lastRunDay uint, lateDays []uint) []uint {
	if loc == nil {
		loc = time.Local
	}
	if now.IsZero() {
		now = time.Now()
	}
	today := StatDayKey(now, loc)
	seen := map[uint]struct{}{today: {}}
	var addDay func(day uint)
	addDay = func(day uint) {
		if day == 0 || day == today {
			return
		}
		if _, ok := StatDayTime(day, loc); !ok {
			return
		}
		seen[day] = struct{}{}
	}
	if lastRunDay == 0 || lastRunDay != today {
		for i := 1; i <= 4; i++ {
			addDay(StatDayKey(now.AddDate(0, 0, -i), loc))
		}
	}
	for _, day := range lateDays {
		addDay(day)
	}
	days := make([]uint, 0, len(seen))
	for day := range seen {
		days = append(days, day)
	}
	sort.Slice(days, func(i, j int) bool { return days[i] < days[j] })
	return days
}

// rollupStatDaysInternal 校验原始事件表存在后逐日幂等重算；
// 每天成功后回调 onDayDone（用于清理迟到标记），失败即返回并保留后续标记。
func (w *Website) rollupStatDaysInternal(dayKeys []uint, onDayDone func(day uint)) error {
	if w == nil || w.DB == nil || len(dayKeys) == 0 {
		return nil
	}
	if !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return nil
	}
	seen := map[uint]bool{}
	for _, day := range dayKeys {
		if day == 0 || seen[day] {
			continue
		}
		seen[day] = true
		if err := w.rollupStatDay(day); err != nil {
			return err
		}
		if onDayDone != nil {
			onDayDone(day)
		}
	}
	return nil
}

// statRollupSelectColumns 是 rollup 需要的列（列裁剪：不加载 url/referrer/extra_json/
// ua_hash 等大字段；含 ip 是因为 statVisitorKey 在无 visitor_id/visitor_hash 时回落到 IP）。
// device/browser/os、country/region/city、event_value 供 P1 维度与事件聚合使用，
// 新增聚合维度时务必同步补列，否则聚合结果会静默退化为空串/0。
const statRollupSelectColumns = "id, event_name, event_value, visitor_id, visitor_hash, session_id, url_key, url_path, page_id, channel, referrer_host, device, browser, os, country, region, city, utm_source, utm_medium, utm_campaign, utm_content, utm_term, platform, click_id, ip, is_new_visitor, event_at, day_key"

// rollupStatDay 重算某一天的八张聚合表（查询 + 写事务）：stat_daily / stat_page_daily /
// stat_ref_daily / stat_campaign_daily / stat_device_daily / stat_geo_daily /
// stat_event_daily / stat_goal_daily；聚合口径在纯函数 buildStatDayAggregates 中实现，便于无 DB 单测。
//
// 读取窗口：own-day（day_key = D）+ 次日 0–30 分钟（day_key = nextDay 且
// event_at < day_end + 30min），用于把跨天会话的后续事件计入会话首日 D；
// 额外读取前一日最后 30 分钟（day_key = prevDay 且 event_at >= day_start - 30min）
// 作为会话归属上下文：若会话窗口内最早事件早于 day_start，则其首事件不在 D，
// D 不得计入该会话（保证跨天会话只归首日、日汇总可相加）。
//
// 原始事件为空（无 own-day 事件）时不覆盖已有聚合（原始事件可能已按保留期清理，
// 聚合表是永久数据）。
func (w *Website) rollupStatDay(dayKey uint) error {
	if w == nil || w.DB == nil || dayKey == 0 {
		return nil
	}
	loc := w.statLocation()
	dayStart, ok := StatDayTime(dayKey, loc)
	if !ok {
		return nil
	}
	dayEnd := dayStart.AddDate(0, 0, 1)
	nextDay := StatDayKey(dayEnd, loc)
	prevDay := StatDayKey(dayStart.AddDate(0, 0, -1), loc)
	const rolloverSeconds = int64(statDurationCapSeconds)
	where := dialect.Q(w.DB, "(`day_key` = ?) OR (`day_key` = ? AND `event_at` < ?) OR (`day_key` = ? AND `event_at` >= ?)")
	whereArgs := []interface{}{dayKey, nextDay, dayEnd.Unix() + rolloverSeconds, prevDay, dayStart.Unix() - rolloverSeconds}

	var total int64
	if err := w.DB.Model(&model.StatEvent{}).Where(where, whereArgs...).Count(&total).Error; err != nil {
		return err
	}
	if total == 0 {
		return nil
	}
	if total > statRollupLargeDayThreshold {
		// 已做列裁剪；超过 20 万行/日会变慢，超过 100 万行/日应改为 SQL GROUP BY 聚合
		// 或接归档/ClickHouse（聚合表结构不变）。
		log.Printf("站点 %d 日 %d 事件数 %d 超过阈值 %d，本次仍按列裁剪聚合", w.Id, dayKey, total, statRollupLargeDayThreshold)
	}

	var events []*model.StatEvent
	if err := w.DB.Select(statRollupSelectColumns).Where(where, whereArgs...).
		Order(dialect.Q(w.DB, "`event_at` asc, `id` asc")).Find(&events).Error; err != nil {
		return err
	}
	// 无 own-day 原始事件时不覆盖已有聚合（仅前一日尾部上下文或次日窗口事件不算本日有数）。
	hasOwnDayEvent := false
	for _, ev := range events {
		if ev != nil && ev.DayKey == dayKey {
			hasOwnDayEvent = true
			break
		}
	}
	if !hasOwnDayEvent {
		return nil
	}

	// 活跃转化目标参与当日聚合（stat_goal_daily 由 rollup 派生，不新增写入路径）。
	var goals []model.StatGoal
	if w.DB.Migrator().HasTable(&model.StatGoal{}) {
		if err := w.DB.Where(dialect.Q(w.DB, "`active` = ?"), true).Find(&goals).Error; err != nil {
			return err
		}
	}

	res := buildStatDayAggregatesWithGoals(dayKey, events, loc, goals)
	if res.daily == nil {
		return nil
	}
	nowUnix := time.Now().Unix()
	res.daily.UpdatedTime = nowUnix
	for i := range res.pageRows {
		res.pageRows[i].UpdatedTime = nowUnix
	}
	for i := range res.refRows {
		res.refRows[i].UpdatedTime = nowUnix
	}
	for i := range res.campRows {
		res.campRows[i].UpdatedTime = nowUnix
	}
	for i := range res.deviceRows {
		res.deviceRows[i].UpdatedTime = nowUnix
	}
	for i := range res.geoRows {
		res.geoRows[i].UpdatedTime = nowUnix
	}
	for i := range res.eventRows {
		res.eventRows[i].UpdatedTime = nowUnix
	}
	for i := range res.goalRows {
		res.goalRows[i].UpdatedTime = nowUnix
	}

	return w.DB.Transaction(func(tx *gorm.DB) error {
		where := dialect.Q(tx, "`day_key` = ?")
		for _, dest := range []interface{}{
			&model.StatDaily{},
			&model.StatPageDaily{},
			&model.StatRefDaily{},
			&model.StatCampaignDaily{},
			&model.StatDeviceDaily{},
			&model.StatGeoDaily{},
			&model.StatEventDaily{},
			&model.StatGoalDaily{},
		} {
			if err := tx.Where(where, dayKey).Delete(dest).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(res.daily).Error; err != nil {
			return err
		}
		if len(res.pageRows) > 0 {
			if err := tx.CreateInBatches(&res.pageRows, 200).Error; err != nil {
				return err
			}
		}
		if len(res.refRows) > 0 {
			if err := tx.CreateInBatches(&res.refRows, 200).Error; err != nil {
				return err
			}
		}
		if len(res.campRows) > 0 {
			if err := tx.CreateInBatches(&res.campRows, 200).Error; err != nil {
				return err
			}
		}
		if len(res.deviceRows) > 0 {
			if err := tx.CreateInBatches(&res.deviceRows, 200).Error; err != nil {
				return err
			}
		}
		if len(res.geoRows) > 0 {
			if err := tx.CreateInBatches(&res.geoRows, 200).Error; err != nil {
				return err
			}
		}
		if len(res.eventRows) > 0 {
			if err := tx.CreateInBatches(&res.eventRows, 200).Error; err != nil {
				return err
			}
		}
		if len(res.goalRows) > 0 {
			if err := tx.CreateInBatches(&res.goalRows, 200).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// buildStatDayAggregates 是纯聚合函数（不访问 DB、不依赖当前时间，UpdatedTime 留 0
// 由写库前统一填充），保证同一批事件的多次运行结果完全一致（reflect.DeepEqual）。
//
// events 应包含目标日 D 及其窗口上下文：own-day 事件、次日 0–30 分钟事件、
// 必要的前一日尾部 30 分钟事件；函数自身按 event_at 与会话归属规则过滤。
//
// 不参与转化目标聚合（goals 传 nil），保留既有调用方兼容；需要目标达成时用
// buildStatDayAggregatesWithGoals。
func buildStatDayAggregates(dayKey uint, events []*model.StatEvent, loc *time.Location) statDayResult {
	return buildStatDayAggregatesWithGoals(dayKey, events, loc, nil)
}

// buildStatDayAggregatesWithGoals 与 buildStatDayAggregates 相同，额外按活跃目标
// goals（Active=true）派生 stat_goal_daily：只统计 own-day 事件，按 session 去重
// 计 conversions，按访客去重计 visitors，value_sum = goal.Value * conversions。
func buildStatDayAggregatesWithGoals(dayKey uint, events []*model.StatEvent, loc *time.Location, goals []model.StatGoal) statDayResult {
	if loc == nil {
		loc = time.Local
	}
	res := statDayResult{daily: &model.StatDaily{DayKey: dayKey}}
	dayStart, ok := StatDayTime(dayKey, loc)
	if !ok {
		return res
	}
	dayEnd := dayStart.AddDate(0, 0, 1)
	dayStartUnix := dayStart.Unix()
	dayEndUnix := dayEnd.Unix()
	windowStartUnix := dayStartUnix - statDurationCapSeconds
	windowEndUnix := dayEndUnix + statDurationCapSeconds

	ordered := make([]*model.StatEvent, 0, len(events))
	for _, ev := range events {
		if ev != nil {
			ordered = append(ordered, ev)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].EventAt != ordered[j].EventAt {
			return ordered[i].EventAt < ordered[j].EventAt
		}
		return ordered[i].Id < ordered[j].Id
	})

	dayAgg := &statDayAgg{
		dayKey:      dayKey,
		newVisitors: map[string]struct{}{},
		visitors:    map[string]struct{}{},
		sessions:    map[string]struct{}{},
	}
	pages := map[string]*statPageAgg{}
	refs := map[statRefKey]*statRefAgg{}
	campaigns := map[statCampKey]*statCampAgg{}
	sessionEvents := map[string][]*model.StatEvent{}
	devices := map[statDeviceKey]*statDeviceAgg{}
	geos := map[statGeoKey]*statGeoAgg{}
	eventDims := map[statEventDimKey]*statEventDimAgg{}
	// 只保留启用且规则完整的目标；inactive / 空 pattern 不产出 stat_goal_daily 行。
	activeGoals := make([]model.StatGoal, 0, len(goals))
	goalValues := make(map[uint]int64, len(goals))
	for _, g := range goals {
		if !g.Active || strings.TrimSpace(g.Pattern) == "" {
			continue
		}
		switch strings.TrimSpace(g.MatchType) {
		case statGoalMatchEvent, statGoalMatchURL, statGoalMatchPageviewEvent:
		default:
			continue
		}
		activeGoals = append(activeGoals, g)
		goalValues[g.Id] = g.Value
	}
	goalAggs := map[uint]*statGoalAgg{}

	getPage := func(ev *model.StatEvent) *statPageAgg {
		key := ev.UrlKey
		if key == "" {
			key = ev.UrlPath
		}
		page := pages[key]
		if page == nil {
			page = &statPageAgg{urlKey: key, urlPath: ev.UrlPath, pageId: ev.PageId, visitors: map[string]struct{}{}}
			pages[key] = page
		}
		if page.urlPath == "" {
			page.urlPath = ev.UrlPath
		}
		if page.pageId == 0 && ev.PageId != 0 {
			page.pageId = ev.PageId
		}
		return page
	}

	getCampaign := func(k statCampKey) *statCampAgg {
		c := campaigns[k]
		if c == nil {
			c = &statCampAgg{
				visitors:           map[string]struct{}{},
				sessions:           map[string]struct{}{},
				conversionSessions: map[string]struct{}{},
			}
			campaigns[k] = c
		}
		return c
	}

	// 事件级指标：PV / 页面 / 来源 / 活动 PV 只统计 own-day 事件（ev.DayKey == D）。
	// 同时按「会话上下文窗口 [day_start-30min, day_end+30min)」把事件归入会话。
	for _, ev := range ordered {
		if ev.EventAt >= windowStartUnix && ev.EventAt < windowEndUnix {
			sk := statSessionKey(ev)
			sessionEvents[sk] = append(sessionEvents[sk], ev)
		}
		if ev.DayKey != dayKey {
			continue
		}
		dayAgg.events++
		vk := statVisitorKey(ev)
		sk := statSessionKey(ev)

		// 事件明细（stat_event_daily）：所有 own-day 事件按 (event_name, url_key) 分组；
		// count=事件数、visitors=去重访客、value_sum 累加可解析为整数的 event_value。
		eventKey := statEventDimKey{eventName: ev.EventName, urlKey: ev.UrlKey}
		eventAgg := eventDims[eventKey]
		if eventAgg == nil {
			eventAgg = &statEventDimAgg{visitors: map[string]struct{}{}}
			eventDims[eventKey] = eventAgg
		}
		eventAgg.count++
		eventAgg.visitors[vk] = struct{}{}
		eventAgg.valueSum += statParseEventValue(ev.EventValue)

		// 转化目标：own-day 事件命中规则即按会话去重计一次达成（同一会话多次命中只计 1）。
		for gi := range activeGoals {
			g := &activeGoals[gi]
			if !statGoalEventMatches(g, ev) {
				continue
			}
			ga := goalAggs[g.Id]
			if ga == nil {
				ga = &statGoalAgg{conversions: map[string]struct{}{}, visitors: map[string]struct{}{}}
				goalAggs[g.Id] = ga
			}
			ga.conversions[sk] = struct{}{}
			ga.visitors[vk] = struct{}{}
		}

		if ev.EventName != StatEventPageView {
			continue
		}
		dayAgg.pv++
		dayAgg.visitors[vk] = struct{}{}
		if ev.IsNewVisitor != 0 {
			dayAgg.newVisitors[vk] = struct{}{}
		}
		page := getPage(ev)
		page.pv++
		page.visitors[vk] = struct{}{}

		// 设备维度（stat_device_daily）：空 device/browser/os 照实保留一列，
		// pv/visitors 与 pageview 口径一致（空串分组由前端显示为「未知」）。
		devKey := statDeviceKey{device: ev.Device, browser: ev.Browser, os: ev.Os}
		devAgg := devices[devKey]
		if devAgg == nil {
			devAgg = &statDeviceAgg{visitors: map[string]struct{}{}}
			devices[devKey] = devAgg
		}
		devAgg.pv++
		devAgg.visitors[vk] = struct{}{}

		// 地域维度（stat_geo_daily）：GeoIP 关闭/缺失时 country/region/city 全为空串一行。
		geoKey := statGeoKey{country: ev.Country, region: ev.Region, city: ev.City}
		geoAgg := geos[geoKey]
		if geoAgg == nil {
			geoAgg = &statGeoAgg{visitors: map[string]struct{}{}}
			geos[geoKey] = geoAgg
		}
		geoAgg.pv++
		geoAgg.visitors[vk] = struct{}{}

		rk := statRefKey{channel: ev.Channel, referrerHost: ev.ReferrerHost}
		ref := refs[rk]
		if ref == nil {
			ref = &statRefAgg{visitors: map[string]struct{}{}, sessions: map[string]struct{}{}}
			refs[rk] = ref
		}
		ref.pv++
		ref.visitors[vk] = struct{}{}
		ref.sessions[sk] = struct{}{}

		if statHasCampaign(ev) {
			camp := getCampaign(statCampaignKeyOf(ev))
			camp.pv++
			camp.visitors[vk] = struct{}{}
			camp.sessions[sk] = struct{}{}
		}
	}

	// 活动转化按 session 去重 + 归因：优先转化事件自身的 campaign，否则取同一会话
	// 上下文窗口内最早一个带 campaign 的事件（通常是落地 pageview）；找不到触点则
	// 不计入任何活动行。Conversions = 去重后的 conversionSessions 数。
	for _, ev := range ordered {
		if ev.DayKey != dayKey || !statIsConversionEvent(ev) {
			continue
		}
		sk := statSessionKey(ev)
		var ck statCampKey
		hasTouch := false
		if statHasCampaign(ev) {
			ck = statCampaignKeyOf(ev)
			hasTouch = true
		} else {
			for _, se := range sessionEvents[sk] {
				if statHasCampaign(se) {
					ck = statCampaignKeyOf(se)
					hasTouch = true
					break
				}
			}
		}
		if !hasTouch {
			continue
		}
		getCampaign(ck).conversionSessions[sk] = struct{}{}
	}

	// 会话级指标只统计「首事件落在 D 内」的会话（[day_start, day_end)）；
	// 首事件在 D+1 凌晨的会话属次日，不计入 D 的 sessions/bounces/duration。
	// 归属 D 的会话统计其上下文窗口内全部事件（含次日 0–30 分钟）：
	// 跳出（仅 1 次 pageview 且无其他业务事件，pageleave 不计）、停留时长
	// （最后事件 − 首事件，上限 1800s，负值归零，单事件记 0）、入口页（首个 pageview）、
	// 退出页（最后 pageview）。
	sessionKeys := make([]string, 0, len(sessionEvents))
	for sk := range sessionEvents {
		sessionKeys = append(sessionKeys, sk)
	}
	sort.Strings(sessionKeys)
	for _, sk := range sessionKeys {
		list := sessionEvents[sk]
		if len(list) == 0 {
			continue
		}
		first := list[0]
		if first.EventAt < dayStartUnix || first.EventAt >= dayEndUnix {
			continue
		}
		var pvEvents []*model.StatEvent
		otherEvents := 0
		for _, ev := range list {
			if ev.EventName == StatEventPageView {
				pvEvents = append(pvEvents, ev)
			} else if ev.EventName != StatEventPageLeave {
				otherEvents++
			}
		}
		// 只含 pageleave 的会话（无 Cookie 口径超 30 分钟窗口/跨零点被切出的
		// pageleave 事件）不计入 sessions，否则会虚增会话数并稀释跳出率。
		if len(pvEvents) == 0 {
			continue
		}
		dayAgg.sessions[sk] = struct{}{}
		duration := list[len(list)-1].EventAt - first.EventAt
		if duration < 0 {
			duration = 0
		}
		if duration > statDurationCapSeconds {
			duration = statDurationCapSeconds
		}
		if len(list) <= 1 {
			duration = 0
		}
		dayAgg.durationSum += duration
		bounce := len(pvEvents) == 1 && otherEvents == 0
		if bounce {
			dayAgg.bounces++
		}
		entryPage := getPage(pvEvents[0])
		exitPage := getPage(pvEvents[len(pvEvents)-1])
		entryPage.entries++
		exitPage.exits++
		if bounce {
			entryPage.bounces++
		}
		exitPage.durationSum += duration
	}

	// 组装待写入行，排序保证重算结果稳定、可幂等对比；UpdatedTime 由写库前统一填充。
	pageKeys := make([]string, 0, len(pages))
	for k := range pages {
		pageKeys = append(pageKeys, k)
	}
	sort.Strings(pageKeys)
	pageRows := make([]model.StatPageDaily, 0, len(pageKeys))
	for _, k := range pageKeys {
		p := pages[k]
		pageRows = append(pageRows, model.StatPageDaily{
			DayKey:      dayKey,
			UrlKey:      p.urlKey,
			UrlPath:     p.urlPath,
			PageId:      p.pageId,
			Pv:          p.pv,
			Visitors:    int64(len(p.visitors)),
			Entries:     p.entries,
			Exits:       p.exits,
			Bounces:     p.bounces,
			DurationSum: p.durationSum,
		})
	}

	refKeys := make([]statRefKey, 0, len(refs))
	for k := range refs {
		refKeys = append(refKeys, k)
	}
	sort.Slice(refKeys, func(i, j int) bool {
		if refKeys[i].channel != refKeys[j].channel {
			return refKeys[i].channel < refKeys[j].channel
		}
		return refKeys[i].referrerHost < refKeys[j].referrerHost
	})
	refRows := make([]model.StatRefDaily, 0, len(refKeys))
	for _, k := range refKeys {
		r := refs[k]
		refRows = append(refRows, model.StatRefDaily{
			DayKey:       dayKey,
			Channel:      k.channel,
			ReferrerHost: k.referrerHost,
			Pv:           r.pv,
			Visitors:     int64(len(r.visitors)),
			Sessions:     int64(len(r.sessions)),
		})
	}

	campKeys := make([]statCampKey, 0, len(campaigns))
	for k := range campaigns {
		campKeys = append(campKeys, k)
	}
	sort.Slice(campKeys, func(i, j int) bool {
		return statCampaignKeyString(campKeys[i]) < statCampaignKeyString(campKeys[j])
	})
	campRows := make([]model.StatCampaignDaily, 0, len(campKeys))
	for _, k := range campKeys {
		c := campaigns[k]
		campRows = append(campRows, model.StatCampaignDaily{
			DayKey:      dayKey,
			CampaignKey: statCampaignKeyString(k),
			Platform:    k.platform,
			Source:      k.source,
			Medium:      k.medium,
			Campaign:    k.campaign,
			Content:     k.content,
			Term:        k.term,
			Pv:          c.pv,
			Visitors:    int64(len(c.visitors)),
			Sessions:    int64(len(c.sessions)),
			Conversions: int64(len(c.conversionSessions)),
		})
	}

	res.daily = &model.StatDaily{
		DayKey:      dayKey,
		Pv:          dayAgg.pv,
		Visitors:    int64(len(dayAgg.visitors)),
		Sessions:    int64(len(dayAgg.sessions)),
		Bounces:     dayAgg.bounces,
		Events:      dayAgg.events,
		DurationSum: dayAgg.durationSum,
		NewVisitors: int64(len(dayAgg.newVisitors)),
	}
	res.pageRows = pageRows
	res.refRows = refRows
	res.campRows = campRows

	// 设备维度行：按 (device, browser, os) 排序，保证重算结果可幂等对比。
	devKeys := make([]statDeviceKey, 0, len(devices))
	for k := range devices {
		devKeys = append(devKeys, k)
	}
	sort.Slice(devKeys, func(i, j int) bool {
		if devKeys[i].device != devKeys[j].device {
			return devKeys[i].device < devKeys[j].device
		}
		if devKeys[i].browser != devKeys[j].browser {
			return devKeys[i].browser < devKeys[j].browser
		}
		return devKeys[i].os < devKeys[j].os
	})
	deviceRows := make([]model.StatDeviceDaily, 0, len(devKeys))
	for _, k := range devKeys {
		d := devices[k]
		deviceRows = append(deviceRows, model.StatDeviceDaily{
			DayKey:   dayKey,
			Device:   k.device,
			Browser:  k.browser,
			Os:       k.os,
			Pv:       d.pv,
			Visitors: int64(len(d.visitors)),
		})
	}

	// 地域维度行：按 (country, region, city) 排序。
	geoKeys := make([]statGeoKey, 0, len(geos))
	for k := range geos {
		geoKeys = append(geoKeys, k)
	}
	sort.Slice(geoKeys, func(i, j int) bool {
		if geoKeys[i].country != geoKeys[j].country {
			return geoKeys[i].country < geoKeys[j].country
		}
		if geoKeys[i].region != geoKeys[j].region {
			return geoKeys[i].region < geoKeys[j].region
		}
		return geoKeys[i].city < geoKeys[j].city
	})
	geoRows := make([]model.StatGeoDaily, 0, len(geoKeys))
	for _, k := range geoKeys {
		g := geos[k]
		geoRows = append(geoRows, model.StatGeoDaily{
			DayKey:   dayKey,
			Country:  k.country,
			Region:   k.region,
			City:     k.city,
			Pv:       g.pv,
			Visitors: int64(len(g.visitors)),
		})
	}

	// 事件明细行：按 (event_name, url_key) 排序。
	eventKeys := make([]statEventDimKey, 0, len(eventDims))
	for k := range eventDims {
		eventKeys = append(eventKeys, k)
	}
	sort.Slice(eventKeys, func(i, j int) bool {
		if eventKeys[i].eventName != eventKeys[j].eventName {
			return eventKeys[i].eventName < eventKeys[j].eventName
		}
		return eventKeys[i].urlKey < eventKeys[j].urlKey
	})
	eventRows := make([]model.StatEventDaily, 0, len(eventKeys))
	for _, k := range eventKeys {
		e := eventDims[k]
		eventRows = append(eventRows, model.StatEventDaily{
			DayKey:    dayKey,
			EventName: k.eventName,
			UrlKey:    k.urlKey,
			Count:     e.count,
			Visitors:  int64(len(e.visitors)),
			ValueSum:  e.valueSum,
		})
	}

	// 目标达成行：只输出 conversions > 0 的启用目标，按 goal_id 升序。
	goalIDs := make([]uint, 0, len(goalAggs))
	for id := range goalAggs {
		goalIDs = append(goalIDs, id)
	}
	sort.Slice(goalIDs, func(i, j int) bool { return goalIDs[i] < goalIDs[j] })
	goalRows := make([]model.StatGoalDaily, 0, len(goalIDs))
	for _, id := range goalIDs {
		agg := goalAggs[id]
		conversions := int64(len(agg.conversions))
		if conversions <= 0 {
			continue
		}
		goalRows = append(goalRows, model.StatGoalDaily{
			DayKey:      dayKey,
			GoalId:      id,
			Conversions: conversions,
			Visitors:    int64(len(agg.visitors)),
			ValueSum:    goalValues[id] * conversions,
		})
	}

	res.deviceRows = deviceRows
	res.geoRows = geoRows
	res.eventRows = eventRows
	res.goalRows = goalRows
	return res
}

// RollupStatDays 幂等重算指定日期列表；重复调用结果一致。
func (w *Website) RollupStatDays(dayKeys ...uint) error {
	return w.rollupStatDaysInternal(dayKeys, nil)
}

// RollupStatRange 重算 [startDay, endDay] 的聚合（跨度上限 370 天，避免被大范围拖死）。
// 供后台/手动重建使用；报表读取路径不走这里。
func (w *Website) RollupStatRange(startDay, endDay uint) error {
	if w == nil || w.DB == nil {
		return nil
	}
	if startDay == 0 || endDay == 0 || startDay > endDay {
		return nil
	}
	loc := w.statLocation()
	start, ok := StatDayTime(startDay, loc)
	if !ok {
		return nil
	}
	mu := statRollupLockFor(w.Id)
	mu.Lock()
	defer mu.Unlock()
	var days []uint
	cur := start
	for i := 0; i < 370; i++ {
		day := StatDayKey(cur, loc)
		if day > endDay {
			break
		}
		days = append(days, day)
		cur = cur.AddDate(0, 0, 1)
	}
	return w.RollupStatDays(days...)
}

// RefreshStatRollupsRecent 供定时任务调用（10 分钟一次）：
// 报表读取路径只读聚合表，不触发任何重算；「今天」的新鲜度由这里维护：
//   - 每次只重算今天；
//   - 进程首次运行 / 跨日后首次任务补算昨天 + 前 3 天一次；
//   - 补算迟到标记日期（成功重算后清除标记，失败保留）。
func (w *Website) RefreshStatRollupsRecent(now time.Time) error {
	if w == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	loc := w.statLocation()
	siteID := w.Id
	mu := statRollupLockFor(siteID)
	mu.Lock()
	defer mu.Unlock()

	today := StatDayKey(now, loc)
	var lastRunDay uint
	if v, ok := statRollupLast.Load(siteID); ok {
		if d, ok := v.(uint); ok {
			lastRunDay = d
		}
	}
	lateDays := statLateDaysSnapshot(siteID)
	days := statRollupScheduleDays(now, loc, lastRunDay, lateDays)
	if err := w.rollupStatDaysInternal(days, func(day uint) {
		clearStatLateDay(siteID, day)
	}); err != nil {
		log.Printf("站点 %d 定时重算事件聚合失败：%v", siteID, err)
		return err
	}
	statRollupLast.Store(siteID, today)
	return nil
}

// CleanupStatEvents 按配置的保留天数分批清理原始事件（聚合表永久保留）。
// 双引擎兼容：先 SELECT id ... LIMIT 5000 再 DELETE ... WHERE id IN (...)（PG 不支持
// DELETE ... LIMIT）；每批独立提交，单日任务最多 200 批，避免长事务。
// 任何查询/删除错误都直接返回，不静默吞掉。
func (w *Website) CleanupStatEvents() error {
	if w == nil || w.DB == nil {
		return nil
	}
	if !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return nil
	}
	cfg := w.GetStatisticSetting()
	retention := 90
	if cfg != nil && cfg.RetentionDays > 0 {
		retention = cfg.RetentionDays
	}
	loc := w.statLocation()
	cutoff := StatDayKey(time.Now().AddDate(0, 0, -retention), loc)
	for i := 0; i < 200; i++ {
		var ids []uint
		if err := w.DB.Model(&model.StatEvent{}).
			Where(dialect.Q(w.DB, "`day_key` < ?"), cutoff).
			Order(dialect.Q(w.DB, "`id` asc")).Limit(5000).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		if err := w.DB.Where("id IN ?", ids).Delete(&model.StatEvent{}).Error; err != nil {
			return err
		}
		if len(ids) < 5000 {
			return nil
		}
	}
	return nil
}

// ===== 报表查询 =====

type StatOverviewRow struct {
	DayKey      uint    `json:"day_key"`
	Date        string  `json:"date"`
	Pv          int64   `json:"pv"`
	Visitors    int64   `json:"visitors"`
	Sessions    int64   `json:"sessions"`
	Bounces     int64   `json:"bounces"`
	BounceRate  float64 `json:"bounce_rate"`
	Events      int64   `json:"events"`
	DurationSum int64   `json:"duration_sum"`
	AvgDuration float64 `json:"avg_duration"`
	NewVisitors int64   `json:"new_visitors"`
}

type StatOverviewSummary struct {
	Pv          int64   `json:"pv"`
	Visitors    int64   `json:"visitors"`
	Sessions    int64   `json:"sessions"`
	Bounces     int64   `json:"bounces"`
	BounceRate  float64 `json:"bounce_rate"`
	Events      int64   `json:"events"`
	DurationSum int64   `json:"duration_sum"`
	AvgDuration float64 `json:"avg_duration"`
	NewVisitors int64   `json:"new_visitors"`
}

type StatOverviewReport struct {
	StartDay uint                `json:"start_day"`
	EndDay   uint                `json:"end_day"`
	List     []StatOverviewRow   `json:"list"`
	Summary  StatOverviewSummary `json:"summary"`
}

func statBounceRate(bounces, sessions int64) float64 {
	if sessions <= 0 {
		return 0
	}
	return float64(bounces) / float64(sessions)
}

func statAvgDuration(durationSum, sessions int64) float64 {
	if sessions <= 0 {
		return 0
	}
	return float64(durationSum) / float64(sessions)
}

// GetStatOverview 返回按天访问概览与区间汇总；读路径只读 stat_daily 聚合表，
// 不扫描原始事件（今天的新鲜度由 10 分钟定时任务维护）。
func (w *Website) GetStatOverview(startDay, endDay uint) *StatOverviewReport {
	report := &StatOverviewReport{StartDay: startDay, EndDay: endDay, List: []StatOverviewRow{}}
	if w == nil || w.DB == nil {
		return report
	}
	var rows []model.StatDaily
	if err := w.DB.Where(dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?"), startDay, endDay).
		Order(dialect.Q(w.DB, "`day_key` asc")).Find(&rows).Error; err != nil {
		return report
	}
	loc := w.statLocation()
	for _, r := range rows {
		date := ""
		if t, ok := StatDayTime(r.DayKey, loc); ok {
			date = t.Format("2006-01-02")
		}
		row := StatOverviewRow{
			DayKey:      r.DayKey,
			Date:        date,
			Pv:          r.Pv,
			Visitors:    r.Visitors,
			Sessions:    r.Sessions,
			Bounces:     r.Bounces,
			BounceRate:  statBounceRate(r.Bounces, r.Sessions),
			Events:      r.Events,
			DurationSum: r.DurationSum,
			AvgDuration: statAvgDuration(r.DurationSum, r.Sessions),
			NewVisitors: r.NewVisitors,
		}
		report.List = append(report.List, row)
		report.Summary.Pv += r.Pv
		report.Summary.Visitors += r.Visitors
		report.Summary.Sessions += r.Sessions
		report.Summary.Bounces += r.Bounces
		report.Summary.Events += r.Events
		report.Summary.DurationSum += r.DurationSum
		report.Summary.NewVisitors += r.NewVisitors
	}
	report.Summary.BounceRate = statBounceRate(report.Summary.Bounces, report.Summary.Sessions)
	report.Summary.AvgDuration = statAvgDuration(report.Summary.DurationSum, report.Summary.Sessions)
	return report
}

type StatPageRow struct {
	UrlKey      string  `json:"url_key"`
	UrlPath     string  `json:"url_path"`
	PageId      uint    `json:"page_id"`
	Title       string  `json:"title"`
	Pv          int64   `json:"pv"`
	Visitors    int64   `json:"visitors"`
	Entries     int64   `json:"entries"`
	Exits       int64   `json:"exits"`
	Bounces     int64   `json:"bounces"`
	BounceRate  float64 `json:"bounce_rate"`
	DurationSum int64   `json:"duration_sum"`
	AvgDuration float64 `json:"avg_duration"`
}

// statPageAggRow 是页面报表按 url_key 汇总后的分组行。
type statPageAggRow struct {
	UrlKey      string `gorm:"column:url_key"`
	UrlPath     string `gorm:"column:url_path"`
	PageId      uint   `gorm:"column:page_id"`
	Pv          int64  `gorm:"column:pv"`
	Visitors    int64  `gorm:"column:visitors"`
	Entries     int64  `gorm:"column:entries"`
	Exits       int64  `gorm:"column:exits"`
	Bounces     int64  `gorm:"column:bounces"`
	DurationSum int64  `gorm:"column:duration_sum"`
}

// statPageRowFromAgg 把页面分组聚合转换成报表行。
// bounces/duration_sum 都是会话级指标（bounces 记在入口页、duration_sum 记在
// 退出页，见 buildStatDayAggregates），所以跳出率分母是 entries（入口会话数）、
// 平均停留分母是 exits（退出会话数），不能用事件级 pv，否则会被多页浏览稀释。
func statPageRowFromAgg(a statPageAggRow) StatPageRow {
	return StatPageRow{
		UrlKey:      a.UrlKey,
		UrlPath:     a.UrlPath,
		PageId:      a.PageId,
		Pv:          a.Pv,
		Visitors:    a.Visitors,
		Entries:     a.Entries,
		Exits:       a.Exits,
		Bounces:     a.Bounces,
		BounceRate:  statBounceRate(a.Bounces, a.Entries),
		DurationSum: a.DurationSum,
		AvgDuration: statAvgDuration(a.DurationSum, a.Exits),
	}
}

// GetStatPageReport 按 URL 路径汇总页面级报表；支持分页、关键词与排序白名单。
func (w *Website) GetStatPageReport(startDay, endDay uint, keyword string, orderBy, order string, current, pageSize int) ([]StatPageRow, int64) {
	if w == nil || w.DB == nil {
		return []StatPageRow{}, 0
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

	where := dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?")
	args := []interface{}{startDay, endDay}
	keyword = strings.TrimSpace(keyword)
	if keyword != "" {
		where += " AND " + dialect.Q(w.DB, "`url_path` LIKE ?")
		args = append(args, "%"+keyword+"%")
	}

	orderCols := map[string]string{
		"pv":           "pv",
		"visitors":     "visitors",
		"entries":      "entries",
		"exits":        "exits",
		"bounces":      "bounces",
		"duration_sum": "duration_sum",
	}
	orderCol := orderCols[strings.ToLower(strings.TrimSpace(orderBy))]
	if orderCol == "" {
		orderCol = "pv"
	}
	dir := "DESC"
	if strings.EqualFold(strings.TrimSpace(order), "asc") {
		dir = "ASC"
	}

	var total int64
	if err := w.DB.Model(&model.StatPageDaily{}).Where(where, args...).
		Select("COUNT(DISTINCT url_key)").Row().Scan(&total); err != nil {
		return []StatPageRow{}, 0
	}

	var aggs []statPageAggRow
	selectSQL := "url_key, MAX(url_path) AS url_path, MAX(page_id) AS page_id, " +
		"SUM(pv) AS pv, SUM(visitors) AS visitors, SUM(entries) AS entries, " +
		"SUM(exits) AS exits, SUM(bounces) AS bounces, SUM(duration_sum) AS duration_sum"
	err := w.DB.Model(&model.StatPageDaily{}).Where(where, args...).
		Select(selectSQL).Group("url_key").
		Order(orderCol + " " + dir + ", url_key ASC").
		Limit(pageSize).Offset((current - 1) * pageSize).Scan(&aggs).Error
	if err != nil {
		return []StatPageRow{}, total
	}

	rows := make([]StatPageRow, 0, len(aggs))
	pageIDs := make([]int64, 0)
	seenIDs := map[uint]bool{}
	for _, a := range aggs {
		rows = append(rows, statPageRowFromAgg(a))
		if a.PageId > 0 && !seenIDs[a.PageId] {
			seenIDs[a.PageId] = true
			pageIDs = append(pageIDs, int64(a.PageId))
		}
	}
	if len(pageIDs) > 0 && w.DB.Migrator().HasTable(&model.Archive{}) {
		var titles []struct {
			Id    uint   `gorm:"column:id"`
			Title string `gorm:"column:title"`
		}
		if err := w.DB.Table("archives").Select("id, title").Where("id IN ?", pageIDs).Scan(&titles).Error; err == nil {
			titleMap := make(map[uint]string, len(titles))
			for _, t := range titles {
				titleMap[t.Id] = t.Title
			}
			for i := range rows {
				if rows[i].PageId > 0 {
					rows[i].Title = titleMap[rows[i].PageId]
				}
			}
		}
	}
	return rows, total
}

type StatChannelRow struct {
	Channel  string `json:"channel"`
	Pv       int64  `json:"pv"`
	Visitors int64  `json:"visitors"`
	Sessions int64  `json:"sessions"`
}

type StatReferrerRow struct {
	Channel      string `json:"channel"`
	ReferrerHost string `json:"referrer_host"`
	Pv           int64  `json:"pv"`
	Visitors     int64  `json:"visitors"`
	Sessions     int64  `json:"sessions"`
}

type StatSourceReport struct {
	Channels  []StatChannelRow  `json:"channels"`
	Referrers []StatReferrerRow `json:"referrers"`
}

// GetStatSourceReport 返回渠道分布与来源域名明细。
func (w *Website) GetStatSourceReport(startDay, endDay uint) *StatSourceReport {
	report := &StatSourceReport{Channels: []StatChannelRow{}, Referrers: []StatReferrerRow{}}
	if w == nil || w.DB == nil {
		return report
	}
	where := dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?")
	var channels []StatChannelRow
	if err := w.DB.Model(&model.StatRefDaily{}).Where(where, startDay, endDay).
		Select("channel, SUM(pv) AS pv, SUM(visitors) AS visitors, SUM(sessions) AS sessions").
		Group("channel").Order("pv DESC, channel ASC").Scan(&channels).Error; err == nil {
		report.Channels = channels
	}
	var rows []StatReferrerRow
	if err := w.DB.Model(&model.StatRefDaily{}).Where(where, startDay, endDay).
		Select("channel, referrer_host, SUM(pv) AS pv, SUM(visitors) AS visitors, SUM(sessions) AS sessions").
		Group("channel, referrer_host").Order("pv DESC, referrer_host ASC").Limit(100).Scan(&rows).Error; err == nil {
		report.Referrers = rows
	}
	return report
}

type StatCampaignRow struct {
	Platform    string `json:"platform"`
	Source      string `json:"source"`
	Medium      string `json:"medium"`
	Campaign    string `json:"campaign"`
	Content     string `json:"content"`
	Term        string `json:"term"`
	Pv          int64  `json:"pv"`
	Visitors    int64  `json:"visitors"`
	Sessions    int64  `json:"sessions"`
	Conversions int64  `json:"conversions"`
}

// GetStatCampaignReport 返回 UTM/广告平台活动报表。
func (w *Website) GetStatCampaignReport(startDay, endDay uint) []StatCampaignRow {
	if w == nil || w.DB == nil {
		return []StatCampaignRow{}
	}
	var rows []StatCampaignRow
	if err := w.DB.Model(&model.StatCampaignDaily{}).
		Where(dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?"), startDay, endDay).
		Select("platform, source, medium, campaign, content, term, SUM(pv) AS pv, SUM(visitors) AS visitors, SUM(sessions) AS sessions, SUM(conversions) AS conversions").
		Group("platform, source, medium, campaign, content, term").
		Order("pv DESC, campaign ASC").Limit(200).Scan(&rows).Error; err != nil {
		log.Printf("站点 %d 查询活动报表失败：%v", w.Id, err)
		return []StatCampaignRow{}
	}
	if rows == nil {
		return []StatCampaignRow{}
	}
	return rows
}

type StatRealtimeRow struct {
	Id          uint   `json:"id"`
	EventName   string `json:"event_name"`
	UrlPath     string `json:"url_path"`
	PageId      uint   `json:"page_id"`
	Referrer    string `json:"referrer"`
	Channel     string `json:"channel"`
	Source      string `json:"source"`
	Device      string `json:"device"`
	Ip          string `json:"ip"`
	EventAt     int64  `json:"event_at"`
	CreatedTime int64  `json:"created_time"`
}

type StatRealtimeReport struct {
	Online int               `json:"online"`
	Rows   []StatRealtimeRow `json:"rows"`
}

// GetStatRealtimeReport 返回近 N 分钟在线会话数与最近事件流水（IP 脱敏）。
// 索引：按 event_at >= since 过滤并 event_at desc 排序，走 idx_stat_event_event_at
// （近 1 小时窗口跨零点时不需要额外 day_key 条件）；limit 上限 200，非法值回落默认 20。
func (w *Website) GetStatRealtimeReport(minutes, limit int) *StatRealtimeReport {
	report := &StatRealtimeReport{Rows: []StatRealtimeRow{}}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return report
	}
	if minutes < 1 {
		minutes = 5
	}
	if minutes > 60 {
		minutes = 60
	}
	if limit < 1 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	since := time.Now().Add(-time.Duration(minutes) * time.Minute).Unix()
	var sessions []string
	if err := w.DB.Model(&model.StatEvent{}).
		Where(dialect.Q(w.DB, "`event_at` >= ?"), since).
		Distinct("session_id").Pluck("session_id", &sessions).Error; err != nil {
		log.Printf("站点 %d 查询实时在线会话失败：%v", w.Id, err)
	}
	online := 0
	for _, s := range sessions {
		if strings.TrimSpace(s) != "" {
			online++
		}
	}
	var events []model.StatEvent
	if err := w.DB.Where(dialect.Q(w.DB, "`event_at` >= ?"), since).
		Order(dialect.Q(w.DB, "`event_at` desc, `id` desc")).Limit(limit).Find(&events).Error; err != nil {
		log.Printf("站点 %d 查询实时事件流水失败：%v", w.Id, err)
		report.Online = online
		return report
	}
	for _, ev := range events {
		report.Rows = append(report.Rows, StatRealtimeRow{
			Id:          ev.Id,
			EventName:   ev.EventName,
			UrlPath:     ev.UrlPath,
			PageId:      ev.PageId,
			Referrer:    ev.ReferrerHost,
			Channel:     ev.Channel,
			Source:      ev.UtmSource,
			Device:      ev.Device,
			Ip:          MaskStatIP(ev.Ip, configMaskMode()),
			EventAt:     ev.EventAt,
			CreatedTime: ev.CreatedTime,
		})
	}
	report.Online = online
	return report
}

func configMaskMode() string {
	return "mask"
}
