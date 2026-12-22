package provider

import (
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// TestGeoQuestionUniqueness 锁定唯一作用域 (question_hash, locale, place_id, business_id)：
// 重复创建返回已有 ID；归档问题仍占用作用域；编辑排除自身；不同 locale 可并存。
// 反向对照：把归档问题移出唯一检查 → 归档后重复创建断言变红。
func TestGeoQuestionUniqueness(t *testing.T) {
	w := newGeoTestSite(t)
	q1 := seedGeoQuestion(t, w, "唯一作用域测试问题", "brand", "zh-CN")

	// 同作用域重复 → 冲突并返回已有 ID。
	dupReq := &request.GeoQuestionSave{
		Question:    "唯一作用域测试问题",
		IntentType:  "brand",
		FunnelStage: "awareness",
		Locale:      "zh-CN",
		Priority:    2,
		Status:      1,
	}
	dupFields := geoFields(map[string]any{
		"question": "唯一作用域测试问题", "intent_type": "brand", "funnel_stage": "awareness",
		"locale": "zh-CN", "priority": 2, "status": 1,
	})
	_, err := w.SaveGeoQuestion(dupReq, dupFields, 0)
	var dupErr *GeoDuplicateError
	if !errors.As(err, &dupErr) {
		t.Fatalf("同作用域重复应返回 GeoDuplicateError，实际 %v", err)
	}
	if dupErr.DuplicateId != q1.Id {
		t.Errorf("重复 ID 应为 %d，实际 %d", q1.Id, dupErr.DuplicateId)
	}

	// 归档（status=2）后仍占用唯一作用域，再次命中已归档记录。
	if _, err := w.SetGeoQuestionsStatus([]uint{q1.Id}, 2); err != nil {
		t.Fatalf("归档问题失败：%v", err)
	}
	_, err = w.SaveGeoQuestion(dupReq, dupFields, 0)
	dupErr = nil
	if !errors.As(err, &dupErr) || dupErr.DuplicateId != q1.Id {
		t.Errorf("归档问题仍应占用唯一作用域并返回已归档记录 %d，实际 err=%v", q1.Id, err)
	}

	// 编辑自身：排除自身 ID，不触发冲突。
	editReq := &request.GeoQuestionSave{Id: q1.Id, Notes: "编辑备注"}
	edited, err := w.SaveGeoQuestion(editReq, geoFields(map[string]any{"notes": "编辑备注"}), 0)
	if err != nil {
		t.Fatalf("编辑自身失败：%v", err)
	}
	if edited.Notes != "编辑备注" {
		t.Errorf("编辑后备注应为「编辑备注」，实际 %q", edited.Notes)
	}

	// 不同 locale 同一问题可并存。
	q2 := seedGeoQuestion(t, w, "唯一作用域测试问题", "brand", "en-US")
	if q2.Id == q1.Id {
		t.Errorf("不同 locale 应可并存，不应命中同一条记录")
	}
}

// TestGeoQuestionPartialUpdate 锁定编辑部分更新语义：未传字段保持原值，显式传值才覆盖。
func TestGeoQuestionPartialUpdate(t *testing.T) {
	w := newGeoTestSite(t)
	q := seedGeoQuestion(t, w, "部分更新测试问题", "product", "zh-CN")

	// 先补齐 tags / target_urls / notes / priority。
	fullReq := &request.GeoQuestionSave{
		Id:         q.Id,
		Tags:       []string{"a", "b"},
		TargetUrls: []string{"https://example.com"},
		Notes:      "原始备注",
		Priority:   3,
	}
	fullFields := geoFields(map[string]any{
		"tags": []string{"a", "b"}, "target_urls": []string{"https://example.com"},
		"notes": "原始备注", "priority": 3,
	})
	if _, err := w.SaveGeoQuestion(fullReq, fullFields, 0); err != nil {
		t.Fatalf("初始化字段失败：%v", err)
	}

	// 只改 notes：其余字段必须原样保留。
	patchReq := &request.GeoQuestionSave{Id: q.Id, Notes: "改后备注"}
	row, err := w.SaveGeoQuestion(patchReq, geoFields(map[string]any{"notes": "改后备注"}), 0)
	if err != nil {
		t.Fatalf("部分更新失败：%v", err)
	}
	if row.Notes != "改后备注" {
		t.Errorf("备注应更新为「改后备注」，实际 %q", row.Notes)
	}
	if len(row.Tags) != 2 || row.Tags[0] != "a" || row.Tags[1] != "b" {
		t.Errorf("未传 tags 应保留原值，实际 %v", row.Tags)
	}
	if len(row.TargetUrls) != 1 || row.TargetUrls[0] != "https://example.com" {
		t.Errorf("未传 target_urls 应保留原值，实际 %v", row.TargetUrls)
	}
	if row.Priority != 3 {
		t.Errorf("未传 priority 应保留原值 3，实际 %d", row.Priority)
	}
}

// TestGeoQuestionImportCSV 锁定 CSV 导入统计、物理行号、字段定位与重复判断。
// 反向对照：行级错误改成整批失败 / 静默吞掉 → 错误列表与统计断言变红。
func TestGeoQuestionImportCSV(t *testing.T) {
	w := newGeoTestSite(t)
	body := strings.Join([]string{
		"question,intent_type,funnel_stage,locale,region_code,place_id,business_id,priority,status,tags,target_urls,notes",
		"导入问题一,brand,awareness,zh-CN,,,,2,1,标签A,https://example.com/1,备注一",
		"导入问题一,brand,awareness,zh-CN,,,,2,1,,,,",
		"导入问题三,badintent,awareness,zh-CN,,,,2,1,,,,",
		"导入问题四,product,consideration,zh-CN,,,,3,1,,,,",
	}, "\n")

	res, err := w.ImportGeoQuestions(strings.NewReader(body))
	if err != nil {
		t.Fatalf("导入失败：%v", err)
	}
	if res.Total != 4 {
		t.Errorf("Total 应为 4，实际 %d", res.Total)
	}
	if res.Created != 2 {
		t.Errorf("Created 应为 2，实际 %d", res.Created)
	}
	if res.Duplicate != 1 {
		t.Errorf("Duplicate 应为 1，实际 %d", res.Duplicate)
	}
	if res.Invalid != 1 {
		t.Errorf("Invalid 应为 1，实际 %d", res.Invalid)
	}
	if len(res.Errors) != 1 {
		t.Fatalf("错误列表应为 1 条，实际 %d", len(res.Errors))
	}
	// 表头第 1 行；非法行是第 3 条数据行，物理行号为 4。
	if res.Errors[0].Row != 4 {
		t.Errorf("物理行号应为 4，实际 %d", res.Errors[0].Row)
	}
	if res.Errors[0].Field != "intent_type" {
		t.Errorf("错误字段应为 intent_type，实际 %q", res.Errors[0].Field)
	}

	// 清理本用例导入的问题。
	var imported []model.GeoQuestion
	w.DB.Where("question IN ?", []string{"导入问题一", "导入问题四"}).Find(&imported)
	for _, q := range imported {
		_ = w.DB.Unscoped().Delete(&model.GeoQuestion{}, q.Id).Error
	}
}

// TestGeoQuestionImportErrorCap 锁定错误列表上限 200 条（超出静默丢弃，不 panic）。
func TestGeoQuestionImportErrorCap(t *testing.T) {
	w := newGeoTestSite(t)
	var lines []string
	lines = append(lines, "question,intent_type,funnel_stage,locale,region_code,place_id,business_id,priority,status,tags,target_urls,notes")
	for i := 0; i < 250; i++ {
		lines = append(lines, "超限问题,badintent,awareness,zh-CN,,,,2,1,,,,")
	}
	res, err := w.ImportGeoQuestions(strings.NewReader(strings.Join(lines, "\n")))
	if err != nil {
		t.Fatalf("导入失败：%v", err)
	}
	if res.Invalid != 250 {
		t.Errorf("Invalid 应为 250，实际 %d", res.Invalid)
	}
	if len(res.Errors) > 200 {
		t.Errorf("错误列表不得超过 200 条，实际 %d", len(res.Errors))
	}
}

// TestGeoQuestionExportCSVStreaming 锁定问题导出：onMeta 先回调（总数 / 截断标记）、
// UTF-8 BOM、表头 13 列、分批行全部落盘、公式注入单元格加前导单引号。
// 反向对照：导出改成先 Find 全量再写 / 去掉 SanitizeCSVCell → 行数与公式前缀断言变红。
func TestGeoQuestionExportCSVStreaming(t *testing.T) {
	w := newGeoTestSite(t)
	q1 := seedGeoQuestion(t, w, "流式导出问题一", "brand", "zh-CN")
	// 公式注入特征首字符；导出单元格必须被加前导单引号，不得以 = 开头。
	seedGeoQuestion(t, w, "=cmd|' /C calc'", "product", "en-US")

	var metaTotal int64
	var metaTruncated bool
	var buf strings.Builder
	if err := w.ExportGeoQuestionsCSV(&buf, GeoQuestionListFilter{}, func(total int64, truncated bool) {
		metaTotal, metaTruncated = total, truncated
	}); err != nil {
		t.Fatalf("导出失败：%v", err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "\xEF\xBB\xBF") {
		t.Error("导出缺少 UTF-8 BOM")
	}
	if metaTotal < 2 {
		t.Errorf("onMeta 总数应 >= 2，got %d", metaTotal)
	}
	if metaTruncated {
		t.Error("小数据集不应标记截断")
	}

	r := csv.NewReader(strings.NewReader(out[len("\xEF\xBB\xBF"):]))
	header, err := r.Read()
	if err != nil {
		t.Fatalf("读取导出头失败：%v", err)
	}
	wantHeader := []string{"id", "question", "intent_type", "funnel_stage", "locale", "region_code",
		"place_id", "business_id", "priority", "status", "tags", "target_urls", "notes"}
	if strings.Join(header, ",") != strings.Join(wantHeader, ",") {
		t.Errorf("导出头不一致：%v", header)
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
	if len(rows) != int(metaTotal) {
		t.Errorf("导出行数应等于 onMeta 总数，got %d / %d", len(rows), metaTotal)
	}

	var found1, found2 bool
	for _, row := range rows {
		switch row[1] {
		case q1.Question:
			found1 = true
		case "'=cmd|' /C calc'":
			found2 = true
			if strings.HasPrefix(row[1], "=") {
				t.Errorf("公式注入单元格不得以 = 开头：%q", row[1])
			}
		}
	}
	if !found1 || !found2 {
		t.Errorf("两条种子问题都应出现在导出中，found1=%v found2=%v", found1, found2)
	}
}

// TestGeoQuestionOrderWhitelist 锁定排序白名单：非法 order_by / order 报错，白名单字段可排序。
func TestGeoQuestionOrderWhitelist(t *testing.T) {
	w := newGeoTestSite(t)

	if _, _, err := w.GetGeoQuestionList(GeoQuestionListFilter{OrderBy: "bogus", Order: "desc"}); err == nil {
		t.Errorf("非法 order_by 应报错")
	}
	if _, _, err := w.GetGeoQuestionList(GeoQuestionListFilter{OrderBy: "priority", Order: "sideways"}); err == nil {
		t.Errorf("非法 order 应报错")
	}

	list, total, err := w.GetGeoQuestionList(GeoQuestionListFilter{
		OrderBy: "priority", Order: "asc", Current: 1, PageSize: 20,
	})
	if err != nil {
		t.Errorf("白名单排序应成功：%v", err)
	}
	_ = total
	_ = list
}

// TestGeoQuestionAggregationFilters 锁定列表聚合口径：有效已确认样本计入 valid；
// 待确认样本计入 pending 但不进 valid。反向对照：去掉 analysis_status 过滤 →
// 待确认样本进入分母 / valid 计数，本测试断言变红。
func TestGeoQuestionAggregationFilters(t *testing.T) {
	w := newGeoTestSite(t)
	q := seedGeoQuestion(t, w, "聚合口径校验问题", "compare", "zh-CN")

	// 一条有效已确认样本。
	seedGeoSample(t, w, q, "doubao")
	// 一条待确认样本（status=1, analysis_status=0），不进 valid 分母。
	pending := &model.GeoAnswerSample{
		QuestionId:     q.Id,
		QuestionText:   q.Question,
		Platform:       "kimi",
		Status:         1,
		AnalysisStatus: 0,
	}
	if err := w.DB.Create(pending).Error; err != nil {
		t.Fatalf("写入待确认样本失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Delete(&model.GeoAnswerSample{}, pending.Id).Error
	})

	list, _, err := w.GetGeoQuestionList(GeoQuestionListFilter{Current: 1, PageSize: 20})
	if err != nil {
		t.Fatalf("查询问题列表失败：%v", err)
	}
	// 直接按 ID 取响应行（列表按 priority 排序，避免顺序假设）。
	var found *response.GeoQuestionRow
	for i := range list {
		if list[i].Id == q.Id {
			found = list[i]
		}
	}
	if found == nil {
		t.Fatal("未查到种子问题行")
	}
	if found.ValidSampleCount != 1 {
		t.Errorf("有效样本数应为 1（待确认不计入），实际 %d", found.ValidSampleCount)
	}
	if found.PendingSampleCount != 1 {
		t.Errorf("待确认样本数应为 1，实际 %d", found.PendingSampleCount)
	}
	if len(found.Platforms) != 1 || found.Platforms[0] != "doubao" {
		t.Errorf("覆盖平台应仅含有效样本平台 doubao，实际 %v", found.Platforms)
	}
}

// TestGeoQuestionCreateExplicitZeroStatus 锁定新建时显式 status=0（暂停）不被 gorm default:1 覆盖。
// 反向对照：去掉新建后的 status=0 补写 → 读回状态变成 1，断言变红。
func TestGeoQuestionCreateExplicitZeroStatus(t *testing.T) {
	w := geoTestSite(t)
	text := "显式暂停状态问题-零值写入"
	req := &request.GeoQuestionSave{
		Question: text, IntentType: "other", FunnelStage: "awareness",
		Locale: "zh-CN", Priority: 2, Status: 0,
	}
	fields := geoFields(map[string]any{
		"question": text, "intent_type": "other", "funnel_stage": "awareness",
		"locale": "zh-CN", "priority": 2, "status": 0,
	})
	row, err := w.SaveGeoQuestion(req, fields, 0)
	if err != nil {
		t.Fatalf("新建暂停问题失败：%v", err)
	}
	t.Cleanup(func() { w.DB.Unscoped().Delete(&model.GeoQuestion{}, row.Id) })
	if row.Status != 0 {
		t.Fatalf("返回状态应为 0，实际 %d", row.Status)
	}
	var stored model.GeoQuestion
	if err := w.DB.First(&stored, row.Id).Error; err != nil {
		t.Fatalf("读回问题失败：%v", err)
	}
	if stored.Status != 0 {
		t.Errorf("库中状态应为 0（暂停），实际 %d", stored.Status)
	}
}
