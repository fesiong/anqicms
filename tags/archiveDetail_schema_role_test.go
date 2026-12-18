package tags

import (
	"testing"

	"kandaoni.com/anqicms/config"
)

// 护栏：archiveDetail 的 schemaRole 过滤（模板取 FAQ / 参数字段靠它）。
//
// 为什么需要：模板要分开取「常见问题（faq）」和「技术参数（property）」，
// 唯一依据是模型上声明的 schema_role；没有过滤，模板只能按类型猜，猜错就会把
// 普通 texts 字段当 FAQ 输出。
//
// 另一个硬约束：过滤结果必须是**切片**。map 形态下 {% for f in extras %} 迭代到的是
// key 字符串，{{f.Name}} 在运行期才报「can't access a field by name on type string」，
// 模板解析测试抓不到 —— 这条必须由单测钉死。
//
// 反向对照：校验器要能抓住「漏过滤」「过滤写反」「返回 map」三种坏实现。

func TestFilterArchiveExtrasBySchemaRole(t *testing.T) {
	fields := map[string]*config.CustomField{
		"faq": {
			Name: "常见问题", FieldName: "faq", Type: config.CustomFieldTypeTexts,
			SchemaRole: config.SchemaRoleFaq,
			Value:      []config.CustomFieldTexts{{Key: "问？", Value: "答", Values: []string{"答"}}},
		},
		"material": {
			Name: "材质", FieldName: "material", Type: config.CustomFieldTypeText,
			SchemaRole: config.SchemaRoleProperty, Value: "304不锈钢",
		},
		"plain": {
			Name: "备注", FieldName: "plain", Type: config.CustomFieldTypeText, Value: "普通字段",
		},
	}

	faq := filterArchiveExtrasBySchemaRole(fields, config.SchemaRoleFaq)
	if len(faq) != 1 {
		t.Fatalf("faq 过滤应命中 1 个字段，实际 %d 个：%#v", len(faq), faq)
	}
	if faq[0].FieldName != "faq" {
		t.Fatalf("faq 过滤命中了错误字段：%s", faq[0].FieldName)
	}
	// 过滤结果必须带 SchemaRole，否则模板没法二次确认字段角色。
	if faq[0].SchemaRole != config.SchemaRoleFaq {
		t.Fatalf("过滤结果必须保留 SchemaRole，实际 %q", faq[0].SchemaRole)
	}
	// 值必须原样带出，否则模板拿到的是空字段。
	if texts, ok := faq[0].Value.([]config.CustomFieldTexts); !ok || len(texts) != 1 || texts[0].Key != "问？" {
		t.Fatalf("过滤结果必须保留字段值，实际 %#v", faq[0].Value)
	}

	property := filterArchiveExtrasBySchemaRole(fields, config.SchemaRoleProperty)
	if len(property) != 1 || property[0].FieldName != "material" {
		t.Fatalf("property 过滤应命中 material，实际 %#v", property)
	}

	// 没标 schema_role 的字段不能被任何角色命中。
	if got := filterArchiveExtrasBySchemaRole(fields, ""); got != nil {
		t.Fatalf("空角色必须返回 nil，实际 %#v", got)
	}
	if got := filterArchiveExtrasBySchemaRole(fields, "howto_steps"); len(got) != 0 {
		t.Fatalf("不存在的角色应返回空，实际 %#v", got)
	}

	// 顺序必须稳定（map 迭代随机）：两个同角色字段应按 field_name 排序。
	multi := map[string]*config.CustomField{
		"b": {FieldName: "b", SchemaRole: config.SchemaRoleFaq},
		"a": {FieldName: "a", SchemaRole: config.SchemaRoleFaq},
		"c": {FieldName: "c", SchemaRole: config.SchemaRoleFaq},
	}
	for i := 0; i < 20; i++ {
		got := filterArchiveExtrasBySchemaRole(multi, config.SchemaRoleFaq)
		if len(got) != 3 || got[0].FieldName != "a" || got[1].FieldName != "b" || got[2].FieldName != "c" {
			t.Fatalf("过滤顺序不稳定：%s,%s,%s", got[0].FieldName, got[1].FieldName, got[2].FieldName)
		}
	}
}

// property 角色必须丢掉空值字段。
//
// 模板用 {% if props %} 判断"有没有参数表"，如果空值字段还在，表会渲染成
// 一堆「参数项 / 空格子」；JSON-LD 侧 jsonLdScalarText 同样跳过空值，
// 两边口径必须一致，否则页面上有的参数结构化数据里没有。
func TestFilterArchiveExtrasSkipsEmptyPropertyValues(t *testing.T) {
	fields := map[string]*config.CustomField{
		"filled": {FieldName: "filled", Name: "材质", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleProperty, Value: "304不锈钢"},
		"blank":  {FieldName: "blank", Name: "备注", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleProperty, Value: "   "},
		"empty":  {FieldName: "empty", Name: "MOQ", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleProperty, Value: ""},
		"nil":    {FieldName: "nil", Name: "起订量", Type: config.CustomFieldTypeNumber, SchemaRole: config.SchemaRoleProperty, Value: nil},
		"zero":   {FieldName: "zero", Name: "层数", Type: config.CustomFieldTypeNumber, SchemaRole: config.SchemaRoleProperty, Value: int64(0)},
	}
	got := filterArchiveExtrasBySchemaRole(fields, config.SchemaRoleProperty)
	if len(got) != 1 || got[0].FieldName != "filled" {
		t.Fatalf("property 过滤应只保留有值的字段，实际 %#v", got)
	}

	// faq/points 这类复合角色不按空值过滤：它们的"空"取决于条目内容，由模板判断。
	faq := map[string]*config.CustomField{
		"faq": {FieldName: "faq", Name: "常见问题", Type: config.CustomFieldTypeTexts, SchemaRole: config.SchemaRoleFaq, Value: []config.CustomFieldTexts{}},
	}
	if got := filterArchiveExtrasBySchemaRole(faq, config.SchemaRoleFaq); len(got) != 1 {
		t.Fatalf("faq 角色不应按空值过滤，实际 %#v", got)
	}
}

// points 角色（模板专用）必须能取到要点字段。
//
// points 没有对应的 JSON-LD 节点，但模板要靠它把「要点列表」和 FAQ 字段分开取；
// 过滤认不得这个角色，模板就只能按类型猜，猜错就把 FAQ 当要点输出。
func TestFilterArchiveExtrasSupportsPointsRole(t *testing.T) {
	fields := map[string]*config.CustomField{
		"points": {
			FieldName: "points", Name: "核心要点", Type: config.CustomFieldTypeTexts,
			SchemaRole: config.SchemaRolePoints,
			Value:      []config.CustomFieldTexts{{Key: "提高生产效率", Value: "自动化流水线", Values: []string{"自动化流水线"}}},
		},
		"faq": {FieldName: "faq", Name: "常见问题", Type: config.CustomFieldTypeTexts, SchemaRole: config.SchemaRoleFaq},
	}
	got := filterArchiveExtrasBySchemaRole(fields, config.SchemaRolePoints)
	if len(got) != 1 || got[0].FieldName != "points" {
		t.Fatalf("points 过滤应只命中要点字段，实际 %#v", got)
	}
	if got[0].SchemaRole != config.SchemaRolePoints {
		t.Fatalf("过滤结果必须保留 SchemaRole，实际 %q", got[0].SchemaRole)
	}
	texts, ok := got[0].Value.([]config.CustomFieldTexts)
	if !ok || len(texts) != 1 || texts[0].Key != "提高生产效率" {
		t.Fatalf("过滤结果必须保留条目内容，实际 %#v", got[0].Value)
	}
}

// 边界输入：大小写/空格、nil 字段、nil map 都不能让过滤崩掉或漏命中。
//
// 这一组断言本身就是反向对照的抓手：任何「忽略大小写」「直接比较原串」
// 「不判空」的实现改坏后，下面至少有一条会变红。
func TestFilterArchiveExtrasBySchemaRoleEdgeCases(t *testing.T) {
	fields := map[string]*config.CustomField{
		"faq":  {FieldName: "faq", SchemaRole: " FAQ "},
		"nil":  nil,
		"none": {FieldName: "none"},
	}

	// 角色大小写与空格不应影响命中。
	got := filterArchiveExtrasBySchemaRole(fields, "faq")
	if len(got) != 1 || got[0].FieldName != "faq" {
		t.Fatalf("角色大小写/空格应不影响命中，实际 %#v", got)
	}
	// nil map 与空角色都返回 nil（模板据此判定「没有这类字段」）。
	if got := filterArchiveExtrasBySchemaRole(nil, "faq"); got != nil {
		t.Fatalf("nil map 应返回 nil，实际 %#v", got)
	}
	if got := filterArchiveExtrasBySchemaRole(fields, "  "); got != nil {
		t.Fatalf("空白角色应返回 nil，实际 %#v", got)
	}
	// 没有标 schema_role 的字段不能被命中。
	if got := filterArchiveExtrasBySchemaRole(fields, "faq"); len(got) != 1 {
		t.Fatalf("未标角色的字段不应被命中，实际 %#v", got)
	}
}
