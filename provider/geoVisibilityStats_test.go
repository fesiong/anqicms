package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// ── 纯逻辑测试（不依赖数据库）─────────────────────────────────────────────

func TestGeoBoardDateDefaultsAndCompareRange(t *testing.T) {
	w := &Website{}
	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{})
	if err != nil {
		t.Fatalf("默认范围不应报错：%v", err)
	}
	loc := w.GetLocation()
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	wantFrom := today.AddDate(0, 0, -29).Format("2006-01-02")
	if overview.Range.DateTo != today.Format("2006-01-02") {
		t.Errorf("date_to 默认应为今天，got %s", overview.Range.DateTo)
	}
	if overview.Range.DateFrom != wantFrom {
		t.Errorf("date_from 默认应为今天-29 天，got %s want %s", overview.Range.DateFrom, wantFrom)
	}
	// 对比段：紧邻当前区间之前的等长段。
	wantCompareTo := today.AddDate(0, 0, -30).Format("2006-01-02")
	if overview.Range.CompareTo != wantCompareTo {
		t.Errorf("compare_to 应为 date_from-1 天，got %s want %s", overview.Range.CompareTo, wantCompareTo)
	}
}

func TestGeoBoardDateValidation(t *testing.T) {
	w := &Website{}
	cases := []struct {
		name   string
		filter GeoOverviewFilter
	}{
		{"格式非法", GeoOverviewFilter{DateFrom: "2026/12/01", DateTo: "2026-12-22"}},
		{"起止倒置", GeoOverviewFilter{DateFrom: "2026-12-22", DateTo: "2026-12-01"}},
		{"跨度超 366 天", GeoOverviewFilter{DateFrom: "2025-01-01", DateTo: "2026-12-22"}},
		{"question_status 非法", GeoOverviewFilter{QuestionStatus: "paused"}},
		{"intent_type 非法", GeoOverviewFilter{IntentType: "brandx"}},
		{"funnel_stage 非法", GeoOverviewFilter{FunnelStage: "middle"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := w.GetGeoVisibilityOverview(c.filter); err == nil {
				t.Errorf("应返回校验错误，got nil")
			}
		})
	}
}

func TestGeoWeekMonday(t *testing.T) {
	cases := []struct {
		date string
		want string
	}{
		{"2026-12-22", "2026-12-21"}, // 周二 → 周一
		{"2026-12-21", "2026-12-21"}, // 周一
		{"2026-12-27", "2026-12-21"}, // 周日 → 本周一
		{"2026-12-28", "2026-12-28"}, // 下周一
	}
	for _, c := range cases {
		dt, _ := time.ParseInLocation("2006-01-02", c.date, time.Local)
		got := geoWeekMonday(dt, time.Local).Format("2006-01-02")
		if got != c.want {
			t.Errorf("geoWeekMonday(%s) = %s, want %s", c.date, got, c.want)
		}
	}
}

func TestGeoBoardMetricZeroDenominator(t *testing.T) {
	m := geoBoardMetric(0, 0, 3)
	if m.Rate != nil {
		t.Errorf("分母为 0 时 rate 必须为 nil，got %v", *m.Rate)
	}
	if !m.Insufficient {
		t.Errorf("分母为 0 时应标记 insufficient")
	}
	m = geoBoardMetric(2, 4, 3)
	if m.Rate == nil || *m.Rate != 0.5 {
		t.Errorf("rate 应为 0.5，got %v", m.Rate)
	}
	if m.Insufficient {
		t.Errorf("4 >= 3 不应标记 insufficient")
	}
}

func TestGeoAttachDeltaRequiresBothSufficient(t *testing.T) {
	minN := 3
	// 本期 3/3，上期 0/3：两端分母均 >= 3，delta = (1 - 0) * 100 = 100.0pp。
	cur := geoBoardMetric(3, 3, minN)
	geoAttachDelta(&cur, 0, 3, minN)
	if cur.DeltaPP == nil {
		t.Fatal("两端样本足够时 delta_pp 不应为 nil")
	}
	if *cur.DeltaPP != 100.0 {
		t.Errorf("delta_pp 应为 100.0（百分点），got %v", *cur.DeltaPP)
	}

	// 上期分母不足 → delta_pp 为 nil。
	cur2 := geoBoardMetric(3, 3, minN)
	geoAttachDelta(&cur2, 0, 1, minN)
	if cur2.DeltaPP != nil {
		t.Errorf("上期样本不足时 delta_pp 应为 nil，got %v", *cur2.DeltaPP)
	}

	// 本期分母为 0 → delta_pp 为 nil。
	cur3 := geoBoardMetric(0, 0, minN)
	geoAttachDelta(&cur3, 3, 3, minN)
	if cur3.DeltaPP != nil {
		t.Errorf("本期分母为 0 时 delta_pp 应为 nil，got %v", *cur3.DeltaPP)
	}
}

func TestBuildTrendPointsDailyContinuity(t *testing.T) {
	from, _ := time.Parse("2006-01-02", "2026-12-15")
	to, _ := time.Parse("2006-01-02", "2026-12-17")
	agg := map[string]geoTrendRow{
		"2026-12-16": {Date: "2026-12-16", Valid: 2, MentionN: 1, RecommendN: 1},
	}
	points := (&Website{}).buildTrendPoints(agg, from, to, 3, 3)
	if len(points) != 3 {
		t.Fatalf("应返回 3 个连续点，got %d", len(points))
	}
	wantDates := []string{"2026-12-15", "2026-12-16", "2026-12-17"}
	for i, p := range points {
		if p.Date != wantDates[i] {
			t.Errorf("点 %d 日期 = %s, want %s", i, p.Date, wantDates[i])
		}
	}
	if points[0].ValidSamples != 0 || points[0].MentionRate.Rate != nil {
		t.Errorf("零样本点应 valid=0 且 rate=null，got %+v", points[0])
	}
	if points[1].ValidSamples != 2 || points[1].MentionRate.Denominator != 2 {
		t.Errorf("中间点指标错误，got %+v", points[1])
	}
}

func TestBuildTrendPointsWeeklyLabels(t *testing.T) {
	from, _ := time.Parse("2006-01-02", "2026-10-01") // 周四
	to, _ := time.Parse("2006-01-02", "2026-12-21")   // 周一
	agg := map[string]geoTrendRow{
		"2026-12-16": {Date: "2026-12-16", Valid: 1, MentionN: 1, RecommendN: 0},
	}
	points := (&Website{}).buildTrendPoints(agg, from, to, 82, 3)
	if len(points) < 10 {
		t.Fatalf("周粒度应覆盖连续周，got %d 点", len(points))
	}
	// 首周标签为 2026-10-01 所在周的周一。
	if points[0].Date != "2026-09-28" {
		t.Errorf("首周标签应为 2026-09-28，got %s", points[0].Date)
	}
	if points[len(points)-1].Date != "2026-12-21" {
		t.Errorf("末周标签应为 2026-12-21，got %s", points[len(points)-1].Date)
	}
	// 有样本的周（2026-12-16 所在周，周一 2026-12-14）聚合到周一标签。
	var weekRow *response.GeoTrendPoint
	for i := range points {
		if points[i].Date == "2026-12-14" {
			weekRow = &points[i]
		}
	}
	if weekRow == nil {
		t.Fatal("缺少 2026-12-14 周标签点")
	}
	if weekRow.ValidSamples != 1 {
		t.Errorf("样本所在周应聚合 1 条，got %d", weekRow.ValidSamples)
	}
}

// ── 数据库聚合测试（临时库，无库自动 Skip）─────────────────────────────────

// newGeoBoardTestSite 建隔离临时库并迁移看板相关模型。
func newGeoBoardTestSite(t *testing.T, minN int) *Website {
	t.Helper()
	db := newGeoMonitorTempDB(t)
	if err := db.AutoMigrate(
		&model.GeoQuestion{}, &model.GeoAnswerSample{}, &model.GeoCitation{},
		&model.GeoAudit{}, &model.GeoCrawlDaily{},
	); err != nil {
		t.Fatalf("AutoMigrate 失败：%v", err)
	}
	return &Website{
		DB: db,
		GeoMonitor: &config.GeoMonitorConfig{
			MinSampleN: minN,
			Platforms:  config.DefaultGeoMonitorPlatforms(),
		},
	}
}

// geoBoardSeedQuestion 写入一条测试问题，返回问题 ID。
func geoBoardSeedQuestion(t *testing.T, w *Website, intent, locale string, status uint) uint {
	t.Helper()
	marker := fmt.Sprintf("q%d", time.Now().UnixNano())
	q := &model.GeoQuestion{
		Question:     "看板测试问题 " + marker,
		QuestionHash: marker,
		IntentType:   intent,
		FunnelStage:  "awareness",
		Locale:       locale,
		Status:       status,
	}
	if err := w.DB.Create(q).Error; err != nil {
		t.Fatalf("写入问题失败：%v", err)
	}
	// GORM 对带 default 的零值字段省略插入，显式回写以保留 status=0（暂停/归档）。
	if err := w.DB.Model(q).Update("status", status).Error; err != nil {
		t.Fatalf("回写问题状态失败：%v", err)
	}
	return q.Id
}

// geoBoardSeedSample 写入一条测试样本。
func geoBoardSeedSample(t *testing.T, w *Website, qid uint, platform, sampledDate string, fields struct {
	analysisStatus uint
	status         uint
	brandMentioned uint
	recommendLevel uint
	observable     uint
	accuracyStatus uint
}) uint {
	t.Helper()
	ts, _ := time.ParseInLocation("2006-01-02", sampledDate, w.GetLocation())
	s := &model.GeoAnswerSample{
		QuestionId:          qid,
		QuestionText:        "看板测试问题",
		Platform:            platform,
		SampleMode:          "manual",
		Locale:              "zh-CN",
		SampledAt:           ts.Unix(),
		SampledDate:         sampledDate,
		AnswerText:          "answer",
		CitationObservable:  fields.observable,
		BrandMentioned:      fields.brandMentioned,
		RecommendationLevel: fields.recommendLevel,
		AccuracyStatus:      fields.accuracyStatus,
		Status:              fields.status,
		AnalysisStatus:      fields.analysisStatus,
	}
	if err := w.DB.Create(s).Error; err != nil {
		t.Fatalf("写入样本失败：%v", err)
	}
	// GORM 对带 default 的零值字段省略插入，显式回写 status/analysis_status 零值。
	if err := w.DB.Model(s).Updates(map[string]any{
		"status":          fields.status,
		"analysis_status": fields.analysisStatus,
	}).Error; err != nil {
		t.Fatalf("回写样本状态失败：%v", err)
	}
	return s.Id
}

func geoBoardSeedCitation(t *testing.T, w *Website, sampleId uint, isOwn uint, marker string) {
	t.Helper()
	c := &model.GeoCitation{
		SampleId: sampleId,
		Url:      "https://" + marker + ".example.com/",
		UrlHash:  marker,
		Domain:   marker + ".example.com",
		IsOwn:    isOwn,
	}
	if err := w.DB.Create(c).Error; err != nil {
		t.Fatalf("写入引用失败：%v", err)
	}
}

// TestGeoVisibilityPendingAndInvalidExcluded 锁定：待确认 / 作废样本不进任何比率分母。
func TestGeoVisibilityPendingAndInvalidExcluded(t *testing.T) {
	w := newGeoBoardTestSite(t, 3)
	qid := geoBoardSeedQuestion(t, w, "brand", "zh-CN", 1)

	// 有效已确认样本 ×2。
	geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 1, 3, 1, 1})
	geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 0, 1, 0, 3})
	// 待确认样本（analysis_status=0）：只进 pending_samples。
	geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{0, 1, 1, 4, 1, 1})
	// 作废样本（status=0）：完全排除。
	geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 0, 1, 4, 1, 1})

	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{
		DateFrom: "2026-12-15", DateTo: "2026-12-17",
	})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}
	s := overview.Summary
	if s.ValidSamples.Value != 2 {
		t.Errorf("有效样本应为 2（待确认/作废不计入），got %d", s.ValidSamples.Value)
	}
	if s.PendingSamples.Value != 1 {
		t.Errorf("待确认样本应为 1，got %d", s.PendingSamples.Value)
	}
	if s.MentionRate.Numerator != 1 || s.MentionRate.Denominator != 2 {
		t.Errorf("提及率分子/分母应为 1/2，got %d/%d", s.MentionRate.Numerator, s.MentionRate.Denominator)
	}
	if s.CandidateRate.Numerator != 1 {
		t.Errorf("候选率分子应为 1（level=3），got %d", s.CandidateRate.Numerator)
	}
	if s.RecommendationRate.Numerator != 1 {
		t.Errorf("推荐率分子应为 1（level=3），got %d", s.RecommendationRate.Numerator)
	}
	if s.FactErrorSamples.Value != 1 {
		t.Errorf("事实错误样本应为 1（accuracy_status=3），got %d", s.FactErrorSamples.Value)
	}
	if s.AccuracyRate.Denominator != 2 {
		t.Errorf("准确率分母应为 2（accuracy_status ∈ 1,2,3），got %d", s.AccuracyRate.Denominator)
	}
}

// TestGeoVisibilityOwnCitationObservableDenominator 锁定：observable=0 不进自有引用率分母。
func TestGeoVisibilityOwnCitationObservableDenominator(t *testing.T) {
	w := newGeoBoardTestSite(t, 3)
	qid := geoBoardSeedQuestion(t, w, "product", "zh-CN", 1)

	// S1：可观察 + 自有引用。
	s1 := geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 1, 3, 1, 1})
	geoBoardSeedCitation(t, w, s1, 1, "own1")
	// S2：可观察 + 无自有引用。
	s2 := geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 1, 2, 1, 1})
	geoBoardSeedCitation(t, w, s2, 0, "third2")
	// S3：不可观察，即便有自有引用行也不进分母。
	s3 := geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 1, 2, 0, 1})
	geoBoardSeedCitation(t, w, s3, 1, "own3")

	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{
		DateFrom: "2026-12-15", DateTo: "2026-12-17",
	})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}
	s := overview.Summary
	if s.CitationObservableSamples.Value != 2 {
		t.Errorf("可观察样本应为 2（observable=0 不计入），got %d", s.CitationObservableSamples.Value)
	}
	if s.OwnCitationRate.Numerator != 1 || s.OwnCitationRate.Denominator != 2 {
		t.Errorf("自有引用率应为 1/2，got %d/%d", s.OwnCitationRate.Numerator, s.OwnCitationRate.Denominator)
	}
}

// TestGeoVisibilityPlatformRows 锁定：启用平台零值行补齐、停用平台有样本保留、无样本停用平台不返回。
func TestGeoVisibilityPlatformRows(t *testing.T) {
	w := newGeoBoardTestSite(t, 3)
	// 配置：一个有样本的停用平台 legacy*，一个无样本的停用平台 ghost*。
	legacyKey := "legacy" + fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	ghostKey := "ghost" + fmt.Sprintf("%d", time.Now().UnixNano()%100000)
	w.GeoMonitor.Platforms = append(config.DefaultGeoMonitorPlatforms(),
		config.GeoMonitorPlatform{Key: legacyKey, Label: "停用旧平台", Enabled: false},
		config.GeoMonitorPlatform{Key: ghostKey, Label: "幽灵平台", Enabled: false},
	)

	qid := geoBoardSeedQuestion(t, w, "brand", "zh-CN", 1)
	geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 1, 3, 1, 1})
	geoBoardSeedSample(t, w, qid, legacyKey, "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 0, 1, 1, 1})

	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{
		DateFrom: "2026-12-15", DateTo: "2026-12-17",
	})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}

	byKey := map[string]struct {
		row     response.GeoPlatformMetricRow
		present bool
	}{}
	for _, r := range overview.ByPlatform {
		byKey[r.Platform] = struct {
			row     response.GeoPlatformMetricRow
			present bool
		}{r, true}
	}

	// 8 个默认启用平台全部返回（零值行不省略）。
	for _, p := range config.DefaultGeoMonitorPlatforms() {
		item, ok := byKey[p.Key]
		if !ok {
			t.Errorf("启用平台 %s 应返回零值行", p.Key)
			continue
		}
		if !item.row.Enabled {
			t.Errorf("平台 %s 应为 enabled", p.Key)
		}
	}
	// 停用但有样本：保留，Enabled=false。
	item, ok := byKey[legacyKey]
	if !ok {
		t.Errorf("停用平台 %s 有样本应保留", legacyKey)
	} else if !item.row.Enabled {
		if item.row.Label != "停用旧平台" {
			t.Errorf("停用平台 label 应取配置 label，got %q", item.row.Label)
		}
		if item.row.ValidSamples != 1 {
			t.Errorf("停用平台有效样本应为 1，got %d", item.row.ValidSamples)
		}
	}
	// 停用且无样本：不返回。
	if _, ok := byKey[ghostKey]; ok {
		t.Errorf("无样本的停用平台 %s 不应返回", ghostKey)
	}
}

// TestGeoVisibilityIntentRows 锁定：by_intent 固定返回 10 个意图类型，零值行补全。
func TestGeoVisibilityIntentRows(t *testing.T) {
	w := newGeoBoardTestSite(t, 3)
	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{
		DateFrom: "2026-12-15", DateTo: "2026-12-17",
	})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}
	if len(overview.ByIntent) != len(GeoMonitorIntentTypes) {
		t.Fatalf("by_intent 应返回 %d 行，got %d", len(GeoMonitorIntentTypes), len(overview.ByIntent))
	}
	for i, intent := range GeoMonitorIntentTypes {
		if overview.ByIntent[i].IntentType != intent {
			t.Errorf("by_intent[%d] = %s, want %s", i, overview.ByIntent[i].IntentType, intent)
		}
		row := overview.ByIntent[i]
		if row.ValidSamples != 0 || row.MentionRate.Rate != nil {
			t.Errorf("零值意图行样本/率应置空，got %+v", row)
		}
	}

	// 写入一条 product 意图样本后，对应行应有数值。
	qid := geoBoardSeedQuestion(t, w, "product", "zh-CN", 1)
	geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 1, 3, 1, 1})
	overview, err = w.GetGeoVisibilityOverview(GeoOverviewFilter{
		DateFrom: "2026-12-15", DateTo: "2026-12-17",
	})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}
	for _, row := range overview.ByIntent {
		if row.IntentType == "product" {
			if row.ValidSamples != 1 || row.MentionRate.Denominator != 1 {
				t.Errorf("product 行指标错误，got %+v", row)
			}
		}
	}
}

// TestGeoVisibilityDeltaPP 锁定：delta_pp 为百分点（×100），两端样本足够时返回。
func TestGeoVisibilityDeltaPP(t *testing.T) {
	w := newGeoBoardTestSite(t, 3)
	qid := geoBoardSeedQuestion(t, w, "brand", "zh-CN", 1)

	// 本期（2026-12-15..17）：3 条全部提及。
	for i := 0; i < 3; i++ {
		geoBoardSeedSample(t, w, qid, "doubao", "2026-12-16", struct {
			analysisStatus uint
			status         uint
			brandMentioned uint
			recommendLevel uint
			observable     uint
			accuracyStatus uint
		}{1, 1, 1, 3, 1, 1})
	}
	// 上期（2026-12-12..14）：3 条均未提及。
	for i := 0; i < 3; i++ {
		geoBoardSeedSample(t, w, qid, "doubao", "2026-12-13", struct {
			analysisStatus uint
			status         uint
			brandMentioned uint
			recommendLevel uint
			observable     uint
			accuracyStatus uint
		}{1, 1, 0, 0, 1, 1})
	}

	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{
		DateFrom: "2026-12-15", DateTo: "2026-12-17",
	})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}
	m := overview.Summary.MentionRate
	if m.DeltaPP == nil {
		t.Fatal("两端样本足够，delta_pp 不应为 nil")
	}
	// curRate=1.0, prevRate=0 → (1-0)*100 = 100.0pp。
	if *m.DeltaPP != 100.0 {
		t.Errorf("delta_pp 应为 100.0 个百分点（×100），got %v", *m.DeltaPP)
	}
	if overview.Range.CompareFrom != "2026-12-12" || overview.Range.CompareTo != "2026-12-14" {
		t.Errorf("对比区间错误：%+v", overview.Range)
	}
}

// TestGeoVisibilityCoverage 锁定：活跃问题 / 已采样问题 / 未采样问题 / 待确认样本计数。
func TestGeoVisibilityCoverage(t *testing.T) {
	w := newGeoBoardTestSite(t, 3)
	qActiveWithSample := geoBoardSeedQuestion(t, w, "brand", "zh-CN", 1)
	// 启用但无样本的问题（不持有 ID 引用，临时库随测试清理）。
	_ = geoBoardSeedQuestion(t, w, "product", "zh-CN", 1)
	qPaused := geoBoardSeedQuestion(t, w, "compare", "zh-CN", 0)

	geoBoardSeedSample(t, w, qActiveWithSample, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 1, 3, 1, 1})
	// 待确认样本挂在已采样问题上。
	geoBoardSeedSample(t, w, qActiveWithSample, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{0, 1, 1, 4, 1, 1})
	// 暂停问题的样本不计入 coverage 问题数。
	geoBoardSeedSample(t, w, qPaused, "doubao", "2026-12-16", struct {
		analysisStatus uint
		status         uint
		brandMentioned uint
		recommendLevel uint
		observable     uint
		accuracyStatus uint
	}{1, 1, 1, 3, 1, 1})

	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{
		DateFrom: "2026-12-15", DateTo: "2026-12-17",
	})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}
	c := overview.Coverage
	if c.ActiveQuestions != 2 {
		t.Errorf("active_questions 应为 2（暂停问题排除），got %d", c.ActiveQuestions)
	}
	if c.SampledQuestions != 1 {
		t.Errorf("sampled_questions 应为 1，got %d", c.SampledQuestions)
	}
	if c.UnsampledQuestions != 1 {
		t.Errorf("unsampled_questions 应为 1，got %d", c.UnsampledQuestions)
	}
	if c.PendingSamples != 1 {
		t.Errorf("pending_samples 应为 1，got %d", c.PendingSamples)
	}
}

// TestGeoVisibilityLatestAudit 锁定：最新审计含失败记录（status=-1）字段映射。
func TestGeoVisibilityLatestAudit(t *testing.T) {
	w := newGeoBoardTestSite(t, 3)
	if err := w.DB.Create(&model.GeoAudit{
		CreatedTime: 100, Score: 86.5, Grade: "B", VetoFailed: 0,
		Status: 2, CheckVersion: "2026.12-r1",
	}).Error; err != nil {
		t.Fatalf("写入完成审计失败：%v", err)
	}
	if err := w.DB.Create(&model.GeoAudit{
		CreatedTime: 200, Score: 0, Grade: "", VetoFailed: 1,
		Status: -1, FailReason: "首页抓取超时", CheckVersion: "2026.12-r1",
	}).Error; err != nil {
		t.Fatalf("写入失败审计失败：%v", err)
	}

	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}
	if overview.LatestAudit == nil {
		t.Fatal("latest_audit 不应为 nil")
	}
	a := overview.LatestAudit
	if a.Status != -1 {
		t.Errorf("应返回最新的失败记录（status=-1），got %d", a.Status)
	}
	if a.FailReason != "首页抓取超时" {
		t.Errorf("fail_reason 映射错误，got %q", a.FailReason)
	}
	if a.VetoFailed != 1 || a.CheckVersion != "2026.12-r1" || a.CreatedTime != 200 {
		t.Errorf("审计字段映射错误：%+v", a)
	}
}

// TestGeoVisibilityCrawl7d 锁定：最近 7 个自然日聚合，第 8 天排除。
func TestGeoVisibilityCrawl7d(t *testing.T) {
	w := newGeoBoardTestSite(t, 3)
	loc := w.GetLocation()
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	marker := "bot" + fmt.Sprintf("%d", time.Now().UnixNano()%100000)

	insert := func(offset int, vendor, kind string, requests int) {
		d := today.AddDate(0, 0, offset).Format("2006-01-02")
		if err := w.DB.Create(&model.GeoCrawlDaily{
			StatisticDate: d, Vendor: vendor, Kind: kind, PlaceId: 0, Requests: requests,
		}).Error; err != nil {
			t.Fatalf("写入抓取行失败：%v", err)
		}
	}
	insert(0, marker, "search", 10)
	insert(-6, marker, "search", 20)
	insert(-7, marker, "search", 99) // 超出 7 日窗口
	insert(0, marker, "train", 5)

	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{})
	if err != nil {
		t.Fatalf("看板查询失败：%v", err)
	}
	c := overview.Crawl7d
	if c.Requests != 35 {
		t.Errorf("7 日请求总数应为 35（排除第 8 天 99），got %d", c.Requests)
	}
	byKey := map[string]int64{}
	for _, r := range c.ByVendor {
		byKey[r.Vendor+"/"+r.Kind] = r.Requests
	}
	if byKey[marker+"/search"] != 30 {
		t.Errorf("search 聚合应为 30，got %d", byKey[marker+"/search"])
	}
	if byKey[marker+"/train"] != 5 {
		t.Errorf("train 聚合应为 5，got %d", byKey[marker+"/train"])
	}
}

// TestGeoBoardResolveRangeByLocation 锁定看板日期范围按站点时区解析：单边日期合法、
// 默认 30 天、1..366 日历天上限、DST 周跨度不被 23/25 小时误差影响。
// 反向对照：把 ParseInLocation 换成 UTC 解析 / geoCalendarDays 换成小时差 →
// 东八区日期整体前移一天、DST 周少算或多算一天，下列断言变红。
func TestGeoBoardResolveRangeByLocation(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("加载 Asia/Shanghai 失败：%v", err)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("加载 America/New_York 失败：%v", err)
	}
	utc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Skipf("加载 UTC 失败：%v", err)
	}

	now := time.Now().In(shanghai)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, shanghai)
	todayStr := today.Format("2006-01-02")

	// ① 只传 DateTo：from=今天-29，to=今天，跨度 30 个日历天。
	from, to, days, err := geoResolveBoardRange(GeoOverviewFilter{DateTo: todayStr}, shanghai)
	if err != nil {
		t.Fatalf("单边 DateTo 不应报错：%v", err)
	}
	if days != 30 {
		t.Errorf("单边 DateTo 跨度应为 30 天，got %d", days)
	}
	if !to.Equal(today) {
		t.Errorf("to 应为今天零点，got %s", to)
	}
	if !from.Equal(today.AddDate(0, 0, -29)) {
		t.Errorf("from 应为今天-29，got %s", from)
	}

	// ② 只传 DateFrom：from=今天，to 回落今天，跨度 1 天（单边合法）。
	from, to, days, err = geoResolveBoardRange(GeoOverviewFilter{DateFrom: todayStr}, shanghai)
	if err != nil {
		t.Fatalf("单边 DateFrom 不应报错：%v", err)
	}
	if days != 1 || !from.Equal(today) || !to.Equal(today) {
		t.Errorf("单边 DateFrom 应 from=to=今天，got from=%s to=%s days=%d", from, to, days)
	}

	// ③ 空筛选：默认最近 30 天。
	_, _, days, err = geoResolveBoardRange(GeoOverviewFilter{}, shanghai)
	if err != nil || days != 30 {
		t.Errorf("空筛选默认跨度应为 30 天，got days=%d err=%v", days, err)
	}

	// ④ UTC 同日对比：from==to 合法，跨度 1 天。
	from, to, days, err = geoResolveBoardRange(GeoOverviewFilter{DateFrom: "2026-12-22", DateTo: "2026-12-22"}, utc)
	if err != nil {
		t.Fatalf("UTC 同日不应报错：%v", err)
	}
	if days != 1 || !from.Equal(to) {
		t.Errorf("UTC 同日应跨度 1 天，got from=%s to=%s days=%d", from, to, days)
	}

	// ⑤ 纽约夏令时切换周（2026-03-08 拨快 1 小时）：日历跨度 8 天。
	from, to, days, err = geoResolveBoardRange(GeoOverviewFilter{DateFrom: "2026-03-08", DateTo: "2026-03-15"}, ny)
	if err != nil {
		t.Fatalf("NY 夏令时周不应报错：%v", err)
	}
	if days != 8 {
		t.Errorf("NY 2026-03-08..03-15 应为 8 日历天，got %d", days)
	}

	// ⑥ 纽约冬令时切换周（2026-11-01 拨慢 1 小时）：日历跨度 8 天。
	from, to, days, err = geoResolveBoardRange(GeoOverviewFilter{DateFrom: "2026-11-01", DateTo: "2026-11-08"}, ny)
	if err != nil {
		t.Fatalf("NY 冬令时周不应报错：%v", err)
	}
	if days != 8 {
		t.Errorf("NY 2026-11-01..11-08 应为 8 日历天，got %d", days)
	}

	// ⑦ 366 天合法（含两端）。
	from, to, days, err = geoResolveBoardRange(GeoOverviewFilter{DateFrom: "2025-12-22", DateTo: "2026-12-22"}, ny)
	if err != nil {
		t.Fatalf("366 天跨度不应报错：%v", err)
	}
	if days != 366 {
		t.Errorf("2025-12-22..2026-12-22 应为 366 日历天，got %d", days)
	}

	// ⑧ 367 天上限拒绝。
	if _, _, _, err = geoResolveBoardRange(GeoOverviewFilter{DateFrom: "2025-12-21", DateTo: "2026-12-22"}, ny); err == nil {
		t.Error("367 天跨度应报错")
	}

	// ⑨ 起止倒置拒绝。
	if _, _, _, err = geoResolveBoardRange(GeoOverviewFilter{DateFrom: "2026-12-22", DateTo: "2026-12-01"}, utc); err == nil {
		t.Error("起止倒置应报错")
	}
}

// TestGeoWeekMondayByLocation 锁定周标签按站点时区落周一零点：DST 周日回溯到当周周一。
// 反向对照：geoWeekMonday 去掉 loc 参数 / 用 UTC 零点 → NY 周日被算到下周，断言变红。
func TestGeoWeekMondayByLocation(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("加载 America/New_York 失败：%v", err)
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("加载 Asia/Shanghai 失败：%v", err)
	}

	cases := []struct {
		loc  *time.Location
		date string
		want string
	}{
		{ny, "2026-03-08", "2026-03-02"},       // 夏令时切换周日 → 当周周一
		{ny, "2026-11-01", "2026-10-26"},       // 冬令时切换周日 → 当周周一
		{shanghai, "2026-12-22", "2026-12-21"}, // 周二 → 周一
	}
	for _, c := range cases {
		dt, _ := time.ParseInLocation("2006-01-02", c.date, c.loc)
		got := geoWeekMonday(dt, c.loc)
		if got.Format("2006-01-02") != c.want {
			t.Errorf("geoWeekMonday(%s, loc) = %s, want %s", c.date, got.Format("2006-01-02"), c.want)
		}
		if got.Location() != c.loc {
			t.Errorf("周标签应落在站点时区，got %s", got.Location())
		}
	}
}

// TestGeoVisibilityMissingTables 锁定：表不存在时看板返回零值结构而非 panic。
func TestGeoVisibilityMissingTables(t *testing.T) {
	db := newGeoMonitorTempDB(t)
	w := &Website{DB: db, GeoMonitor: config.DefaultGeoMonitorConfig()}
	overview, err := w.GetGeoVisibilityOverview(GeoOverviewFilter{})
	if err != nil {
		t.Fatalf("空库看板不应报错：%v", err)
	}
	if overview.LatestAudit != nil {
		t.Errorf("无审计表时 latest_audit 应为 nil，got %+v", overview.LatestAudit)
	}
	if len(overview.ByPlatform) == 0 {
		t.Error("启用平台零值行应补齐")
	}
	if len(overview.ByIntent) != len(GeoMonitorIntentTypes) {
		t.Errorf("by_intent 零值行应补齐 10 行，got %d", len(overview.ByIntent))
	}
}
