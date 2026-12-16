package config

import (
	"testing"
)

// 分站站群新增页面的菜单项同时是管理员分组权限 KEY（R-1202）。
// 缺一项的后果：前端权限页勾不到，非超管即使授权了分站管理也进不去。
func TestPlaceStationMenuPathsRegistered(t *testing.T) {
	want := map[string]string{
		"/archive/place/region":   "/plugin/place/region",
		"/archive/place/business": "/plugin/place/business",
		"/archive/place/batch":    "/plugin/place/batch",
		"/archive/place/publish":  "/plugin/place/publish-task",
	}
	found := map[string]*Menu{}
	var archiveMenus []*Menu
	for _, g := range MenuGroups() {
		if g.Key == "archive" {
			archiveMenus = g.Menus
		}
		for _, m := range g.Menus {
			if _, ok := want[m.Path]; ok {
				found[m.Path] = m
			}
		}
	}
	for path, backend := range want {
		m, ok := found[path]
		if !ok {
			t.Fatalf("菜单清单缺少 %s（站群子页面无法被授权）", path)
		}
		if m.Backend != backend {
			t.Errorf("%s 的 Backend=%q，期望 %q", path, m.Backend, backend)
		}
		if m.GroupKey != "archive" {
			t.Errorf("%s 的 GroupKey=%q，期望 archive", path, m.GroupKey)
		}
	}

	// 通用 /plugin/place 的前缀比子端点短，必须排在子菜单之后，
	// 否则 AdminMenuPathForURI 先命中通用项，子权限项永远不可达。
	genericIdx := -1
	subLastIdx := -1
	for i, m := range archiveMenus {
		if m.Path == "/archive/place" {
			genericIdx = i
		}
		if _, ok := want[m.Path]; ok {
			subLastIdx = i
		}
	}
	if genericIdx < 0 {
		t.Fatal("断言空转：archive 组里找不到 /archive/place")
	}
	if subLastIdx > genericIdx {
		t.Errorf("站群子菜单必须排在 /archive/place 之前（generic=%d, subLast=%d）", genericIdx, subLastIdx)
	}
}
