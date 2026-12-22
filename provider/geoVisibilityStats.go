package provider

import (
	"fmt"
	"math"
	"sort"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// 本文件实现 GEO 可见度看板（规格 5.5 / 6.1 / 6.2 / 6.3 / 9.2 / 9.4）。
// 看板只读，不写库；聚合尽量下推到 SQL，不在 Go 侧加载全量样本。

// ── 纯逻辑辅助（日期 / 舍入 / 指标）─────────────────────────────────────────

func geoRound4(v float64) float64 { return math.Round(v*10000) / 10000 }
func geoRound1(v float64) float64 { return math.Round(v*10) / 10 }

// geoParseBoardDate 按站点时区解析 YYYY-MM-DD；空串返回零值时间（由调用方填默认值）。
// 日期必须落在站点时区的零点，避免 UTC 解析在东八区把日期整体前移一天。
func geoParseBoardDate(s string, loc *time.Location) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if loc == nil {
		loc = time.Local
	}
	t, err := time.ParseInLocation("2006-01-02", s, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("date_from/date_to: 日期格式应为 YYYY-MM-DD")
	}
	return t, nil
}

// geoCalendarDays 返回 from..to 含两端的日历天数；按日历日迭代，避免 DST 23/25 小时
// 把跨度少算 / 多算一天。
func geoCalendarDays(from, to time.Time) int {
	days := 0
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		days++
	}
	return days
}

// geoResolveBoardRange 解析看板日期范围：默认最近 30 天（含今天）；单边日期合法；
// 跨度 1..366 个日历天。返回解析后的起止时间（站点时区零点）与天数。
func geoResolveBoardRange(filter GeoOverviewFilter, loc *time.Location) (from, to time.Time, days int, err error) {
	if loc == nil {
		loc = time.Local
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)

	if from, err = geoParseBoardDate(filter.DateFrom, loc); err != nil {
		return time.Time{}, time.Time{}, 0, err
	}
	if to, err = geoParseBoardDate(filter.DateTo, loc); err != nil {
		return time.Time{}, time.Time{}, 0, err
	}
	if to.IsZero() {
		to = today
	}
	if from.IsZero() {
		from = to.AddDate(0, 0, -29)
	}
	if from.After(to) {
		return time.Time{}, time.Time{}, 0, fmt.Errorf("date_from: 不能晚于 date_to")
	}
	days = geoCalendarDays(from, to)
	if days > 366 {
		return time.Time{}, time.Time{}, 0, fmt.Errorf("日期跨度不能超过 366 天")
	}
	return from, to, days, nil
}

// geoWeekMonday 返回 t 所在 ISO 周的周一零点（按站点时区，仅用于周标签）。
func geoWeekMonday(t time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.Local
	}
	wd := int(t.Weekday()) // Sunday=0
	if wd == 0 {
		wd = 7
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -(wd - 1))
}

// geoBoardConfig 读取站点监测配置；配置未加载时回落默认值（含默认 min_sample_n=3）。
func (w *Website) geoBoardConfig() *config.GeoMonitorConfig {
	if w.GeoMonitor != nil {
		return w.GeoMonitor
	}
	return config.DefaultGeoMonitorConfig()
}

// geoBoardHasSampleTables 判断样本相关表是否已迁移；缺表时聚合返回零值，不报错。
func (w *Website) geoBoardHasSampleTables() bool {
	if w.DB == nil {
		return false
	}
	return w.DB.Migrator().HasTable(&model.GeoAnswerSample{}) &&
		w.DB.Migrator().HasTable(&model.GeoQuestion{})
}

// geoSampleAgg 是一次样本聚合查询的汇总行。
type geoSampleAgg struct {
	Valid       int
	MentionN    int
	CandidateN  int
	RecommendN  int
	ObservableN int
	OwnN        int
	AccuracyN   int
	AccuracyOkN int
	FactErrorN  int
}

// geoBoardMetric 按分子/分母构造指标；分母为 0 时 rate=null，不伪装成 0%。
func geoBoardMetric(n, d, minN int) response.GeoMetric {
	m := response.GeoMetric{Numerator: n, Denominator: d}
	if d > 0 {
		r := geoRound4(float64(n) / float64(d))
		m.Rate = &r
	}
	m.Insufficient = d < minN
	return m
}

// geoAttachDelta 仅当本期与上期分母均 >= min_sample_n（且非 0）时计算百分点差值。
// delta_pp = (current_rate - previous_rate) * 100，保留 1 位小数。
func geoAttachDelta(m *response.GeoMetric, prevN, prevD, minN int) {
	if m.Denominator <= 0 || prevD <= 0 {
		return
	}
	if m.Denominator < minN || prevD < minN {
		return
	}
	curRate := float64(m.Numerator) / float64(m.Denominator)
	prevRate := float64(prevN) / float64(prevD)
	d := geoRound1((curRate - prevRate) * 100)
	m.DeltaPP = &d
}

// ── 筛选条件构造 ──────────────────────────────────────────────────────────

// geoBoardWhere 收集样本查询 / 问题查询的动态条件与参数（全部参数化）。
type geoBoardWhere struct {
	sampleClauses   []string
	sampleArgs      []any
	questionClauses []string
	questionArgs    []any
	activeOnly      bool
}

func newGeoBoardWhere(filter GeoOverviewFilter) (*geoBoardWhere, error) {
	w := &geoBoardWhere{}

	if filter.QuestionStatus != "" && filter.QuestionStatus != "all" && filter.QuestionStatus != "active" {
		return nil, fmt.Errorf("question_status: 非法值（仅支持 all/active）")
	}
	w.activeOnly = filter.QuestionStatus == "active"

	if filter.IntentType != "" && !IsGeoIntentType(filter.IntentType) {
		return nil, fmt.Errorf("intent_type: 非法意图类型")
	}
	if filter.FunnelStage != "" && !IsGeoFunnelStage(filter.FunnelStage) {
		return nil, fmt.Errorf("funnel_stage: 非法采购阶段")
	}

	if filter.Platform != "" {
		w.sampleClauses = append(w.sampleClauses, "s.platform = ?")
		w.sampleArgs = append(w.sampleArgs, filter.Platform)
	}
	if filter.SampleMode != "" {
		w.sampleClauses = append(w.sampleClauses, "s.sample_mode = ?")
		w.sampleArgs = append(w.sampleArgs, filter.SampleMode)
	}
	if filter.Locale != "" {
		w.sampleClauses = append(w.sampleClauses, "s.locale = ?")
		w.sampleArgs = append(w.sampleArgs, filter.Locale)
	}

	if filter.IntentType != "" {
		w.questionClauses = append(w.questionClauses, "q.intent_type = ?")
		w.questionArgs = append(w.questionArgs, filter.IntentType)
	}
	if filter.FunnelStage != "" {
		w.questionClauses = append(w.questionClauses, "q.funnel_stage = ?")
		w.questionArgs = append(w.questionArgs, filter.FunnelStage)
	}
	if filter.PlaceId != nil {
		w.questionClauses = append(w.questionClauses, "q.place_id = ?")
		w.questionArgs = append(w.questionArgs, *filter.PlaceId)
	}
	if filter.BusinessId != nil {
		w.questionClauses = append(w.questionClauses, "q.business_id = ?")
		w.questionArgs = append(w.questionArgs, *filter.BusinessId)
	}
	if w.activeOnly {
		w.questionClauses = append(w.questionClauses, "q.status = ?")
		w.questionArgs = append(w.questionArgs, 1)
	}
	return w, nil
}

// sampleWhere 返回样本主查询的 WHERE 片段（含日期闭区间）与参数。
// dateFrom/dateTo 已在站点时区解析为 YYYY-MM-DD。
func (w *geoBoardWhere) sampleWhere(dateFrom, dateTo string, validOnly bool) (string, []any) {
	clauses := []string{"s.sampled_date BETWEEN ? AND ?"}
	args := []any{dateFrom, dateTo}
	if validOnly {
		clauses = append(clauses, "s.status = ?", "s.analysis_status = ?")
		args = append(args, 1, 1)
	} else {
		clauses = append(clauses, "s.status = ?", "s.analysis_status = ?")
		args = append(args, 1, 0)
	}
	clauses = append(clauses, w.sampleClauses...)
	args = append(args, w.sampleArgs...)
	clauses = append(clauses, w.questionClauses...)
	args = append(args, w.questionArgs...)
	where := ""
	for i, c := range clauses {
		if i == 0 {
			where = "WHERE " + c
		} else {
			where += " AND " + c
		}
	}
	return where, args
}

// questionWhere 返回问题查询的 WHERE 片段与参数（不含样本日期）。
func (w *geoBoardWhere) questionWhere() (string, []any) {
	clauses := []string{"q.status = ?"}
	args := []any{1}
	clauses = append(clauses, w.questionClauses...)
	args = append(args, w.questionArgs...)
	where := ""
	for i, c := range clauses {
		if i == 0 {
			where = "WHERE " + c
		} else {
			where += " AND " + c
		}
	}
	return where, args
}

// ── 聚合查询 ──────────────────────────────────────────────────────────────

// geoSummaryRow 是 summary 主查询的扫描行。
type geoSummaryRow struct {
	Valid       int `gorm:"column:valid"`
	MentionN    int `gorm:"column:mention_n"`
	CandidateN  int `gorm:"column:candidate_n"`
	RecommendN  int `gorm:"column:recommend_n"`
	ObservableN int `gorm:"column:observable_n"`
	AccuracyN   int `gorm:"column:accuracy_n"`
	AccuracyOkN int `gorm:"column:accuracy_ok_n"`
	FactErrorN  int `gorm:"column:fact_error_n"`
}

// geoAggregateSummary 汇总指定日期段内的有效样本指标；ownN 由独立去重查询给出。
func (w *Website) geoAggregateSummary(filter *geoBoardWhere, dateFrom, dateTo string) (geoSampleAgg, error) {
	agg := geoSampleAgg{}
	if !w.geoBoardHasSampleTables() {
		return agg, nil
	}
	where, args := filter.sampleWhere(dateFrom, dateTo, true)
	sql := `
SELECT
  COUNT(*) AS valid,
  COALESCE(SUM(CASE WHEN s.brand_mentioned = 1 THEN 1 ELSE 0 END), 0) AS mention_n,
  COALESCE(SUM(CASE WHEN s.recommendation_level IN (2,3,4) THEN 1 ELSE 0 END), 0) AS candidate_n,
  COALESCE(SUM(CASE WHEN s.recommendation_level IN (3,4) THEN 1 ELSE 0 END), 0) AS recommend_n,
  COALESCE(SUM(CASE WHEN s.citation_observable = 1 THEN 1 ELSE 0 END), 0) AS observable_n,
  COALESCE(SUM(CASE WHEN s.accuracy_status IN (1,2,3) THEN 1 ELSE 0 END), 0) AS accuracy_n,
  COALESCE(SUM(CASE WHEN s.accuracy_status = 1 THEN 1 ELSE 0 END), 0) AS accuracy_ok_n,
  COALESCE(SUM(CASE WHEN s.accuracy_status = 3 THEN 1 ELSE 0 END), 0) AS fact_error_n
FROM geo_answer_samples s
JOIN geo_questions q ON s.question_id = q.id
` + where
	var row geoSummaryRow
	if err := w.DB.Raw(sql, args...).Scan(&row).Error; err != nil {
		return agg, err
	}
	agg.Valid = row.Valid
	agg.MentionN = row.MentionN
	agg.CandidateN = row.CandidateN
	agg.RecommendN = row.RecommendN
	agg.ObservableN = row.ObservableN
	agg.AccuracyN = row.AccuracyN
	agg.AccuracyOkN = row.AccuracyOkN
	agg.FactErrorN = row.FactErrorN

	// 自有引用分子：可观察引用样本中，至少存在一条 is_own=1 引用的去重样本数。
	if w.DB.Migrator().HasTable(&model.GeoCitation{}) {
		ownWhere, ownArgs := filter.sampleWhere(dateFrom, dateTo, true)
		ownSQL := `
SELECT COUNT(DISTINCT s.id) AS own_n
FROM geo_answer_samples s
JOIN geo_questions q ON s.question_id = q.id
JOIN geo_citations c ON c.sample_id = s.id AND c.is_own = 1
` + ownWhere + ` AND s.citation_observable = 1`
		var ownRow struct {
			OwnN int `gorm:"column:own_n"`
		}
		if err := w.DB.Raw(ownSQL, ownArgs...).Scan(&ownRow).Error; err != nil {
			return agg, err
		}
		agg.OwnN = ownRow.OwnN
	}
	return agg, nil
}

// geoPendingCount 统计范围内待确认样本数（status=1 AND analysis_status=0），不进任何比率分母。
func (w *Website) geoPendingCount(filter *geoBoardWhere, dateFrom, dateTo string) (int64, error) {
	if !w.geoBoardHasSampleTables() {
		return 0, nil
	}
	where, args := filter.sampleWhere(dateFrom, dateTo, false)
	sql := `SELECT COUNT(*) AS pending FROM geo_answer_samples s
JOIN geo_questions q ON s.question_id = q.id
` + where
	var row struct {
		Pending int64 `gorm:"column:pending"`
	}
	if err := w.DB.Raw(sql, args...).Scan(&row).Error; err != nil {
		return 0, err
	}
	return row.Pending, nil
}

// geoPlatformRow 是 by_platform 分组聚合的扫描行。
type geoPlatformRow struct {
	Platform    string `gorm:"column:platform"`
	Valid       int    `gorm:"column:valid"`
	MentionN    int    `gorm:"column:mention_n"`
	CandidateN  int    `gorm:"column:candidate_n"`
	RecommendN  int    `gorm:"column:recommend_n"`
	ObservableN int    `gorm:"column:observable_n"`
	OwnN        int    `gorm:"column:own_n"`
	AccuracyN   int    `gorm:"column:accuracy_n"`
	AccuracyOkN int    `gorm:"column:accuracy_ok_n"`
	FactErrorN  int    `gorm:"column:fact_error_n"`
}

// geoPlatformAgg 按平台聚合有效样本指标。
func (w *Website) geoPlatformAgg(filter *geoBoardWhere, dateFrom, dateTo string) (map[string]geoPlatformRow, error) {
	result := map[string]geoPlatformRow{}
	if !w.geoBoardHasSampleTables() {
		return result, nil
	}
	where, args := filter.sampleWhere(dateFrom, dateTo, true)
	sql := `
SELECT
  s.platform AS platform,
  COUNT(*) AS valid,
  COALESCE(SUM(CASE WHEN s.brand_mentioned = 1 THEN 1 ELSE 0 END), 0) AS mention_n,
  COALESCE(SUM(CASE WHEN s.recommendation_level IN (2,3,4) THEN 1 ELSE 0 END), 0) AS candidate_n,
  COALESCE(SUM(CASE WHEN s.recommendation_level IN (3,4) THEN 1 ELSE 0 END), 0) AS recommend_n,
  COALESCE(SUM(CASE WHEN s.citation_observable = 1 THEN 1 ELSE 0 END), 0) AS observable_n,
  COALESCE(SUM(CASE WHEN s.accuracy_status IN (1,2,3) THEN 1 ELSE 0 END), 0) AS accuracy_n,
  COALESCE(SUM(CASE WHEN s.accuracy_status = 1 THEN 1 ELSE 0 END), 0) AS accuracy_ok_n,
  COALESCE(SUM(CASE WHEN s.accuracy_status = 3 THEN 1 ELSE 0 END), 0) AS fact_error_n
FROM geo_answer_samples s
JOIN geo_questions q ON s.question_id = q.id
` + where + ` GROUP BY s.platform`
	var rows []geoPlatformRow
	if err := w.DB.Raw(sql, args...).Scan(&rows).Error; err != nil {
		return result, err
	}
	for _, r := range rows {
		result[r.Platform] = r
	}

	// 各平台自有引用分子（去重样本）。
	if w.DB.Migrator().HasTable(&model.GeoCitation{}) {
		ownSQL := `
SELECT s.platform AS platform, COUNT(DISTINCT s.id) AS own_n
FROM geo_answer_samples s
JOIN geo_questions q ON s.question_id = q.id
JOIN geo_citations c ON c.sample_id = s.id AND c.is_own = 1
` + where + ` AND s.citation_observable = 1 GROUP BY s.platform`
		var ownRows []struct {
			Platform string `gorm:"column:platform"`
			OwnN     int    `gorm:"column:own_n"`
		}
		if err := w.DB.Raw(ownSQL, args...).Scan(&ownRows).Error; err != nil {
			return result, err
		}
		for _, r := range ownRows {
			if row, ok := result[r.Platform]; ok {
				row.OwnN = r.OwnN
				result[r.Platform] = row
			} else {
				result[r.Platform] = geoPlatformRow{Platform: r.Platform, OwnN: r.OwnN}
			}
		}
	}
	return result, nil
}

// geoIntentRow 是 by_intent 分组聚合的扫描行。
type geoIntentRow struct {
	IntentType string `gorm:"column:intent_type"`
	Valid      int    `gorm:"column:valid"`
	MentionN   int    `gorm:"column:mention_n"`
	CandidateN int    `gorm:"column:candidate_n"`
	RecommendN int    `gorm:"column:recommend_n"`
}

// geoIntentAgg 按意图类型聚合有效样本指标。
func (w *Website) geoIntentAgg(filter *geoBoardWhere, dateFrom, dateTo string) (map[string]geoIntentRow, error) {
	result := map[string]geoIntentRow{}
	if !w.geoBoardHasSampleTables() {
		return result, nil
	}
	where, args := filter.sampleWhere(dateFrom, dateTo, true)
	sql := `
SELECT
  q.intent_type AS intent_type,
  COUNT(*) AS valid,
  COALESCE(SUM(CASE WHEN s.brand_mentioned = 1 THEN 1 ELSE 0 END), 0) AS mention_n,
  COALESCE(SUM(CASE WHEN s.recommendation_level IN (2,3,4) THEN 1 ELSE 0 END), 0) AS candidate_n,
  COALESCE(SUM(CASE WHEN s.recommendation_level IN (3,4) THEN 1 ELSE 0 END), 0) AS recommend_n
FROM geo_answer_samples s
JOIN geo_questions q ON s.question_id = q.id
` + where + ` GROUP BY q.intent_type`
	var rows []geoIntentRow
	if err := w.DB.Raw(sql, args...).Scan(&rows).Error; err != nil {
		return result, err
	}
	for _, r := range rows {
		result[r.IntentType] = r
	}
	return result, nil
}

// geoTrendRow 是趋势分组聚合的扫描行。
type geoTrendRow struct {
	Date       string `gorm:"column:date"`
	Valid      int    `gorm:"column:valid"`
	MentionN   int    `gorm:"column:mention_n"`
	RecommendN int    `gorm:"column:recommend_n"`
}

// geoTrendAgg 按 sampled_date 分组聚合趋势点。
func (w *Website) geoTrendAgg(filter *geoBoardWhere, dateFrom, dateTo string) (map[string]geoTrendRow, error) {
	result := map[string]geoTrendRow{}
	if !w.geoBoardHasSampleTables() {
		return result, nil
	}
	where, args := filter.sampleWhere(dateFrom, dateTo, true)
	sql := `
SELECT
  s.sampled_date AS date,
  COUNT(*) AS valid,
  COALESCE(SUM(CASE WHEN s.brand_mentioned = 1 THEN 1 ELSE 0 END), 0) AS mention_n,
  COALESCE(SUM(CASE WHEN s.recommendation_level IN (3,4) THEN 1 ELSE 0 END), 0) AS recommend_n
FROM geo_answer_samples s
JOIN geo_questions q ON s.question_id = q.id
` + where + ` GROUP BY s.sampled_date`
	var rows []geoTrendRow
	if err := w.DB.Raw(sql, args...).Scan(&rows).Error; err != nil {
		return result, err
	}
	for _, r := range rows {
		result[r.Date] = r
	}
	return result, nil
}

// ── 主入口 ────────────────────────────────────────────────────────────────

// GetGeoVisibilityOverview 返回 GEO 可见度看板聚合数据（规格 5.5）。
func (w *Website) GetGeoVisibilityOverview(filter GeoOverviewFilter) (*response.GeoOverview, error) {
	overview := &response.GeoOverview{
		ByPlatform: []response.GeoPlatformMetricRow{},
		ByIntent:   []response.GeoIntentMetricRow{},
		Trend:      []response.GeoTrendPoint{},
	}
	if w == nil {
		return overview, nil
	}

	where, err := newGeoBoardWhere(filter)
	if err != nil {
		return nil, err
	}

	// ── 日期范围：默认最近 30 天（含今天），按站点时区 ──
	loc := w.GetLocation()
	from, to, days, err := geoResolveBoardRange(filter, loc)
	if err != nil {
		return nil, err
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	compareTo := from.AddDate(0, 0, -1)
	compareFrom := compareTo.AddDate(0, 0, -(days - 1))

	overview.Range = response.GeoOverviewRange{
		DateFrom:    from.Format("2006-01-02"),
		DateTo:      to.Format("2006-01-02"),
		CompareFrom: compareFrom.Format("2006-01-02"),
		CompareTo:   compareTo.Format("2006-01-02"),
	}

	cfg := w.geoBoardConfig()
	minN := cfg.MinSampleN
	if minN < 1 {
		minN = 1
	}

	// ── Summary（本期 + 对比期）──
	curAgg, err := w.geoAggregateSummary(where, overview.Range.DateFrom, overview.Range.DateTo)
	if err != nil {
		return nil, err
	}
	prevAgg, err := w.geoAggregateSummary(where, overview.Range.CompareFrom, overview.Range.CompareTo)
	if err != nil {
		return nil, err
	}
	pending, err := w.geoPendingCount(where, overview.Range.DateFrom, overview.Range.DateTo)
	if err != nil {
		return nil, err
	}

	summary := response.GeoOverviewSummary{
		ValidSamples:              response.GeoCountMetric{Value: curAgg.Valid, Insufficient: curAgg.Valid < minN},
		PendingSamples:            response.GeoCountMetric{Value: int(pending)},
		CitationObservableSamples: response.GeoCountMetric{Value: curAgg.ObservableN},
		FactErrorSamples:          response.GeoCountMetric{Value: curAgg.FactErrorN},
	}

	summary.MentionRate = geoBoardMetric(curAgg.MentionN, curAgg.Valid, minN)
	geoAttachDelta(&summary.MentionRate, prevAgg.MentionN, prevAgg.Valid, minN)

	summary.CandidateRate = geoBoardMetric(curAgg.CandidateN, curAgg.Valid, minN)
	geoAttachDelta(&summary.CandidateRate, prevAgg.CandidateN, prevAgg.Valid, minN)

	summary.RecommendationRate = geoBoardMetric(curAgg.RecommendN, curAgg.Valid, minN)
	geoAttachDelta(&summary.RecommendationRate, prevAgg.RecommendN, prevAgg.Valid, minN)

	summary.OwnCitationRate = geoBoardMetric(curAgg.OwnN, curAgg.ObservableN, minN)
	geoAttachDelta(&summary.OwnCitationRate, prevAgg.OwnN, prevAgg.ObservableN, minN)

	summary.AccuracyRate = geoBoardMetric(curAgg.AccuracyOkN, curAgg.AccuracyN, minN)
	geoAttachDelta(&summary.AccuracyRate, prevAgg.AccuracyOkN, prevAgg.AccuracyN, minN)

	overview.Summary = summary

	// ── by_platform ──
	platformAgg, err := w.geoPlatformAgg(where, overview.Range.DateFrom, overview.Range.DateTo)
	if err != nil {
		return nil, err
	}
	overview.ByPlatform = w.buildPlatformRows(platformAgg, cfg.Platforms, minN)

	// ── by_intent ──
	intentAgg, err := w.geoIntentAgg(where, overview.Range.DateFrom, overview.Range.DateTo)
	if err != nil {
		return nil, err
	}
	overview.ByIntent = w.buildIntentRows(intentAgg, minN)

	// ── trend ──
	trendAgg, err := w.geoTrendAgg(where, overview.Range.DateFrom, overview.Range.DateTo)
	if err != nil {
		return nil, err
	}
	overview.Trend = w.buildTrendPoints(trendAgg, from, to, days, minN)

	// ── coverage ──
	coverage, err := w.buildCoverage(where, overview.Range.DateFrom, overview.Range.DateTo)
	if err != nil {
		return nil, err
	}
	overview.Coverage = coverage

	// ── latest_audit / crawl_7d（表不存在时容错返回零值）──
	overview.LatestAudit = w.latestGeoAudit()
	overview.Crawl7d = w.geoCrawl7d(today)

	return overview, nil
}

// buildPlatformRows 按配置顺序补齐启用平台零值行；停用平台仅在范围内有样本时保留。
func (w *Website) buildPlatformRows(agg map[string]geoPlatformRow, platforms []config.GeoMonitorPlatform, minN int) []response.GeoPlatformMetricRow {
	rows := []response.GeoPlatformMetricRow{}
	seen := map[string]bool{}

	appendRow := func(platform string, label string, enabled bool, row geoPlatformRow) {
		rows = append(rows, response.GeoPlatformMetricRow{
			Platform:           platform,
			Label:              label,
			Enabled:            enabled,
			ValidSamples:       row.Valid,
			MentionRate:        geoBoardMetric(row.MentionN, row.Valid, minN),
			CandidateRate:      geoBoardMetric(row.CandidateN, row.Valid, minN),
			RecommendationRate: geoBoardMetric(row.RecommendN, row.Valid, minN),
			OwnCitationRate:    geoBoardMetric(row.OwnN, row.ObservableN, minN),
			AccuracyRate:       geoBoardMetric(row.AccuracyOkN, row.AccuracyN, minN),
		})
	}

	// 配置内平台：启用的固定返回零值行；停用的仅在有样本时返回。
	for _, p := range platforms {
		seen[p.Key] = true
		row, ok := agg[p.Key]
		if !ok && !p.Enabled {
			continue
		}
		appendRow(p.Key, p.Label, p.Enabled, row)
	}

	// 配置外的额外平台（历史样本引用）：按 key 排序追加，标记停用。
	extra := []string{}
	for key := range agg {
		if !seen[key] {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)
	for _, key := range extra {
		appendRow(key, key, false, agg[key])
	}
	return rows
}

// buildIntentRows 固定返回 10 个意图类型枚举，无样本补零值行。
func (w *Website) buildIntentRows(agg map[string]geoIntentRow, minN int) []response.GeoIntentMetricRow {
	rows := make([]response.GeoIntentMetricRow, 0, len(GeoMonitorIntentTypes))
	for _, intent := range GeoMonitorIntentTypes {
		row, ok := agg[intent]
		if !ok {
			rows = append(rows, response.GeoIntentMetricRow{
				IntentType:         intent,
				ValidSamples:       0,
				MentionRate:        geoBoardMetric(0, 0, minN),
				CandidateRate:      geoBoardMetric(0, 0, minN),
				RecommendationRate: geoBoardMetric(0, 0, minN),
			})
			continue
		}
		rows = append(rows, response.GeoIntentMetricRow{
			IntentType:         intent,
			ValidSamples:       row.Valid,
			MentionRate:        geoBoardMetric(row.MentionN, row.Valid, minN),
			CandidateRate:      geoBoardMetric(row.CandidateN, row.Valid, minN),
			RecommendationRate: geoBoardMetric(row.RecommendN, row.Valid, minN),
		})
	}
	return rows
}

// buildTrendPoints 生成连续趋势点：<=62 天按日，63-366 天按 ISO 周（周一标签）。
func (w *Website) buildTrendPoints(agg map[string]geoTrendRow, from, to time.Time, days, minN int) []response.GeoTrendPoint {
	points := []response.GeoTrendPoint{}
	weekly := days > 62

	zeroPoint := func(label string) response.GeoTrendPoint {
		return response.GeoTrendPoint{
			Date:               label,
			ValidSamples:       0,
			MentionRate:        geoBoardMetric(0, 0, minN),
			RecommendationRate: geoBoardMetric(0, 0, minN),
		}
	}

	if !weekly {
		for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
			label := d.Format("2006-01-02")
			row, ok := agg[label]
			if !ok {
				points = append(points, zeroPoint(label))
				continue
			}
			points = append(points, response.GeoTrendPoint{
				Date:               label,
				ValidSamples:       row.Valid,
				MentionRate:        geoBoardMetric(row.MentionN, row.Valid, minN),
				RecommendationRate: geoBoardMetric(row.RecommendN, row.Valid, minN),
			})
		}
		return points
	}

	// 周粒度：把样本按所在 ISO 周归桶，再枚举连续周（两端非完整周保留周一标签）。
	loc := w.GetLocation()
	weekAgg := map[string]geoTrendRow{}
	for date, row := range agg {
		t, err := time.ParseInLocation("2006-01-02", date, loc)
		if err != nil {
			continue
		}
		label := geoWeekMonday(t, loc).Format("2006-01-02")
		bucket := weekAgg[label]
		bucket.Date = label
		bucket.Valid += row.Valid
		bucket.MentionN += row.MentionN
		bucket.RecommendN += row.RecommendN
		weekAgg[label] = bucket
	}

	start := geoWeekMonday(from, loc)
	end := geoWeekMonday(to, loc)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 7) {
		label := d.Format("2006-01-02")
		row, ok := weekAgg[label]
		if !ok {
			points = append(points, zeroPoint(label))
			continue
		}
		points = append(points, response.GeoTrendPoint{
			Date:               label,
			ValidSamples:       row.Valid,
			MentionRate:        geoBoardMetric(row.MentionN, row.Valid, minN),
			RecommendationRate: geoBoardMetric(row.RecommendN, row.Valid, minN),
		})
	}
	return points
}

// buildCoverage 计算问题覆盖：启用问题数、其中有有效已确认样本的问题数、待确认样本数。
func (w *Website) buildCoverage(where *geoBoardWhere, dateFrom, dateTo string) (response.GeoCoverage, error) {
	coverage := response.GeoCoverage{}
	if !w.geoBoardHasSampleTables() {
		return coverage, nil
	}

	qWhere, qArgs := where.questionWhere()

	// active_questions：当前问题筛选下 status=1 的问题数。
	activeSQL := `SELECT COUNT(*) AS active FROM geo_questions q ` + qWhere
	var activeRow struct {
		Active int64 `gorm:"column:active"`
	}
	if err := w.DB.Raw(activeSQL, qArgs...).Scan(&activeRow).Error; err != nil {
		return coverage, err
	}
	coverage.ActiveQuestions = activeRow.Active

	// sampled_questions：启用问题中，范围内至少有一条有效已确认样本（满足样本筛选）的问题数。
	sampledSQL, sampledQueryArgs := w.buildSampledQuestionsQuery(where, dateFrom, dateTo)
	var sampledRow struct {
		Sampled int64 `gorm:"column:sampled"`
	}
	if err := w.DB.Raw(sampledSQL, sampledQueryArgs...).Scan(&sampledRow).Error; err != nil {
		return coverage, err
	}
	coverage.SampledQuestions = sampledRow.Sampled
	coverage.UnsampledQuestions = coverage.ActiveQuestions - coverage.SampledQuestions

	pending, err := w.geoPendingCount(where, dateFrom, dateTo)
	if err != nil {
		return coverage, err
	}
	coverage.PendingSamples = pending
	return coverage, nil
}

// buildSampledQuestionsQuery 构造 sampled_questions 计数 SQL 与参数（EXISTS 子查询复用样本筛选）。
// 外层问题条件与内层样本条件的占位符按 SQL 出现顺序依次绑定。
func (w *Website) buildSampledQuestionsQuery(where *geoBoardWhere, dateFrom, dateTo string) (string, []any) {
	qClauses := []string{"q.status = ?"}
	qArgs := []any{1}
	qClauses = append(qClauses, where.questionClauses...)
	qArgs = append(qArgs, where.questionArgs...)

	sClauses := []string{
		"s.question_id = q.id",
		"s.status = 1",
		"s.analysis_status = 1",
		"s.sampled_date BETWEEN ? AND ?",
	}
	sArgs := []any{dateFrom, dateTo}
	sClauses = append(sClauses, where.sampleClauses...)
	sArgs = append(sArgs, where.sampleArgs...)
	sClauses = append(sClauses, where.questionClauses...)
	sArgs = append(sArgs, where.questionArgs...)

	sql := `SELECT COUNT(DISTINCT q.id) AS sampled FROM geo_questions q WHERE ` + joinClauses(qClauses) +
		` AND EXISTS (SELECT 1 FROM geo_answer_samples s WHERE ` + joinClauses(sClauses) + `)`
	args := append(qArgs, sArgs...)
	return sql, args
}

// joinClauses 用 AND 拼接 SQL 条件片段。
func joinClauses(clauses []string) string {
	out := ""
	for i, c := range clauses {
		if i == 0 {
			out = c
		} else {
			out += " AND " + c
		}
	}
	return out
}

// latestGeoAudit 读取最新一条 GEO 审计记录；表不存在或无记录时返回 nil。
func (w *Website) latestGeoAudit() *response.GeoLatestAudit {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.GeoAudit{}) {
		return nil
	}
	var row model.GeoAudit
	err := w.DB.Order("created_time DESC, id DESC").Take(&row).Error
	if err != nil {
		return nil
	}
	return &response.GeoLatestAudit{
		Id:           row.Id,
		Score:        row.Score,
		Grade:        row.Grade,
		VetoFailed:   row.VetoFailed,
		Status:       row.Status,
		FailReason:   row.FailReason,
		CheckVersion: row.CheckVersion,
		CreatedTime:  row.CreatedTime,
	}
}

// geoCrawl7d 汇总最近 7 个自然日（站点时区）的 AI 抓取请求；表不存在返回零值。
func (w *Website) geoCrawl7d(today time.Time) response.GeoCrawl7d {
	result := response.GeoCrawl7d{ByVendor: []response.GeoCrawlVendorSummary{}}
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.GeoCrawlDaily{}) {
		return result
	}
	since := today.AddDate(0, 0, -6).Format("2006-01-02")
	todayStr := today.Format("2006-01-02")
	var rows []struct {
		Vendor   string `gorm:"column:vendor"`
		Kind     string `gorm:"column:kind"`
		Requests int64  `gorm:"column:requests"`
	}
	err := w.DB.Model(&model.GeoCrawlDaily{}).
		Where("statistic_date BETWEEN ? AND ?", since, todayStr).
		Select("vendor, kind, SUM(requests) AS requests").
		Group("vendor, kind").
		Order("vendor ASC, kind ASC").
		Scan(&rows).Error
	if err != nil {
		return result
	}
	for _, r := range rows {
		result.ByVendor = append(result.ByVendor, response.GeoCrawlVendorSummary{
			Vendor:   r.Vendor,
			Kind:     r.Kind,
			Requests: r.Requests,
		})
		result.Requests += r.Requests
	}
	return result
}
