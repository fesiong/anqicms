package middleware

import (
	"testing"

	"kandaoni.com/anqicms/config"
)

// SubBackends 必须也参与 URI→权限 Path 映射：财务页的提现/佣金 tab 共用页面权限。
func TestAdminMenuPathForURISupportsSubBackends(t *testing.T) {
	groups := []*config.MenuGroup{{
		Key: "plugin",
		Menus: []*config.Menu{
			{
				Path:        "/plugin/commerce/finance",
				Name:        "财务管理",
				Backend:     "/plugin/finance",
				SubBackends: []string{"/plugin/withdraw", "/plugin/commission"},
			},
		},
	}}
	cases := map[string]string{
		"/plugin/finance/list":      "/plugin/commerce/finance",
		"/plugin/withdraw/list":     "/plugin/commerce/finance",
		"/plugin/withdraw/approval": "/plugin/commerce/finance",
		"/plugin/commission/list":   "/plugin/commerce/finance",
	}
	for uri, want := range cases {
		got, ok := AdminMenuPathForURI(uri, groups)
		if !ok || got != want {
			t.Errorf("AdminMenuPathForURI(%q)=%q(%v)，期望 %q", uri, got, ok, want)
		}
	}
	// 反向对照：未登记的 URI 仍必须 mapped=false，证明不是命中任意路径。
	if got, ok := AdminMenuPathForURI("/plugin/unknown/list", groups); ok || got != "" {
		t.Errorf("未登记 URI 不应映射，实际 %q(%v)", got, ok)
	}
}

// 生产菜单清单对 5 个历史错配项的现行映射必须成立（API 权限归口到真实页面权限）。
func TestProductionMenuMapsTabEndpointsToPagePermission(t *testing.T) {
	cases := map[string]string{
		"/setting/diyfield":       "/design/diyfield",
		"/plugin/withdraw/list":   "/plugin/commerce/finance",
		"/plugin/commission/list": "/plugin/commerce/finance",
		"/plugin/subscriber/list": "/plugin/channel/subscription",
		"/admin/group/detail":     "/account/group/list",
		"/admin/group/delete":     "/account/group/list",
		"/admin/delete":           "/account/list",
	}
	for uri, want := range cases {
		got, ok := AdminMenuPathForURI(uri, config.MenuGroups())
		if !ok {
			t.Errorf("%s 未映射到菜单权限（非超管会被拒绝或落到错误权限）", uri)
			continue
		}
		if got != want {
			t.Errorf("%s 映射到 %q，期望 %q", uri, got, want)
		}
	}
}

// 旧分组里存的 /plugin/withdraw 等历史 KEY 在权限校验时必须等同于新 Path。
func TestAdminGroupAllowsLegacyPermissionAliases(t *testing.T) {
	// 直接验证归一化后前缀匹配的语义，避免依赖数据库构造非超管分组。
	for oldPerm, front := range map[string]string{
		"/setting/diyfield":     "/design/diyfield",
		"/plugin/withdraw":      "/plugin/commerce/finance",
		"/plugin/佣金管理":          "/plugin/commerce/finance",
		"/plugin/subscriber":    "/plugin/channel/subscription",
		"/account/group/detail": "/account/group/list",
	} {
		perms := config.NormalizeMenuPermissions([]string{oldPerm})
		if len(perms) != 1 || perms[0] != front {
			t.Errorf("旧权限 %q 归一化为 %v，期望 [%q]", oldPerm, perms, front)
		}
	}
	// 反向对照：未授权的新 Path 不能被旧 KEY 误放行。
	perms := config.NormalizeMenuPermissions([]string{"/setting/diyfield"})
	if got, ok := AdminMenuPathForURI("/plugin/finance/list", config.MenuGroups()); !ok || got == perms[0] {
		t.Errorf("反向对照失败：/plugin/finance/list 映射=%q(%v) 不应等于旧权限归一化结果 %q", got, ok, perms[0])
	}
}
