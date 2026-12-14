package provider

import (
	"reflect"
	"testing"
)

// TestLoadGeoSettingMigratesLegacyPhrases 锁住旧键的兼容：
// 老库把绝对化用语存在 forbidden_phrases 下，合并后必须仍能命中，
// 且不能在两份字段里各留一份（否则保存时会写回旧键）。
func TestLoadGeoSettingMigratesLegacyPhrases(t *testing.T) {
	w := &Website{}
	w.LoadGeoSetting(`{"open":true,"forbidden_phrases":["最","第一"]}`)
	if !reflect.DeepEqual(w.PluginGeo.BannedPhrases, []string{"最", "第一"}) {
		t.Fatalf("旧词表未并入新键：%#v", w.PluginGeo.BannedPhrases)
	}
	if w.PluginGeo.ForbiddenPhrasesLegacy != nil {
		t.Fatalf("迁移后旧字段必须清空，实际 %#v", w.PluginGeo.ForbiddenPhrasesLegacy)
	}

	// 新键已存在时以新键为准，不能被旧键覆盖。
	w.LoadGeoSetting(`{"geo_banned_phrases":["新词"],"forbidden_phrases":["旧词"]}`)
	if !reflect.DeepEqual(w.PluginGeo.BannedPhrases, []string{"新词"}) {
		t.Fatalf("新键应优先：%#v", w.PluginGeo.BannedPhrases)
	}
}
