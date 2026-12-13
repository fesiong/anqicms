package provider

import (
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// HowTo 的步骤来源是 schema_role=howto_steps 的 timeline 字段。
//
// 两条硬约束：
//  1. 只认标记过且类型为 timeline 的字段 —— 同模块可能有「发展历程」「制作步骤」
//     两个 timeline，自动取第一个会把公司年表输出成操作步骤，且不报错；
//  2. 只输出真实数据 —— status（已完成/进行中）是自由文本、不是 schema 字段，
//     extra 里可能是内部标识，都不能 dump 出去。
//
// 反向对照：把 status/extra 加进 step，TestJsonLdTimelineStepsMappingInProgress
// 的「不得出现 status」断言立即变红。
func TestJsonLdTimelineStepsMapping(t *testing.T) {
	timeline := config.TimelineField{
		Items: []config.TimelineField{
			{
				Title:   " 备料 ",
				Content: "<p>洗净<b>切块</b></p>",
				Status:  "已完成",
				Images:  []string{"https://cdn.example.com/a.jpg", "https://cdn.example.com/b.jpg"},
				Extra:   map[string]string{"internal": "x"},
			},
			{
				// 标题留空、只写了内容：名称用正文截断兜底，不能整条丢掉。
				Content: "<b>焯水</b>两分钟",
				Images:  []string{"/uploads/relative.jpg"},
			},
			{
				// 完全空行不产出步骤。
				Title: "   ",
			},
		},
	}

	steps := jsonLdTimelineSteps(timeline)
	if len(steps) != 2 {
		t.Fatalf("应输出 2 个步骤（空行跳过），实际 %d：%#v", len(steps), steps)
	}

	first := steps[0]
	if first["@type"] != "HowToStep" {
		t.Errorf("step @type = %v, want HowToStep", first["@type"])
	}
	if first["name"] != "备料" {
		t.Errorf("step name = %v, want 备料（trim）", first["name"])
	}
	if first["text"] != "洗净 切块" {
		t.Errorf("step text = %v, want 去掉 HTML 后的「洗净 切块」", first["text"])
	}
	if first["image"] != "https://cdn.example.com/a.jpg" {
		t.Errorf("step image 应取第一张绝对地址，实际 %v", first["image"])
	}
	if _, ok := first["status"]; ok {
		t.Error("status 是自由文本不是 schema 字段，不能输出")
	}
	if _, ok := first["extra"]; ok {
		t.Error("extra 可能含内部标识，不能输出")
	}

	second := steps[1]
	if second["name"] != "焯水 两分钟" {
		t.Errorf("无标题时 name 应用正文兜底，实际 %v", second["name"])
	}
	if _, ok := second["image"]; ok {
		t.Errorf("相对路径图片拼不出可信 URL，应跳过，实际 %v", second["image"])
	}
}

// 根节点没有 items 时，timeline 本身视为单步（后台只填了一行、没建子项）。
func TestJsonLdTimelineStepsSingleRoot(t *testing.T) {
	steps := jsonLdTimelineSteps(config.TimelineField{Title: "开机", Content: "按下电源"})
	if len(steps) != 1 || steps[0]["name"] != "开机" {
		t.Fatalf("根节点应折成单步，实际 %#v", steps)
	}

	if got := jsonLdTimelineSteps(config.TimelineField{}); got != nil {
		t.Fatalf("空 timeline 必须返回 nil，实际 %#v", got)
	}
}

// 只认 howto_steps 标记；两个都标记时按 field_name 排序取第一个，保证输出确定。
func TestBuildJsonLdHowToStepsFromFieldsIsDeterministic(t *testing.T) {
	defs := []*config.CustomField{
		{FieldName: "a_steps", Type: config.CustomFieldTypeTimeline, SchemaRole: config.SchemaRoleHowToSteps, Value: config.TimelineField{Title: "第一步A"}},
		{FieldName: "b_steps", Type: config.CustomFieldTypeTimeline, SchemaRole: config.SchemaRoleHowToSteps, Value: config.TimelineField{Title: "第一步B"}},
		{FieldName: "c_history", Type: config.CustomFieldTypeTimeline, Value: config.TimelineField{Title: "不是步骤"}},
		{FieldName: "d_text", Type: config.CustomFieldTypeText, SchemaRole: config.SchemaRoleHowToSteps, Value: "类型不对"},
	}
	get := func(f *config.CustomField) interface{} { return f.Value }

	steps := buildJsonLdHowToStepsFromFields(defs, get)
	if len(steps) != 1 || steps[0]["name"] != "第一步A" {
		t.Fatalf("应只取排在最前的 howto_steps 字段，实际 %#v", steps)
	}

	// map 值（分类 categories.extra 从 JSON 反序列化后是 map）也要能解析。
	asMap := buildJsonLdHowToStepsFromFields([]*config.CustomField{{
		FieldName:  "steps",
		Type:       config.CustomFieldTypeTimeline,
		SchemaRole: config.SchemaRoleHowToSteps,
		Value: map[string]interface{}{
			"items": []interface{}{
				map[string]interface{}{"title": "拆箱", "content": "<p>取出主机</p>"},
			},
		},
	}}, get)
	if len(asMap) != 1 || asMap[0]["name"] != "拆箱" {
		t.Fatalf("map 形态的 timeline 应能解析，实际 %#v", asMap)
	}
}

// 接线：详情页配了 HowTo 且有标记字段 → 输出 HowTo；没有数据 → 返回 nil 由调用方回落。
func TestBuildDetailJsonLdHowToUsesTaggedTimeline(t *testing.T) {
	w := &Website{
		System:       &config.SystemConfig{},
		Contact:      &config.ContactConfig{},
		PluginJsonLd: &config.PluginJsonLdConfig{},
	}
	archive := &model.Archive{Title: "304 不锈钢管安装", Description: "安装说明"}
	webInfo := &response.WebInfo{CanonicalUrl: "https://example.com/a/1"}

	extra := map[string]*config.CustomField{
		"steps": {
			Name:       "安装步骤",
			FieldName:  "steps",
			Type:       config.CustomFieldTypeTimeline,
			SchemaRole: config.SchemaRoleHowToSteps,
			Value: config.TimelineField{Items: []config.TimelineField{
				{Title: "测量", Content: "量好尺寸"},
				{Title: "固定", Content: "打孔固定"},
			}},
		},
	}

	got := w.buildDetailJsonLd("HowTo", archive, webInfo, nil, nil, extra)
	if got == nil {
		t.Fatal("有 howto_steps 数据时应输出 HowTo 节点")
	}
	if got["@type"] != "HowTo" {
		t.Errorf("@type = %v, want HowTo", got["@type"])
	}
	if got["name"] != archive.Title {
		t.Errorf("name = %v, want %q", got["name"], archive.Title)
	}
	steps, ok := got["step"].([]iris.Map)
	if !ok || len(steps) != 2 {
		t.Fatalf("step 应为 2 条，实际 %#v", got["step"])
	}
	if got["description"] != archive.Description {
		t.Errorf("公共字段 description 缺失：%#v", got)
	}

	// 反向：没有标记字段（或字段为空）时不得产出空壳 HowTo。
	if shell := w.buildDetailJsonLd("HowTo", archive, webInfo, nil, nil, nil); shell != nil {
		t.Fatalf("无数据时必须返回 nil，实际 %#v", shell)
	}
	empty := map[string]*config.CustomField{
		"steps": {FieldName: "steps", Type: config.CustomFieldTypeTimeline, SchemaRole: config.SchemaRoleHowToSteps},
	}
	if shell := w.buildDetailJsonLd("HowTo", archive, webInfo, nil, nil, empty); shell != nil {
		t.Fatalf("timeline 为空时必须返回 nil，实际 %#v", shell)
	}
}

// 单页/分类配了 HowTo 等「必须有专属数据」的类型但没有数据时，回落 WebPage，
// 不能输出一个只有 name/url 的 HowTo。反向对照：让 shouldFallback 恒 false，
// 下面第三条断言变红。
func TestJsonLdPageSchemaTypeFallsBackWithoutData(t *testing.T) {
	if got := jsonLdPageSchemaTypeOrFallback("HowTo", true); got != "HowTo" {
		t.Errorf("有数据时应保留 HowTo，实际 %q", got)
	}
	if got := jsonLdPageSchemaTypeOrFallback("HowTo", false); got != "WebPage" {
		t.Errorf("无数据时应回落 WebPage，实际 %q", got)
	}
	if got := jsonLdPageSchemaTypeOrFallback("Recipe", false); got != "WebPage" {
		t.Errorf("Recipe 无数据也应回落，实际 %q", got)
	}
	// AboutPage/ContactPage 不是「专属数据」类型，不能被这条规则改写。
	if got := jsonLdPageSchemaTypeOrFallback("AboutPage", false); got != "AboutPage" {
		t.Errorf("AboutPage 不应受专属数据闸门影响，实际 %q", got)
	}
	if got := jsonLdPageSchemaTypeOrFallback("WebPage", false); got != "WebPage" {
		t.Errorf("WebPage 应原样返回，实际 %q", got)
	}
}
