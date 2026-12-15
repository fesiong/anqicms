package middleware

import (
	"testing"

	"kandaoni.com/anqicms/config"
)

// GEO 端点URI是 /plugin/geo/*（route/manage.go 的 geo party），
// 前端权限 KEY 是 /plugin/seo/geo。菜单项的 Backend 必须能把前者映射到后者，
// 否则非超管分组即使勾了 GEO 菜单，访问这些端点仍会被 AdminPermission 拒绝。
func TestGeoMenuMapsAllEndpoints(t *testing.T) {
	uris := []string{
		"/plugin/geo/setting",
		"/plugin/geo/seed",
		"/plugin/geo/ai",
		"/plugin/geo/audit",
		"/plugin/geo/audit/status",
		"/plugin/geo/audit/latest",
		"/plugin/geo/report/1",
	}
	for _, uri := range uris {
		front, mapped := AdminMenuPathForURI(uri, config.MenuGroups())
		if !mapped {
			t.Errorf("%s 无法映射到任何菜单项：非超管访问会被拦截", uri)
			continue
		}
		if front != "/plugin/seo/geo" {
			t.Errorf("%s 映射到 %q，期望 /plugin/seo/geo", uri, front)
		}
	}
}
