package provider

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/geomonitor"
	"kandaoni.com/anqicms/request"
)

// geoTestSite 装配测试站点：确保 GEO 相关表存在，默认监测配置就位。
// 无库时由 newZeroValueTestSite 自动 Skip。
func geoTestSite(t *testing.T) *Website {
	t.Helper()
	w := newZeroValueTestSite(t)
	if err := w.DB.AutoMigrate(
		&model.GeoQuestion{}, &model.GeoAnswerSample{}, &model.GeoCitation{},
		&model.GeoSourceAsset{}, &model.GeoSourceQuestion{}, &model.Attachment{},
	); err != nil {
		t.Skipf("AutoMigrate 失败：%v", err)
	}
	orig := w.GeoMonitor
	w.GeoMonitor = config.DefaultGeoMonitorConfig()
	t.Cleanup(func() { w.GeoMonitor = orig })
	return w
}

// geoSaveFields 把请求结构体序列化为部分更新字段集合；nil 指针与值类型零值
// （null / 0 / ""）不出现在 fields 中，显式空数组 [] 保留以表达“清空”。
func geoSaveFields(req any) map[string]json.RawMessage {
	b, _ := json.Marshal(req)
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	for k, v := range m {
		switch string(v) {
		case "null", "0", `""`:
			delete(m, k)
		}
	}
	return m
}

// geoCreateTestQuestion 在问题库插入一条测试问题，返回记录；注册清理。
func geoCreateTestQuestion(t *testing.T, w *Website, text string) model.GeoQuestion {
	t.Helper()
	q := model.GeoQuestion{
		Question:     text,
		QuestionHash: geomonitor.QuestionHash(text),
		IntentType:   "other",
		FunnelStage:  "awareness",
		Locale:       "zh-CN",
		Status:       1,
	}
	if err := w.DB.Create(&q).Error; err != nil {
		t.Fatalf("创建问题失败：%v", err)
	}
	t.Cleanup(func() {
		var sampleIds []uint
		w.DB.Model(&model.GeoAnswerSample{}).Where("question_id = ?", q.Id).Pluck("id", &sampleIds)
		if len(sampleIds) > 0 {
			w.DB.Unscoped().Delete(&model.GeoCitation{}, "sample_id IN (?)", sampleIds)
		}
		w.DB.Unscoped().Delete(&model.GeoAnswerSample{}, "question_id = ?", q.Id)
		w.DB.Unscoped().Delete(&model.GeoQuestion{}, "id = ?", q.Id)
	})
	return q
}

func geoBaseSampleReq(q model.GeoQuestion) request.GeoAnswerSampleSave {
	return request.GeoAnswerSampleSave{
		QuestionId: q.Id,
		Platform:   "doubao",
		AnswerText: "这是一条测试答案样本。",
	}
}

// TestGeoSampleConfirmThreeStates 覆盖 confirm 三态：
// 省略→新建待确认/编辑保持；true→已确认；false→退回待确认。
func TestGeoAnswerSampleConfirmThreeStates(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("确认三态问题-%d", time.Now().UnixNano()))

	// ① 新建省略 confirm → analysis_status=0。
	req := geoBaseSampleReq(q)
	saved, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("新建样本失败：%v", err)
	}
	if saved.AnalysisStatus != 0 {
		t.Fatalf("新建省略 confirm 应为待确认，实际 %d", saved.AnalysisStatus)
	}

	// ② 编辑省略 confirm → 保持原值（0）。
	edit := request.GeoAnswerSampleSave{Id: saved.Id}
	saved, err = w.SaveGeoAnswerSample(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("编辑样本失败：%v", err)
	}
	if saved.AnalysisStatus != 0 {
		t.Fatalf("编辑省略 confirm 应保持待确认，实际 %d", saved.AnalysisStatus)
	}

	// ③ confirm=true → 1。
	confirmed := true
	edit = request.GeoAnswerSampleSave{Id: saved.Id, Confirm: &confirmed}
	saved, err = w.SaveGeoAnswerSample(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("确认样本失败：%v", err)
	}
	if saved.AnalysisStatus != 1 {
		t.Fatalf("confirm=true 应为已确认，实际 %d", saved.AnalysisStatus)
	}

	// ④ confirm=false → 0。
	decline := false
	edit = request.GeoAnswerSampleSave{Id: saved.Id, Confirm: &decline}
	saved, err = w.SaveGeoAnswerSample(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("退回样本失败：%v", err)
	}
	if saved.AnalysisStatus != 0 {
		t.Fatalf("confirm=false 应退回待确认，实际 %d", saved.AnalysisStatus)
	}
}

// TestGeoSampleLevelBrandConsistency 覆盖推荐层级 ↔ 品牌提及分段一致性：
// 待确认组合 9+2 必须允许；0/1 与提及冲突必须拒绝。
func TestGeoAnswerSampleLevelBrandConsistency(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("层级一致性问题-%d", time.Now().UnixNano()))

	cases := []struct {
		name    string
		level   int
		brand   int
		wantErr bool
	}{
		{"待确认 9+2 允许", 9, 2, false},
		{"层级 0 搭配提及 0 允许", 0, 0, false},
		{"层级 1 搭配提及 1 允许", 1, 1, false},
		{"层级 0 搭配提及 1 拒绝", 0, 1, true},
		{"层级 1 搭配提及 0 拒绝", 1, 0, true},
		{"层级 9 搭配提及 1 拒绝", 9, 1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lvl := tc.level
			brand := tc.brand
			req := request.GeoAnswerSampleSave{
				QuestionId:          q.Id,
				Platform:            "doubao",
				AnswerText:          "答案",
				RecommendationLevel: &lvl,
				BrandMentioned:      &brand,
			}
			_, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1)
			if tc.wantErr && err == nil {
				t.Fatalf("期望校验错误，实际保存成功")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("期望保存成功，实际错误：%v", err)
			}
		})
	}
}

// TestGeoSampleCitationsPartialUpdate 覆盖引用部分更新：省略保持原值，显式 [] 清空并全量替换。
func TestGeoAnswerSampleCitationsPartialUpdate(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("引用部分更新问题-%d", time.Now().UnixNano()))

	req := geoBaseSampleReq(q)
	req.Citations = []request.GeoCitationInput{
		{Url: "https://a.com/1", Title: "A"},
		{Url: "https://b.com/2", Title: "B"},
	}
	saved, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("新建样本失败：%v", err)
	}
	if len(saved.Citations) != 2 {
		t.Fatalf("新建应有 2 条引用，实际 %d", len(saved.Citations))
	}

	// 省略 citations → 保持 2 条。
	edit := request.GeoAnswerSampleSave{Id: saved.Id}
	saved, err = w.SaveGeoAnswerSample(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("编辑样本失败：%v", err)
	}
	if len(saved.Citations) != 2 {
		t.Fatalf("省略 citations 应保持 2 条，实际 %d", len(saved.Citations))
	}

	// 显式 [] → 清空。
	edit = request.GeoAnswerSampleSave{Id: saved.Id, Citations: []request.GeoCitationInput{}}
	saved, err = w.SaveGeoAnswerSample(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("清空引用失败：%v", err)
	}
	if len(saved.Citations) != 0 {
		t.Fatalf("显式 [] 应清空引用，实际 %d", len(saved.Citations))
	}

	// 全量替换为 1 条。
	edit = request.GeoAnswerSampleSave{Id: saved.Id, Citations: []request.GeoCitationInput{
		{Url: "https://c.com/3"},
	}}
	saved, err = w.SaveGeoAnswerSample(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("替换引用失败：%v", err)
	}
	if len(saved.Citations) != 1 || saved.Citations[0].Domain != "c.com" {
		t.Fatalf("替换后应为 c.com 一条，实际 %+v", saved.Citations)
	}
}

// TestGeoSampleExternalKeyCaseSensitive 覆盖 external_key：trim 后大小写敏感，
// 同值重复返回 GeoDuplicateError；不同大小写不算重复。
func TestGeoAnswerSampleExternalKeyCaseSensitive(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("幂等键问题-%d", time.Now().UnixNano()))

	req := geoBaseSampleReq(q)
	req.ExternalKey = "  KeyABC  "
	saved, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("新建样本失败：%v", err)
	}

	// 同值（含首尾空格）→ 唯一冲突。
	dup := geoBaseSampleReq(q)
	dup.ExternalKey = "KeyABC"
	_, err = w.SaveGeoAnswerSample(&dup, geoSaveFields(&dup), 1)
	var dupErr *GeoDuplicateError
	if err == nil {
		t.Fatalf("重复 external_key 应返回冲突错误")
	}
	if !asGeoDuplicate(err, &dupErr) {
		t.Fatalf("错误类型应为 GeoDuplicateError，实际 %T: %v", err, err)
	}
	if dupErr.DuplicateId != saved.Id {
		t.Fatalf("冲突应返回已有记录 %d，实际 %d", saved.Id, dupErr.DuplicateId)
	}

	// 不同大小写 → 不视为重复，允许保存。
	other := geoBaseSampleReq(q)
	other.ExternalKey = "keyabc"
	if _, err := w.SaveGeoAnswerSample(&other, geoSaveFields(&other), 1); err != nil {
		t.Fatalf("不同大小写应允许保存：%v", err)
	}
}

// TestGeoSampleDisabledPlatformRejected 覆盖停用平台校验：新建不得使用 enabled=false 平台。
func TestGeoAnswerSampleDisabledPlatformRejected(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("停用平台问题-%d", time.Now().UnixNano()))

	for i := range w.GeoMonitor.Platforms {
		if w.GeoMonitor.Platforms[i].Key == "doubao" {
			w.GeoMonitor.Platforms[i].Enabled = false
		}
	}

	req := geoBaseSampleReq(q)
	_, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1)
	if err == nil {
		t.Fatalf("停用平台应被拒绝")
	}
	if !strings.Contains(err.Error(), "停用") {
		t.Fatalf("错误应定位到平台停用，实际 %v", err)
	}
}

// TestGeoSampleScreenshotValidation 覆盖截图附件白名单校验：
// 非图片 / SVG / 远程 / 超 5MB / 超 5 张均被拒绝。
func TestGeoAnswerSampleScreenshotValidation(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("截图校验问题-%d", time.Now().UnixNano()))

	newAtt := func(t *testing.T, fileName, location string, size int64, isImage, isRemote int) model.Attachment {
		att := model.Attachment{
			FileName:     fileName,
			FileLocation: location,
			FileSize:     size,
			FileMd5:      strings.Repeat("a", 13) + fmt.Sprintf("%019d", time.Now().UnixNano()),
			IsImage:      isImage,
			IsRemote:     isRemote,
		}
		if err := w.DB.Create(&att).Error; err != nil {
			t.Fatalf("创建附件失败：%v", err)
		}
		t.Cleanup(func() { w.DB.Unscoped().Delete(&model.Attachment{}, "id = ?", att.Id) })
		return att
	}

	// ① 合法图片 → 保存成功。
	good := newAtt(t, "ok.png", "uploads/ok.png", 1024, 1, 0)
	req := geoBaseSampleReq(q)
	req.ScreenshotIds = []uint{good.Id}
	saved, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("合法截图应保存成功：%v", err)
	}
	if len(saved.Screenshots) != 1 {
		t.Fatalf("详情应有 1 张截图，实际 %d", len(saved.Screenshots))
	}

	// ② SVG → 拒绝。
	svg := newAtt(t, "icon.svg", "uploads/icon.svg", 1024, 1, 0)
	bad := geoBaseSampleReq(q)
	bad.ScreenshotIds = []uint{svg.Id}
	if _, err := w.SaveGeoAnswerSample(&bad, geoSaveFields(&bad), 1); err == nil {
		t.Fatalf("SVG 附件应被拒绝")
	}

	// ③ 远程附件 → 拒绝。
	remote := newAtt(t, "remote.png", "https://cdn.example.com/r.png", 1024, 1, 1)
	bad = geoBaseSampleReq(q)
	bad.ScreenshotIds = []uint{remote.Id}
	if _, err := w.SaveGeoAnswerSample(&bad, geoSaveFields(&bad), 1); err == nil {
		t.Fatalf("远程附件应被拒绝")
	}

	// ④ 非图片 → 拒绝。
	nonImage := newAtt(t, "video.mp4", "uploads/video.mp4", 1024, 0, 0)
	bad = geoBaseSampleReq(q)
	bad.ScreenshotIds = []uint{nonImage.Id}
	if _, err := w.SaveGeoAnswerSample(&bad, geoSaveFields(&bad), 1); err == nil {
		t.Fatalf("非图片附件应被拒绝")
	}

	// ⑤ 超 5MB → 拒绝。
	big := newAtt(t, "big.png", "uploads/big.png", 6<<20, 1, 0)
	bad = geoBaseSampleReq(q)
	bad.ScreenshotIds = []uint{big.Id}
	if _, err := w.SaveGeoAnswerSample(&bad, geoSaveFields(&bad), 1); err == nil {
		t.Fatalf("超 5MB 附件应被拒绝")
	}

	// ⑥ 超 5 张 → 拒绝。
	var six []uint
	for i := 0; i < 6; i++ {
		a := newAtt(t, fmt.Sprintf("n%d.png", i), fmt.Sprintf("uploads/n%d.png", i), 1024, 1, 0)
		six = append(six, a.Id)
	}
	bad = geoBaseSampleReq(q)
	bad.ScreenshotIds = six
	if _, err := w.SaveGeoAnswerSample(&bad, geoSaveFields(&bad), 1); err == nil {
		t.Fatalf("超 5 张截图应被拒绝")
	}
}

// TestGeoSampleCitationDedupAndOwnMatch 覆盖引用去重与 is_own 精确匹配：
// 重复 URL 只留一条；自有域名精确匹配，evil-example.com / example.com.evil.com 不算自有。
func TestGeoAnswerSampleCitationDedupAndOwnMatch(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("引用归属问题-%d", time.Now().UnixNano()))
	w.GeoMonitor.OwnedDomains = []string{"own-example.com"}

	req := geoBaseSampleReq(q)
	req.Citations = []request.GeoCitationInput{
		{Url: "https://own-example.com/a"},
		{Url: "https://own-example.com/a"}, // 重复
		{Url: "https://evil-example.com"},
		{Url: "https://example.com.evil.com"},
	}
	saved, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("保存样本失败：%v", err)
	}
	if len(saved.Citations) != 3 {
		t.Fatalf("去重后应为 3 条引用，实际 %d", len(saved.Citations))
	}

	ownByDomain := map[string]bool{}
	for _, c := range saved.Citations {
		ownByDomain[c.Domain] = c.IsOwn
	}
	if !ownByDomain["own-example.com"] {
		t.Fatalf("own-example.com 应判为自有引用")
	}
	if ownByDomain["evil-example.com"] {
		t.Fatalf("evil-example.com 不应判为自有（后缀匹配误判）")
	}
	if ownByDomain["example.com.evil.com"] {
		t.Fatalf("example.com.evil.com 不应判为自有（后缀匹配误判）")
	}
}

// TestGeoSampleListFilterAndAggregation 覆盖列表筛选与信源聚合口径：
// 同一回答多次引用同一信源只计 1；待确认样本不计入 cited_sample_count。
func TestGeoAnswerSampleListFilterAndAggregation(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("列表聚合问题-%d", time.Now().UnixNano()))

	// 信源 X：https://news.example.com/x。
	sourceReq := request.GeoSourceSave{
		Title: "新闻信源",
		Url:   "https://news.example.com/x",
	}
	source, err := w.SaveGeoSourceAsset(&sourceReq, geoSaveFields(&sourceReq), 1)
	if err != nil {
		t.Fatalf("保存信源失败：%v", err)
	}
	t.Cleanup(func() {
		if source == nil {
			return
		}
		w.DB.Unscoped().Delete(&model.GeoSourceQuestion{}, "source_id = ?", source.Id)
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id = ?", source.Id)
	})

	// 样本 A：已确认，引用 X（输入两次，验证去重计数）。
	now := time.Now().Unix()
	aReq := request.GeoAnswerSampleSave{
		QuestionId: q.Id,
		Platform:   "doubao",
		AnswerText: "已确认答案",
		Citations: []request.GeoCitationInput{
			{Url: "https://news.example.com/x"},
			{Url: "https://news.example.com/x"},
		},
	}
	confirmed := true
	aReq.Confirm = &confirmed
	savedA, err := w.SaveGeoAnswerSample(&aReq, geoSaveFields(&aReq), 1)
	if err != nil {
		t.Fatalf("保存样本 A 失败：%v", err)
	}

	// 样本 B：待确认，引用 X（不计入有效样本聚合）。
	bReq := geoBaseSampleReq(q)
	bReq.Citations = []request.GeoCitationInput{{Url: "https://news.example.com/x"}}
	savedB, err := w.SaveGeoAnswerSample(&bReq, geoSaveFields(&bReq), 1)
	if err != nil {
		t.Fatalf("保存样本 B 失败：%v", err)
	}

	// 信源聚合：cited_sample_count=1（A），cited_question_count=1，last_cited_at=A.sampled_at。
	sources, _, err := w.GetGeoSourceAssetList(GeoSourceListFilter{Cited: ptrInt(1)})
	if err != nil {
		t.Fatalf("信源列表失败：%v", err)
	}
	if len(sources) != 1 || sources[0].Id != source.Id {
		t.Fatalf("cited=1 应只返回信源 X，实际 %+v", sources)
	}
	if sources[0].CitedSampleCount != 1 {
		t.Fatalf("cited_sample_count 应为 1（同回答重复引用去重），实际 %d", sources[0].CitedSampleCount)
	}
	if sources[0].CitedQuestionCount != 1 {
		t.Fatalf("cited_question_count 应为 1，实际 %d", sources[0].CitedQuestionCount)
	}
	if sources[0].LastCitedAt != savedA.SampledAt {
		t.Fatalf("last_cited_at 应为 A 的采样时间，实际 %d", sources[0].LastCitedAt)
	}

	// cited=0 不应返回 X（X 已被有效样本引用）。
	unCited, _, err := w.GetGeoSourceAssetList(GeoSourceListFilter{Cited: ptrInt(0)})
	if err != nil {
		t.Fatalf("信源列表失败：%v", err)
	}
	for _, s := range unCited {
		if s.Id == source.Id {
			t.Fatalf("cited=0 不应返回已被引用的信源 X")
		}
	}

	// 样本列表：analysis_status=1 只返回 A；=0 只返回 B。
	valid, total, err := w.GetGeoAnswerSampleList(GeoAnswerSampleListFilter{AnalysisStatus: ptrInt(1)})
	if err != nil {
		t.Fatalf("样本列表失败：%v", err)
	}
	if total != 1 || valid[0].Id != savedA.Id {
		t.Fatalf("已确认样本应只有 A，实际 total=%d list=%+v", total, valid)
	}
	pending, total, err := w.GetGeoAnswerSampleList(GeoAnswerSampleListFilter{AnalysisStatus: ptrInt(0)})
	if err != nil {
		t.Fatalf("样本列表失败：%v", err)
	}
	if total != 1 || pending[0].Id != savedB.Id {
		t.Fatalf("待确认样本应只有 B，实际 total=%d list=%+v", total, pending)
	}

	// 占位避免 now 未使用告警（时间断言通过 sampled_at 比对完成）。
	_ = now
}

// TestGeoSourceQuestionIdsPartialUpdate 覆盖信源关联问题部分更新：省略保持、[] 清空、全量替换。
func TestGeoSourceQuestionIdsPartialUpdate(t *testing.T) {
	w := geoTestSite(t)
	q1 := geoCreateTestQuestion(t, w, fmt.Sprintf("信源关联问题1-%d", time.Now().UnixNano()))
	q2 := geoCreateTestQuestion(t, w, fmt.Sprintf("信源关联问题2-%d", time.Now().UnixNano()))

	req := request.GeoSourceSave{
		Title:       "部分更新信源",
		Url:         "https://rel.example.com/1",
		QuestionIds: []uint{q1.Id},
	}
	source, err := w.SaveGeoSourceAsset(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("保存信源失败：%v", err)
	}
	t.Cleanup(func() {
		if source == nil {
			return
		}
		w.DB.Unscoped().Delete(&model.GeoSourceQuestion{}, "source_id = ?", source.Id)
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id = ?", source.Id)
	})

	// 省略 question_ids → 保持 [q1]。
	edit := request.GeoSourceSave{Id: source.Id}
	source, err = w.SaveGeoSourceAsset(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("编辑信源失败：%v", err)
	}
	if len(source.QuestionIds) != 1 || source.QuestionIds[0] != q1.Id {
		t.Fatalf("省略 question_ids 应保持 [q1]，实际 %+v", source.QuestionIds)
	}

	// 全量替换为 [q2]。
	edit = request.GeoSourceSave{Id: source.Id, QuestionIds: []uint{q2.Id}}
	source, err = w.SaveGeoSourceAsset(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("替换关联失败：%v", err)
	}
	if len(source.QuestionIds) != 1 || source.QuestionIds[0] != q2.Id {
		t.Fatalf("替换后应为 [q2]，实际 %+v", source.QuestionIds)
	}

	// 显式 [] → 清空。
	edit = request.GeoSourceSave{Id: source.Id, QuestionIds: []uint{}}
	source, err = w.SaveGeoSourceAsset(&edit, geoSaveFields(&edit), 1)
	if err != nil {
		t.Fatalf("清空关联失败：%v", err)
	}
	if len(source.QuestionIds) != 0 {
		t.Fatalf("显式 [] 应清空关联，实际 %+v", source.QuestionIds)
	}
}

// TestGeoSourceDueFilter 覆盖到期复查筛选：next_review_at 过去 → due=1；未来 → due=0。
func TestGeoSourceDueFilter(t *testing.T) {
	w := geoTestSite(t)

	past := time.Now().Add(-time.Hour).Unix()
	future := time.Now().Add(time.Hour).Unix()

	pastReq := request.GeoSourceSave{Title: "到期信源", Url: "https://due.example.com/p", NextReviewAt: past}
	pastSource, err := w.SaveGeoSourceAsset(&pastReq, geoSaveFields(&pastReq), 1)
	if err != nil {
		t.Fatalf("保存信源失败：%v", err)
	}
	futureReq := request.GeoSourceSave{Title: "未到期信源", Url: "https://due.example.com/f", NextReviewAt: future}
	futureSource, err := w.SaveGeoSourceAsset(&futureReq, geoSaveFields(&futureReq), 1)
	if err != nil {
		t.Fatalf("保存信源失败：%v", err)
	}
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id IN (?)", []uint{pastSource.Id, futureSource.Id})
	})

	due, _, err := w.GetGeoSourceAssetList(GeoSourceListFilter{Due: ptrInt(1)})
	if err != nil {
		t.Fatalf("信源列表失败：%v", err)
	}
	if len(due) != 1 || due[0].Id != pastSource.Id {
		t.Fatalf("due=1 应只返回到期信源，实际 %+v", due)
	}

	notDue, _, err := w.GetGeoSourceAssetList(GeoSourceListFilter{Due: ptrInt(0)})
	if err != nil {
		t.Fatalf("信源列表失败：%v", err)
	}
	for _, s := range notDue {
		if s.Id == pastSource.Id {
			t.Fatalf("未到期筛选不应返回已到期信源")
		}
	}
}

// TestGeoSampleCSVImport 覆盖 CSV 导入：带引号/换行答案正确解析；行级错误带物理行号；
// 批内 external_key 重复计入 duplicate。
func TestGeoAnswerSampleCSVImport(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("CSV导入问题-%d", time.Now().UnixNano()))

	csvBody := strings.Join([]string{
		"question_id,question_text,platform,model_name,search_mode,locale,region,sampled_at,answer_text,citations_json,citation_observable,brand_mentioned,recommendation_level,sentiment,accuracy_status,competitors,external_key,notes",
		fmt.Sprintf(`%d,,doubao,model-x,unknown,zh-CN,,%d,"第一行答案
第二行答案",[],false,2,9,9,0,,"csv-key-1",备注`, q.Id, time.Now().Unix()),
		fmt.Sprintf(`%d,,badplatform,,,,,,,,,,,,,,,,,`, q.Id),                                                                 // 第 3 行：未知平台
		fmt.Sprintf(`%d,,doubao,model-y,unknown,zh-CN,,%d,"另一行答案",[],false,2,9,9,0,,"csv-key-1",备注`, q.Id, time.Now().Unix()), // 第 4 行：批内重复 external_key
	}, "\n")

	result, err := w.ImportGeoAnswerSamples(strings.NewReader(csvBody))
	if err != nil {
		t.Fatalf("导入失败：%v", err)
	}
	if result.Created != 1 {
		t.Fatalf("应创建 1 条，实际 created=%d", result.Created)
	}
	if result.Duplicate != 1 {
		t.Fatalf("应重复 1 条，实际 duplicate=%d", result.Duplicate)
	}
	if result.Invalid != 1 {
		t.Fatalf("应无效 1 条，实际 invalid=%d", result.Invalid)
	}
	if len(result.Errors) != 1 {
		t.Fatalf("错误列表应为 1 条，实际 %d", len(result.Errors))
	}
	if result.Errors[0].Row != 3 {
		t.Fatalf("错误行号应为 3，实际 %d", result.Errors[0].Row)
	}
	if !strings.Contains(result.Errors[0].Message, "平台") {
		t.Fatalf("错误应定位到平台，实际 %s", result.Errors[0].Message)
	}

	// 入库答案保留换行。
	var sample model.GeoAnswerSample
	if err := w.DB.Where("external_key_hash IS NOT NULL").First(&sample).Error; err != nil {
		t.Fatalf("查询导入样本失败：%v", err)
	}
	if !strings.Contains(sample.AnswerText, "第二行答案") {
		t.Fatalf("换行答案未正确入库：%q", sample.AnswerText)
	}
	if sample.SampleMode != "csv" || sample.AnalysisStatus != 0 || sample.Status != 1 {
		t.Fatalf("导入样本状态应为 csv/待确认/有效，实际 mode=%s analysis=%d status=%d",
			sample.SampleMode, sample.AnalysisStatus, sample.Status)
	}
}

// TestGeoSampleExportMeta 覆盖导出元数据回调：按筛选统计总数，小数据集 truncated=false。
func TestGeoAnswerSampleExportMeta(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("导出元数据问题-%d", time.Now().UnixNano()))
	req := geoBaseSampleReq(q)
	if _, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1); err != nil {
		t.Fatalf("保存样本失败：%v", err)
	}

	var metaTotal int64
	var metaTruncated bool
	err := w.ExportGeoAnswerSamplesCSV(&strings.Builder{}, GeoAnswerSampleListFilter{}, func(total int64, truncated bool) {
		metaTotal = total
		metaTruncated = truncated
	})
	if err != nil {
		t.Fatalf("导出失败：%v", err)
	}
	if metaTotal < 1 {
		t.Fatalf("导出总数应 >= 1，实际 %d", metaTotal)
	}
	if metaTruncated {
		t.Fatalf("小数据集不应标记截断")
	}
}

// TestGeoAnswerSampleImportSyntaxErrorContinues 锁定单行 CSV 语法错误：记录物理行号后
// 继续解析后续行，不因一行解析失败整文件中止；Total 计入该行，Errors 非空。
// 反向对照：导入改成 ReadAll + 一次性解析 / 语法错误即 return → 后续合法行不入库，
// Created 与错误行号断言变红。
func TestGeoAnswerSampleImportSyntaxErrorContinues(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("语法错误续跑问题-%d", time.Now().UnixNano()))
	ts := time.Now().Unix()

	header := "question_id,question_text,platform,model_name,search_mode,locale,region,sampled_at,answer_text,citations_json,citation_observable,brand_mentioned,recommendation_level,sentiment,accuracy_status,competitors,external_key,notes"
	// 第 2 行：合法；第 3 行：纯文本字段内嵌裸引号（语法错误）；第 4 行：仍应合法入库。
	line2 := fmt.Sprintf(`%d,,doubao,model-x,unknown,zh-CN,,%d,"答案一",[],false,2,9,9,0,,"syn-key-1",备注`, q.Id, ts)
	line3 := fmt.Sprintf(`%d,,doubao,model-x,unknown,zh-CN,,%d,bad"quote,[]`, q.Id, ts)
	line4 := fmt.Sprintf(`%d,,doubao,model-y,unknown,zh-CN,,%d,"答案二",[],false,2,9,9,0,,"syn-key-2",备注`, q.Id, ts)
	body := strings.Join([]string{header, line2, line3, line4}, "\n")

	result, err := w.ImportGeoAnswerSamples(strings.NewReader(body))
	if err != nil {
		t.Fatalf("导入不应因单行语法错误整体失败：%v", err)
	}
	if result.Total != 3 {
		t.Errorf("Total 应计入 3 行（含语法错误行），got %d", result.Total)
	}
	if result.Created != 2 {
		t.Errorf("两条合法行应入库，got created=%d", result.Created)
	}
	if result.Invalid != 1 {
		t.Errorf("语法错误行应计 invalid=1，got invalid=%d", result.Invalid)
	}
	if len(result.Errors) != 1 {
		t.Fatalf("错误列表应为 1 条，got %d", len(result.Errors))
	}
	if result.Errors[0].Row != 3 {
		t.Errorf("语法错误物理行号应为 3，got %d", result.Errors[0].Row)
	}
}

// TestGeoAnswerSampleImportInvalidRowDoesNotOccupyKey 锁定 external_key 登记时机：
// 整行校验未通过的行不得占用本批幂等键；后续同键合法行仍应计入 created 而非 duplicate。
// 反向对照：在校验通过前先登记 inBatchKeys → 合法行被误判重复，Duplicate=1，断言变红。
func TestGeoAnswerSampleImportInvalidRowDoesNotOccupyKey(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("键占用问题-%d", time.Now().UnixNano()))
	ts := time.Now().Unix()

	header := "question_id,question_text,platform,model_name,search_mode,locale,region,sampled_at,answer_text,citations_json,citation_observable,brand_mentioned,recommendation_level,sentiment,accuracy_status,competitors,external_key,notes"
	// 第 2 行：平台非法（校验失败），external_key=K1；第 3 行：同 K1 合法行。
	line2 := fmt.Sprintf(`%d,,badplatform,,,,,,,,,,,,,,,,,K1,备注`, q.Id)
	line3 := fmt.Sprintf(`%d,,doubao,model-x,unknown,zh-CN,,%d,"合法答案",[],false,2,9,9,0,,"K1",备注`, q.Id, ts)
	body := strings.Join([]string{header, line2, line3}, "\n")

	result, err := w.ImportGeoAnswerSamples(strings.NewReader(body))
	if err != nil {
		t.Fatalf("导入失败：%v", err)
	}
	if result.Invalid != 1 {
		t.Errorf("非法行应计 invalid=1，got invalid=%d", result.Invalid)
	}
	if result.Duplicate != 0 {
		t.Errorf("非法行不应占用幂等键，合法行不得重复，got duplicate=%d", result.Duplicate)
	}
	if result.Created != 1 {
		t.Errorf("合法同键行应入库，got created=%d", result.Created)
	}
	if result.Total != result.Created+result.Duplicate+result.Invalid {
		t.Errorf("Total 应等于 created+duplicate+invalid，got total=%d 拆分=%d/%d/%d",
			result.Total, result.Created, result.Duplicate, result.Invalid)
	}
	if len(result.Errors) != 1 || result.Errors[0].Field != "platform" {
		t.Errorf("错误应定位 platform，got %+v", result.Errors)
	}
}

// TestGeoAnswerSampleImportStatsSerialize 锁定导入统计契约：Total 逐行累加、Errors
// 序列化为数组（非 null），空错误列表 JSON 中仍是 []。
// 反向对照：errors 初始化为 nil / Total 只在末尾赋值 → JSON 出现 null，断言变红。
func TestGeoAnswerSampleImportStatsSerialize(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("统计契约问题-%d", time.Now().UnixNano()))
	ts := time.Now().Unix()

	header := "question_id,question_text,platform,model_name,search_mode,locale,region,sampled_at,answer_text,citations_json,citation_observable,brand_mentioned,recommendation_level,sentiment,accuracy_status,competitors,external_key,notes"
	line1 := fmt.Sprintf(`%d,,doubao,model-x,unknown,zh-CN,,%d,"统计答案",[],false,2,9,9,0,,"stat-key-1",备注`, q.Id, ts)
	line2 := fmt.Sprintf(`%d,,doubao,,,,,,,,,,,,,,,,,`, q.Id)
	body := strings.Join([]string{header, line1, line2}, "\n")

	result, err := w.ImportGeoAnswerSamples(strings.NewReader(body))
	if err != nil {
		t.Fatalf("导入失败：%v", err)
	}
	if result.Total != 2 {
		t.Errorf("Total 应为 2，got %d", result.Total)
	}
	if result.Created+result.Duplicate+result.Invalid != result.Total {
		t.Errorf("拆分计数应与 Total 闭合，got %d/%d/%d total=%d",
			result.Created, result.Duplicate, result.Invalid, result.Total)
	}
	if result.Errors == nil {
		t.Fatal("Errors 初始化为空数组，不能为 nil")
	}
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("统计结果序列化失败：%v", err)
	}
	if !strings.Contains(string(b), `"errors":[{"row"`) {
		t.Errorf("错误列表序列化为数组，got %s", string(b))
	}
}

// TestGeoAnswerSampleExportBatchCitationsAndSanitize 锁定样本流式导出：跨批引用按
// sample_id 批量带出、每批行全部落盘、locale/region/answer 等字符串单元格做公式注入
// 防护、BOM 与表头 18 列、onMeta 总数 / 截断标记正确。
// 反向对照：导出改成逐行查引用（N+1）/ 去掉字符串单元格 Sanitize → 引用缺失或公式前缀断言变红。
func TestGeoAnswerSampleExportBatchCitationsAndSanitize(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("样本导出问题-%d", time.Now().UnixNano()))

	mk := func(platform, answer, locale, region, cite string) {
		req := geoBaseSampleReq(q)
		req.Platform = platform
		req.AnswerText = answer
		req.Locale = locale
		req.Region = region
		if cite != "" {
			req.Citations = []request.GeoCitationInput{{Url: cite}}
		}
		if _, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1); err != nil {
			t.Fatalf("保存样本失败：%v", err)
		}
	}
	// 前导 - 属于危险首字符，导出必须加前导单引号。
	mk("doubao", "-一份带减号的答案", "zh-CN", "-华东", "https://a.com/1")
	mk("kimi", "普通答案二", "en-US", "US-East", "https://b.com/2")

	var metaTotal int64
	var metaTruncated bool
	var buf strings.Builder
	if err := w.ExportGeoAnswerSamplesCSV(&buf, GeoAnswerSampleListFilter{}, func(total int64, truncated bool) {
		metaTotal, metaTruncated = total, truncated
	}); err != nil {
		t.Fatalf("导出失败：%v", err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "\xEF\xBB\xBF") {
		t.Error("导出缺少 UTF-8 BOM")
	}
	if metaTotal != 2 {
		t.Errorf("onMeta 总数应为 2，got %d", metaTotal)
	}
	if metaTruncated {
		t.Error("小数据集不应标记截断")
	}

	r := csv.NewReader(strings.NewReader(out[len("\xEF\xBB\xBF"):]))
	header, err := r.Read()
	if err != nil {
		t.Fatalf("读取导出头失败：%v", err)
	}
	if len(header) != 19 {
		t.Errorf("表头应为 19 列（id + 18 导入列），got %d", len(header))
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("读取导出行失败：%v", err)
		}
		rows = append(rows, row)
	}
	if len(rows) != 2 {
		t.Fatalf("应导出 2 行，got %d", len(rows))
	}

	// 引用 URL 必须随样本带出；危险首字符单元格必须被加前缀。
	// 列序：0 id,1 question_id,2 question_text,3 platform,4 model_name,5 search_mode,
	// 6 locale,7 region,8 sampled_at,9 answer_text,10 citations_json。
	var citeA, citeB, sanitizedRegion bool
	for _, row := range rows {
		if strings.Contains(row[10], "a.com/1") {
			citeA = true
		}
		if strings.Contains(row[10], "b.com/2") {
			citeB = true
		}
		if row[7] == "'-华东" {
			sanitizedRegion = true
		}
	}
	if !citeA || !citeB {
		t.Errorf("两条引用都应随样本导出，citeA=%v citeB=%v", citeA, citeB)
	}
	if !sanitizedRegion {
		t.Errorf("region 危险首字符应被加前导单引号，got rows=%+v", rows)
	}
}

// TestGeoAnswerSampleExportTruncation 锁定截断：超过导出上限时 onMeta 标记 truncated=true，
// 落盘行数 = 上限（稳定排序前 N）。反向对照：去掉 Limit 截断 / truncated 判断 → 行数与
// 截断标记断言变红。
func TestGeoAnswerSampleExportTruncation(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("截断导出问题-%d", time.Now().UnixNano()))
	for i := 0; i < 3; i++ {
		req := geoBaseSampleReq(q)
		req.AnswerText = fmt.Sprintf("截断答案 %d", i)
		if _, err := w.SaveGeoAnswerSample(&req, geoSaveFields(&req), 1); err != nil {
			t.Fatalf("保存样本失败：%v", err)
		}
	}

	origCap := geoSampleMaxExportRows
	geoSampleMaxExportRows = 2
	t.Cleanup(func() { geoSampleMaxExportRows = origCap })

	var metaTotal int64
	var metaTruncated bool
	var buf strings.Builder
	if err := w.ExportGeoAnswerSamplesCSV(&buf, GeoAnswerSampleListFilter{}, func(total int64, truncated bool) {
		metaTotal, metaTruncated = total, truncated
	}); err != nil {
		t.Fatalf("导出失败：%v", err)
	}
	if metaTotal != 3 {
		t.Errorf("onMeta 总数应为 3，got %d", metaTotal)
	}
	if !metaTruncated {
		t.Error("超过上限应标记 truncated=true")
	}
	r := csv.NewReader(strings.NewReader(buf.String()[len("\xEF\xBB\xBF"):]))
	if _, err := r.Read(); err != nil {
		t.Fatalf("读取导出头失败：%v", err)
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("读取导出行失败：%v", err)
		}
		rows = append(rows, row)
	}
	if len(rows) != 2 {
		t.Errorf("截断后应落盘 2 行，got %d", len(rows))
	}
}

// TestGeoAnswerSampleImportDBErrorStats 锁定数据库级错误统计：当前批回滚不计入 created，
// 已通过行校验的 invalid 保留，committed 反映已提交批次；错误以 数据库错误 返回且 result 非空。
// 反向对照：回滚批误计入 created / 错误丢弃 result → Created 与返回值断言变红。
func TestGeoAnswerSampleImportDBErrorStats(t *testing.T) {
	db := newGeoMonitorTempDB(t)
	if err := db.AutoMigrate(&model.GeoQuestion{}, &model.GeoAnswerSample{}, &model.GeoCitation{}); err != nil {
		t.Fatalf("AutoMigrate 失败：%v", err)
	}
	w := &Website{DB: db, GeoMonitor: config.DefaultGeoMonitorConfig()}

	q := &model.GeoQuestion{
		Question:     fmt.Sprintf("DB 错误统计问题-%d", time.Now().UnixNano()),
		QuestionHash: fmt.Sprintf("dbhash-%d", time.Now().UnixNano()),
		IntentType:   "other", FunnelStage: "awareness", Locale: "zh-CN", Status: 1,
	}
	if err := db.Create(q).Error; err != nil {
		t.Fatalf("写入问题失败：%v", err)
	}
	// 删掉样本表，制造插入时的数据库级错误（问题表仍在，行级校验可走完）。
	if err := db.Exec("DROP TABLE geo_answer_samples").Error; err != nil {
		t.Fatalf("删样本表失败：%v", err)
	}

	ts := time.Now().Unix()
	header := "question_id,question_text,platform,model_name,search_mode,locale,region,sampled_at,answer_text,citations_json,citation_observable,brand_mentioned,recommendation_level,sentiment,accuracy_status,competitors,external_key,notes"
	valid := fmt.Sprintf(`%d,,doubao,model-x,unknown,zh-CN,,%d,"数据库错误答案",[],false,2,9,9,0,,"db-err-key",备注`, q.Id, ts)
	invalid := fmt.Sprintf(`%d,,badplatform,,,,,,,,,,,,,,,,,`, q.Id)
	body := strings.Join([]string{header, valid, invalid}, "\n")

	result, err := w.ImportGeoAnswerSamples(strings.NewReader(body))
	if err == nil {
		t.Fatal("数据库错误应返回非 nil error")
	}
	if result == nil {
		t.Fatal("数据库错误应返回统计 result")
	}
	if !strings.Contains(err.Error(), "数据库错误") {
		t.Errorf("错误信息应标注数据库错误，got %q", err.Error())
	}
	if result.Created != 0 {
		t.Errorf("回滚批不得计入 created，got %d", result.Created)
	}
	if result.Invalid != 1 {
		t.Errorf("已校验失败行应保留 invalid=1，got %d", result.Invalid)
	}
	if result.Committed != 0 {
		t.Errorf("无已提交批次时 committed 应为 0，got %d", result.Committed)
	}
	if len(result.Errors) != 1 {
		t.Errorf("错误列表应为 1 条，got %d", len(result.Errors))
	}
}

// ptrInt 构造 *int 筛选值。
func ptrInt(v int) *int { return &v }

// asGeoDuplicate 用类型断言判断错误是否为 GeoDuplicateError。
func asGeoDuplicate(err error, target **GeoDuplicateError) bool {
	if err == nil {
		return false
	}
	if dup, ok := err.(*GeoDuplicateError); ok {
		*target = dup
		return true
	}
	return false
}

// TestGeoAnswerSampleCreateExplicitZeroDefaults 锁定新建样本时显式零值
// （brand_mentioned=0 / recommendation_level=0 / sentiment=0）不被 gorm default 回填。
// 反向对照：去掉 geoSamplePersistZeroDefaults → 读回变成默认值 2 / 9 / 9，断言变红。
func TestGeoAnswerSampleCreateExplicitZeroDefaults(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("零值默认回填问题-%d", time.Now().UnixNano()))

	zero, neutral := 0, 0
	req := geoBaseSampleReq(q)
	req.BrandMentioned = &zero
	req.RecommendationLevel = &zero
	req.Sentiment = &neutral
	fields := geoFields(map[string]any{
		"question_id":          q.Id,
		"platform":             "doubao",
		"answer_text":          req.AnswerText,
		"brand_mentioned":      0,
		"recommendation_level": 0,
		"sentiment":            0,
	})
	saved, err := w.SaveGeoAnswerSample(&req, fields, 1)
	if err != nil {
		t.Fatalf("新建零值样本失败：%v", err)
	}
	var stored model.GeoAnswerSample
	if err := w.DB.First(&stored, saved.Id).Error; err != nil {
		t.Fatalf("读回样本失败：%v", err)
	}
	if stored.BrandMentioned != 0 || stored.RecommendationLevel != 0 || stored.Sentiment != 0 {
		t.Errorf("显式零值应原样落库，实际 brand=%d level=%d sentiment=%d",
			stored.BrandMentioned, stored.RecommendationLevel, stored.Sentiment)
	}
}
