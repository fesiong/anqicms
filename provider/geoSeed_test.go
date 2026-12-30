package provider

import (
	"reflect"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
)

// 确认后用户要能回看「每个字段当初选了哪份旧配置」：选择必须和值一起落进配置，
// 不能只留 SeedsResolved=true 一句结论。跳过的字段也要留下所选来源，否则无法解释
// 为什么这一项没跟着迁移。
func TestApplyGeoSeedRecordsPerFieldChoices(t *testing.T) {
	w := &Website{
		System: &config.SystemConfig{
			SiteName: "系统站点名",
			BaseUrl:  "https://system.example.com",
		},
		PluginJsonLd: &config.PluginJsonLdConfig{
			OrganizationLegalName: "结构化全称有限公司",
			StreetAddress:         "结构化路 9 号",
		},
		PluginGeo: &config.PluginGeoConfig{},
	}

	skipped, err := w.ApplyGeoSeed(map[string]string{
		"name":           "system",
		"legal_name":     "json_ld",
		"telephone":      "contact", // Contact 为 nil：该来源为空，应跳过
		"street_address": "json_ld",
	}, time.Now().Unix())
	if err != nil {
		t.Fatalf("应用迁移失败：%v", err)
	}
	if !reflect.DeepEqual(skipped, []string{"telephone"}) {
		t.Fatalf("跳过的字段不符：%#v", skipped)
	}

	wantChoices := map[string]string{
		"name":           "system",
		"legal_name":     "json_ld",
		"telephone":      "contact",
		"street_address": "json_ld",
	}
	if !reflect.DeepEqual(w.PluginGeo.SeedChoices, wantChoices) {
		t.Fatalf("逐字段来源未记录：%#v", w.PluginGeo.SeedChoices)
	}
	if !reflect.DeepEqual(w.PluginGeo.SeedSkipped, []string{"telephone"}) {
		t.Fatalf("跳过字段未记录：%#v", w.PluginGeo.SeedSkipped)
	}
	// 跳过字段的实体值不能被清空，其余按所选来源写入。
	if w.PluginGeo.Name != "系统站点名" || w.PluginGeo.LegalName != "结构化全称有限公司" {
		t.Fatalf("写入值不符：name=%q legal_name=%q", w.PluginGeo.Name, w.PluginGeo.LegalName)
	}
	if w.PluginGeo.Telephone != "" {
		t.Fatalf("跳过字段不该写入值：%q", w.PluginGeo.Telephone)
	}
	if !w.PluginGeo.SeedsResolved {
		t.Fatal("应标记迁移已确认")
	}
}
