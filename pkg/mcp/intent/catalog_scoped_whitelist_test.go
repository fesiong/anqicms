package intent

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
)

// 本文件守卫 switchComposeScoped 的两条性质：
//  1. allow 缺失 action 必须 fail closed（报错），不能退回 switchCompose 的全量透传；
//  2. 每个 action 的参数白名单必须与「action → capEndpoints → api_catalog」推导出的
//     期望集逐项一致（允许的表见 scopedAllowAliases），防止手写白名单漏字段/写错名
//     导致合法参数被永久静默剔除，或放进端点根本不读的字段。
//
// 现有 TestActionParamWhitelistsCoverDeclaredParams 只检查「并集覆盖所有声明参数」，
// 从单个 action 白名单里删掉 seo_title 仍能过；TestIntentParamsCoverEndpointFields
// 又只抽样 5 个写端点，list 类动作与 redirect 都没覆盖（2026-12-26 复审发现）。

type scopedAllowCase struct {
	intent string
	routes map[string]string
	allow  map[string]map[string]bool
}

var scopedAllowCases = []scopedAllowCase{
	{intent: "content_manage", routes: contentManageRoutes, allow: contentManageActionParams},
	{intent: "structure", routes: structureRoutes, allow: structureActionParams},
}

// scopedAllowAliases 登记「取端点原生字段名、不来自意图参数名」的合法白名单项。
// redirect 的 capEndpoints 把 from/to 改名为 from_url/to_url，但白名单同时保留端点
// 原名：直接以端点名调用（TestPreserveOnUpdateBothNamingAccepted）的既有用法不能被误删。
var scopedAllowAliases = map[string]map[string]bool{
	"redirect_list":   {"from_url": true},
	"redirect_create": {"from_url": true, "to_url": true},
	"redirect_update": {"from_url": true, "to_url": true},
}

// endpointFieldFor 复刻 invokeCapEndpoint 的参数名换算顺序：
// 先 capEndpoint.Rename，再分页词表（目标键已存在不覆盖）。
func endpointFieldFor(name string, ep capEndpoint) string {
	target := name
	if to, ok := ep.Rename[target]; ok {
		target = to
	}
	if !paginationRenameExempt(ep.Path) {
		if to, ok := paginationRenames[target]; ok {
			target = to
		}
	}
	return target
}

// deriveScopedAllow 从 api_catalog 的端点字段推导某 action 的期望白名单：
// 意图声明的参数（action 除外）换算成端点字段后，若端点确实读取该字段则应放行。
func deriveScopedAllow(declared map[string]ParamSpec, ep capEndpoint, endpointFields map[string]string) map[string]bool {
	out := map[string]bool{}
	for name := range declared {
		if name == "action" {
			continue
		}
		if _, ok := endpointFields[endpointFieldFor(name, ep)]; ok {
			out[name] = true
		}
	}
	return out
}

func sortedSetKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// scopedAllowDiff 比较实际白名单与期望集：missing=端点会读但被白名单挡掉
// （合法字段静默失效），extra=白名单放行但端点不读（返回 ok 却什么都没写）。
func scopedAllowDiff(got, want map[string]bool) (missing, extra []string) {
	for k := range want {
		if !got[k] {
			missing = append(missing, k)
		}
	}
	for k := range got {
		if !want[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	return missing, extra
}

// TestScopedActionWhitelistsMatchEndpoints 全量逐 action 对照：白名单 == 推导期望集 + 合法别名。
func TestScopedActionWhitelistsMatchEndpoints(t *testing.T) {
	doc := loadSmsCatalog(t)
	for _, c := range scopedAllowCases {
		spec := mustSpec(t, c.intent)

		// 路由键集、白名单键集、action 枚举三者必须完全一致：
		// 任何一处漏登记都会让该动作在运行时 fail closed（或被静默测试漏掉）。
		enum := map[string]bool{}
		for _, a := range spec.Params["action"].Enum {
			enum[a] = true
		}
		routes := map[string]bool{}
		for a := range c.routes {
			routes[a] = true
		}
		allow := map[string]bool{}
		for a := range c.allow {
			allow[a] = true
		}
		for _, pair := range []struct {
			label string
			a, b  map[string]bool
		}{
			{"action 枚举 vs 路由表", enum, routes},
			{"路由表 vs 参数白名单", routes, allow},
		} {
			if !sameBoolSet(pair.a, pair.b) {
				t.Errorf("%s 的 %s 不一致：%v vs %v", c.intent, pair.label, sortedSetKeys(pair.a), sortedSetKeys(pair.b))
			}
		}

		for action := range c.routes {
			capName := c.routes[action]
			ep, ok := capEndpoints[capName]
			if !ok {
				t.Errorf("%s action=%s 的 cap %q 不在 capEndpoints（回落 handler，无法用端点字段推导白名单）", c.intent, action, capName)
				continue
			}
			fields := smsCatalogParams(t, doc, ep.Method, normalizePath(ep.Path))
			want := deriveScopedAllow(spec.Params, ep, fields)
			for k := range scopedAllowAliases[action] {
				if _, ok := fields[k]; !ok {
					t.Errorf("scopedAllowAliases[%s] 的 %q 不在端点 %s %s 字段表里（别名表已失效）", action, k, ep.Method, ep.Path)
					continue
				}
				want[k] = true
			}
			missing, extra := scopedAllowDiff(c.allow[action], want)
			if len(missing) > 0 || len(extra) > 0 {
				t.Errorf("%s action=%s（%s %s）白名单与端点字段不符：缺少 %v；多出 %v",
					c.intent, action, ep.Method, ep.Path, missing, extra)
			}
		}
	}
}

// TestScopedWhitelistGuardIsLoadBearing 反向对照：用手工构造的偏差证明 scopedAllowDiff
// 与推导逻辑会变红，否则「全部一致」可能只是对照逻辑空转。
func TestScopedWhitelistGuardIsLoadBearing(t *testing.T) {
	doc := loadSmsCatalog(t)

	// 1) 缺失：从真实 tag_create 白名单副本里删掉 seo_title，必须报 missing。
	epTag := capEndpoints["tag_create"]
	fieldsTag := smsCatalogParams(t, doc, epTag.Method, normalizePath(epTag.Path))
	specManage := mustSpec(t, "content_manage")
	wantTag := deriveScopedAllow(specManage.Params, epTag, fieldsTag)
	if !wantTag["seo_title"] {
		t.Fatal("推导期望集本身不含 seo_title，反向对照失效：端点字段或白名单口径已漂移")
	}
	shrunk := map[string]bool{}
	for k := range contentManageActionParams["tag_create"] {
		shrunk[k] = true
	}
	delete(shrunk, "seo_title")
	missing, _ := scopedAllowDiff(shrunk, wantTag)
	if len(missing) != 1 || missing[0] != "seo_title" {
		t.Errorf("反向对照失败：删掉 seo_title 后应恰好报 missing=[seo_title]，实际=%v", missing)
	}

	// 2) 多出：structure.friendlink_create 白名单里塞一个端点不读的声明参数 nav_type。
	epLink := capEndpoints["friendlink_create"]
	fieldsLink := smsCatalogParams(t, doc, epLink.Method, normalizePath(epLink.Path))
	specStruct := mustSpec(t, "structure")
	wantLink := deriveScopedAllow(specStruct.Params, epLink, fieldsLink)
	if !wantLink["back_link"] {
		t.Fatal("friendlink_create 端点应读 back_link，推导期望集未包含它")
	}
	if wantLink["nav_type"] {
		t.Fatal("friendlink_create 端点不应读 nav_type，推导期望集出错")
	}
	padded := map[string]bool{"nav_type": true}
	_, extra := scopedAllowDiff(padded, wantLink)
	if len(extra) != 1 || extra[0] != "nav_type" {
		t.Errorf("反向对照失败：塞入端点不读的 nav_type 后应恰好报 extra=[nav_type]，实际=%v", extra)
	}
}

func sameBoolSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// TestScopedComposeFailClosedOnUnregisteredAction 直接锁 switchComposeScoped：
// allow 缺失的 action 必须报错且不发请求，不能退回全量透传。
//
// 旧实现是 `if set, ok := allow[action]; ok { keepOnlyParams }`——缺键直接把
// 全部参数透传给端点（fail open）。以后新增 action 忘了登记白名单时，跨动作
// 参数透传会静默复活且没有任何测试变红。
func TestScopedComposeFailClosedOnUnregisteredAction(t *testing.T) {
	routes := map[string]string{"listed": "archive_list", "unlisted": "archive_list"}
	allow := map[string]map[string]bool{"listed": {"title": true}}
	c := switchComposeScoped(routes, allow)

	called := false
	inv := func(_ context.Context, _ string, _ map[string]any) (string, error) {
		called = true
		return `{"ok":true,"data":null}`, nil
	}
	_, err := c(context.Background(),
		map[string]any{"action": "unlisted", "title": "x", "order_by": "id"}, inv)
	if err == nil {
		t.Fatal("allow 未登记 action 必须报错（fail closed），不能退回全量透传")
	}
	if !strings.Contains(err.Error(), "unlisted") {
		t.Errorf("报错应点明缺失白名单的 action，实际=%v", err)
	}
	if called {
		t.Error("allow 缺失时不应发出任何端点请求")
	}

	// 反向对照 1：同一路由补上空白名单后必须成功且不带任何参数（收紧逻辑生效）。
	allow["unlisted"] = map[string]bool{}
	var sent map[string]any
	inv2 := func(_ context.Context, _ string, m map[string]any) (string, error) {
		called = true
		sent, _ = m["params"].(map[string]any)
		return `{"ok":true,"data":null}`, nil
	}
	called = false
	if _, err := c(context.Background(),
		map[string]any{"action": "unlisted", "title": "x", "order_by": "id"}, inv2); err != nil {
		t.Fatalf("补齐 allow 后不应报错：%v", err)
	}
	if !called {
		t.Error("补齐 allow 后应调用端点")
	}
	if len(sent) != 0 {
		t.Errorf("空白名单应剔除全部动作参数，实际发出 %v（退回全量透传了）", sent)
	}

	// 反向对照 2：已登记 action 仍按白名单只保留 title。
	allow["listed"] = map[string]bool{"title": true}
	called = false
	sent = nil
	if _, err := c(context.Background(),
		map[string]any{"action": "listed", "title": "x", "order_by": "id"}, inv2); err != nil {
		t.Fatalf("listed 应成功：%v", err)
	}
	if fmt.Sprint(sent["title"]) != "x" {
		t.Errorf("listed 应保留白名单字段 title，实际=%v", sent)
	}
	if _, ok := sent["order_by"]; ok {
		t.Errorf("listed 不应透传白名单外字段 order_by，实际=%v", sent)
	}
}
