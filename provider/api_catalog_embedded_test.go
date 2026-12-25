package provider

import (
	"reflect"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// catalogParamsOf 取出某个端点声明的参数名集合。
//
// ⚠️ 必须走 BuildAPICatalogFromSource（强制从源码派生），不能用 BuildAPICatalog：
// 后者优先读编译进去的 api_catalog.json，那张表是用**当前这份代码**生成的，
// 于是「展开逻辑坏掉 + 重新生成过」会互相掩盖，护栏永远绿。
// 这里要验的就是「从源码能不能推出完整参数表」。
func catalogParamsOf(t *testing.T, method, path string) map[string]bool {
	t.Helper()
	cat, err := BuildAPICatalogFromSource()
	if err != nil {
		t.Fatalf("从源码构建元数据失败: %v", err)
	}
	ep, ok := cat.FindEndpoint(method, path)
	if !ok {
		t.Fatalf("端点不存在: %s %s", method, path)
	}
	out := map[string]bool{}
	for _, p := range ep.Params {
		out[p.Name] = true
	}
	return out
}

// TestCatalogExpandsAnonymousEmbeddedStructs 护栏：匿名嵌入结构体的字段必须出现在参数表里。
//
// 实测踩过（2026-12-25）：结构体字段提取只遍历顶层字段，遇到匿名嵌入字段直接跳过
// （源码注释写着「嵌入字段暂不展开」）。config.PluginHtmlCache 内嵌
// config.PluginStorageConfig，于是 POST /plugin/htmlcache/config 的参数表只剩 4 个缓存字段，
// 30 多个存储凭据参数全部凭空消失——接口照常工作，但模型看到的 schema 是残缺的，
// 意图层参数门禁也会把这些参数误判成幽灵参数。
//
// 反向对照：断言逐个点名凭据字段，展开逻辑一旦失效必然变红。
func TestCatalogExpandsAnonymousEmbeddedStructs(t *testing.T) {
	params := catalogParamsOf(t, "POST", "/system/api/plugin/htmlcache/config")
	// 两层嵌入：PluginHtmlCache → PluginStorageConfig → PluginStorageCredentials。
	// 每一层的字段都必须出现在参数表里。
	mustHave := []string{
		// 外层：缓存开关与时长
		"open", "index_cache", "category_cache", "detail_cache",
		// 中层：PluginStorageConfig 自己的字段
		"storage_url", "storage_type", "keep_local",
	}
	for _, name := range mustHave {
		if !params[name] {
			t.Errorf("POST /plugin/htmlcache/config 参数表缺少 %s（匿名嵌入字段未展开）", name)
		}
	}
	// 内层：凭据字段清单直接从真实结构体取，避免「新增厂商忘了加断言」而静默通过。
	credType := reflect.TypeOf(config.PluginStorageCredentials{})
	for i := 0; i < credType.NumField(); i++ {
		field := credType.Field(i)
		if !field.IsExported() {
			continue
		}
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			t.Fatalf("凭据字段 %s 缺少 json tag", field.Name)
		}
		if !params[name] {
			t.Errorf("POST /plugin/htmlcache/config 参数表缺少凭据字段 %s（匿名嵌入字段未展开）", name)
		}
	}
	if len(params) < len(mustHave)+credType.NumField() {
		t.Errorf("参数表只有 %d 个，少于预期的 %d", len(params), len(mustHave)+credType.NumField())
	}
}

// TestCatalogDoesNotExpandBeyondStructFields 护栏：参数表不能凭空多出结构体里没有的字段。
//
// 展开逻辑只做「把嵌入结构体的字段提上来」，不能自己造字段。
// 反向对照：用一个结构体里根本不存在的名字去查，必须查不到。
func TestCatalogDoesNotExpandBeyondStructFields(t *testing.T) {
	params := catalogParamsOf(t, "POST", "/system/api/plugin/htmlcache/config")
	for _, ghost := range []string{"plugin_storage_credentials", "credentials", "PluginStorageConfig", "storage"} {
		if params[ghost] {
			t.Errorf("参数表出现了不该有的字段 %s（嵌入字段被当成了整体具名字段）", ghost)
		}
	}
}
