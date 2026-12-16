package middleware

import (
	"testing"

	"kandaoni.com/anqicms/config"
)

// 站群子页面的前端权限 KEY（/archive/place/region|business|batch）必须能承接
// 对应的后端端点前缀（/plugin/place/region|business|batch）。
// 同时既有 /plugin/place 下的列表/详情/设置仍映射回 /archive/place ——
// 顺序写反就会让所有分站端点都落到子权限项上或反之。
func TestPlaceStationMenuMapsAllEndpoints(t *testing.T) {
	cases := []struct {
		uri  string
		want string
	}{
		{"/plugin/place/regions", "/archive/place/region"},
		{"/plugin/place/region-count", "/archive/place/region"},
		{"/plugin/place/region/form", "/archive/place/region"},
		{"/plugin/place/region/delete", "/archive/place/region"},
		{"/plugin/place/business/list", "/archive/place/business"},
		{"/plugin/place/business/detail", "/archive/place/business"},
		{"/plugin/place/business/form", "/archive/place/business"},
		{"/plugin/place/business/delete", "/archive/place/business"},
		{"/plugin/place/batch-generate", "/archive/place/batch"},
		{"/plugin/place/batch-generate/status", "/archive/place/batch"},
		{"/plugin/place/batch-delete", "/archive/place/batch"},
		{"/plugin/place/publish-task/list", "/archive/place/publish"},
		{"/plugin/place/publish-task/form", "/archive/place/publish"},
		{"/plugin/place/publish-task/delete", "/archive/place/publish"},
		{"/plugin/place/title-pool", "/archive/place"},
		{"/plugin/place/title/allocate", "/archive/place"},
		{"/plugin/place/list", "/archive/place"},
		{"/plugin/place/detail", "/archive/place"},
		{"/plugin/place/delete", "/archive/place"},
		{"/plugin/place/setting", "/archive/place"},
	}
	for _, c := range cases {
		front, mapped := AdminMenuPathForURI(c.uri, config.MenuGroups())
		if !mapped {
			t.Errorf("%s 无法映射到菜单项", c.uri)
			continue
		}
		if front != c.want {
			t.Errorf("%s 映射到 %q，期望 %q", c.uri, front, c.want)
		}
	}

	// 既有分组只勾了 /archive/place（父路径）时，新子页面的权限仍按前缀覆盖。
	// 与 adminGroupAllows 的 strings.HasPrefix(front, permission) 保持一致。
	if !hasPermissionPrefix("/archive/place/region", "/archive/place") {
		t.Error("既有 /archive/place 权限应覆盖新子页面")
	}
}

func hasPermissionPrefix(front, permission string) bool {
	return len(front) >= len(permission) && front[:len(permission)] == permission
}
