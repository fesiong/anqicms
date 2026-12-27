package manageController

import (
	"testing"

	"kandaoni.com/anqicms/config"
)

func TestMergeConversionConfigPartialUpdateKeepsSecrets(t *testing.T) {
	base := config.DefaultPluginConversionConfig()
	base.Open = true
	base.Platforms[config.ConversionPlatformMeta] = config.ConversionPlatformConfig{
		Enabled:   true,
		AccountId: "pixel-1",
		Token:     "real-meta-token",
		Extra:     map[string]string{"ldu": "1"},
	}
	base.Platforms[config.ConversionPlatformGoogle] = config.ConversionPlatformConfig{
		Enabled:   true,
		AccountId: "cust-1",
		Token:     "real-google-token",
		Extra:     map[string]string{"conversion_action": "act-1"},
	}
	// 只提交 open + google 的 token（哨兵）+ meta 的 enabled；未传字段必须保留。
	body := []byte(`{
		"open": false,
		"platforms": {
			"google": {"token": "******"},
			"meta": {"enabled": false}
		}
	}`)
	merged, _, err := mergeConversionConfig(body, base)
	if err != nil {
		t.Fatalf("合并配置失败：%v", err)
	}
	if merged.Open {
		t.Fatal("部分更新 open=false 未生效")
	}
	if merged.AttributionWindowDays != 30 || !merged.RequireAdConsent {
		t.Fatalf("未传字段被默认值覆盖：%+v", merged)
	}
	if got := merged.Platforms[config.ConversionPlatformGoogle].Token; got != "real-google-token" {
		t.Fatalf("Google token 哨兵未回填真值：%q", got)
	}
	if merged.Platforms[config.ConversionPlatformGoogle].Extra["conversion_action"] != "act-1" {
		t.Fatal("Google extra 丢失")
	}
	if merged.Platforms[config.ConversionPlatformMeta].Enabled {
		t.Fatal("Meta enabled=false 未生效")
	}
	if got := merged.Platforms[config.ConversionPlatformMeta].Token; got != "real-meta-token" ||
		merged.Platforms[config.ConversionPlatformMeta].Extra["ldu"] != "1" {
		t.Fatalf("Meta 未传字段被清空：%+v", merged.Platforms[config.ConversionPlatformMeta])
	}
	if base.Platforms[config.ConversionPlatformMeta].Token != "real-meta-token" {
		t.Fatal("合并修改了基底配置")
	}
	// 反向对照：换成被哨兵覆盖的基底时，不得把 ****** 当真密钥落库。
	badBase := base.DeepCopy()
	badBase.Platforms[config.ConversionPlatformGoogle] = config.ConversionPlatformConfig{Token: config.ConversionSecretMask}
	badMerged, _, err := mergeConversionConfig(body, badBase)
	if err != nil {
		t.Fatalf("反向对照合并失败：%v", err)
	}
	if badMerged.Platforms[config.ConversionPlatformGoogle].Token == config.ConversionSecretMask {
		t.Fatal("哨兵被当作真密钥落库")
	}
	// extra 整对象替换语义：只提交一个键时其余键被删除（后台表单总是提交完整对象）。
	extraBody := []byte(`{"platforms":{"google":{"extra":{"event_group_id":"grp-2"}}}}`)
	extraMerged, _, err := mergeConversionConfig(extraBody, base)
	if err != nil {
		t.Fatalf("extra 替换失败：%v", err)
	}
	if got := extraMerged.Platforms[config.ConversionPlatformGoogle].Extra; len(got) != 1 || got["event_group_id"] != "grp-2" {
		t.Fatalf("extra 应按整对象替换：%+v", got)
	}
	// 删除键/清空值：空对象清空 extra；空值被剔除（反向对照：之前只增不删会留下旧键）。
	clearBody := []byte(`{"platforms":{"google":{"extra":{"conversion_action":"","x":"1"}}}}`)
	clearMerged, _, err := mergeConversionConfig(clearBody, base)
	if err != nil {
		t.Fatalf("extra 清空值失败：%v", err)
	}
	if got := clearMerged.Platforms[config.ConversionPlatformGoogle].Extra; len(got) != 1 || got["x"] != "1" {
		t.Fatalf("清空的键应被删除、其它键保留：%+v", got)
	}
	emptyBody := []byte(`{"platforms":{"google":{"extra":{}}}}`)
	emptyMerged, _, err := mergeConversionConfig(emptyBody, base)
	if err != nil {
		t.Fatalf("extra 清空失败：%v", err)
	}
	if got := emptyMerged.Platforms[config.ConversionPlatformGoogle].Extra; len(got) != 0 {
		t.Fatalf("空 extra 应清空旧键：%+v", got)
	}
	// 未提交 extra 时仍保留基底（部分更新其它字段不受影响）。
	noExtraBody := []byte(`{"platforms":{"google":{"account_id":"cust-2"}}}`)
	noExtraMerged, _, err := mergeConversionConfig(noExtraBody, base)
	if err != nil {
		t.Fatalf("未提交 extra 的合并失败：%v", err)
	}
	if noExtraMerged.Platforms[config.ConversionPlatformGoogle].Extra["conversion_action"] != "act-1" {
		t.Fatalf("未提交 extra 不应改动既有 extra：%+v", noExtraMerged.Platforms[config.ConversionPlatformGoogle].Extra)
	}
}
