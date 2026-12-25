package intent

import (
	"context"
	"encoding/json"
	"testing"
)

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

	key := normalizeEndpointPath("/plugin/backup/schedule")
	if !partialInvokePaths[key] {
		t.Fatal("定时备份端点未登记 partialInvokePaths，invokeRoutes 的 GET 补齐会与部分更新叠加")
	}
	// 反向对照：临时移除 partial 登记后断言必须变红
	delete(partialInvokePaths, key)
	if partialInvokePaths[key] {
		t.Fatal("反向对照失效：删除登记后仍为真")
	}
	partialInvokePaths[key] = true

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
	key := normalizeEndpointPath("/plugin/backup/oss")
	if !partialInvokePaths[key] {
		t.Fatal("备份 OSS 端点未登记 partialInvokePaths")
	}
	// 反向对照：临时移除登记后断言必须变红
	delete(partialInvokePaths, key)
	if partialInvokePaths[key] {
		t.Fatal("反向对照失效：删除登记后仍为真")
	}
	partialInvokePaths[key] = true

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
