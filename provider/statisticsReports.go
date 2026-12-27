package provider

import (
	"errors"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 设备/地域/事件/目标报表、转化目标管理（stat_goal）与 CSV 导出（§5.2 / §6 / §10 P1）。
//
// 读路径只读聚合表（stat_device_daily / stat_geo_daily / stat_event_daily /
// stat_goal_daily / stat_goal），不扫描原始事件，也不在请求内触发重算。
// 聚合表新鲜度由 10 分钟定时任务维护；目标定义变更（保存/删除）会标记今天补算。

// 转化目标 match_type 枚举（§5.2）。
const (
	statGoalMatchEvent         = "event_match"
	statGoalMatchURL           = "url_match"
	statGoalMatchPageviewEvent = "pageview_event"

	// statGoalMaxValue 限制目标价值的绝对值，防止 value * conversions 溢出。
	statGoalMaxValue = int64(1_000_000_000_000)
)

// statGoalURLPatternMatches 判断事件归一化路径是否命中 url_match/pageview_event 规则：
// 完全相等，或 pattern 以 * 结尾时按其前缀匹配（去掉 * 后 strings.HasPrefix）。
func statGoalURLPatternMatches(pattern, urlPath string) bool {
	if pattern == "" {
		return false
	}
	if urlPath == pattern {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		prefix := strings.TrimSuffix(pattern, "*")
		return strings.HasPrefix(urlPath, prefix)
	}
	return false
}

// statGoalEventMatches 判断一条事件是否命中启用中的目标规则（§5.2）：
//   - event_match：event_name 完全等于 pattern；
//   - url_match：url_path 命中 pattern（任意事件）；
//   - pageview_event：仅 event_name=pageview 且 url_path 命中 pattern。
func statGoalEventMatches(goal *model.StatGoal, ev *model.StatEvent) bool {
	if goal == nil || ev == nil || !goal.Active {
		return false
	}
	pattern := strings.TrimSpace(goal.Pattern)
	if pattern == "" {
		return false
	}
	switch strings.TrimSpace(goal.MatchType) {
	case statGoalMatchEvent:
		return ev.EventName != "" && ev.EventName == pattern
	case statGoalMatchURL:
		return statGoalURLPatternMatches(pattern, ev.UrlPath)
	case statGoalMatchPageviewEvent:
		return ev.EventName == StatEventPageView && statGoalURLPatternMatches(pattern, ev.UrlPath)
	default:
		return false
	}
}

// statParseEventValue 把 event_value 解析为整数（base 10）；空串/小数/非法值按 0。
func statParseEventValue(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// ===== 设备 / 地域 / 事件 报表 =====

type StatDeviceRow struct {
	Device   string `json:"device"`
	Pv       int64  `json:"pv"`
	Visitors int64  `json:"visitors"`
}

type StatBrowserRow struct {
	Browser  string `json:"browser"`
	Pv       int64  `json:"pv"`
	Visitors int64  `json:"visitors"`
}

type StatOSRow struct {
	Os       string `json:"os"`
	Pv       int64  `json:"pv"`
	Visitors int64  `json:"visitors"`
}

type StatDeviceReport struct {
	Devices  []StatDeviceRow  `json:"devices"`
	Browsers []StatBrowserRow `json:"browsers"`
	Os       []StatOSRow      `json:"os"`
}

// GetStatDeviceReport 读取 stat_device_daily，按设备/浏览器/操作系统三组聚合（pv 降序）。
func (w *Website) GetStatDeviceReport(startDay, endDay uint) *StatDeviceReport {
	report := &StatDeviceReport{
		Devices:  []StatDeviceRow{},
		Browsers: []StatBrowserRow{},
		Os:       []StatOSRow{},
	}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatDeviceDaily{}) {
		return report
	}
	where := dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?")
	if err := w.DB.Model(&model.StatDeviceDaily{}).Where(where, startDay, endDay).
		Select("device, SUM(pv) AS pv, SUM(visitors) AS visitors").
		Group("device").Order("pv DESC, device ASC").Scan(&report.Devices).Error; err != nil {
		log.Printf("站点 %d 查询设备报表失败：%v", w.Id, err)
		report.Devices = []StatDeviceRow{}
	}
	if report.Devices == nil {
		report.Devices = []StatDeviceRow{}
	}
	if err := w.DB.Model(&model.StatDeviceDaily{}).Where(where, startDay, endDay).
		Select("browser, SUM(pv) AS pv, SUM(visitors) AS visitors").
		Group("browser").Order("pv DESC, browser ASC").Scan(&report.Browsers).Error; err != nil {
		log.Printf("站点 %d 查询浏览器报表失败：%v", w.Id, err)
		report.Browsers = []StatBrowserRow{}
	}
	if report.Browsers == nil {
		report.Browsers = []StatBrowserRow{}
	}
	if err := w.DB.Model(&model.StatDeviceDaily{}).Where(where, startDay, endDay).
		Select("os, SUM(pv) AS pv, SUM(visitors) AS visitors").
		Group("os").Order("pv DESC, os ASC").Scan(&report.Os).Error; err != nil {
		log.Printf("站点 %d 查询操作系统报表失败：%v", w.Id, err)
		report.Os = []StatOSRow{}
	}
	if report.Os == nil {
		report.Os = []StatOSRow{}
	}
	return report
}

type StatGeoRow struct {
	Country  string `json:"country"`
	Region   string `json:"region"`
	City     string `json:"city"`
	Pv       int64  `json:"pv"`
	Visitors int64  `json:"visitors"`
}

type StatGeoReport struct {
	Countries []StatGeoRow `json:"countries"`
	Regions   []StatGeoRow `json:"regions"`
	Cities    []StatGeoRow `json:"cities"`
}

// GetStatGeoReport 读取 stat_geo_daily，分别聚合国家/国家+省份/国家+省份+城市，
// 各取 top 100（pv 降序，空串维度排后）。
func (w *Website) GetStatGeoReport(startDay, endDay uint) *StatGeoReport {
	report := &StatGeoReport{
		Countries: []StatGeoRow{},
		Regions:   []StatGeoRow{},
		Cities:    []StatGeoRow{},
	}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatGeoDaily{}) {
		return report
	}
	where := dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?")

	countryOrder := dialect.Q(w.DB, "pv DESC, CASE WHEN `country` = '' THEN 1 ELSE 0 END ASC, `country` ASC")
	if err := w.DB.Model(&model.StatGeoDaily{}).Where(where, startDay, endDay).
		Select("country, SUM(pv) AS pv, SUM(visitors) AS visitors").
		Group("country").Order(countryOrder).Limit(100).Scan(&report.Countries).Error; err != nil {
		log.Printf("站点 %d 查询国家地域报表失败：%v", w.Id, err)
		report.Countries = []StatGeoRow{}
	}
	if report.Countries == nil {
		report.Countries = []StatGeoRow{}
	}

	regionOrder := dialect.Q(w.DB, "pv DESC, CASE WHEN `region` = '' THEN 1 ELSE 0 END ASC, `country` ASC, `region` ASC")
	if err := w.DB.Model(&model.StatGeoDaily{}).Where(where, startDay, endDay).
		Select("country, region, SUM(pv) AS pv, SUM(visitors) AS visitors").
		Group("country, region").Order(regionOrder).Limit(100).Scan(&report.Regions).Error; err != nil {
		log.Printf("站点 %d 查询省份地域报表失败：%v", w.Id, err)
		report.Regions = []StatGeoRow{}
	}
	if report.Regions == nil {
		report.Regions = []StatGeoRow{}
	}

	cityOrder := dialect.Q(w.DB, "pv DESC, CASE WHEN `city` = '' THEN 1 ELSE 0 END ASC, `country` ASC, `region` ASC, `city` ASC")
	if err := w.DB.Model(&model.StatGeoDaily{}).Where(where, startDay, endDay).
		Select("country, region, city, SUM(pv) AS pv, SUM(visitors) AS visitors").
		Group("country, region, city").Order(cityOrder).Limit(100).Scan(&report.Cities).Error; err != nil {
		log.Printf("站点 %d 查询城市地域报表失败：%v", w.Id, err)
		report.Cities = []StatGeoRow{}
	}
	if report.Cities == nil {
		report.Cities = []StatGeoRow{}
	}
	return report
}

type StatEventRow struct {
	EventName string `json:"event_name"`
	Count     int64  `json:"count"`
	Visitors  int64  `json:"visitors"`
	ValueSum  int64  `json:"value_sum"`
}

// GetStatEventReport 读取 stat_event_daily，按事件名聚合（count 降序 top 200）。
func (w *Website) GetStatEventReport(startDay, endDay uint) []StatEventRow {
	rows := []StatEventRow{}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatEventDaily{}) {
		return rows
	}
	if err := w.DB.Model(&model.StatEventDaily{}).
		Where(dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?"), startDay, endDay).
		Select("event_name, SUM(count) AS count, SUM(visitors) AS visitors, SUM(value_sum) AS value_sum").
		Group("event_name").Order("count DESC, event_name ASC").Limit(200).Scan(&rows).Error; err != nil {
		log.Printf("站点 %d 查询事件明细报表失败：%v", w.Id, err)
		return []StatEventRow{}
	}
	if rows == nil {
		return []StatEventRow{}
	}
	return rows
}

// ===== 转化目标（stat_goal）管理 =====

// GetStatGoals 返回全部转化目标（含未启用），按 id 升序；无数据/表不存在返回空数组。
func (w *Website) GetStatGoals() []model.StatGoal {
	goals := []model.StatGoal{}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatGoal{}) {
		return goals
	}
	if err := w.DB.Order(dialect.Q(w.DB, "`id` asc")).Find(&goals).Error; err != nil {
		log.Printf("站点 %d 查询转化目标失败：%v", w.Id, err)
		return []model.StatGoal{}
	}
	if goals == nil {
		return []model.StatGoal{}
	}
	return goals
}

// statValidateGoalSave 校验并归一化保存目标请求（纯函数，便于单测）。
func statValidateGoalSave(req request.StatGoalSaveRequest) (request.StatGoalSaveRequest, error) {
	out := req
	out.Name = strings.TrimSpace(req.Name)
	if out.Name == "" {
		return out, errors.New("目标名称不能为空")
	}
	if utf8.RuneCountInString(out.Name) > 120 {
		return out, errors.New("目标名称不能超过 120 个字符")
	}
	out.MatchType = strings.ToLower(strings.TrimSpace(req.MatchType))
	switch out.MatchType {
	case statGoalMatchEvent, statGoalMatchURL, statGoalMatchPageviewEvent:
	default:
		return out, errors.New("match_type 只支持 event_match、url_match、pageview_event")
	}
	out.Pattern = strings.TrimSpace(req.Pattern)
	if out.Pattern == "" {
		return out, errors.New("匹配规则不能为空")
	}
	if utf8.RuneCountInString(out.Pattern) > 500 {
		return out, errors.New("匹配规则不能超过 500 个字符")
	}
	if out.Value > statGoalMaxValue || out.Value < -statGoalMaxValue {
		return out, errors.New("目标价值超出允许范围")
	}
	out.Active = req.Active
	return out, nil
}

// SaveStatGoal 新建（Id=0）或更新转化目标。
//
// 注意：model.StatGoal.Active 带 gorm default:1，GORM 在 Create 时会把 bool 零值 false
// 替换成默认值 true，所以这里先以 true 落库，再用 map 更新把 active=false 写进去。
func (w *Website) SaveStatGoal(req request.StatGoalSaveRequest) (*model.StatGoal, error) {
	norm, err := statValidateGoalSave(req)
	if err != nil {
		return nil, err
	}
	if w == nil || w.DB == nil {
		return nil, errors.New("站点数据库未初始化")
	}
	if !w.DB.Migrator().HasTable(&model.StatGoal{}) {
		return nil, errors.New("转化目标表尚未就绪")
	}
	nowUnix := time.Now().Unix()
	var goal *model.StatGoal
	err = w.DB.Transaction(func(tx *gorm.DB) error {
		if norm.Id == 0 {
			row := &model.StatGoal{
				Name:        norm.Name,
				MatchType:   norm.MatchType,
				Pattern:     norm.Pattern,
				Value:       norm.Value,
				Active:      true,
				CreatedTime: nowUnix,
				UpdatedTime: nowUnix,
			}
			if err := tx.Create(row).Error; err != nil {
				return err
			}
			if !norm.Active {
				if err := tx.Model(&model.StatGoal{}).
					Where(dialect.Q(tx, "`id` = ?"), row.Id).
					Updates(map[string]interface{}{"active": false}).Error; err != nil {
					return err
				}
				row.Active = false
			}
			goal = row
			return nil
		}
		var existing model.StatGoal
		if err := tx.Where(dialect.Q(tx, "`id` = ?"), norm.Id).First(&existing).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("转化目标不存在")
			}
			return err
		}
		updates := map[string]interface{}{
			"name":         norm.Name,
			"match_type":   norm.MatchType,
			"pattern":      norm.Pattern,
			"value":        norm.Value,
			"active":       norm.Active,
			"updated_time": nowUnix,
		}
		if err := tx.Model(&model.StatGoal{}).
			Where(dialect.Q(tx, "`id` = ?"), norm.Id).
			Updates(updates).Error; err != nil {
			return err
		}
		updated := existing
		updated.Name = norm.Name
		updated.MatchType = norm.MatchType
		updated.Pattern = norm.Pattern
		updated.Value = norm.Value
		updated.Active = norm.Active
		updated.UpdatedTime = nowUnix
		goal = &updated
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 目标定义变化影响今天的达成聚合：标记今天补算（下一次 10 分钟任务重算当天）。
	w.MarkStatLateDay(StatDayKey(time.Now(), w.statLocation()))
	return goal, nil
}

// DeleteStatGoal 删除转化目标及其全部日聚合行（幂等：目标不存在也返回 nil）。
func (w *Website) DeleteStatGoal(id uint) error {
	if w == nil || w.DB == nil {
		return errors.New("站点数据库未初始化")
	}
	if id == 0 {
		return errors.New("目标 ID 不能为空")
	}
	return w.DB.Transaction(func(tx *gorm.DB) error {
		if tx.Migrator().HasTable(&model.StatGoalDaily{}) {
			if err := tx.Where(dialect.Q(tx, "`goal_id` = ?"), id).
				Delete(&model.StatGoalDaily{}).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable(&model.StatGoal{}) {
			if err := tx.Where(dialect.Q(tx, "`id` = ?"), id).
				Delete(&model.StatGoal{}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

type StatGoalReportRow struct {
	GoalId      uint   `json:"goal_id"`
	Name        string `json:"name"`
	MatchType   string `json:"match_type"`
	Pattern     string `json:"pattern"`
	Active      bool   `json:"active"`
	Conversions int64  `json:"conversions"`
	Visitors    int64  `json:"visitors"`
	ValueSum    int64  `json:"value_sum"`
}

// GetStatGoalReport 返回所有目标（含未达成/未启用）在日期范围内的达成情况，
// 按转化次数降序、id 升序。
func (w *Website) GetStatGoalReport(startDay, endDay uint) []StatGoalReportRow {
	rows := []StatGoalReportRow{}
	if w == nil || w.DB == nil {
		return rows
	}
	goals := w.GetStatGoals()
	if len(goals) == 0 {
		return rows
	}
	type statGoalAggRow struct {
		GoalId      uint  `gorm:"column:goal_id"`
		Conversions int64 `gorm:"column:conversions"`
		Visitors    int64 `gorm:"column:visitors"`
		ValueSum    int64 `gorm:"column:value_sum"`
	}
	aggs := map[uint]statGoalAggRow{}
	if w.DB.Migrator().HasTable(&model.StatGoalDaily{}) {
		var list []statGoalAggRow
		if err := w.DB.Model(&model.StatGoalDaily{}).
			Where(dialect.Q(w.DB, "`day_key` >= ? AND `day_key` <= ?"), startDay, endDay).
			Select("goal_id, SUM(conversions) AS conversions, SUM(visitors) AS visitors, SUM(value_sum) AS value_sum").
			Group("goal_id").Scan(&list).Error; err != nil {
			log.Printf("站点 %d 查询目标达成报表失败：%v", w.Id, err)
		} else {
			for _, a := range list {
				aggs[a.GoalId] = a
			}
		}
	}
	for _, g := range goals {
		a := aggs[g.Id]
		rows = append(rows, StatGoalReportRow{
			GoalId:      g.Id,
			Name:        g.Name,
			MatchType:   g.MatchType,
			Pattern:     g.Pattern,
			Active:      g.Active,
			Conversions: a.Conversions,
			Visitors:    a.Visitors,
			ValueSum:    a.ValueSum,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Conversions != rows[j].Conversions {
			return rows[i].Conversions > rows[j].Conversions
		}
		return rows[i].GoalId < rows[j].GoalId
	})
	return rows
}

// ===== CSV 导出 =====

func statExportRound2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

func statExportPercent(rate float64) float64 {
	return statExportRound2(rate * 100)
}

// ExportStatisticReport 按类型导出报表为 CSV 的 header + content（由管理端组装文件）。
// 未知 type 返回空 header/content（不报错）；空数据返回空切片（非 nil）。
func (w *Website) ExportStatisticReport(req request.StatExportRequest) (header []string, content [][]interface{}) {
	header = []string{}
	content = make([][]interface{}, 0)
	if w == nil {
		return header, content
	}
	startDay, endDay, _, _ := w.StatReportRange(req.StartDate, req.EndDate, 7)
	switch strings.ToLower(strings.TrimSpace(req.Type)) {
	case "overview":
		rep := w.GetStatOverview(startDay, endDay)
		header = []string{"日期", "PV", "访客", "会话", "跳出", "跳出率(%)", "事件数", "停留总时长(秒)", "平均停留(秒)", "新访客"}
		for _, row := range rep.List {
			content = append(content, []interface{}{
				row.Date, row.Pv, row.Visitors, row.Sessions, row.Bounces,
				statExportPercent(row.BounceRate), row.Events, row.DurationSum,
				statExportRound2(row.AvgDuration), row.NewVisitors,
			})
		}
	case "page":
		rows, _ := w.GetStatPageReport(startDay, endDay, req.Keyword, "pv", "desc", 1, 5000)
		header = []string{"路径", "文档ID", "标题", "PV", "访客", "入口", "退出", "跳出", "跳出率(%)", "平均停留(秒)"}
		for _, row := range rows {
			content = append(content, []interface{}{
				row.UrlPath, row.PageId, row.Title, row.Pv, row.Visitors,
				row.Entries, row.Exits, row.Bounces,
				statExportPercent(row.BounceRate), statExportRound2(row.AvgDuration),
			})
		}
	case "source":
		rep := w.GetStatSourceReport(startDay, endDay)
		header = []string{"渠道", "来源域名", "PV", "访客", "会话"}
		for _, row := range rep.Referrers {
			content = append(content, []interface{}{row.Channel, row.ReferrerHost, row.Pv, row.Visitors, row.Sessions})
		}
	case "campaign":
		rows := w.GetStatCampaignReport(startDay, endDay)
		header = []string{"平台", "来源", "媒介", "活动", "内容", "关键词", "PV", "访客", "会话", "转化"}
		for _, row := range rows {
			content = append(content, []interface{}{
				row.Platform, row.Source, row.Medium, row.Campaign, row.Content, row.Term,
				row.Pv, row.Visitors, row.Sessions, row.Conversions,
			})
		}
	case "device":
		rep := w.GetStatDeviceReport(startDay, endDay)
		header = []string{"类型", "名称", "PV", "访客"}
		for _, row := range rep.Devices {
			content = append(content, []interface{}{"设备", row.Device, row.Pv, row.Visitors})
		}
		for _, row := range rep.Browsers {
			content = append(content, []interface{}{"浏览器", row.Browser, row.Pv, row.Visitors})
		}
		for _, row := range rep.Os {
			content = append(content, []interface{}{"操作系统", row.Os, row.Pv, row.Visitors})
		}
	case "geo":
		rep := w.GetStatGeoReport(startDay, endDay)
		header = []string{"类型", "国家", "省份", "城市", "PV", "访客"}
		for _, row := range rep.Countries {
			content = append(content, []interface{}{"国家", row.Country, "", "", row.Pv, row.Visitors})
		}
		for _, row := range rep.Regions {
			content = append(content, []interface{}{"省份", row.Country, row.Region, "", row.Pv, row.Visitors})
		}
		for _, row := range rep.Cities {
			content = append(content, []interface{}{"城市", row.Country, row.Region, row.City, row.Pv, row.Visitors})
		}
	case "event":
		rows := w.GetStatEventReport(startDay, endDay)
		header = []string{"事件名", "次数", "访客", "价值合计"}
		for _, row := range rows {
			content = append(content, []interface{}{row.EventName, row.Count, row.Visitors, row.ValueSum})
		}
	case "goal":
		rows := w.GetStatGoalReport(startDay, endDay)
		header = []string{"目标ID", "目标名称", "匹配类型", "匹配规则", "是否启用", "转化次数", "访客", "价值合计"}
		for _, row := range rows {
			active := "否"
			if row.Active {
				active = "是"
			}
			content = append(content, []interface{}{
				row.GoalId, row.Name, row.MatchType, row.Pattern, active,
				row.Conversions, row.Visitors, row.ValueSum,
			})
		}
	case "content":
		rows, _ := w.GetStatContentReport(startDay, endDay, req.Keyword, "pv", "desc", 1, 5000)
		header = []string{"文档ID", "路径", "标题", "PV", "访客", "线索", "订单"}
		for _, row := range rows {
			content = append(content, []interface{}{
				row.PageId, row.UrlPath, row.Title, row.Pv, row.Visitors, row.Leads, row.Orders,
			})
		}
	}
	return header, content
}
