package provider

import (
	"encoding/json"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 迁移应用必须真的落进 settings 表：只改内存的话接口会「成功」返回，
// 重启后配置全丢 —— 这种静默失效靠读代码看不出来，只能真的写一遍再读回来。
//
// 测试直接操作开发库，所以结束时无条件恢复原配置。
func TestApplyGeoSeedPersistsThroughSettingTable(t *testing.T) {
	w := newZeroValueTestSite(t)

	original := *w.GetGeoSetting()
	originalRaw, hasRaw := readGeoSettingRaw(t, w)
	defer func() {
		if hasRaw {
			var setting model.Setting
			setting.Key = GeoSettingKey
			setting.Value = originalRaw
			if err := w.DB.Save(&setting).Error; err != nil {
				t.Fatalf("恢复 GEO 原始行失败：%v", err)
			}
		} else if err := w.DB.Where("`key` = ?", GeoSettingKey).Delete(&model.Setting{}).Error; err != nil {
			t.Fatalf("清理测试写入的 GEO 行失败：%v", err)
		}
		w.PluginGeo = &original
	}()

	w.PluginJsonLd = &config.PluginJsonLdConfig{
		OrganizationLegalName: "迁移落库全称有限公司",
		StreetAddress:         "测试路 1 号",
	}
	w.PluginGeo = &config.PluginGeoConfig{}

	skipped, err := w.ApplyGeoSeed(map[string]string{
		"legal_name":     "json_ld",
		"street_address": "json_ld",
	}, time.Now().Unix())
	if err != nil {
		t.Fatalf("应用迁移失败：%v", err)
	}
	if len(skipped) != 0 {
		t.Fatalf("不该有跳过的字段：%#v", skipped)
	}
	if err := w.SaveSettingValue(GeoSettingKey, w.PluginGeo); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}

	// 真的从库里读回来，而不是断言内存对象。
	var row model.Setting
	if err := w.DB.Where("`key` = ?", GeoSettingKey).Take(&row).Error; err != nil {
		t.Fatalf("读取 settings 行失败：%v", err)
	}
	var reloaded config.PluginGeoConfig
	if err := json.Unmarshal([]byte(row.Value), &reloaded); err != nil {
		t.Fatalf("反序列化失败：%v", err)
	}
	if reloaded.LegalName != "迁移落库全称有限公司" {
		t.Fatalf("legal_name 没落库：%q", reloaded.LegalName)
	}
	if reloaded.StreetAddress != "测试路 1 号" {
		t.Fatalf("street_address 没落库：%q", reloaded.StreetAddress)
	}
	if !reloaded.SeedsResolved {
		t.Fatal("seeds_resolved 没落库，下次打开页面还会当成未迁移")
	}
	// 逐字段选择也要落库：确认页刷新后靠它回答「我当时选的是哪份」。
	if reloaded.SeedChoices["legal_name"] != "json_ld" || reloaded.SeedChoices["street_address"] != "json_ld" {
		t.Fatalf("seed_choices 没落库：%#v", reloaded.SeedChoices)
	}
}

// readGeoSettingRaw 读原始 JSON 串：恢复时要逐字节还原，不能靠结构体往返。
func readGeoSettingRaw(t *testing.T, w *Website) (string, bool) {
	t.Helper()
	var row model.Setting
	err := w.DB.Where("`key` = ?", GeoSettingKey).Take(&row).Error
	if err != nil {
		return "", false
	}
	return row.Value, true
}
