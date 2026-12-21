package provider

import (
	"os"
	"strings"
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// schema_role 必须与字段类型匹配，否则忽略。反向对照：若这里不做类型校验，
// image/texts 会被当成 property/faq 输出，下面的 "" 期望就会变红。
func TestJsonLdNormalizeSchemaRole(t *testing.T) {
	cases := []struct {
		name  string
		field *config.CustomField
		want  string
	}{
		{"property-text", &config.CustomField{Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleProperty}, config.SchemaRoleProperty},
		{"property-number", &config.CustomField{Type: config.CustomFieldTypeNumber, SchemaRole: config.SchemaRoleProperty}, config.SchemaRoleProperty},
		{"property-select", &config.CustomField{Type: config.CustomFieldTypeSelect, SchemaRole: config.SchemaRoleProperty}, config.SchemaRoleProperty},
		{"property-image-rejected", &config.CustomField{Type: config.CustomFieldTypeImage, SchemaRole: config.SchemaRoleProperty}, ""},
		{"property-texts-rejected", &config.CustomField{Type: config.CustomFieldTypeTexts, SchemaRole: config.SchemaRoleProperty}, ""},
		{"property-timeline-rejected", &config.CustomField{Type: config.CustomFieldTypeTimeline, SchemaRole: config.SchemaRoleProperty}, ""},
		{"faq-texts", &config.CustomField{Type: config.CustomFieldTypeTexts, SchemaRole: config.SchemaRoleFaq}, config.SchemaRoleFaq},
		{"faq-text-rejected", &config.CustomField{Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleFaq}, ""},
		{"howto-timeline", &config.CustomField{Type: config.CustomFieldTypeTimeline, SchemaRole: config.SchemaRoleHowToSteps}, config.SchemaRoleHowToSteps},
		{"howto-text-rejected", &config.CustomField{Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleHowToSteps}, ""},
		{"points-texts", &config.CustomField{Type: config.CustomFieldTypeTexts, SchemaRole: config.SchemaRolePoints}, config.SchemaRolePoints},
		{"points-text-rejected", &config.CustomField{Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRolePoints}, ""},
		{"role-case-insensitive", &config.CustomField{Type: config.CustomFieldTypeText, SchemaRole: " PROPERTY "}, config.SchemaRoleProperty},
		{"empty-role", &config.CustomField{Type: config.CustomFieldTypeText}, ""},
		{"nil-field", nil, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jsonLdNormalizeSchemaRole(tc.field); got != tc.want {
				t.Fatalf("jsonLdNormalizeSchemaRole(%+v) = %q, want %q", tc.field, got, tc.want)
			}
		})
	}
}

// additionalProperty 只收 schema_role=property 且值非空的标量字段。
// 反向对照：删掉 role 判断，plain 会混进来；删掉空值判断，blank/zero 会混进来。
func TestBuildJsonLdPropertyValuesSkipsUnmarkedAndEmpty(t *testing.T) {
	extra := map[string]*config.CustomField{
		"material": {FieldName: "material", Name: "材质", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleProperty, Value: " 304不锈钢 "},
		"moq":      {FieldName: "moq", Name: "MOQ", Type: config.CustomFieldTypeNumber, SchemaRole: config.SchemaRoleProperty, Value: int64(100)},
		"zero":     {FieldName: "zero", Name: "起订量", Type: config.CustomFieldTypeNumber, SchemaRole: config.SchemaRoleProperty, Value: int64(0)},
		"blank":    {FieldName: "blank", Name: "备注", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleProperty, Value: "   "},
		"cover":    {FieldName: "cover", Name: "图片", Type: config.CustomFieldTypeImage, SchemaRole: config.SchemaRoleProperty, Value: []string{"a.png"}},
		"plain":    {FieldName: "plain", Name: "内部备注", Type: config.CustomFieldTypeText, Value: "不该输出"},
	}

	props := buildJsonLdPropertyValues(extra)
	if len(props) != 2 {
		t.Fatalf("additionalProperty 数量 = %d, want 2（只有 material/moq）: %#v", len(props), props)
	}
	// 顺序按 field_name 固定：material < moq。
	if props[0]["name"] != "材质" || props[0]["value"] != "304不锈钢" {
		t.Fatalf("props[0] = %#v, want 材质=304不锈钢（值要 trim）", props[0])
	}
	if props[1]["name"] != "MOQ" || props[1]["value"] != "100" {
		t.Fatalf("props[1] = %#v, want MOQ=100（数字转字符串）", props[1])
	}
	for _, prop := range props {
		if prop["@type"] != "PropertyValue" {
			t.Fatalf("@type = %v, want PropertyValue", prop["@type"])
		}
	}
}

// FAQ 来自 schema_role=faq 的 texts 字段：key=问题，value=答案。
// 反向对照：不跳过空问题/空答案时，条目数会变成 4；不校验 role 时，普通 texts 也会被算进来。
func TestJsonLdFaqItemsFromTexts(t *testing.T) {
	defs := []*config.CustomField{
		{
			FieldName:  "faq",
			Name:       "常见问题",
			Type:       config.CustomFieldTypeTexts,
			SchemaRole: config.SchemaRoleFaq,
			Value: []config.CustomFieldTexts{
				{Key: " 问一 ", Value: " 答一 "},
				{Key: "问二", Value: ""},
				{Key: "", Value: "答三"},
				{Key: "问四", Value: "答四", Type: "textarea", Values: []string{"答四"}},
			},
		},
		{
			// 没标记的 texts 字段不能进 FAQPage
			FieldName: "spec",
			Name:      "参数",
			Type:      config.CustomFieldTypeTexts,
			Value:     []config.CustomFieldTexts{{Key: "功率", Value: "800W"}},
		},
	}

	items := jsonLdFaqItemsFromFields(defs, func(field *config.CustomField) interface{} {
		return field.Value
	})
	if len(items) != 2 {
		t.Fatalf("FAQ 条目数 = %d, want 2（空答案/空问题/未标记字段都要跳过）: %#v", len(items), items)
	}
	if items[0].Question != "问一" || items[0].Answer != "答一" {
		t.Fatalf("items[0] = %#v, want 问一/答一（要 trim）", items[0])
	}
	if items[1].Question != "问四" || items[1].Answer != "答四" {
		t.Fatalf("items[1] = %#v, want 问四/答四（多值 texts 取展示文本）", items[1])
	}

	// 分类/单页的 extra 里 texts 是 JSON 字符串，同样要能解析。
	fromJSON := jsonLdFaqItemsFromFields(defs[:1], func(field *config.CustomField) interface{} {
		return `[{"key":"从 JSON 来","value":"答案在这里"}]`
	})
	if len(fromJSON) != 1 || fromJSON[0].Question != "从 JSON 来" {
		t.Fatalf("JSON 字符串形态解析失败: %#v", fromJSON)
	}
}

// points 是模板侧专用角色：normalize 识别它，但所有 JSON-LD builder 都不产出节点。
// 反向对照：任一 builder 放宽 role 判断，下面的非空断言就会变红。
func TestJsonLdBuildersIgnorePointsRole(t *testing.T) {
	defs := []*config.CustomField{
		{FieldName: "points", Name: "核心要点", Type: config.CustomFieldTypeTexts, SchemaRole: config.SchemaRolePoints,
			Value: []config.CustomFieldTexts{{Key: "要点", Value: "要点内容"}}},
	}
	if items := jsonLdFaqItemsFromFields(defs, func(f *config.CustomField) interface{} { return f.Value }); len(items) != 0 {
		t.Fatalf("points 字段不得进入 FAQPage：%#v", items)
	}
	if props := buildJsonLdPropertyValues(map[string]*config.CustomField{"points": defs[0]}); len(props) != 0 {
		t.Fatalf("points 字段不得进入 additionalProperty：%#v", props)
	}
	if steps := buildJsonLdHowToStepsFromFields(defs, func(f *config.CustomField) interface{} { return f.Value }); len(steps) != 0 {
		t.Fatalf("points 字段不得进入 HowTo.step：%#v", steps)
	}
}

func TestBuildFaqPageJsonLd(t *testing.T) {
	webInfo := &response.WebInfo{CanonicalUrl: "https://example.com/a/1"}
	if got := buildFaqPageJsonLd(nil, webInfo); got != nil {
		t.Fatalf("没有问答时不能输出 FAQPage，实际 %#v", got)
	}

	got := buildFaqPageJsonLd([]jsonLdFaqItem{{Question: "问", Answer: "答"}}, webInfo)
	if got == nil {
		t.Fatal("有问答时必须输出 FAQPage")
	}
	if got["@type"] != "FAQPage" {
		t.Fatalf("@type = %v, want FAQPage", got["@type"])
	}
	if got["@id"] != "https://example.com/a/1#faq" {
		t.Fatalf("@id = %v, want 宿主页 + #faq", got["@id"])
	}
	main, ok := got["mainEntity"].([]interface{})
	if !ok || len(main) != 1 {
		t.Fatalf("mainEntity 结构不对: %#v", got["mainEntity"])
	}
	question, ok := main[0].(iris.Map)
	if !ok {
		t.Fatalf("question 类型异常: %T", main[0])
	}
	if question["name"] != "问" {
		t.Fatalf("question.name = %v, want 问", question["name"])
	}
}

// 空壳闸门：这些类型需要专属数据，没数据时必须返回 nil（调用方回落 Article/Product），
// 不能输出只有 name 的 HowTo/Recipe 节点。
func TestBuildDetailJsonLdRejectsShellTypes(t *testing.T) {
	w := &Website{
		System:      &config.SystemConfig{},
		Contact:     &config.ContactConfig{},
		PluginJsonLd: &config.PluginJsonLdConfig{},
	}
	archive := &model.Archive{Title: "标题", Description: "描述"}
	webInfo := &response.WebInfo{CanonicalUrl: "https://example.com/a/1"}

	for _, typ := range []string{"HowTo", "FAQPage", "Recipe", "Course", "Event", "Person", "Place"} {
		if got := w.buildDetailJsonLd(typ, archive, webInfo, nil, nil, nil); got != nil {
			t.Fatalf("%s 没有专属数据时必须返回 nil（不能输出空壳），实际 %#v", typ, got)
		}
	}

	// 正向对照：Article 仍要正常输出，否则上面的断言可能因为函数整体坏掉而空转。
	got := w.buildDetailJsonLd("Article", archive, webInfo, nil, nil, nil)
	if got == nil || got["headline"] != "标题" {
		t.Fatalf("Article 主实体输出异常: %#v", got)
	}
}

// 作者资质：真实用户优先，用户的 jobTitle/url/description 都要带上；
// 站点级 AuthorJobTitle 只在回落全站作者时生效，不能串到真实用户身上。
func TestBuildJsonLdAuthorNodeCarriesQualification(t *testing.T) {
	setting := &config.PluginJsonLdConfig{Author: "站点小编", AuthorJobTitle: "主编"}
	user := &model.User{
		RealName:  "张三",
		JobTitle:  "高级工程师",
		Introduce: "十年建材行业经验",
		Link:      "https://example.com/people/zhangsan",
		AvatarURL: "/uploads/a.png",
	}

	got := buildJsonLdAuthorNode(setting, user)
	if got["jobTitle"] != "高级工程师" {
		t.Fatalf("用户 jobTitle = %v, want 高级工程师", got["jobTitle"])
	}
	if got["description"] != "十年建材行业经验" {
		t.Fatalf("用户 description = %v", got["description"])
	}
	if got["url"] != "https://example.com/people/zhangsan" {
		t.Fatalf("用户 url = %v", got["url"])
	}
	if got["jobTitle"] == setting.AuthorJobTitle {
		t.Fatal("真实用户的职务被全站兜底覆盖了")
	}

	// 用户没填职务时不能凭空用站点职务（那是另一个人的资质）。
	noTitle := buildJsonLdAuthorNode(setting, &model.User{RealName: "李四"})
	if _, ok := noTitle["jobTitle"]; ok {
		t.Fatalf("用户未填职务时不该输出 jobTitle: %#v", noTitle)
	}

	// 查不到用户才回落全站作者，此时才带站点职务。
	fallback := buildJsonLdAuthorNode(setting, nil)
	if fallback["jobTitle"] != "主编" {
		t.Fatalf("全站作者 jobTitle = %v, want 主编", fallback["jobTitle"])
	}
}

// 接线护栏：schema_role 字段必须真的被详情页读取并输出，
// 旧版 jsonld="faqs" 的兼容路径必须彻底移除（用户已确认不做兼容）。
func TestJsonLdWiresSchemaFields(t *testing.T) {
	src, err := os.ReadFile("jsonLd.go")
	if err != nil {
		t.Fatalf("读取 jsonLd.go 失败: %v", err)
	}
	text := string(src)
	for _, want := range []string{
		"extra := w.jsonLdArchiveExtra(archive)",
		"buildFaqPageJsonLd(jsonLdFaqItems(extra), webInfo)",
		"buildJsonLdPropertyValues(extra)",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("jsonLd.go 缺少接线 %q，自定义字段不会进入结构化数据", want)
		}
	}

	tagsSrc, err := os.ReadFile("../tags/archiveList.go")
	if err != nil {
		t.Fatalf("读取 archiveList.go 失败: %v", err)
	}
	if strings.Contains(string(tagsSrc), `ViewData("faqs"`) {
		t.Fatal("旧版 jsonld=\"faqs\" 路径仍在，会与新 FAQ 节点重复")
	}
}
