package config

import (
	"strings"
	"testing"
)

// firstMenuForURI 复刻 middleware.AdminMenuPathForURI 的前缀匹配规则（只看菜单顺序里的第一条命中）。
func firstMenuForURI(groups []*MenuGroup, uri string) *Menu {
	for _, g := range groups {
		for _, m := range g.Menus {
			if m.Backend != "" && strings.HasPrefix(uri, m.Backend) {
				return m
			}
			for _, backend := range m.SubBackends {
				if backend != "" && strings.HasPrefix(uri, backend) {
					return m
				}
			}
		}
	}
	return nil
}

// 积分记录页（前端路由 /plugin/commerce/user/integral）同时是管理员分组权限 KEY（AGENTS.md §8）：
// 前端加了路由，这里不登记的话权限就永远勾不上；登记了但排在通用 /plugin/user
// （用户管理）之后，又会被前缀抢先命中，权限仍然落不到新 KEY 上。
// 反向对照：删掉登记项、把 Path 写错、或把登记项挪到 /plugin/user 之后，本测试立即变红。
func TestIntegralMenuPathRegistered(t *testing.T) {
	for _, uri := range []string{"/plugin/user/integral", "/plugin/user/integral/logs"} {
		m := firstMenuForURI(DefaultMenuGroups, uri)
		if m == nil {
			t.Fatalf("%s 未映射到任何菜单", uri)
		}
		if m.Path != "/plugin/commerce/user/integral" {
			t.Errorf("%s 应映射到 /plugin/commerce/user/integral，实际 %+v", uri, m)
		}
		if m.Backend != "/plugin/user/integral" {
			t.Errorf("/plugin/commerce/user/integral 的 Backend 应为 /plugin/user/integral，实际 %q", m.Backend)
		}
	}

	// 反向对照：确认前缀匹配函数确实会命中更早的 /plugin/user，证明上面的“不落空”不是靠函数写死。
	shadowed := []*MenuGroup{{
		Key: "plugin",
		Menus: []*Menu{
			{Path: "/plugin/commerce/user", Backend: "/plugin/user"},
			{Path: "/plugin/commerce/user/integral", Backend: "/plugin/user/integral"},
		},
	}}
	if m := firstMenuForURI(shadowed, "/plugin/user/integral/logs"); m == nil || m.Path != "/plugin/commerce/user" {
		t.Fatalf("反向对照失败：前置 /plugin/user 菜单应抢走匹配，实际 %+v", m)
	}
}
