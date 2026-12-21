package intent

import (
	"context"
	"strings"
	"testing"
)

// catalog_integral_test.go —— 用户积分闭环 P2-1（MCP 意图）护栏。
//
// 这两个意图直接增减/查看会员积分（用户资产）：默认关闭，且必须在
// gatedDomainIntents 登记非空理由、不得进入 defaultOpenDomainIntents 或
// RecommendedExposed()。
//
// 反向对照：
//   - 把 DefaultOff 改回 false → TestIntegralIntentsStayGated 必红；
//   - 漏登记 gatedDomainIntents → TestIntegralIntentsStayGated 与
//     TestDomainIntentExposureIsDeliberate 必红；
//   - 路由写错 method/path 或改动 action 枚举 → 路由断言与分派断言必红；
//   - 漏声明 user_id/amount/remark 或 page/page_size 换算失效 → 参数断言必红。

func TestIntegralIntentsStayGated(t *testing.T) {
	cases := []struct {
		name  string
		title string
		risk  Risk
	}{
		{name: "user_integral", title: "调整会员积分", risk: RiskWrite},
		{name: "user_integral_logs", title: "积分流水查询", risk: RiskRead},
	}
	for _, c := range cases {
		spec, ok := specByName(c.name)
		if !ok {
			t.Fatalf("意图 %s 不存在于 IntentCatalog", c.name)
		}
		if spec.Title != c.title {
			t.Errorf("%s 的 Title 应为 %q，实得 %q", c.name, c.title, spec.Title)
		}
		if spec.Domain != DomainCommerce {
			t.Errorf("%s 归域应为 %s，实得 %s", c.name, DomainCommerce, spec.Domain)
		}
		if spec.Risk != c.risk {
			t.Errorf("%s 风险等级应为 %s，实得 %s", c.name, c.risk, spec.Risk)
		}
		if !spec.DefaultOff {
			t.Errorf("%s 必须 DefaultOff：直接涉及用户资产/用户数据", c.name)
		}
		if strings.TrimSpace(gatedDomainIntents[c.name]) == "" {
			t.Errorf("%s 未在 gatedDomainIntents 登记非空理由", c.name)
		}
		for _, n := range defaultOpenDomainIntents {
			if n == c.name {
				t.Errorf("%s 出现在 defaultOpenDomainIntents，与 DefaultOff 自相矛盾", c.name)
			}
		}
		for _, n := range RecommendedExposed() {
			if n == c.name {
				t.Errorf("推荐白名单包含了 DefaultOff 的 %s，与「保守起步」定位相反", c.name)
			}
		}
		if len(spec.Caps) != 1 || spec.Caps[0] != "api_invoke" {
			t.Errorf("%s 的能力集应为 [api_invoke]，实得 %v", c.name, spec.Caps)
		}
		if len(spec.Required) != 1 || spec.Required[0] != "action" {
			t.Errorf("%s 的 Required 应为 [action]，实得 %v", c.name, spec.Required)
		}
	}
}

func TestUserIntegralIntentRouteAndParams(t *testing.T) {
	spec, ok := specByName("user_integral")
	if !ok {
		t.Fatal("意图 user_integral 不存在")
	}
	action, ok := spec.Params["action"]
	if !ok {
		t.Fatal("user_integral 未声明 action 参数")
	}
	if action.Type != "string" || !action.Required {
		t.Errorf("action 应为必填 string，实得 %+v", action)
	}
	if strings.Join(action.Enum, ",") != "adjust" {
		t.Errorf("user_integral 的 action 枚举应仅含 adjust，实得 %v", action.Enum)
	}
	for _, p := range []struct {
		name string
		typ  string
	}{
		{"user_id", "integer"},
		{"amount", "integer"},
		{"remark", "string"},
	} {
		got, declared := spec.Params[p.name]
		if !declared {
			t.Errorf("user_integral 缺少参数 %s（端点请求结构体字段名必须一致）", p.name)
			continue
		}
		if got.Type != p.typ {
			t.Errorf("user_integral 参数 %s 类型应为 %s，实得 %s", p.name, p.typ, got.Type)
		}
	}

	routes, ok := intentRouteRegistry["user_integral"]
	if !ok || len(routes) == 0 {
		t.Fatal("user_integral 未用 invokeRoutes 登记路由")
	}
	if got := normalizeTarget(routes["adjust"]); got != "POST /system/api/plugin/user/integral" {
		t.Errorf("adjust 路由应为 POST /system/api/plugin/user/integral，实得 %s", got)
	}
	if len(routes) != 1 {
		t.Errorf("user_integral 应只登记 adjust 一个动作，实得 %d 个：%v", len(routes), routes)
	}
	targets := DeclaredEndpointTargets()
	found := false
	for _, via := range targets["POST /system/api/plugin/user/integral"] {
		if via == "intent:user_integral" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("DeclaredEndpointTargets 未把 POST /system/api/plugin/user/integral 归到 intent:user_integral")
	}

	// 实跑一次，确认顶层平铺参数直达端点、action 不泄漏。
	c := &captureInvoker{}
	if _, err := spec.Compose(context.Background(), map[string]any{
		"action": "adjust", "user_id": 7, "amount": -5, "remark": "纠正积分",
	}, c.invoke); err != nil {
		t.Fatalf("user_integral adjust 执行失败: %v", err)
	}
	if c.name != "api_invoke" {
		t.Fatalf("应经 api_invoke 执行，实得 %s", c.name)
	}
	if c.args["method"] != "POST" || c.args["path"] != "/system/api/plugin/user/integral" {
		t.Fatalf("adjust 端点分派错误: %#v", c.args)
	}
	params, _ := c.args["params"].(map[string]any)
	if _, leaked := params["action"]; leaked {
		t.Error("action 不应透传进端点参数")
	}
	if params["user_id"] != 7 || params["amount"] != -5 || params["remark"] != "纠正积分" {
		t.Errorf("顶层参数未原样落到端点参数: %#v", params)
	}
}

func TestUserIntegralLogsIntentRouteAndParams(t *testing.T) {
	spec, ok := specByName("user_integral_logs")
	if !ok {
		t.Fatal("意图 user_integral_logs 不存在")
	}
	action, ok := spec.Params["action"]
	if !ok {
		t.Fatal("user_integral_logs 未声明 action 参数")
	}
	if action.Type != "string" || !action.Required {
		t.Errorf("action 应为必填 string，实得 %+v", action)
	}
	if strings.Join(action.Enum, ",") != "list" {
		t.Errorf("user_integral_logs 的 action 枚举应仅含 list，实得 %v", action.Enum)
	}
	for _, p := range []struct {
		name string
		typ  string
	}{
		{"user_id", "integer"},
		{"type", "integer"},
		{"start_time", "integer"},
		{"end_time", "integer"},
		{"page", "integer"},
		{"page_size", "integer"},
	} {
		got, declared := spec.Params[p.name]
		if !declared {
			t.Errorf("user_integral_logs 缺少参数 %s", p.name)
			continue
		}
		if got.Type != p.typ {
			t.Errorf("user_integral_logs 参数 %s 类型应为 %s，实得 %s", p.name, p.typ, got.Type)
		}
	}
	if got := toFloat(spec.Params["page"].Default); got != 1 {
		t.Errorf("page 默认值应为 1，实得 %v", spec.Params["page"].Default)
	}
	if got := toFloat(spec.Params["page_size"].Default); got != 20 {
		t.Errorf("page_size 默认值应为 20，实得 %v", spec.Params["page_size"].Default)
	}

	routes, ok := intentRouteRegistry["user_integral_logs"]
	if !ok || len(routes) == 0 {
		t.Fatal("user_integral_logs 未用 invokeRoutes 登记路由")
	}
	if got := normalizeTarget(routes["list"]); got != "GET /system/api/plugin/user/integral/logs" {
		t.Errorf("list 路由应为 GET /system/api/plugin/user/integral/logs，实得 %s", got)
	}
	if len(routes) != 1 {
		t.Errorf("user_integral_logs 应只登记 list 一个动作，实得 %d 个：%v", len(routes), routes)
	}
	targets := DeclaredEndpointTargets()
	found := false
	for _, via := range targets["GET /system/api/plugin/user/integral/logs"] {
		if via == "intent:user_integral_logs" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("DeclaredEndpointTargets 未把 GET /system/api/plugin/user/integral/logs 归到 intent:user_integral_logs")
	}

	// 实跑一次，确认筛选参数原样透传、分页词换算成端点读的 current/pageSize。
	c := &captureInvoker{}
	if _, err := spec.Compose(context.Background(), map[string]any{
		"action": "list", "user_id": 7, "type": 10,
		"start_time": 100, "end_time": 200, "page": 2, "page_size": 50,
	}, c.invoke); err != nil {
		t.Fatalf("user_integral_logs list 执行失败: %v", err)
	}
	if c.name != "api_invoke" {
		t.Fatalf("应经 api_invoke 执行，实得 %s", c.name)
	}
	if c.args["method"] != "GET" || c.args["path"] != "/system/api/plugin/user/integral/logs" {
		t.Fatalf("list 端点分派错误: %#v", c.args)
	}
	params, _ := c.args["params"].(map[string]any)
	if _, leaked := params["action"]; leaked {
		t.Error("action 不应透传进端点参数")
	}
	if params["user_id"] != 7 || params["type"] != 10 ||
		params["start_time"] != 100 || params["end_time"] != 200 {
		t.Errorf("筛选参数未原样透传: %#v", params)
	}
	if params["current"] != 2 || params["pageSize"] != 50 {
		t.Errorf("分页参数应换算为 current/pageSize，实得 %#v", params)
	}
	if _, leaked := params["page"]; leaked {
		t.Error("page 不应原样出现在端点参数里（端点读 current）")
	}
	if _, leaked := params["page_size"]; leaked {
		t.Error("page_size 不应原样出现在端点参数里（端点读 pageSize）")
	}
}

func TestIntegralIntentActionRisks(t *testing.T) {
	if got := ActionRiskFromArgsJSON("user_integral", `{"action":"adjust"}`); got != RiskWrite {
		t.Errorf("user_integral adjust 风险应为 %s，实得 %s（审批门会放行写操作）", RiskWrite, got)
	}
	if got := ActionRiskFromArgsJSON("user_integral_logs", `{"action":"list"}`); got != RiskRead {
		t.Errorf("user_integral_logs list 风险应为 %s，实得 %s", RiskRead, got)
	}
}
