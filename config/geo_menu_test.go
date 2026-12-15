package config

import (
	"testing"
)

// GEO 就绪度页的路径兼职管理员分组权限 KEY。若 menu.go 漏了这一项，
// 非超管即使勾了「SEO/GEO」也拿不到 /plugin/seo/geo 权限，访问 /plugin/geo/*
// 端点会被 AdminPermission 拒掉（菜单映射丢失 → front 解析不到该前缀）。
func TestMenuGroupsIncludeGeoReadiness(t *testing.T) {
	var found *Menu
	for _, g := range MenuGroups() {
		for _, m := range g.Menus {
			if m.Path == "/plugin/seo/geo" {
				found = m
				break
			}
		}
	}
	if found == nil {
		t.Fatal("菜单清单缺少 /plugin/seo/geo（GEO 就绪度），非超管无法被授权访问该页")
	}
	// Backend 必须匹配真实端点 URI：/plugin/geo/*（见 route/manage.go 的 geo party）。
	// 填错成 /plugin/seo/geo 会让 AdminMenuPathForURI 映射不到，权限形同虚设。
	if found.Backend != "/plugin/geo" {
		t.Errorf("GEO 菜单 Backend=%q，期望 /plugin/geo", found.Backend)
	}
	if found.GroupKey != "plugin" {
		t.Errorf("GEO 菜单 GroupKey=%q，期望 plugin", found.GroupKey)
	}

	// 前端 i18n 已有 menu.plugin.seo.geo 文案；菜单 Path 必须与之一致，
	// 否则侧边栏显示原始路径。这里直接断言路径常量，防止改名漏改文案。
	if found.Path != "/plugin/seo/geo" {
		t.Errorf("GEO 菜单 Path=%q，期望 /plugin/seo/geo", found.Path)
	}
}
