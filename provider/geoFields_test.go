package provider

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// ── 纯函数：字段合并 ──────────────────────────────────────────────────────

// 无同角色字段时新增 points/faq 两个系统字段。
// 反向对照：不新增、或把用户自建字段误标成系统字段，下面的 IsSystem 断言会变红。
func TestMergeGeoFieldsAddsMissingRoles(t *testing.T) {
	merged, res := mergeGeoFields(nil, defaultGeoFieldRoles)
	if len(merged) != 2 {
		t.Fatalf("应新增 2 个字段，实际 %#v", merged)
	}
	want := []struct{ fieldName, role string }{
		{"points", config.SchemaRolePoints},
		{"faq", config.SchemaRoleFaq},
	}
	for i, w := range want {
		f := merged[i]
		if f.FieldName != w.fieldName {
			t.Fatalf("merged[%d].FieldName = %q, want %q", i, f.FieldName, w.fieldName)
		}
		if f.Type != config.CustomFieldTypeTexts {
			t.Fatalf("merged[%d].Type = %q, want texts", i, f.Type)
		}
		if f.SchemaRole != w.role {
			t.Fatalf("merged[%d].SchemaRole = %q, want %q", i, f.SchemaRole, w.role)
		}
		if !f.IsSystem {
			t.Fatalf("本次新增的字段必须 IsSystem=true：%#v", f)
		}
	}
	if strings.Join(res.Added, ",") != "points,faq" {
		t.Fatalf("Added = %#v", res.Added)
	}
	if len(res.Skipped) != 0 || len(res.Conflicts) != 0 {
		t.Fatalf("初次补齐不应有 skipped/conflicts：%#v", res)
	}
}

// 已有任意字段名的合法 points/faq 字段时跳过，不重复新增，也不改其定义。
func TestMergeGeoFieldsSkipsExistingValidRole(t *testing.T) {
	existing := []config.CustomField{
		{Name: "要点", FieldName: "main_points", Type: config.CustomFieldTypeTexts, SchemaRole: config.SchemaRolePoints},
		{Name: "问答", FieldName: "faq_list", Type: config.CustomFieldTypeTexts, SchemaRole: config.SchemaRoleFaq},
	}
	merged, res := mergeGeoFields(existing, defaultGeoFieldRoles)
	if len(merged) != 2 {
		t.Fatalf("已存在合法角色字段不应重复新增，实际 %#v", merged)
	}
	if len(res.Added) != 0 {
		t.Fatalf("Added 应为空，实际 %#v", res.Added)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("Skipped 应有 2 条，实际 %#v", res.Skipped)
	}
	// 原字段保持用户自建状态，不被改成系统字段。
	for _, f := range merged {
		if f.IsSystem {
			t.Fatalf("用户自建字段不得被补齐器改成系统字段：%#v", f)
		}
	}
}

// 同角色但类型错误：记冲突，不转换类型、不删除、不追加第二个同角色字段。
func TestMergeGeoFieldsReportsTypeConflict(t *testing.T) {
	existing := []config.CustomField{
		{Name: "要点", FieldName: "points", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRolePoints},
	}
	merged, res := mergeGeoFields(existing, []string{config.SchemaRolePoints})
	if len(merged) != 1 {
		t.Fatalf("冲突时不追加第二个同角色字段，实际 %#v", merged)
	}
	if len(res.Conflicts) != 1 {
		t.Fatalf("Conflicts 应有 1 条，实际 %#v", res.Conflicts)
	}
	conflict := res.Conflicts[0]
	if !strings.Contains(conflict, "texts") || !strings.Contains(conflict, "text") {
		t.Fatalf("冲突信息应点出期望/实际类型：%s", conflict)
	}
	if merged[0].Type != config.CustomFieldTypeText {
		t.Fatal("类型错误的字段不得被自动转换")
	}
	if merged[0].IsSystem {
		t.Fatal("用户自建字段不得被改成系统字段")
	}
	if len(res.Added) != 0 {
		t.Fatalf("冲突角色不得再补新字段：%#v", res.Added)
	}
}

// 规范字段名被其它字段占用时，使用备选名 geo_points / geo_faqs，并保持同模块字段名唯一。
func TestMergeGeoFieldsUsesFallbackName(t *testing.T) {
	existing := []config.CustomField{
		{Name: "占用要点", FieldName: "points", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleProperty},
		{Name: "占用问答", FieldName: "faq", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleProperty},
	}
	merged, res := mergeGeoFields(existing, defaultGeoFieldRoles)
	if len(res.Added) != 2 {
		t.Fatalf("应新增 2 个备选名字段，实际 %#v", res.Added)
	}
	if res.Added[0] != "geo_points" || res.Added[1] != "geo_faqs" {
		t.Fatalf("备选名错误：%#v", res.Added)
	}
	names := map[string]struct{}{}
	for _, f := range merged {
		if _, ok := names[f.FieldName]; ok {
			t.Fatalf("字段名重复：%s", f.FieldName)
		}
		names[f.FieldName] = struct{}{}
	}
}

// 连续执行两次结果一致：第二次全部 skipped，不产生重复列或重复字段。
func TestMergeGeoFieldsIdempotent(t *testing.T) {
	merged1, res1 := mergeGeoFields(nil, defaultGeoFieldRoles)
	if len(res1.Added) != 2 {
		t.Fatalf("第一次应新增 2 个，实际 %#v", res1.Added)
	}
	merged2, res2 := mergeGeoFields(merged1, defaultGeoFieldRoles)
	if len(merged2) != 2 {
		t.Fatalf("重复执行不应产生重复字段，实际 %#v", merged2)
	}
	if len(res2.Added) != 0 {
		t.Fatalf("第二次不应再新增，实际 %#v", res2.Added)
	}
	if len(res2.Skipped) != 2 {
		t.Fatalf("第二次应全部 skipped，实际 %#v", res2.Skipped)
	}
}

// 未知角色返回错误，不静默跳过。
func TestMergeGeoFieldsRejectsUnknownRole(t *testing.T) {
	_, res := mergeGeoFields(nil, []string{"answer_block"})
	if len(res.Conflicts) != 1 {
		t.Fatalf("未知角色应记入 conflicts，实际 %#v", res.Conflicts)
	}
}

// ── 持久化路径（真实站点库；本地无库时 skip） ────────────────────────────

// 构造一个临时探针模型，返回模型与清理函数。
func newGeoProbeModule(t *testing.T, w *Website, fields []config.CustomField) (*model.Module, func()) {
	t.Helper()
	suffix := time.Now().UnixNano()
	tableName := fmt.Sprintf("zz_geo_field_%d", suffix)
	created, err := w.SaveModule(&request.ModuleRequest{
		TableName: tableName,
		UrlToken:  fmt.Sprintf("geo-field-%d", suffix),
		Title:     "GEO 字段探针",
		Name:      fmt.Sprintf("geoField%d", suffix),
		UpdateAll: true,
		Fields:    fields,
	})
	if err != nil {
		t.Skipf("测试库无法创建模型（会建扩展表），跳过：%v", err)
	}
	cleanup := func() {
		w.DeleteCacheModules()
		_ = w.DB.Unscoped().Delete(&model.Module{}, created.Id).Error
		_ = w.DB.Exec("DROP TABLE IF EXISTS `" + tableName + "`").Error
		_ = os.RemoveAll(w.GetTemplateDir() + "/" + tableName)
		w.DeleteCacheModules()
	}
	return created, cleanup
}

// EnsureModuleGeoFields 真实落库：首次补齐 points/faq，第二次幂等不重复。
func TestEnsureModuleGeoFieldsPersistsIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)
	created, cleanup := newGeoProbeModule(t, w, nil)
	defer cleanup()

	res1, err := w.EnsureModuleGeoFields(created.Id, nil)
	if err != nil {
		t.Fatalf("首次补齐失败：%v", err)
	}
	if len(res1.Added) != 2 {
		t.Fatalf("首次应新增 points/faq，实际 %#v", res1.Added)
	}

	var saved model.Module
	if err := w.DB.Where("`id` = ?", created.Id).Take(&saved).Error; err != nil {
		t.Fatalf("重查模型失败：%v", err)
	}
	byRole := map[string]config.CustomField{}
	for _, f := range saved.Fields {
		byRole[f.SchemaRole] = f
	}
	for _, role := range defaultGeoFieldRoles {
		f, ok := byRole[role]
		if !ok {
			t.Fatalf("补齐后缺少角色 %s 的字段", role)
		}
		if f.Type != config.CustomFieldTypeTexts || !f.IsSystem {
			t.Fatalf("角色 %s 字段定义不正确：%#v", role, f)
		}
	}

	res2, err := w.EnsureModuleGeoFields(created.Id, nil)
	if err != nil {
		t.Fatalf("二次补齐失败：%v", err)
	}
	if len(res2.Added) != 0 || len(res2.Skipped) != 2 {
		t.Fatalf("二次执行应幂等：added=%#v skipped=%#v", res2.Added, res2.Skipped)
	}
}

// 系统字段保护：SaveModule 全量提交时遗漏的系统字段由服务端保留；
// 修改系统字段的类型/角色/名称必须报错；DeleteModuleField 拒绝删除系统字段。
func TestSystemFieldProtection(t *testing.T) {
	w := newZeroValueTestSite(t)
	systemField := config.CustomField{
		Name: "核心要点", FieldName: "points", Type: config.CustomFieldTypeTexts,
		IsSystem: true, SchemaRole: config.SchemaRolePoints,
	}
	created, cleanup := newGeoProbeModule(t, w, []config.CustomField{systemField})
	defer cleanup()

	// ① 全量提交携带空字段列表：系统字段必须保留，不被旧前端/API 删掉。
	if _, err := w.SaveModule(&request.ModuleRequest{
		Id: created.Id, UpdateAll: true,
		TableName: created.TableName, UrlToken: created.UrlToken,
		Title: created.Title, Name: created.Name,
		Fields: []config.CustomField{},
	}); err != nil {
		t.Fatalf("空字段列表保存失败：%v", err)
	}
	var kept model.Module
	if err := w.DB.Where("`id` = ?", created.Id).Take(&kept).Error; err != nil {
		t.Fatalf("重查模型失败：%v", err)
	}
	if len(kept.Fields) != 1 || kept.Fields[0].FieldName != "points" || !kept.Fields[0].IsSystem {
		t.Fatalf("遗漏的系统字段未被保留：%#v", kept.Fields)
	}

	// ② 把系统字段类型改成 text：必须明确报错，且库里定义不变。
	changed := systemField
	changed.Type = config.CustomFieldTypeText
	if _, err := w.SaveModule(&request.ModuleRequest{
		Id: created.Id, UpdateAll: true,
		TableName: created.TableName, UrlToken: created.UrlToken,
		Title: created.Title, Name: created.Name,
		Fields: []config.CustomField{changed},
	}); err == nil {
		t.Fatal("修改系统字段类型必须报错，不能静默改库")
	}
	var unchanged model.Module
	if err := w.DB.Where("`id` = ?", created.Id).Take(&unchanged).Error; err != nil {
		t.Fatalf("重查模型失败：%v", err)
	}
	if unchanged.Fields[0].Type != config.CustomFieldTypeTexts {
		t.Fatalf("系统字段类型被错误改写：%#v", unchanged.Fields)
	}

	// ③ 同名字段但改了 field_name：同样拒绝，防止绕过系统字段定义保护。
	renamed := systemField
	renamed.FieldName = "points2"
	if _, err := w.SaveModule(&request.ModuleRequest{
		Id: created.Id, UpdateAll: true,
		TableName: created.TableName, UrlToken: created.UrlToken,
		Title: created.Title, Name: created.Name,
		Fields: []config.CustomField{renamed},
	}); err == nil {
		t.Fatal("修改系统字段的字段名必须报错")
	}

	// ④ 删除系统字段：拒绝，且不得 DROP COLUMN。
	if err := w.DeleteModuleField(created.Id, "points"); err == nil {
		t.Fatal("系统内置字段不可删除")
	}
	var afterDelete model.Module
	if err := w.DB.Where("`id` = ?", created.Id).Take(&afterDelete).Error; err != nil {
		t.Fatalf("重查模型失败：%v", err)
	}
	if len(afterDelete.Fields) != 1 || afterDelete.Fields[0].FieldName != "points" {
		t.Fatalf("删除被拒后字段仍应保留：%#v", afterDelete.Fields)
	}
}

// ── texts 条目序列化（与前端 serializer 对齐） ───────────────────────────

// GEO 写入条目：同时填 value 与 values、type 留空（历史纯文本），经 SyncValues 后仍能拿到文本；
// 只填 value 时由 SyncValues 补齐 values，防止多值序列化成空。
func TestGeoTextsEntrySyncValues(t *testing.T) {
	entry := config.CustomFieldTexts{Key: "", Value: "核心要点一", Values: []string{"核心要点一"}, Type: ""}
	entry.SyncValues()
	if entry.Value != "核心要点一" || len(entry.Values) != 1 || entry.Values[0] != "核心要点一" {
		t.Fatalf("value+values 条目规整错误：%#v", entry)
	}
	if entry.DisplayText() != "核心要点一" {
		t.Fatalf("DisplayText = %q, want 核心要点一", entry.DisplayText())
	}

	onlyValue := config.CustomFieldTexts{Key: "", Value: "核心要点二", Type: ""}
	onlyValue.SyncValues()
	if len(onlyValue.Values) != 1 || onlyValue.Values[0] != "核心要点二" {
		t.Fatalf("只填 value 时应补齐 values：%#v", onlyValue)
	}
	if onlyValue.DisplayText() != "核心要点二" {
		t.Fatalf("DisplayText = %q, want 核心要点二", onlyValue.DisplayText())
	}
}
