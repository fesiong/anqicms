package provider

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// 海外快递公司列表挂在订单配置里：老站点没存过这个字段时，
// 加载配置要给出含 USPS/UPS/FedEx/DHL 的默认值，不能是 nil。
func TestLoadOrderSettingDefaultsExpressCompanies(t *testing.T) {
	w := &Website{}
	w.LoadOrderSetting("")

	got := strings.Join(w.PluginOrder.ExpressCompanies, ",")
	for _, carrier := range []string{"USPS", "UPS", "FedEx", "DHL"} {
		if !strings.Contains(got, carrier) {
			t.Fatalf("默认快递公司列表缺少 %s：%v", carrier, w.PluginOrder.ExpressCompanies)
		}
	}
}

// 已保存过的自定义列表不能被默认值覆盖。
func TestLoadOrderSettingKeepsSavedExpressCompanies(t *testing.T) {
	w := &Website{}
	w.LoadOrderSetting(`{"express_companies":["My Carrier"]}`)

	if len(w.PluginOrder.ExpressCompanies) != 1 || w.PluginOrder.ExpressCompanies[0] != "My Carrier" {
		t.Fatalf("已保存的快递公司被覆盖：%v", w.PluginOrder.ExpressCompanies)
	}
}

// 配置结构体必须真的带这个字段，否则上面的断言就是在测 nil。
func TestOrderConfigHasExpressCompaniesField(t *testing.T) {
	var cfg config.PluginOrderConfig
	cfg.ExpressCompanies = []string{"x"}
	if len(cfg.ExpressCompanies) != 1 {
		t.Fatal("PluginOrderConfig 没有 express_companies 字段")
	}
}
