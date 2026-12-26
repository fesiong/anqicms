package intent

import (
	"context"
	"encoding/json"
	"testing"
)

// partialInvokeRegisteredIn 报告端点是否登记为「走 PATCH 语义、跳过 GET 补齐」。
// 把表作为参数传入是为了能在副本上验证检查本身，而不必改写全局 partialInvokePaths。
func partialInvokeRegisteredIn(table map[string]bool, rawPath string) bool {
	return table[normalizeEndpointPath(rawPath)]
}

// requirePartialInvokeRegistered 断言端点已在全局表登记，并用**表副本**做反向对照。
//
// 原先测试直接 delete(partialInvokePaths, key) 再查一次恒为 false：
//   - 删除后再查当然是 false，是恒真断言，证明不了检查有效；
//   - 中途 t.Fatal 会把登记留在缺失态，污染后续用例；
//   - 与并行测试 / 随机顺序执行冲突。
//
// 现在只读全局表，反向对照在副本删键：副本判定必须变成未登记，且全局表仍为真。
func requirePartialInvokeRegistered(t *testing.T, rawPath, why string) {
	t.Helper()
	if !partialInvokeRegisteredIn(partialInvokePaths, rawPath) {
		t.Fatalf("%s 未登记 partialInvokePaths：%s", rawPath, why)
	}
	cp := make(map[string]bool, len(partialInvokePaths))
	for k, v := range partialInvokePaths {
		cp[k] = v
	}
	key := normalizeEndpointPath(rawPath)
	delete(cp, key)
	if partialInvokeRegisteredIn(cp, rawPath) {
		t.Fatalf("反向对照失效：副本删掉 %s 后仍判定为已登记", key)
	}
	if !partialInvokeRegisteredIn(partialInvokePaths, rawPath) {
		t.Fatalf("全局表被意外修改：partialInvokePaths 已不含 %s", key)
	}
}

// TestSiteopsBackupScheduleMapping 钉住定时备份在 MCP 能力面的两条 action 与部分更新登记。
func TestSiteopsBackupScheduleMapping(t *testing.T) {
	var spec *IntentSpec
	for _, s := range IntentCatalog {
		if s.Name == "siteops_backup" {
			spec = s
			break
		}
	}
	if spec == nil {
		t.Fatal("siteops_backup 不存在于 IntentCatalog")
	}
	if !spec.DefaultOff {
		t.Fatal("siteops_backup 必须保持 DefaultOff")
	}
	for _, action := range []string{"schedule_get", "schedule_set"} {
		found := false
		for _, a := range spec.Params["action"].Enum {
			if a == action {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("siteops_backup action enum 缺少 %s", action)
		}
	}

	requirePartialInvokeRegistered(t, "/plugin/backup/schedule",
		"invokeRoutes 的 GET 补齐会与部分更新叠加")

	var gotMethod, gotPath string
	var gotParams map[string]any
	inv := func(_ context.Context, name string, args map[string]any) (string, error) {
		if name != "api_invoke" {
			t.Fatalf("能力名 = %s, want api_invoke", name)
		}
		gotMethod, _ = args["method"].(string)
		gotPath, _ = args["path"].(string)
		gotParams, _ = args["params"].(map[string]any)
		return `{"code":0,"msg":""}`, nil
	}
	if _, err := spec.Compose(context.Background(), map[string]any{
		"action": "schedule_set",
		"values": map[string]any{"enabled": true, "frequency": "daily", "time_of_day": "02:00"},
	}, inv); err != nil {
		t.Fatalf("schedule_set Compose: %v", err)
	}
	if gotMethod != "POST" || gotPath != "/system/api/plugin/backup/schedule" {
		t.Fatalf("schedule_set 路由 = %s %s", gotMethod, gotPath)
	}
	buf, _ := json.Marshal(gotParams)
	if string(buf) != `{"enabled":true,"frequency":"daily","time_of_day":"02:00"}` {
		t.Fatalf("schedule_set params = %s", buf)
	}

	if _, err := spec.Compose(context.Background(), map[string]any{"action": "schedule_get"}, inv); err != nil {
		t.Fatalf("schedule_get Compose: %v", err)
	}
	if gotMethod != "GET" || gotPath != "/system/api/plugin/backup/schedule" {
		t.Fatalf("schedule_get 路由 = %s %s", gotMethod, gotPath)
	}
}

// TestSiteopsBackupOssMapping 钉住备份专用 OSS 在 MCP 能力面的 action 与部分更新登记。
func TestSiteopsBackupOssMapping(t *testing.T) {
	var spec *IntentSpec
	for _, s := range IntentCatalog {
		if s.Name == "siteops_backup" {
			spec = s
			break
		}
	}
	if spec == nil {
		t.Fatal("siteops_backup 不存在于 IntentCatalog")
	}
	if !spec.DefaultOff {
		t.Fatal("siteops_backup 必须保持 DefaultOff，OSS 备份属破坏性配置")
	}
	for _, action := range []string{"oss_get", "oss_set", "oss_test"} {
		found := false
		for _, a := range spec.Params["action"].Enum {
			if a == action {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("siteops_backup action enum 缺少 %s", action)
		}
	}
	requirePartialInvokeRegistered(t, "/plugin/backup/oss",
		"备份 OSS 配置端点需按 partial 语义更新")

	routes := map[string]struct{ method, path string }{
		"oss_get":  {"GET", "/system/api/plugin/backup/oss"},
		"oss_set":  {"POST", "/system/api/plugin/backup/oss"},
		"oss_test": {"POST", "/system/api/plugin/backup/oss/test"},
	}
	for action, want := range routes {
		var gotMethod, gotPath string
		inv := func(_ context.Context, name string, args map[string]any) (string, error) {
			gotMethod, _ = args["method"].(string)
			gotPath, _ = args["path"].(string)
			return `{"code":0,"msg":""}`, nil
		}
		args := map[string]any{"action": action}
		if action == "oss_set" {
			args["values"] = map[string]any{"enabled": true, "storage_type": "aliyun"}
		}
		if _, err := spec.Compose(context.Background(), args, inv); err != nil {
			t.Fatalf("%s Compose: %v", action, err)
		}
		if gotMethod != want.method || gotPath != want.path {
			t.Fatalf("%s 路由 = %s %s, want %s %s", action, gotMethod, gotPath, want.method, want.path)
		}
	}
}
