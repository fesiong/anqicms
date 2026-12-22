package provider

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// geoActionTestSite 在 geoTestSite 基础上补齐整改任务与审计报告表。
// 无库时由 geoTestSite / newZeroValueTestSite 自动 Skip。
func geoActionTestSite(t *testing.T) *Website {
	t.Helper()
	w := geoTestSite(t)
	if err := w.DB.AutoMigrate(&model.GeoActionItem{}, &model.GeoAudit{}); err != nil {
		t.Skipf("AutoMigrate geo_action_items 失败：%v", err)
	}
	return w
}

// mkAction 保存一条整改任务并注册清理；失败直接 Fatal。
func mkAction(t *testing.T, w *Website, req request.GeoActionSave) *response.GeoActionItemRow {
	t.Helper()
	row, err := w.SaveGeoActionItem(&req, geoSaveFields(&req), 7)
	if err != nil {
		t.Fatalf("保存整改任务失败：%v", err)
	}
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoActionItem{}, "id = ?", row.Id)
	})
	return row
}

// TestGeoActionSaveCreateDefaults 覆盖新建默认值：manual、priority=2、status=0、负责人取当前管理员。
func TestGeoActionSaveCreateDefaults(t *testing.T) {
	w := geoActionTestSite(t)
	req := request.GeoActionSave{
		Title:      "手动整改任务",
		Detail:     "说明文本",
		Suggestion: "处理建议",
	}
	row := mkAction(t, w, req)

	if row.SourceType != "manual" {
		t.Fatalf("新建省略 source_type 应为 manual，实际 %q", row.SourceType)
	}
	if row.Priority != 2 {
		t.Fatalf("新建默认 priority 应为 2，实际 %d", row.Priority)
	}
	if row.Status != 0 {
		t.Fatalf("新建默认 status 应为 0，实际 %d", row.Status)
	}
	if row.OwnerAdminId != 7 {
		t.Fatalf("新建未传 owner_admin_id 应取当前管理员 7，实际 %d", row.OwnerAdminId)
	}
	if row.DueAt != 0 || row.DoneAt != 0 {
		t.Fatalf("新建未传时间应落 0，实际 due_at=%d done_at=%d", row.DueAt, row.DoneAt)
	}
	if row.Title != "手动整改任务" || row.Detail != "说明文本" || row.Suggestion != "处理建议" {
		t.Fatalf("字段回写不一致：%+v", row)
	}
}

// TestGeoActionPartialUpdateKeepsUntouched 覆盖部分更新语义：未传字段保持原值。
func TestGeoActionPartialUpdateKeepsUntouched(t *testing.T) {
	w := geoActionTestSite(t)
	base := mkAction(t, w, request.GeoActionSave{
		Title:        "原标题",
		Suggestion:   "原建议",
		Priority:     1,
		OwnerAdminId: 7,
		DueAt:        1000,
	})

	edit := request.GeoActionSave{Id: base.Id, Title: "新标题"}
	row, err := w.SaveGeoActionItem(&edit, geoSaveFields(&edit), 7)
	if err != nil {
		t.Fatalf("部分更新失败：%v", err)
	}
	if row.Title != "新标题" {
		t.Fatalf("标题应更新为新标题，实际 %q", row.Title)
	}
	if row.Suggestion != "原建议" {
		t.Fatalf("未传 suggestion 应保持原值，实际 %q", row.Suggestion)
	}
	if row.Priority != 1 {
		t.Fatalf("未传 priority 应保持原值 1，实际 %d", row.Priority)
	}
	if row.OwnerAdminId != 7 {
		t.Fatalf("未传 owner_admin_id 应保持原值 7，实际 %d", row.OwnerAdminId)
	}
	if row.DueAt != 1000 {
		t.Fatalf("未传 due_at 应保持原值 1000，实际 %d", row.DueAt)
	}
}

// TestGeoActionSourceConstraint 覆盖来源约束：非 manual 必须至少一个来源 ID 非 0；
// 引用不存在的问题 / 样本 / 信源 / 审计报告必须拒绝。
//
// 反向对照：去掉来源约束后，下面每个「缺来源」用例都会被放行并落库；
// 去掉引用存在性校验后，99999999 这类不存在 ID 也会被接受。
func TestGeoActionSourceConstraint(t *testing.T) {
	w := geoActionTestSite(t)

	// 各非 manual 类型缺来源 ID → 拒绝。
	missingSource := []request.GeoActionSave{
		{Title: "审计来源缺 audit_id", SourceType: "audit"},
		{Title: "问题来源缺 question_id", SourceType: "question"},
		{Title: "样本来源缺 sample_id", SourceType: "sample"},
		{Title: "信源来源缺 source_id", SourceType: "source"},
	}
	for _, req := range missingSource {
		if _, err := w.SaveGeoActionItem(&req, geoSaveFields(&req), 7); err == nil {
			t.Fatalf("source_type=%s 缺来源 ID 应被拒绝", req.SourceType)
		} else if !strings.Contains(err.Error(), "来源") {
			t.Fatalf("错误应点出来源约束，实际：%v", err)
		}
	}

	// manual 无来源 → 允许。
	manualReq := request.GeoActionSave{Title: "手动任务无来源", SourceType: "manual"}
	manualRow, err := w.SaveGeoActionItem(&manualReq, geoSaveFields(&manualReq), 7)
	if err != nil {
		t.Fatalf("manual 任务允许不带来源，实际：%v", err)
	}
	t.Cleanup(func() { w.DB.Unscoped().Delete(&model.GeoActionItem{}, "id = ?", manualRow.Id) })

	// 引用不存在 → 拒绝（当前站点库内查不到）。
	notExists := []request.GeoActionSave{
		{Title: "引用不存在问题", SourceType: "question", QuestionId: 99999999},
		{Title: "引用不存在样本", SourceType: "sample", SampleId: 99999999},
		{Title: "引用不存在信源", SourceType: "source", SourceId: 99999999},
		{Title: "引用不存在审计", SourceType: "audit", AuditId: 99999999},
	}
	for _, req := range notExists {
		if _, err := w.SaveGeoActionItem(&req, geoSaveFields(&req), 7); err == nil {
			t.Fatalf("引用不存在的 ID 应被拒绝：%+v", req)
		}
	}

	// 真实存在的引用 → 允许。
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("来源约束问题-%d", time.Now().UnixNano()))
	sample := model.GeoAnswerSample{
		QuestionId: q.Id, Platform: "doubao", AnswerText: "引用样本回答",
		Status: 1, AnalysisStatus: 1,
	}
	if err := w.DB.Create(&sample).Error; err != nil {
		t.Fatalf("创建样本失败：%v", err)
	}
	t.Cleanup(func() { w.DB.Unscoped().Delete(&model.GeoAnswerSample{}, "id = ?", sample.Id) })

	source := model.GeoSourceAsset{
		Title: "引用信源", Url: "https://example.com/ref-1", UrlHash: "ref-hash-1", SourceType: "official",
	}
	if err := w.DB.Create(&source).Error; err != nil {
		t.Fatalf("创建信源失败：%v", err)
	}
	t.Cleanup(func() { w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id = ?", source.Id) })

	audit := model.GeoAudit{Status: 2, Score: 80}
	if err := w.DB.Create(&audit).Error; err != nil {
		t.Fatalf("创建审计报告失败：%v", err)
	}
	t.Cleanup(func() { w.DB.Unscoped().Delete(&model.GeoAudit{}, "id = ?", audit.Id) })

	realRefs := []request.GeoActionSave{
		{Title: "关联问题", SourceType: "question", QuestionId: q.Id},
		{Title: "关联样本", SourceType: "sample", SampleId: sample.Id},
		{Title: "关联信源", SourceType: "source", SourceId: source.Id},
		{Title: "关联审计", SourceType: "audit", AuditId: audit.Id},
	}
	for _, req := range realRefs {
		row, err := w.SaveGeoActionItem(&req, geoSaveFields(&req), 7)
		if err != nil {
			t.Fatalf("引用存在应允许保存：%v", err)
		}
		t.Cleanup(func() { w.DB.Unscoped().Delete(&model.GeoActionItem{}, "id = ?", row.Id) })
	}
}

// TestGeoActionStatusBatchDoneAt 覆盖批量状态：合并去重、status=2 自动补 done_at、
// 其余状态不清 done_at、不存在 ID 不计入更新数。
func TestGeoActionStatusBatchDoneAt(t *testing.T) {
	w := geoActionTestSite(t)
	a := mkAction(t, w, request.GeoActionSave{Title: "批量任务 A"})
	b := mkAction(t, w, request.GeoActionSave{Title: "批量任务 B"})

	// 置完成：两条都应补 done_at。
	updated, err := w.SetGeoActionItemsStatus(0, []uint{a.Id, b.Id}, 2)
	if err != nil {
		t.Fatalf("批量置完成失败：%v", err)
	}
	if updated != 2 {
		t.Fatalf("应更新 2 条，实际 %d", updated)
	}
	for _, id := range []uint{a.Id, b.Id} {
		var row model.GeoActionItem
		if err := w.DB.Where("`id` = ?", id).First(&row).Error; err != nil {
			t.Fatalf("查询任务失败：%v", err)
		}
		if row.Status != 2 {
			t.Fatalf("状态应为 2，实际 %d", row.Status)
		}
		if row.DoneAt == 0 {
			t.Fatalf("status=2 且 done_at=0 时应自动补完成时间（反向对照：去掉自动填会在这里变红）")
		}
	}

	// 退回进行中：done_at 保留不清零。
	updated, err = w.SetGeoActionItemsStatus(a.Id, nil, 1)
	if err != nil {
		t.Fatalf("批量改状态失败：%v", err)
	}
	if updated != 1 {
		t.Fatalf("应更新 1 条，实际 %d", updated)
	}
	var back model.GeoActionItem
	if err := w.DB.Where("`id` = ?", a.Id).First(&back).Error; err != nil {
		t.Fatalf("查询任务失败：%v", err)
	}
	if back.Status != 1 {
		t.Fatalf("状态应为 1，实际 %d", back.Status)
	}
	if back.DoneAt == 0 {
		t.Fatalf("非完成状态不应清空 done_at，实际为 0")
	}

	// 不存在的 ID → updated=0，不报错。
	updated, err = w.SetGeoActionItemsStatus(0, []uint{99999998, 99999999}, 2)
	if err != nil {
		t.Fatalf("不存在 ID 不应报错：%v", err)
	}
	if updated != 0 {
		t.Fatalf("不存在 ID 应不计入更新数，实际 %d", updated)
	}

	// 非法状态与超量拒绝。
	if _, err := w.SetGeoActionItemsStatus(a.Id, nil, 9); err == nil {
		t.Fatal("非法 status 应被拒绝")
	}
	tooMany := make([]uint, geoActionStatusMax+1)
	for i := range tooMany {
		tooMany[i] = uint(i + 1)
	}
	if _, err := w.SetGeoActionItemsStatus(0, tooMany, 1); err == nil {
		t.Fatal("超过 500 个 ID 应被拒绝")
	}
}

// TestGeoActionListFilterSortPagination 覆盖列表筛选、排序白名单与分页。
func TestGeoActionListFilterSortPagination(t *testing.T) {
	w := geoActionTestSite(t)
	now := time.Now().Unix()

	// 四条基线：status/priority/due_at/keyword 各不相同。
	row1 := mkAction(t, w, request.GeoActionSave{Title: "alpha 任务", Status: 1, Priority: 3, DueAt: now + 3600}) // 未到期
	row2 := mkAction(t, w, request.GeoActionSave{Title: "beta 任务", Status: 0, Priority: 1, DueAt: now - 3600})  // 已到期
	row3 := mkAction(t, w, request.GeoActionSave{Title: "gamma 任务", Status: 0, Priority: 2, DueAt: 0})          // 未设截止
	row4 := mkAction(t, w, request.GeoActionSave{Title: "delta 任务", Status: 2, Priority: 2, DueAt: now - 3600}) // 已到期

	// 状态筛选 status=0 → row2、row3。
	list, total, err := w.GetGeoActionItemList(GeoActionListFilter{Status: ptrInt(0), PageSize: 20})
	if err != nil {
		t.Fatalf("列表查询失败：%v", err)
	}
	if total != 2 {
		t.Fatalf("status=0 应命中 2 条，实际 %d", total)
	}
	ids := map[uint]bool{}
	for _, r := range list {
		ids[r.Id] = true
	}
	if !ids[row2.Id] || !ids[row3.Id] {
		t.Fatalf("status=0 应命中 row2/row3，实际 %v", ids)
	}

	// 优先级筛选 priority=2 → row3、row4。
	list, total, err = w.GetGeoActionItemList(GeoActionListFilter{Priority: ptrInt(2), PageSize: 20})
	if err != nil {
		t.Fatalf("列表查询失败：%v", err)
	}
	if total != 2 {
		t.Fatalf("priority=2 应命中 2 条，实际 %d", total)
	}

	// 到期筛选 due=1（已到期）→ row2、row4；due=0（未到期）→ row1、row3。
	list, total, err = w.GetGeoActionItemList(GeoActionListFilter{Due: ptrInt(1), PageSize: 20})
	if err != nil {
		t.Fatalf("列表查询失败：%v", err)
	}
	if total != 2 {
		t.Fatalf("due=1 应命中 2 条，实际 %d", total)
	}
	dueIds := map[uint]bool{}
	for _, r := range list {
		dueIds[r.Id] = true
	}
	if !dueIds[row2.Id] || !dueIds[row4.Id] {
		t.Fatalf("due=1 应命中 row2/row4，实际 %v", dueIds)
	}
	list, total, err = w.GetGeoActionItemList(GeoActionListFilter{Due: ptrInt(0), PageSize: 20})
	if err != nil {
		t.Fatalf("列表查询失败：%v", err)
	}
	if total != 2 {
		t.Fatalf("due=0 应命中 2 条，实际 %d", total)
	}
	openIds := map[uint]bool{}
	for _, r := range list {
		openIds[r.Id] = true
	}
	if !openIds[row1.Id] || !openIds[row3.Id] {
		t.Fatalf("due=0 应命中 row1/row3，实际 %v", openIds)
	}

	// 关键词匹配 title / detail。
	list, total, err = w.GetGeoActionItemList(GeoActionListFilter{Keyword: "beta", PageSize: 20})
	if err != nil {
		t.Fatalf("列表查询失败：%v", err)
	}
	if total != 1 || list[0].Id != row2.Id {
		t.Fatalf("keyword=beta 应命中 row2，实际 total=%d ids=%v", total, ids)
	}

	// 排序白名单：due_at 升序 → 未设截止(0) 排最前。
	list, _, err = w.GetGeoActionItemList(GeoActionListFilter{OrderBy: "due_at", Order: "asc", PageSize: 20})
	if err != nil {
		t.Fatalf("排序查询失败：%v", err)
	}
	if list[0].Id != row3.Id {
		t.Fatalf("due_at asc 应先返回未设截止的 row3，实际 %d", list[0].Id)
	}

	// 非法排序字段拒绝。
	if _, _, err := w.GetGeoActionItemList(GeoActionListFilter{OrderBy: "password", Order: "desc"}); err == nil {
		t.Fatal("非法 order_by 应被拒绝")
	}
	if _, _, err := w.GetGeoActionItemList(GeoActionListFilter{OrderBy: "due_at", Order: "sideways"}); err == nil {
		t.Fatal("非法 order 应被拒绝")
	}

	// 分页：pageSize=2，第一页 2 条，total=4。
	list, total, err = w.GetGeoActionItemList(GeoActionListFilter{Current: 1, PageSize: 2})
	if err != nil {
		t.Fatalf("分页查询失败：%v", err)
	}
	if total != 4 || len(list) != 2 {
		t.Fatalf("分页应 total=4、本页 2 条，实际 total=%d len=%d", total, len(list))
	}

	// 负责人筛选：不存在的负责人 → 0 条。
	list, total, err = w.GetGeoActionItemList(GeoActionListFilter{OwnerAdminId: ptrUint(999), PageSize: 20})
	if err != nil {
		t.Fatalf("列表查询失败：%v", err)
	}
	if total != 0 {
		t.Fatalf("owner=999 应命中 0 条，实际 %d", total)
	}
}

// TestGeoActionSourceTypeMapping 覆盖 source_type 字符串 ↔ 落库值双向映射。
func TestGeoActionSourceTypeMapping(t *testing.T) {
	w := geoActionTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("映射问题-%d", time.Now().UnixNano()))

	row, err := w.SaveGeoActionItem(
		&request.GeoActionSave{Title: "问题来源", SourceType: "question", QuestionId: q.Id},
		geoSaveFields(&request.GeoActionSave{Title: "问题来源", SourceType: "question", QuestionId: q.Id}), 7,
	)
	if err != nil {
		t.Fatalf("保存问题来源任务失败：%v", err)
	}
	t.Cleanup(func() { w.DB.Unscoped().Delete(&model.GeoActionItem{}, "id = ?", row.Id) })
	if row.SourceType != "question" {
		t.Fatalf("返回 source_type 应为 question，实际 %q", row.SourceType)
	}

	// 内部映射往返一致。
	for name, value := range geoActionSourceTypeValues {
		if geoActionSourceTypeNames[value] != name {
			t.Fatalf("source_type 映射往返不一致：%s→%d→%s", name, value, geoActionSourceTypeNames[value])
		}
	}
}

// TestGeoQuestionBriefRejectsUnknown 覆盖 brief 入参校验：问题不存在 / kind 非法拒绝。
func TestGeoQuestionBriefRejectsUnknown(t *testing.T) {
	w := geoActionTestSite(t)

	// 问题不存在。
	if _, err := w.GenerateGeoQuestionBrief(&request.GeoQuestionBrief{
		QuestionId: 99999999, Kind: GeoAiAnswerBlock,
	}); err == nil {
		t.Fatal("问题不存在应被拒绝")
	} else if !strings.Contains(err.Error(), "问题不存在") {
		t.Fatalf("错误应点出问题不存在，实际：%v", err)
	}

	q := geoCreateTestQuestion(t, w, fmt.Sprintf("brief 问题-%d", time.Now().UnixNano()))

	// kind 非法。
	if _, err := w.GenerateGeoQuestionBrief(&request.GeoQuestionBrief{
		QuestionId: q.Id, Kind: "rm -rf",
	}); err == nil {
		t.Fatal("未知 kind 应被拒绝")
	} else if !strings.Contains(err.Error(), "kind") {
		t.Fatalf("错误应点出 kind，实际：%v", err)
	}
}

// TestGeoQuestionBriefAssemblesFromSamplesAndDoesNotWriteDB 覆盖 brief 只读不写库：
// 校验问题 + 有效已确认样本拼装、返回 warning 文案、Verified 恒 false；
// 生成前后相关表行数不变（反向对照：brief 一旦走写库，行数断言会变红）。
func TestGeoQuestionBriefAssemblesFromSamplesAndDoesNotWriteDB(t *testing.T) {
	w := geoActionTestSite(t)
	q := geoCreateTestQuestion(t, w, "brief 拼装问题：如何选择合适的方案？")

	sample1 := model.GeoAnswerSample{
		QuestionId: q.Id, Platform: "doubao", AnswerText: "方案一适合预算有限的团队。",
		Status: 1, AnalysisStatus: 1, SampledAt: time.Now().Unix() - 100,
	}
	sample2 := model.GeoAnswerSample{
		QuestionId: q.Id, Platform: "deepseek", AnswerText: "方案二适合规模化部署。",
		Status: 1, AnalysisStatus: 1, SampledAt: time.Now().Unix(),
	}
	if err := w.DB.Create(&sample1).Error; err != nil {
		t.Fatalf("创建样本1失败：%v", err)
	}
	if err := w.DB.Create(&sample2).Error; err != nil {
		t.Fatalf("创建样本2失败：%v", err)
	}
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoAnswerSample{}, "id IN (?)", []uint{sample1.Id, sample2.Id})
	})

	// 拼装正文：问题 + 目标 URL + 两条回答摘录。
	content := w.assembleGeoQuestionBriefContent(&q)
	if !strings.Contains(content, "brief 拼装问题：如何选择合适的方案？") {
		t.Fatalf("拼装正文应包含问题原文：%s", content)
	}
	if !strings.Contains(content, "方案一适合预算有限的团队。") ||
		!strings.Contains(content, "方案二适合规模化部署。") {
		t.Fatalf("拼装正文应包含两条有效样本摘录：%s", content)
	}

	countRows := func() map[string]int64 {
		var nAction, nQuestion, nSample, nSource, nAudit int64
		w.DB.Model(&model.GeoActionItem{}).Count(&nAction)
		w.DB.Model(&model.GeoQuestion{}).Where("id = ?", q.Id).Count(&nQuestion)
		w.DB.Model(&model.GeoAnswerSample{}).Where("question_id = ?", q.Id).Count(&nSample)
		w.DB.Model(&model.GeoSourceAsset{}).Count(&nSource)
		w.DB.Model(&model.GeoAudit{}).Count(&nAudit)
		return map[string]int64{
			"geo_action_items":   nAction,
			"geo_questions":      nQuestion,
			"geo_answer_samples": nSample,
			"geo_source_assets":  nSource,
			"geo_audits":         nAudit,
		}
	}
	before := countRows()

	// 替换 AI 调用缝：不触网，只验证 brief 不写库、返回结构与 warning。
	withGeoAiStub(t, "这是根据问题生成的答案块内容。")
	res, err := w.GenerateGeoQuestionBrief(&request.GeoQuestionBrief{
		QuestionId: q.Id, Kind: GeoAiAnswerBlock,
	})
	if err != nil {
		t.Fatalf("brief 生成失败：%v", err)
	}
	if res.Kind != GeoAiAnswerBlock {
		t.Fatalf("返回 kind 应为 answer_block，实际 %q", res.Kind)
	}
	if res.Verified {
		t.Fatal("brief 结果 Verified 恒为 false，等人工确认")
	}
	if res.Warning == "" {
		t.Fatal("brief 必须返回数据发送 AI 引擎的 warning 文案")
	}
	if !strings.Contains(res.Warning, "AI 引擎") {
		t.Fatalf("warning 应说明发送到 AI 引擎：%s", res.Warning)
	}
	if res.Text == "" || res.HTML == "" {
		t.Fatal("brief 文本 / HTML 不能为空")
	}

	after := countRows()
	for table, n := range before {
		if after[table] != n {
			t.Fatalf("brief 不得写库：%s 行数 %d → %d", table, n, after[table])
		}
	}
}

// TestGeoQuestionBriefEmptyTitleFallsBack 覆盖标题省略时回落到问题原文。
func TestGeoQuestionBriefEmptyTitleFallsBack(t *testing.T) {
	w := geoActionTestSite(t)
	q := geoCreateTestQuestion(t, w, "标题回落问题：怎么提升收录？")

	var capturedPrompt string
	old := geoAiCompleteFn
	geoAiCompleteFn = func(_ *Website, prompt string) (string, error) {
		capturedPrompt = prompt
		return "回落生成的答案块。", nil
	}
	t.Cleanup(func() { geoAiCompleteFn = old })

	res, err := w.GenerateGeoQuestionBrief(&request.GeoQuestionBrief{
		QuestionId: q.Id, Kind: GeoAiAnswerBlock, Title: "",
	})
	if err != nil {
		t.Fatalf("brief 生成失败：%v", err)
	}
	if !strings.Contains(capturedPrompt, "标题回落问题：怎么提升收录？") {
		t.Fatalf("标题省略应把问题原文送进 prompt：%s", capturedPrompt)
	}
	if res.Text == "" {
		t.Fatal("brief 文本不能为空")
	}
}

func ptrUint(v uint) *uint { return &v }
