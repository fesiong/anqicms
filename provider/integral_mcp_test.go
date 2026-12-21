package provider

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/pkg/mcp/intent"
)

// integral_mcp_test.go —— 用户积分闭环 P2-1 的轻量契约护栏。
//
// 锁两件事：
//  1. 后台会员详情接口 PluginUserDetail 直接返回 model.User，
//     model.User.Integral 的 json tag 必须是 "integral"（否则 MCP 的
//     commerce user_get 看不到积分，调整前后无从核对）；
//  2. commerce 的 user_get 路由仍指向 GET /plugin/user/detail
//     （路由若被改走别的端点，积分就不再随详情返回）。

// TestPluginUserDetailJSONCarriesIntegral model.User 序列化后必须带上 integral 字段。
func TestPluginUserDetailJSONCarriesIntegral(t *testing.T) {
	raw, err := json.Marshal(model.User{Integral: 88})
	if err != nil {
		t.Fatalf("序列化 model.User 失败: %v", err)
	}
	if !strings.Contains(string(raw), `"integral":88`) {
		t.Errorf("model.User JSON 应包含 \"integral\":88，实际=%s", string(raw))
	}
}

// TestCommerceUserGetRoutesToPluginUserDetail 锁住 commerce.user_get 的端点路由。
func TestCommerceUserGetRoutesToPluginUserDetail(t *testing.T) {
	spec, ok := intent.SpecByName("commerce")
	if !ok {
		t.Fatal("意图 commerce 不存在")
	}
	hasUserGet := false
	for _, a := range spec.Params["action"].Enum {
		if a == "user_get" {
			hasUserGet = true
			break
		}
	}
	if !hasUserGet {
		t.Fatal("commerce 的 action 枚举缺少 user_get")
	}

	var gotCap, gotMethod, gotPath string
	var gotParams map[string]any
	inv := func(_ context.Context, name string, args map[string]any) (string, error) {
		gotCap = name
		gotMethod, _ = args["method"].(string)
		gotPath, _ = args["path"].(string)
		gotParams, _ = args["params"].(map[string]any)
		return `{"code":0,"data":{"id":1,"integral":88}}`, nil
	}
	if _, err := spec.Compose(context.Background(), map[string]any{"action": "user_get", "id": 1}, inv); err != nil {
		t.Fatalf("commerce user_get 执行失败: %v", err)
	}
	if gotCap != "api_invoke" {
		t.Fatalf("user_get 应经 api_invoke 执行，实得 %s", gotCap)
	}
	if gotMethod != "GET" || gotPath != "/system/api/plugin/user/detail" {
		t.Errorf("user_get 应指向 GET /system/api/plugin/user/detail，实得 %s %s", gotMethod, gotPath)
	}
	if gotParams["id"] != 1 {
		t.Errorf("user_get 应把 id 透传给详情端点，实得 %#v", gotParams)
	}
}
