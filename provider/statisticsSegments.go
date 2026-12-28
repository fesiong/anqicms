package provider

import (
	"sort"
	"strings"
	"time"

	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// ============================================================================
// P3 预设细分（来源/设备/页面组）
//
// 边界声明（方案 §10 验收项）：本模块只提供预设维度过滤（channel/device/page_group/
// utm_source/country），条件列名由服务端白名单映射，**不提供任意 Segment SQL
// 构建器**，不接受用户传入列名、表达式或联表。
//
// 细分查询走原始 stat_event（日聚合表是按天+单一维度预聚合的，无法交叉过滤），
// 因此对日期窗口设上限（StatSegmentMaxRangeDays），防止大范围扫描拖垮库。
// ============================================================================

const (
	// StatSegmentMaxRangeDays 是细分/漏斗查询的原始事件扫描窗口上限。
	StatSegmentMaxRangeDays = 31
	// StatSegmentMaxRows 是漏斗会话扫描的行数保护上限（session×step 组合行）。
	StatSegmentMaxRows = 200000
)

// StatSegmentRow 是细分报表的一天一行。
type StatSegmentRow struct {
	DayKey   uint   `json:"day_key"`
	Date     string `json:"date"`
	Pv       int64  `json:"pv"`
	Visitors int64  `json:"visitors"`
	Sessions int64  `json:"sessions"`
}

// StatSegmentSummary 是细分区间汇总。
// 注意：Visitors/Sessions 是按天去重值的求和，跨天同一访客会被重复计
// （原始事件全窗口一次去重代价过高，v1 接受该口径）。
type StatSegmentSummary struct {
	Pv       int64 `json:"pv"`
	Visitors int64 `json:"visitors"`
	Sessions int64 `json:"sessions"`
}

// StatSegmentReport 是预设细分报表（按天 + 汇总）。
type StatSegmentReport struct {
	StartDay uint               `json:"start_day"`
	EndDay   uint               `json:"end_day"`
	Clamped  bool               `json:"clamped"` // true=请求窗口超过上限被裁剪
	Rows     []StatSegmentRow   `json:"rows"`
	Summary  StatSegmentSummary `json:"summary"`
}

// StatSegmentOptions 是细分过滤项的可选值（供前端下拉）。
type StatSegmentOptions struct {
	Channels   []string `json:"channels"`
	Devices    []string `json:"devices"`
	PageGroups []string `json:"page_groups"`
	Countries  []string `json:"countries"`
}

// statSegmentWhere 把白名单过滤条件拼成 WHERE 片段（列名全部来自常量映射，不接受用户输入）。
func statSegmentWhere(f request.StatSegmentFilter) (string, []interface{}) {
	var conds []string
	var args []interface{}
	if v := strings.TrimSpace(f.Channel); v != "" {
		conds = append(conds, "`channel` = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.Device); v != "" {
		conds = append(conds, "`device` = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.PageGroup); v != "" {
		// 页面组 = url_path 前缀（以 / 开头的路径段），LIKE 走索引前缀。
		conds = append(conds, "`url_path` LIKE ?")
		args = append(args, escapeStatLikePrefix(v)+"%")
	}
	if v := strings.TrimSpace(f.UtmSource); v != "" {
		conds = append(conds, "`utm_source` = ?")
		args = append(args, v)
	}
	if v := strings.TrimSpace(f.Country); v != "" {
		conds = append(conds, "`country` = ?")
		args = append(args, v)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return strings.Join(conds, " AND "), args
}

// escapeStatLikePrefix 转义 LIKE 前缀中的通配符，防止过滤值注入通配。
func escapeStatLikePrefix(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	s = strings.ReplaceAll(s, "_", `\_`)
	return s
}

// ClampStatSegmentRange 把区间裁剪到最近 StatSegmentMaxRangeDays 天（含首尾）。
// 返回裁剪后的首尾日与是否发生裁剪。
func ClampStatSegmentRange(startDay, endDay uint) (uint, uint, bool) {
	if startDay == 0 || endDay == 0 || startDay <= endDay {
		if startDay == 0 || endDay == 0 {
			return startDay, endDay, false
		}
		span := int(endDay-startDay) + 1
		if span <= StatSegmentMaxRangeDays {
			return startDay, endDay, false
		}
		return endDay - uint(StatSegmentMaxRangeDays-1), endDay, true
	}
	return endDay, startDay, true
}

// GetStatSegmentReport 返回预设细分过滤后的按天访问报表（原始事件口径）。
func (w *Website) GetStatSegmentReport(startDay, endDay uint, filter request.StatSegmentFilter) *StatSegmentReport {
	report := &StatSegmentReport{Rows: []StatSegmentRow{}}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return report
	}
	startDay, endDay, clamped := ClampStatSegmentRange(startDay, endDay)
	report.StartDay = startDay
	report.EndDay = endDay
	report.Clamped = clamped
	if startDay == 0 || endDay == 0 || startDay > endDay {
		return report
	}
	where := "`day_key` >= ? AND `day_key` <= ? AND `event_name` = 'pageview'"
	args := []interface{}{startDay, endDay}
	if extra, extraArgs := statSegmentWhere(filter); extra != "" {
		where += " AND " + extra
		args = append(args, extraArgs...)
	}
	type segRow struct {
		DayKey   uint  `gorm:"column:day_key"`
		Pv       int64 `gorm:"column:pv"`
		Visitors int64 `gorm:"column:visitors"`
		Sessions int64 `gorm:"column:sessions"`
	}
	var rows []segRow
	err := w.DB.Model(&model.StatEvent{}).
		Where(dialect.Q(w.DB, where), args...).
		Select(dialect.Q(w.DB, "`day_key`, COUNT(*) AS pv, COUNT(DISTINCT `visitor_hash`) AS visitors, COUNT(DISTINCT `session_id`) AS sessions")).
		Group(dialect.Q(w.DB, "`day_key`")).Order(dialect.Q(w.DB, "`day_key` asc")).Scan(&rows).Error
	if err != nil {
		return report
	}
	loc := w.statLocation()
	for _, r := range rows {
		date := ""
		if t, ok := StatDayTime(r.DayKey, loc); ok {
			date = t.Format("2006-01-02")
		}
		report.Rows = append(report.Rows, StatSegmentRow{
			DayKey:   r.DayKey,
			Date:     date,
			Pv:       r.Pv,
			Visitors: r.Visitors,
			Sessions: r.Sessions,
		})
		report.Summary.Pv += r.Pv
		report.Summary.Visitors += r.Visitors
		report.Summary.Sessions += r.Sessions
	}
	return report
}

// GetStatSegmentOptions 返回细分过滤项可选值（distinct 扫描限 200 行/类）。
func (w *Website) GetStatSegmentOptions() *StatSegmentOptions {
	opts := &StatSegmentOptions{Channels: []string{}, Devices: []string{}, PageGroups: []string{}, Countries: []string{}}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return opts
	}
	distinct := func(col string, out *[]string) {
		var vals []string
		// 列名来自调用方常量，不存在注入面；仍走 dialect.Q 以兼容 PG 引号。
		if err := w.DB.Model(&model.StatEvent{}).
			Where(dialect.Q(w.DB, "`"+col+"` <> ''")).
			Distinct(dialect.Q(w.DB, "`"+col+"`")).Limit(200).Order(dialect.Q(w.DB, "`"+col+"` asc")).
			Pluck(dialect.Q(w.DB, "`"+col+"`"), &vals).Error; err == nil {
			*out = vals
		}
	}
	distinct("channel", &opts.Channels)
	distinct("device", &opts.Devices)
	distinct("country", &opts.Countries)
	// 页面组 = url_path 首段（/product/xxx → /product/）。
	var paths []string
	if err := w.DB.Model(&model.StatEvent{}).
		Where(dialect.Q(w.DB, "`event_name` = 'pageview' AND `url_path` LIKE '/%'")).
		Distinct(dialect.Q(w.DB, "`url_path`")).Limit(2000).Pluck(dialect.Q(w.DB, "`url_path`"), &paths).Error; err == nil {
		seen := make(map[string]struct{}, 64)
		for _, p := range paths {
			group := statPageGroupOf(p)
			if group == "" {
				continue
			}
			if _, ok := seen[group]; ok {
				continue
			}
			seen[group] = struct{}{}
			opts.PageGroups = append(opts.PageGroups, group)
			if len(opts.PageGroups) >= 50 {
				break
			}
		}
		sort.Strings(opts.PageGroups)
	}
	return opts
}

// statPageGroupOf 取 url_path 的首段作为页面组（/product/123 → /product/）。
func statPageGroupOf(path string) string {
	path = strings.TrimSpace(path)
	if !strings.HasPrefix(path, "/") {
		return ""
	}
	rest := path[1:]
	if rest == "" {
		return "/"
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		return "/" + rest[:i+1]
	}
	return "/" + rest
}

// ============================================================================
// P3 固定模板漏斗（不做任意步骤构建器）
// ============================================================================

// StatFunnelStep 是漏斗一步的统计结果。
type StatFunnelStep struct {
	Name       string  `json:"name"`
	EventName  string  `json:"event_name"`
	Sessions   int64   `json:"sessions"`   // 到达该步（顺序语义）的会话数
	Reach      int64   `json:"reach"`      // 发生过该步事件的会话数（无序参考）
	StepRate   float64 `json:"step_rate"`  // 相对上一步的转化率
	DropOff    int64   `json:"drop_off"`   // 相对上一步流失会话数
	Conversion float64 `json:"conversion"` // 相对第一步的总转化率
}

// StatFunnelReport 是固定模板漏斗报表。
type StatFunnelReport struct {
	Template  string           `json:"template"`
	StartDay  uint             `json:"start_day"`
	EndDay    uint             `json:"end_day"`
	Clamped   bool             `json:"clamped"`
	Truncated bool             `json:"truncated"` // 会话行数触顶，结果为下界
	Steps     []StatFunnelStep `json:"steps"`
}

// statFunnelTemplates 是固定漏斗模板（步骤顺序即漏斗顺序，不允许用户自定义）。
var statFunnelTemplates = map[string][]struct {
	Name      string
	EventName string
}{
	"lead": {
		{Name: "访问", EventName: "pageview"},
		{Name: "产生线索", EventName: "generate_lead"},
	},
	"shop": {
		{Name: "访问", EventName: "pageview"},
		{Name: "浏览商品", EventName: "view_item"},
		{Name: "加入购物车", EventName: "add_to_cart"},
		{Name: "发起结算", EventName: "begin_checkout"},
		{Name: "支付成功", EventName: "purchase"},
	},
}

// StatFunnelTemplates 返回固定模板清单（模板名 → 步骤名），供前端选择。
func StatFunnelTemplates() map[string][]string {
	out := make(map[string][]string, len(statFunnelTemplates))
	for name, steps := range statFunnelTemplates {
		names := make([]string, 0, len(steps))
		for _, s := range steps {
			names = append(names, s.Name)
		}
		out[name] = names
	}
	return out
}

// statFunnelAdvancePrefix 返回会话按步骤顺序到达的最大前缀下标（0-based）。
// 未到达第 0 步返回 -1；step k 需首达存在且不早于 step k-1 首达（同一时间戳允许，
// 兼容批量上报），断链后之后的步骤不计。
func statFunnelAdvancePrefix(firstAt []int64) int {
	if len(firstAt) == 0 || firstAt[0] == 0 {
		return -1
	}
	maxPrefix := 0
	prev := firstAt[0]
	for i := 1; i < len(firstAt); i++ {
		if firstAt[i] == 0 || firstAt[i] < prev {
			break
		}
		prev = firstAt[i]
		maxPrefix = i
	}
	return maxPrefix
}

// GetStatFunnelReport 返回固定模板漏斗统计。
//
// 顺序语义：会话在步骤 k 的首次发生时间须不早于步骤 k-1 的首次发生时间
// （同一时间戳允许，兼容批量上报）；第 k 步 Sessions 为顺序到达 1..k 前缀的会话数
// （断链只截断后续步骤，已到达前缀仍计入）。
// Reach 为无序发生过该步的会话数，用于识别「跳步」场景。
func (w *Website) GetStatFunnelReport(template string, startDay, endDay uint) *StatFunnelReport {
	report := &StatFunnelReport{Template: template, Steps: []StatFunnelStep{}}
	steps, ok := statFunnelTemplates[template]
	if !ok {
		return report
	}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		return report
	}
	startDay, endDay, clamped := ClampStatSegmentRange(startDay, endDay)
	report.StartDay = startDay
	report.EndDay = endDay
	report.Clamped = clamped
	if startDay == 0 || endDay == 0 || startDay > endDay {
		return report
	}
	eventNames := make([]interface{}, 0, len(steps))
	for _, s := range steps {
		eventNames = append(eventNames, s.EventName)
	}
	type hitRow struct {
		SessionId string `gorm:"column:session_id"`
		EventName string `gorm:"column:event_name"`
		FirstAt   int64  `gorm:"column:first_at"`
	}
	var hits []hitRow
	err := w.DB.Model(&model.StatEvent{}).
		Where(dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ? AND `session_id` <> '' AND `event_name` IN ?"), startDay, endDay, eventNames).
		Select(dialect.Q(w.DB, "`session_id`, `event_name`, MIN(`event_at`) AS first_at")).
		Group(dialect.Q(w.DB, "`session_id`, `event_name`")).
		Order(dialect.Q(w.DB, "`session_id` asc")).Limit(StatSegmentMaxRows + 1).
		Scan(&hits).Error
	if err != nil {
		return report
	}
	if len(hits) > StatSegmentMaxRows {
		report.Truncated = true
		hits = hits[:StatSegmentMaxRows]
	}
	// session → step 首达时间。
	type sessState struct {
		firstAt []int64 // 按 steps 下标
	}
	sessions := make(map[string]*sessState, len(hits)/len(steps)+1)
	stepIdx := make(map[string]int, len(steps))
	for i, s := range steps {
		stepIdx[s.EventName] = i
	}
	for _, h := range hits {
		idx, ok := stepIdx[h.EventName]
		if !ok {
			continue
		}
		st := sessions[h.SessionId]
		if st == nil {
			st = &sessState{firstAt: make([]int64, len(steps))}
			sessions[h.SessionId] = st
		}
		if st.firstAt[idx] == 0 || h.FirstAt < st.firstAt[idx] {
			st.firstAt[idx] = h.FirstAt
		}
	}
	reach := make([]int64, len(steps))
	seq := make([]int64, len(steps))
	for _, st := range sessions {
		for i := range steps {
			if st.firstAt[i] > 0 {
				reach[i]++
			}
		}
		// 顺序前缀语义：会话按步骤顺序能到达的最大前缀 k 计入 seq[0..k]。
		// 中途断链（缺步或时间倒序）时，已到达的前缀仍计入对应步骤，
		// 只有断点之后的步骤不计 —— 与「漏斗每一步的到达会话数」口径一致。
		if p := statFunnelAdvancePrefix(st.firstAt); p >= 0 {
			for i := 0; i <= p; i++ {
				seq[i]++
			}
		}
	}
	var firstSeq int64
	if len(seq) > 0 {
		firstSeq = seq[0]
	}
	for i, s := range steps {
		row := StatFunnelStep{
			Name:      s.Name,
			EventName: s.EventName,
			Sessions:  seq[i],
			Reach:     reach[i],
		}
		if i > 0 {
			row.StepRate = statRoundRate(float64(seq[i]), float64(seq[i-1]))
			row.DropOff = seq[i-1] - seq[i]
		} else {
			row.StepRate = 1
		}
		row.Conversion = statRoundRate(float64(seq[i]), float64(firstSeq))
		report.Steps = append(report.Steps, row)
	}
	return report
}

// statRoundRate 返回 0..1 区间的转化率，保留 4 位小数（分母为 0 时返回 0）。
// 与 statBounceRate / 首步 StepRate=1 及前端 formatRate 的 0..1 比例口径保持一致。
func statRoundRate(num, den float64) float64 {
	if den <= 0 {
		return 0
	}
	v := num / den
	return float64(int64(v*10000+0.5)) / 10000
}

// ============================================================================
// P3 跨站汇总看板
// ============================================================================

// StatSiteSummaryRow 是跨站汇总的单站一行。
type StatSiteSummaryRow struct {
	SiteId   uint   `json:"site_id"`
	SiteName string `json:"site_name"`
	Domain   string `json:"domain"`
	Pv       int64  `json:"pv"`
	Visitors int64  `json:"visitors"`
	Sessions int64  `json:"sessions"`
	Leads    int64  `json:"leads"`
	Orders   int64  `json:"orders"`
}

// StatSitesReport 是跨站汇总看板（P3 决策 5：v1 每站单独看，P3 提供跨站汇总）。
type StatSitesReport struct {
	StartDay uint                 `json:"start_day"`
	EndDay   uint                 `json:"end_day"`
	Rows     []StatSiteSummaryRow `json:"rows"`
	Summary  StatSegmentSummary   `json:"summary"`
}

// GetStatSitesReport 汇总所有已初始化站点的区间访问与转化数量。
// 跨站查询逐站点执行（各站独立 db session），单站失败跳过不影响其余站点。
func GetStatSitesReport(startDay, endDay uint) *StatSitesReport {
	report := &StatSitesReport{StartDay: startDay, EndDay: endDay, Rows: []StatSiteSummaryRow{}}
	if startDay == 0 || endDay == 0 || startDay > endDay {
		return report
	}
	for _, w := range GetWebsites() {
		if w == nil || !w.Initialed || w.DB == nil {
			continue
		}
		row := StatSiteSummaryRow{SiteId: w.Id}
		if w.System != nil {
			row.SiteName = w.System.SiteName
			row.Domain = w.System.BaseUrl
		}
		var dayRows []model.StatDaily
		if err := w.DB.Where(dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?"), startDay, endDay).
			Find(&dayRows).Error; err == nil {
			for _, d := range dayRows {
				row.Pv += d.Pv
				row.Visitors += d.Visitors
				row.Sessions += d.Sessions
			}
		}
		var leadCount int64
		if w.DB.Migrator().HasTable(&model.Guestbook{}) {
			startTime, _ := StatDayTime(startDay, w.statLocation())
			endTime, _ := StatDayTime(endDay, w.statLocation())
			endTime = endTime.Add(24*time.Hour - time.Second)
			w.DB.Model(&model.Guestbook{}).Where(dialect.Q(w.DB, "`created_time` >= ? AND `created_time` <= ?"),
				startTime.Unix(), endTime.Unix()).Count(&leadCount)
		}
		row.Leads = leadCount
		var orderCount int64
		if w.DB.Migrator().HasTable(&model.Order{}) {
			startTime, _ := StatDayTime(startDay, w.statLocation())
			endTime, _ := StatDayTime(endDay, w.statLocation())
			endTime = endTime.Add(24*time.Hour - time.Second)
			w.DB.Model(&model.Order{}).Where(dialect.Q(w.DB, "`created_time` >= ? AND `created_time` <= ?"),
				startTime.Unix(), endTime.Unix()).Count(&orderCount)
		}
		row.Orders = orderCount
		report.Rows = append(report.Rows, row)
		report.Summary.Pv += row.Pv
		report.Summary.Visitors += row.Visitors
		report.Summary.Sessions += row.Sessions
	}
	sort.Slice(report.Rows, func(i, j int) bool {
		if report.Rows[i].Pv != report.Rows[j].Pv {
			return report.Rows[i].Pv > report.Rows[j].Pv
		}
		return report.Rows[i].SiteId < report.Rows[j].SiteId
	})
	return report
}
