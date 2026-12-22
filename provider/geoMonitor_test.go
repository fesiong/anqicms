package provider

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/geomonitor"
	"kandaoni.com/anqicms/request"
)

// newGeoTestSite 装配带 GEO 表的测试站点：复用 newZeroValueTestSite（无本地库会 Skip），
// 确保新表已迁移，并在测试后恢复 geo_monitor 配置原值（DB 行 + 进程内副本）。
func newGeoTestSite(t *testing.T) *Website {
	t.Helper()
	w := newZeroValueTestSite(t)
	if err := w.DB.AutoMigrate(
		&model.GeoQuestion{}, &model.GeoAnswerSample{}, &model.GeoCitation{},
		&model.GeoSourceAsset{}, &model.GeoSourceQuestion{},
	); err != nil {
		t.Fatalf("AutoMigrate GEO 表失败：%v", err)
	}
	orig := w.GetGeoMonitorSetting()
	t.Cleanup(func() {
		restored := cloneGeoMonitorConfig(orig)
		w.GeoMonitor = restored
		if canonical := GetWebsite(w.Id); canonical != nil {
			canonical.GeoMonitor = cloneGeoMonitorConfig(orig)
		}
		buf, _ := json.Marshal(orig)
		_ = w.DB.Save(&model.Setting{Key: GeoMonitorSettingKey, Value: string(buf)}).Error
	})
	return w
}

// geoFields 按请求出现的键构造 fields 集合（未列出的键视为未传，走部分更新保留原值）。
func geoFields(entries map[string]any) map[string]json.RawMessage {
	m := map[string]json.RawMessage{}
	for k, v := range entries {
		b, _ := json.Marshal(v)
		m[k] = b
	}
	return m
}

// seedGeoQuestion 写入一条测试问题并登记清理。
func seedGeoQuestion(t *testing.T, w *Website, question, intent, locale string) *model.GeoQuestion {
	t.Helper()
	req := &request.GeoQuestionSave{
		Question:    question,
		IntentType:  intent,
		FunnelStage: "awareness",
		Locale:      locale,
		Priority:    2,
		Status:      1,
	}
	fields := geoFields(map[string]any{
		"question": question, "intent_type": intent, "funnel_stage": "awareness",
		"locale": locale, "priority": 2, "status": 1,
	})
	row, err := w.SaveGeoQuestion(req, fields, 0)
	if err != nil {
		t.Fatalf("seedGeoQuestion 失败：%v", err)
	}
	var q model.GeoQuestion
	if err := w.DB.First(&q, row.Id).Error; err != nil {
		t.Fatalf("读取种子问题失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Delete(&model.GeoQuestion{}, q.Id).Error
	})
	return &q
}

// seedGeoSample 写入一条有效已确认样本并登记清理。
func seedGeoSample(t *testing.T, w *Website, q *model.GeoQuestion, platform string) *model.GeoAnswerSample {
	t.Helper()
	s := &model.GeoAnswerSample{
		QuestionId:     q.Id,
		QuestionText:   q.Question,
		Platform:       platform,
		Status:         1,
		AnalysisStatus: 1,
		SampledAt:      time.Now().Unix(),
	}
	if err := w.DB.Create(s).Error; err != nil {
		t.Fatalf("seedGeoSample 失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Delete(&model.GeoAnswerSample{}, s.Id).Error
	})
	return s
}

// seedGeoCitation 写入一条引用并登记清理。
func seedGeoCitation(t *testing.T, w *Website, sampleId uint, rawURL string) *model.GeoCitation {
	t.Helper()
	norm, hash, host, err := geomonitor.NormalizeURL(rawURL)
	if err != nil {
		t.Fatalf("seedGeoCitation URL 非法：%v", err)
	}
	c := &model.GeoCitation{
		SampleId: sampleId,
		Url:      norm,
		UrlHash:  hash,
		Domain:   host,
		IsOwn:    0,
	}
	if err := w.DB.Create(c).Error; err != nil {
		t.Fatalf("seedGeoCitation 失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Delete(&model.GeoCitation{}, c.Id).Error
	})
	return c
}

func reloadGeoCitation(t *testing.T, w *Website, id uint) *model.GeoCitation {
	t.Helper()
	var c model.GeoCitation
	if err := w.DB.First(&c, id).Error; err != nil {
		t.Fatalf("引用 #%d 不存在：%v", id, err)
	}
	return &c
}

// TestGeoMonitorSettingPartialUpdate 锁定部分更新语义：未传字段保留默认 / 原值，不被零值覆盖。
func TestGeoMonitorSettingPartialUpdate(t *testing.T) {
	w := newGeoTestSite(t)

	saved, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{Open: true},
		geoFields(map[string]any{"open": true}),
	)
	if err != nil {
		t.Fatalf("保存监测配置失败：%v", err)
	}
	if !saved.Open {
		t.Errorf("open 应保存为 true")
	}
	// 未传的默认值必须保留：默认平台、默认 locale、min_sample_n=3。
	if saved.MinSampleN != 3 {
		t.Errorf("未传 min_sample_n 应保留默认 3，实际 %d", saved.MinSampleN)
	}
	if saved.DefaultLocale != "zh-CN" {
		t.Errorf("未传 default_locale 应保留默认 zh-CN，实际 %q", saved.DefaultLocale)
	}
	if len(saved.Platforms) == 0 {
		t.Errorf("未传 platforms 应保留默认种子平台")
	}
}

// TestGeoMonitorSettingValidation 锁定配置校验：min_sample_n 范围、platform key 正则 / 唯一、
// 已引用 key 删除保护、停用保留。反向对照：去掉 key 删除保护 → 本测试在「引用 key 删除」断言变红。
func TestGeoMonitorSettingValidation(t *testing.T) {
	w := newGeoTestSite(t)

	// min_sample_n 越界（0 / 101）均应报错。
	if _, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{MinSampleN: 0},
		geoFields(map[string]any{"min_sample_n": 0}),
	); err == nil {
		t.Errorf("min_sample_n=0 应报错")
	}
	if _, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{MinSampleN: 101},
		geoFields(map[string]any{"min_sample_n": 101}),
	); err == nil {
		t.Errorf("min_sample_n=101 应报错")
	}

	// platform key 非法字符。
	badPlatforms := []config.GeoMonitorPlatform{{Key: "Bad Key!", Label: "X", Enabled: true}}
	if _, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{Platforms: badPlatforms},
		geoFields(map[string]any{"platforms": badPlatforms}),
	); err == nil {
		t.Errorf("非法 platform key 应报错")
	}

	// platform key 配置内重复。
	dupPlatforms := []config.GeoMonitorPlatform{
		{Key: "a", Label: "A", Enabled: true},
		{Key: "a", Label: "B", Enabled: true},
	}
	if _, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{Platforms: dupPlatforms},
		geoFields(map[string]any{"platforms": dupPlatforms}),
	); err == nil {
		t.Errorf("重复 platform key 应报错")
	}

	// 已被样本引用的 key 不可物理删除（只能停用）。
	q := seedGeoQuestion(t, w, "平台引用保护校验问题", "brand", "zh-CN")
	seedGeoSample(t, w, q, "doubao")
	keepPlatforms := []config.GeoMonitorPlatform{
		{Key: "deepseek", Label: "DeepSeek", Enabled: true},
	}
	_, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{Platforms: keepPlatforms},
		geoFields(map[string]any{"platforms": keepPlatforms}),
	)
	if err == nil {
		t.Errorf("已被样本引用的 doubao 删除应报错")
	} else if !strings.Contains(err.Error(), "doubao") {
		t.Errorf("错误应列出被引用 key doubao，实际：%v", err)
	}

	// 停用保留：doubao 留在列表但 enabled=false，保存成功且历史平台不被删。
	disablePlatforms := []config.GeoMonitorPlatform{
		{Key: "doubao", Label: "豆包", Enabled: false},
		{Key: "deepseek", Label: "DeepSeek", Enabled: true},
	}
	saved, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{Platforms: disablePlatforms},
		geoFields(map[string]any{"platforms": disablePlatforms}),
	)
	if err != nil {
		t.Fatalf("停用平台应保存成功：%v", err)
	}
	var doubao *config.GeoMonitorPlatform
	for i := range saved.Platforms {
		if saved.Platforms[i].Key == "doubao" {
			doubao = &saved.Platforms[i]
		}
	}
	if doubao == nil {
		t.Errorf("停用平台 doubao 应保留在列表中")
	} else if doubao.Enabled {
		t.Errorf("doubao 应为停用状态 enabled=false")
	}
}

// TestGeoMonitorSettingPropagatesToCanonicalCopy 锁定：保存成功后进程内规范站点副本与当前副本
// 都立即读到新值（不必重启）。反向对照：保存只改请求副本、不同步规范实例 → 规范实例断言变红。
func TestGeoMonitorSettingPropagatesToCanonicalCopy(t *testing.T) {
	w := newGeoTestSite(t)

	saved, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{Open: true, MinSampleN: 5},
		geoFields(map[string]any{"open": true, "min_sample_n": 5}),
	)
	if err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	if saved.MinSampleN != 5 {
		t.Errorf("保存返回 min_sample_n 应为 5，实际 %d", saved.MinSampleN)
	}
	if w.GeoMonitor == nil || w.GeoMonitor.MinSampleN != 5 {
		t.Errorf("当前副本应立即读到 min_sample_n=5，实际 %v", w.GeoMonitor)
	}
	canonical := GetWebsite(w.Id)
	if canonical == nil || canonical.GeoMonitor == nil {
		t.Fatal("规范站点实例缺失")
	}
	if canonical.GeoMonitor.MinSampleN != 5 {
		t.Errorf("保存后规范实例应立即读到 min_sample_n=5，实际 %d", canonical.GeoMonitor.MinSampleN)
	}
}

// TestGeoMonitorIsOwnRecalc 锁定：修改 owned_domains 后在同一事务内集合 UPDATE 重算
// geo_citations.is_own；精确 host 匹配，禁止字符串包含 / 后缀通配。
// 反向对照：is_own 改成后缀 / 包含匹配 → evil-example.com 误判断言变红。
func TestGeoMonitorIsOwnRecalc(t *testing.T) {
	w := newGeoTestSite(t)
	q := seedGeoQuestion(t, w, "自有域名引用判定问题", "brand", "zh-CN")
	s := seedGeoSample(t, w, q, "doubao")
	ownC := seedGeoCitation(t, w, s.Id, "https://example.com/page")
	evilC := seedGeoCitation(t, w, s.Id, "https://evil-example.com/page")

	// 初始无自有域名：两条引用均为非自有。
	if got := reloadGeoCitation(t, w, ownC.Id); got.IsOwn != 0 {
		t.Errorf("初始 example.com 引用应为非自有，实际 is_own=%d", got.IsOwn)
	}

	// 加入 example.com：自有引用置 1，evil-example.com 不得因后缀匹配误判。
	if _, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{OwnedDomains: []string{"example.com"}},
		geoFields(map[string]any{"owned_domains": []string{"example.com"}}),
	); err != nil {
		t.Fatalf("保存自有域名失败：%v", err)
	}
	if got := reloadGeoCitation(t, w, ownC.Id); got.IsOwn != 1 {
		t.Errorf("example.com 引用应判为自有，实际 is_own=%d", got.IsOwn)
	}
	if got := reloadGeoCitation(t, w, evilC.Id); got.IsOwn != 0 {
		t.Errorf("evil-example.com 不应判为自有（禁止后缀匹配），实际 is_own=%d", got.IsOwn)
	}

	// 清空自有域名：重算回 0。
	if _, err := w.SaveGeoMonitorSetting(
		&request.GeoMonitorSettingSave{OwnedDomains: []string{}},
		geoFields(map[string]any{"owned_domains": []string{}}),
	); err != nil {
		t.Fatalf("清空自有域名失败：%v", err)
	}
	if got := reloadGeoCitation(t, w, ownC.Id); got.IsOwn != 0 {
		t.Errorf("清空后 example.com 引用应回到非自有，实际 is_own=%d", got.IsOwn)
	}
}
