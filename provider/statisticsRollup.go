package provider

import (
	"crypto/md5"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// 报表读取路径只查按日聚合表（stat_daily / stat_page_daily / ...），
// 不扫原始事件表；今日与最近几天的原始事件用 10 分钟定时任务重算，
// 查询时也会按请求的日期区间幂等重算一次，保证刚入库的数据立即出现在报表里。

const statDurationCapSeconds = int64(1800)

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
	pv          int64
	conversions int64
	visitors    map[string]struct{}
	sessions    map[string]struct{}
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

// rollupStatDay 重算某一天的四个聚合表；原始事件为空时不覆盖已有聚合
// （原始事件可能已按保留期清理，聚合表是永久数据）。
func (w *Website) rollupStatDay(dayKey uint) error {
	if w == nil || w.DB == nil {
		return nil
	}
	var events []*model.StatEvent
	if err := w.DB.Where(dialect.Q(w.DB, "`day_key` = ?"), dayKey).
		Order(dialect.Q(w.DB, "`event_at` asc, `id` asc")).Find(&events).Error; err != nil {
		return err
	}
	if len(events) == 0 {
		return nil
	}

	dayAgg := &statDayAgg{
		dayKey:      dayKey,
		events:      int64(len(events)),
		newVisitors: map[string]struct{}{},
		visitors:    map[string]struct{}{},
		sessions:    map[string]struct{}{},
	}
	pages := map[string]*statPageAgg{}
	refs := map[statRefKey]*statRefAgg{}
	campaigns := map[statCampKey]*statCampAgg{}
	sessionEvents := map[string][]*model.StatEvent{}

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

	for _, ev := range events {
		vk := statVisitorKey(ev)
		sk := statSessionKey(ev)
		sessionEvents[sk] = append(sessionEvents[sk], ev)
		if ev.EventName != StatEventPageView {
			if statHasCampaign(ev) && (ev.EventName == "generate_lead" || ev.EventName == "form_submit") {
				ck := statCampKey{
					platform: ev.Platform,
					source:   ev.UtmSource,
					medium:   ev.UtmMedium,
					campaign: ev.UtmCampaign,
					content:  ev.UtmContent,
					term:     ev.UtmTerm,
				}
				camp := campaigns[ck]
				if camp == nil {
					camp = &statCampAgg{visitors: map[string]struct{}{}, sessions: map[string]struct{}{}}
					campaigns[ck] = camp
				}
				camp.conversions++
			}
			continue
		}
		dayAgg.pv++
		dayAgg.visitors[vk] = struct{}{}
		dayAgg.sessions[sk] = struct{}{}
		if ev.IsNewVisitor != 0 {
			dayAgg.newVisitors[vk] = struct{}{}
		}
		page := getPage(ev)
		page.pv++
		page.visitors[vk] = struct{}{}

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
			ck := statCampKey{
				platform: ev.Platform,
				source:   ev.UtmSource,
				medium:   ev.UtmMedium,
				campaign: ev.UtmCampaign,
				content:  ev.UtmContent,
				term:     ev.UtmTerm,
			}
			camp := campaigns[ck]
			if camp == nil {
				camp = &statCampAgg{visitors: map[string]struct{}{}, sessions: map[string]struct{}{}}
				campaigns[ck] = camp
			}
			camp.pv++
			camp.visitors[vk] = struct{}{}
			camp.sessions[sk] = struct{}{}
		}
	}

	// 会话级指标：停留时长、跳出、入口/退出页。
	for _, list := range sessionEvents {
		if len(list) == 0 {
			continue
		}
		var pvEvents []*model.StatEvent
		otherEvents := 0
		firstAt, lastAt := list[0].EventAt, list[0].EventAt
		for _, ev := range list {
			if ev.EventAt < firstAt {
				firstAt = ev.EventAt
			}
			if ev.EventAt > lastAt {
				lastAt = ev.EventAt
			}
			if ev.EventName == StatEventPageView {
				pvEvents = append(pvEvents, ev)
			} else if ev.EventName != StatEventPageLeave {
				otherEvents++
			}
		}
		if len(pvEvents) == 0 {
			continue
		}
		duration := lastAt - firstAt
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

	nowUnix := time.Now().Unix()

	// 组装待写入行，排序保证重算结果稳定、可幂等对比。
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
			UpdatedTime: nowUnix,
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
			UpdatedTime:  nowUnix,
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
			Conversions: c.conversions,
			UpdatedTime: nowUnix,
		})
	}

	dailyRow := model.StatDaily{
		DayKey:      dayKey,
		Pv:          dayAgg.pv,
		Visitors:    int64(len(dayAgg.visitors)),
		Sessions:    int64(len(dayAgg.sessions)),
		Bounces:     dayAgg.bounces,
		Events:      dayAgg.events,
		DurationSum: dayAgg.durationSum,
		NewVisitors: int64(len(dayAgg.newVisitors)),
		UpdatedTime: nowUnix,
	}

	return w.DB.Transaction(func(tx *gorm.DB) error {
		where := dialect.Q(tx, "`day_key` = ?")
		for _, dest := range []interface{}{
			&model.StatDaily{},
			&model.StatPageDaily{},
			&model.StatRefDaily{},
			&model.StatCampaignDaily{},
		} {
			if err := tx.Where(where, dayKey).Delete(dest).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&dailyRow).Error; err != nil {
			return err
		}
		if len(pageRows) > 0 {
			if err := tx.CreateInBatches(&pageRows, 200).Error; err != nil {
				return err
			}
		}
		if len(refRows) > 0 {
			if err := tx.CreateInBatches(&refRows, 200).Error; err != nil {
				return err
			}
		}
		if len(campRows) > 0 {
			if err := tx.CreateInBatches(&campRows, 200).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// RollupStatDays 幂等重算指定日期列表；重复调用结果一致。
func (w *Website) RollupStatDays(dayKeys ...uint) error {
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
	}
	return nil
}

// RollupStatRange 重算 [startDay, endDay] 的聚合（跨度上限 370 天，避免被大范围拖死）。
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

// RefreshStatRollupsRecent 供定时任务调用：吸收迟到事件，重算今天与最近 3 天。
func (w *Website) RefreshStatRollupsRecent(now time.Time) error {
	if w == nil {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	loc := w.statLocation()
	days := make([]uint, 0, 4)
	for i := 0; i < 4; i++ {
		days = append(days, StatDayKey(now.AddDate(0, 0, -i), loc))
	}
	return w.RollupStatDays(days...)
}

// CleanupStatEvents 按配置的保留天数分批清理原始事件（聚合表永久保留）。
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

// GetStatOverview 返回按天访问概览与区间汇总；读取前幂等重算请求区间。
func (w *Website) GetStatOverview(startDay, endDay uint) *StatOverviewReport {
	report := &StatOverviewReport{StartDay: startDay, EndDay: endDay, List: []StatOverviewRow{}}
	if w == nil || w.DB == nil {
		return report
	}
	_ = w.RollupStatRange(startDay, endDay)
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
	_ = w.RollupStatRange(startDay, endDay)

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

	type aggRow struct {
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
	var aggs []aggRow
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
		rows = append(rows, StatPageRow{
			UrlKey:      a.UrlKey,
			UrlPath:     a.UrlPath,
			PageId:      a.PageId,
			Pv:          a.Pv,
			Visitors:    a.Visitors,
			Entries:     a.Entries,
			Exits:       a.Exits,
			Bounces:     a.Bounces,
			BounceRate:  statBounceRate(a.Bounces, a.Pv),
			DurationSum: a.DurationSum,
			AvgDuration: statAvgDuration(a.DurationSum, a.Pv),
		})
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
	_ = w.RollupStatRange(startDay, endDay)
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
	_ = w.RollupStatRange(startDay, endDay)
	var rows []StatCampaignRow
	_ = w.DB.Model(&model.StatCampaignDaily{}).
		Where(dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?"), startDay, endDay).
		Select("platform, source, medium, campaign, content, term, SUM(pv) AS pv, SUM(visitors) AS visitors, SUM(sessions) AS sessions, SUM(conversions) AS conversions").
		Group("platform, source, medium, campaign, content, term").
		Order("pv DESC, campaign ASC").Scan(&rows).Error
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
	_ = w.DB.Model(&model.StatEvent{}).
		Where(dialect.Q(w.DB, "`event_at` >= ?"), since).
		Distinct("session_id").Pluck("session_id", &sessions).Error
	online := 0
	for _, s := range sessions {
		if strings.TrimSpace(s) != "" {
			online++
		}
	}
	var events []model.StatEvent
	if err := w.DB.Where(dialect.Q(w.DB, "`event_at` >= ?"), since).
		Order(dialect.Q(w.DB, "`event_at` desc, `id` desc")).Limit(limit).Find(&events).Error; err != nil {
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
