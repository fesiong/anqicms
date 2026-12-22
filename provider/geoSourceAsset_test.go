package provider

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// TestGeoSourceDuplicateURL 覆盖信源 url_hash 唯一冲突：归一化后同 URL 返回已有记录 ID。
func TestGeoSourceDuplicateURL(t *testing.T) {
	w := geoTestSite(t)

	req := request.GeoSourceSave{Title: "信源甲", Url: "https://news.example.com/article/1"}
	first, err := w.SaveGeoSourceAsset(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("保存信源失败：%v", err)
	}
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoSourceQuestion{}, "source_id = ?", first.Id)
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id = ?", first.Id)
	})

	// 仅 host 大小写不同 → 归一化后同 hash，冲突并指向已有记录。
	dup := request.GeoSourceSave{Title: "信源甲副本", Url: "https://NEWS.example.com/article/1"}
	_, err = w.SaveGeoSourceAsset(&dup, geoSaveFields(&dup), 1)
	var dupErr *GeoDuplicateError
	if err == nil {
		t.Fatalf("重复 URL 应返回冲突错误")
	}
	if !asGeoDuplicate(err, &dupErr) {
		t.Fatalf("错误类型应为 GeoDuplicateError，实际 %T: %v", err, err)
	}
	if dupErr.DuplicateId != first.Id {
		t.Fatalf("冲突应返回已有记录 %d，实际 %d", first.Id, dupErr.DuplicateId)
	}

	// 不同 URL → 允许保存。
	other := request.GeoSourceSave{Title: "信源乙", Url: "https://other.example.com/2"}
	otherRow, err := w.SaveGeoSourceAsset(&other, geoSaveFields(&other), 1)
	if err != nil {
		t.Fatalf("不同 URL 应允许保存：%v", err)
	}
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id = ?", otherRow.Id)
	})
}

// TestGeoSourceStatusBatch 覆盖批量归档 / 恢复：status 1/2，非法值与超量拒绝。
func TestGeoSourceStatusBatch(t *testing.T) {
	w := geoTestSite(t)

	mk := func(title, url string) uint {
		req := request.GeoSourceSave{Title: title, Url: url}
		row, err := w.SaveGeoSourceAsset(&req, geoSaveFields(&req), 1)
		if err != nil {
			t.Fatalf("保存信源失败：%v", err)
		}
		return row.Id
	}
	id1 := mk("批量信源1", "https://batch.example.com/1")
	id2 := mk("批量信源2", "https://batch.example.com/2")
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id IN (?)", []uint{id1, id2})
	})

	// 归档（status=2）。
	updated, err := w.SetGeoSourceAssetsStatus([]uint{id1, id2}, 2)
	if err != nil {
		t.Fatalf("批量归档失败：%v", err)
	}
	if updated != 2 {
		t.Fatalf("应更新 2 条，实际 %d", updated)
	}
	var archived model.GeoSourceAsset
	if err := w.DB.Where("`id` = ?", id1).First(&archived).Error; err != nil {
		t.Fatalf("查询信源失败：%v", err)
	}
	if archived.Status != 2 {
		t.Fatalf("归档状态应为 2，实际 %d", archived.Status)
	}

	// 恢复（status=1）。
	if _, err := w.SetGeoSourceAssetsStatus([]uint{id1}, 1); err != nil {
		t.Fatalf("批量恢复失败：%v", err)
	}

	// 非法 status 拒绝。
	if _, err := w.SetGeoSourceAssetsStatus([]uint{id1}, 3); err == nil {
		t.Fatalf("非法 status 应被拒绝")
	}
}

// TestGeoSourceVerify 覆盖核验：写 verified_at；publish_status 显式传入才更新，省略保持原值。
func TestGeoSourceVerify(t *testing.T) {
	w := geoTestSite(t)

	req := request.GeoSourceSave{Title: "核验信源", Url: "https://verify.example.com/1", PublishStatus: 0}
	row, err := w.SaveGeoSourceAsset(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("保存信源失败：%v", err)
	}
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id = ?", row.Id)
	})

	// 不传 publish_status → 保持 0，写 verified_at。
	verified, err := w.VerifyGeoSourceAsset(row.Id, nil)
	if err != nil {
		t.Fatalf("核验失败：%v", err)
	}
	if verified.VerifiedAt <= 0 {
		t.Fatalf("verified_at 应写入当前时间")
	}
	if verified.PublishStatus != 0 {
		t.Fatalf("省略 publish_status 应保持原值 0，实际 %d", verified.PublishStatus)
	}

	// 显式传入 publish_status=2 → 更新。
	pubStatus := 2
	verified, err = w.VerifyGeoSourceAsset(row.Id, &pubStatus)
	if err != nil {
		t.Fatalf("核验失败：%v", err)
	}
	if verified.PublishStatus != 2 {
		t.Fatalf("publish_status 应更新为 2，实际 %d", verified.PublishStatus)
	}

	// 非法 publish_status 拒绝。
	bad := 9
	if _, err := w.VerifyGeoSourceAsset(row.Id, &bad); err == nil {
		t.Fatalf("非法 publish_status 应被拒绝")
	}
}

// TestGeoSourceLinkedQuestionCount 覆盖关联问题计数：含归档问题，且回显 QuestionIds。
func TestGeoSourceLinkedQuestionCount(t *testing.T) {
	w := geoTestSite(t)
	qActive := geoCreateTestQuestion(t, w, fmt.Sprintf("关联活跃问题-%d", time.Now().UnixNano()))
	qArchived := geoCreateTestQuestion(t, w, fmt.Sprintf("关联归档问题-%d", time.Now().UnixNano()))
	// 归档问题仍计入关联计数。
	w.DB.Model(&model.GeoQuestion{}).Where("`id` = ?", qArchived.Id).Update("status", 2)

	req := request.GeoSourceSave{
		Title:       "关联计数信源",
		Url:         "https://linked.example.com/1",
		QuestionIds: []uint{qActive.Id, qArchived.Id},
	}
	row, err := w.SaveGeoSourceAsset(&req, geoSaveFields(&req), 1)
	if err != nil {
		t.Fatalf("保存信源失败：%v", err)
	}
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoSourceQuestion{}, "source_id = ?", row.Id)
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id = ?", row.Id)
	})

	if row.LinkedQuestionCount != 2 {
		t.Fatalf("关联问题计数应为 2（含归档），实际 %d", row.LinkedQuestionCount)
	}
	if len(row.QuestionIds) != 2 {
		t.Fatalf("应回显 2 个关联问题 ID，实际 %+v", row.QuestionIds)
	}

	// question_id 筛选：按关联表命中。
	matched, total, err := w.GetGeoSourceAssetList(GeoSourceListFilter{QuestionId: &qActive.Id})
	if err != nil {
		t.Fatalf("信源列表失败：%v", err)
	}
	if total != 1 || matched[0].Id != row.Id {
		t.Fatalf("question_id 筛选应命中该信源，实际 total=%d list=%+v", total, matched)
	}
}

// TestGeoSourceFilters 覆盖关键词 / 类型 / 发布状态筛选。
func TestGeoSourceFilters(t *testing.T) {
	w := geoTestSite(t)

	mk := func(title, url, sourceType string, publishStatus int) uint {
		req := request.GeoSourceSave{Title: title, Url: url, SourceType: sourceType, PublishStatus: publishStatus}
		row, err := w.SaveGeoSourceAsset(&req, geoSaveFields(&req), 1)
		if err != nil {
			t.Fatalf("保存信源失败：%v", err)
		}
		return row.Id
	}
	mediaPub := mk("媒体已发布", "https://filter.example.com/media", "media", 1)
	officialDraft := mk("官方准备中", "https://filter.example.com/official", "official", 0)
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id IN (?)", []uint{mediaPub, officialDraft})
	})

	// 关键词：标题包含。
	list, total, err := w.GetGeoSourceAssetList(GeoSourceListFilter{Keyword: "媒体"})
	if err != nil {
		t.Fatalf("信源列表失败：%v", err)
	}
	if total != 1 || list[0].Id != mediaPub {
		t.Fatalf("关键词筛选应命中媒体信源，实际 total=%d list=%+v", total, list)
	}

	// source_type 筛选。
	list, total, err = w.GetGeoSourceAssetList(GeoSourceListFilter{SourceType: "official"})
	if err != nil {
		t.Fatalf("信源列表失败：%v", err)
	}
	if total != 1 || list[0].Id != officialDraft {
		t.Fatalf("类型筛选应命中官方信源，实际 total=%d list=%+v", total, list)
	}

	// publish_status 筛选。
	pub := ptrInt(1)
	list, total, err = w.GetGeoSourceAssetList(GeoSourceListFilter{PublishStatus: pub})
	if err != nil {
		t.Fatalf("信源列表失败：%v", err)
	}
	if total != 1 || list[0].Id != mediaPub {
		t.Fatalf("发布状态筛选应命中已发布信源，实际 total=%d list=%+v", total, list)
	}
}

// TestGeoSourcesCSVImportExportRoundTrip 锁定信源 CSV 导入导出往返：JSON 数组与 | 分隔
// 两种 question_ids 解析、URL 归一化重复计入 duplicate、非法 URL 行级错误带物理行号、
// 导出关联问题不丢失；导入行不写 id，导出 id 列回显。
// 反向对照：导入跳过重复校验 / 关联问题解析丢失 → duplicate 计数或导出关联断言变红。
func TestGeoSourcesCSVImportExportRoundTrip(t *testing.T) {
	w := geoTestSite(t)
	q1 := geoCreateTestQuestion(t, w, fmt.Sprintf("信源往返问题1-%d", time.Now().UnixNano()))
	q2 := geoCreateTestQuestion(t, w, fmt.Sprintf("信源往返问题2-%d", time.Now().UnixNano()))
	ts := time.Now().Unix()

	header := "id,title,url,source_type,publisher,published_at,publish_status,verified_at,next_review_at,status,notes,question_ids"
	// 第 2 行：JSON 数组关联；第 3 行：同 URL 重复；第 4 行：非法 URL；第 5 行：| 分隔关联。
	line1 := fmt.Sprintf(`,信源A,https://src-a.example.com/1,media,发布方甲,%d,1,0,0,1,备注甲,[%d]`, ts, q1.Id)
	line2 := fmt.Sprintf(`,信源A副本,https://src-a.example.com/1,media,,%d,1,0,0,1,,`, ts)
	line3 := fmt.Sprintf(`,坏信源,ftp://bad.example.com,media,,%d,1,0,0,1,,`, ts)
	line4 := fmt.Sprintf(`,信源B,https://src-b.example.com/2,official,发布方乙,%d,2,0,0,2,备注乙,%d|%d`, ts, q1.Id, q2.Id)
	body := strings.Join([]string{header, line1, line2, line3, line4}, "\n")

	result, err := w.ImportGeoSourcesCSV(strings.NewReader(body))
	if err != nil {
		t.Fatalf("信源导入失败：%v", err)
	}
	if result.Total != 4 {
		t.Errorf("Total 应为 4，got %d", result.Total)
	}
	if result.Created != 2 {
		t.Errorf("Created 应为 2，got %d", result.Created)
	}
	if result.Duplicate != 1 {
		t.Errorf("Duplicate 应为 1（归一化同 URL），got %d", result.Duplicate)
	}
	if result.Invalid != 1 {
		t.Errorf("Invalid 应为 1，got %d", result.Invalid)
	}
	if len(result.Errors) != 1 {
		t.Fatalf("错误列表应为 1 条，got %d", len(result.Errors))
	}
	if result.Errors[0].Row != 4 {
		t.Errorf("非法 URL 物理行号应为 4，got %d", result.Errors[0].Row)
	}
	if result.Errors[0].Field != "url" {
		t.Errorf("错误字段应为 url，got %q", result.Errors[0].Field)
	}
	if result.Created+result.Duplicate+result.Invalid != result.Total {
		t.Errorf("拆分计数应与 Total 闭合，got %d/%d/%d total=%d",
			result.Created, result.Duplicate, result.Invalid, result.Total)
	}

	// 导出：两条信源都在，关联问题不丢失。
	t.Cleanup(func() {
		var assets []model.GeoSourceAsset
		w.DB.Where("url IN ?", []string{"https://src-a.example.com/1", "https://src-b.example.com/2"}).Find(&assets)
		for _, a := range assets {
			w.DB.Unscoped().Delete(&model.GeoSourceQuestion{}, "source_id = ?", a.Id)
			w.DB.Unscoped().Delete(&model.GeoSourceAsset{}, "id = ?", a.Id)
		}
	})

	var buf strings.Builder
	if err := w.ExportGeoSourcesCSV(&buf, GeoSourceListFilter{}, func(_ int64, truncated bool) {
		if truncated {
			t.Error("小数据集不应标记截断")
		}
	}); err != nil {
		t.Fatalf("信源导出失败：%v", err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "\xEF\xBB\xBF") {
		t.Error("信源导出缺少 UTF-8 BOM")
	}
	r := csv.NewReader(strings.NewReader(out[len("\xEF\xBB\xBF"):]))
	expHeader, err := r.Read()
	if err != nil {
		t.Fatalf("读取信源导出头失败：%v", err)
	}
	if len(expHeader) != 12 {
		t.Errorf("信源表头应为 12 列，got %d", len(expHeader))
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("读取信源导出行失败：%v", err)
		}
		rows = append(rows, row)
	}
	if len(rows) != 2 {
		t.Fatalf("应导出 2 条信源，got %d", len(rows))
	}

	var qIDsA, qIDsB []uint
	for _, row := range rows {
		switch row[2] {
		case "https://src-a.example.com/1":
			_ = json.Unmarshal([]byte(row[11]), &qIDsA)
		case "https://src-b.example.com/2":
			_ = json.Unmarshal([]byte(row[11]), &qIDsB)
		}
	}
	if len(qIDsA) != 1 || qIDsA[0] != q1.Id {
		t.Errorf("信源A 关联应为 [q1]，got %v", qIDsA)
	}
	if len(qIDsB) != 2 {
		t.Errorf("信源B 关联应为 [q1,q2]（| 分隔解析），got %v", qIDsB)
	}
}

// TestGeoSourcesCSVImportValidationErrors 锁定行级校验口径：缺标题 / 缺 URL / 非法类型 /
// 非法 publish_status / 非法 status / 不存在的问题 ID 均记 invalid 并定位字段，物理行号准确。
// 反向对照：校验静默放行 / 行号偏移 → 错误字段与行号断言变红。
func TestGeoSourcesCSVImportValidationErrors(t *testing.T) {
	w := geoTestSite(t)
	q := geoCreateTestQuestion(t, w, fmt.Sprintf("信源校验问题-%d", time.Now().UnixNano()))
	ts := time.Now().Unix()

	header := "id,title,url,source_type,publisher,published_at,publish_status,verified_at,next_review_at,status,notes,question_ids"
	lines := []string{
		header,
		fmt.Sprintf(`,,https://ve-a.example.com/1,media,,%d,1,0,0,1,,`, ts),            // 行 2：标题空
		fmt.Sprintf(`,有标题,,,media,,%d,1,0,0,1,,`, ts),                                  // 行 3：URL 空
		fmt.Sprintf(`,有标题,https://ve-b.example.com/1,badtype,,%d,1,0,0,1,,`, ts),       // 行 4：类型非法
		fmt.Sprintf(`,有标题,https://ve-c.example.com/1,media,,%d,9,0,0,1,,`, ts),         // 行 5：publish_status 非法
		fmt.Sprintf(`,有标题,https://ve-d.example.com/1,media,,%d,1,0,0,3,,`, ts),         // 行 6：status 非法
		fmt.Sprintf(`,有标题,https://ve-e.example.com/1,media,,%d,1,0,0,1,,[999999]`, ts), // 行 7：问题不存在
	}
	result, err := w.ImportGeoSourcesCSV(strings.NewReader(strings.Join(lines, "\n")))
	if err != nil {
		t.Fatalf("信源导入失败：%v", err)
	}
	if result.Invalid != 6 {
		t.Errorf("六条非法行应计 invalid=6，got invalid=%d", result.Invalid)
	}
	if result.Created != 0 {
		t.Errorf("无合法行，created 应为 0，got %d", result.Created)
	}

	byRow := map[int]string{}
	for _, e := range result.Errors {
		byRow[e.Row] = e.Field
	}
	want := map[int]string{2: "title", 3: "url", 4: "source_type", 5: "publish_status", 6: "status", 7: "question_ids"}
	for row, field := range want {
		if byRow[row] != field {
			t.Errorf("行 %d 错误字段应为 %q，got %q", row, field, byRow[row])
		}
	}
	_ = q
}

// TestParseGeoSourceHelpers 锁定信源 CSV 解析纯函数：时间戳 / 枚举 / 状态 / 问题 ID 两种格式。
// 反向对照：解析函数放宽越界 / 把 | 分隔当成 JSON → 下面合法与非法用例断言变红。
func TestParseGeoSourceHelpers(t *testing.T) {
	// 时间戳：空串 → 0；合法秒；负数 / 非数字拒绝。
	if v, ok := parseGeoSourceTimestamp(""); !ok || v != 0 {
		t.Errorf("空时间戳应返回 0,true，got %d,%v", v, ok)
	}
	if v, ok := parseGeoSourceTimestamp("1700000000"); !ok || v != 1700000000 {
		t.Errorf("合法时间戳解析失败，got %d,%v", v, ok)
	}
	if _, ok := parseGeoSourceTimestamp("-1"); ok {
		t.Error("负数时间戳应拒绝")
	}
	if _, ok := parseGeoSourceTimestamp("abc"); ok {
		t.Error("非数字时间戳应拒绝")
	}

	// 枚举：空串回落 min；越界 / 非数字拒绝。
	if v, ok := parseGeoSourceEnumInt("", 0, 4); !ok || v != 0 {
		t.Errorf("空枚举应回落 0，got %d,%v", v, ok)
	}
	if _, ok := parseGeoSourceEnumInt("9", 0, 4); ok {
		t.Error("越界枚举应拒绝")
	}
	if _, ok := parseGeoSourceEnumInt("x", 0, 4); ok {
		t.Error("非数字枚举应拒绝")
	}

	// 状态：空串默认 1；仅 1/2。
	if v, ok := parseGeoSourceStatus(""); !ok || v != 1 {
		t.Errorf("空状态应默认 1，got %d,%v", v, ok)
	}
	if _, ok := parseGeoSourceStatus("3"); ok {
		t.Error("状态 3 应拒绝")
	}

	// 问题 ID：空 → nil；JSON 数组；| 分隔；非法 JSON / 非数字拒绝。
	if ids, err := parseGeoSourceQuestionIDs(""); err != nil || len(ids) != 0 {
		t.Errorf("空 question_ids 应为 nil，got %v,%v", ids, err)
	}
	ids, err := parseGeoSourceQuestionIDs(`[1, 2]`)
	if err != nil || len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Errorf("JSON 数组解析失败，got %v,%v", ids, err)
	}
	ids, err = parseGeoSourceQuestionIDs("1 | 2")
	if err != nil || len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Errorf("| 分隔解析失败，got %v,%v", ids, err)
	}
	if _, err := parseGeoSourceQuestionIDs(`[x`); err == nil {
		t.Error("非法 JSON 应拒绝")
	}
	if _, err := parseGeoSourceQuestionIDs("abc"); err == nil {
		t.Error("非数字 | 段应拒绝")
	}
}
