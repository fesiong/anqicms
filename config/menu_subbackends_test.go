package config

import "testing"

// 步骤 1 契约：这些后台接口原本未登记 Backend/SubBackends，宽松版权限中间件对
// 「未映射 URI」直接放行，导致零权限管理员也能调用。它们各自对应前端已有菜单页面，
// 必须归口到该页面的权限 Path（复用现有 Path，不新增权限 KEY，避免存量分组失权）。
func TestAdminEndpointsMapToExistingMenuPermissions(t *testing.T) {
	cases := map[string]string{
		// 全局设置 / 内容设置 / Robots / 更新缓存页
		"/setting/favicon":        "/setting/system",
		"/setting/favicon/delete": "/setting/system",
		"/setting/currency":       "/setting/system",
		"/setting/thumb/rebuild":  "/setting/content",
		"/setting/convert/webp":   "/setting/content",
		"/setting/robots-preset":  "/plugin/seo/robots",
		"/setting/migratedb":      "/tool/cache",
		// 文档列表批量操作 / 导入
		"/archive/delete":               "/archive/list",
		"/archive/delete/image":         "/archive/list",
		"/archive/recover":              "/archive/list",
		"/archive/release":              "/archive/list",
		"/archive/recommend":            "/archive/list",
		"/archive/status":               "/archive/list",
		"/archive/time":                 "/archive/list",
		"/archive/sort":                 "/archive/list",
		"/archive/parent":               "/archive/list",
		"/archive/plan":                 "/archive/list",
		"/archive/category":             "/archive/list",
		"/archive/import":               "/archive/list",
		"/archive/import/status":        "/archive/list",
		"/archive/import/exceltemplate": "/archive/list",
		"/archive/tags":                 "/archive/list",
		"/archive/fill-img-alt":         "/archive/list",
		// 分类 / 内容模型
		"/category/delete":          "/archive/category",
		"/category/count":           "/archive/category",
		"/module/list":              "/archive/module",
		"/module/delete":            "/archive/module",
		"/module/field/delete":      "/archive/module",
		"/module/geo-fields/ensure": "/archive/module",
		// 内容采集
		"/collector/setting":                 "/plugin/contentops/collector",
		"/collector/article/replace":         "/plugin/contentops/collector",
		"/collector/article/collect":         "/plugin/contentops/collector",
		"/collector/article/start":           "/plugin/contentops/collector",
		"/collector/article/combination/get": "/plugin/contentops/collector",
		"/collector/keyword/dig":             "/plugin/contentops/collector",
		// AI 自动写作
		"/aigenerate/checkapi":        "/plugin/contentops/aigenerate",
		"/aigenerate/setting":         "/plugin/contentops/aigenerate",
		"/aigenerate/article/collect": "/plugin/contentops/aigenerate",
		"/aigenerate/article/start":   "/plugin/contentops/aigenerate",
		"/aigenerate/plans":           "/plugin/contentops/aigenerate",
		// 商城功能（暂归口订单/用户管理）
		"/plugin/communication/order/list": "/plugin/commerce/order",
		"/plugin/communication/setting":    "/plugin/commerce/order",
		"/plugin/shipping/setting":         "/plugin/commerce/order",
		"/plugin/coupon/list":              "/plugin/commerce/order",
		"/plugin/activity/list":            "/plugin/commerce/order",
		"/plugin/wishlist/list":            "/plugin/commerce/user",
		// 旧版统计页
		"/statistic/archive":        "/statistic/archive",
		"/statistic/spider":         "/statistic/spider",
		"/statistic/traffic":        "/statistic/traffic",
		"/statistic/detail":         "/statistic/detail",
		"/statistic/detail/export":  "/statistic/detail",
		"/statistic/dates":          "/statistic/detail",
		"/statistic/include":        "/statistic/includes",
		"/statistic/include/detail": "/statistic/includes",
		"/statistic/live":           "/statistic/archive",
		"/statistic/conversion":     "/statistic/archive",
		"/statistic/coupon":         "/statistic/archive",
		"/statistic/customer":       "/statistic/archive",
		"/statistic/product":        "/statistic/archive",
		"/statistic/search":         "/statistic/archive",
		"/statistic/search/detail":  "/statistic/archive",
		"/statistic/order":          "/statistic/archive",
	}
	for uri, want := range cases {
		got := firstMenuForURI(DefaultMenuGroups, uri)
		if got == nil {
			t.Errorf("%s 未映射到任何菜单，期望 %s", uri, want)
			continue
		}
		if got.Path != want {
			t.Errorf("%s 映射到 %q，期望 %s", uri, got.Path, want)
		}
	}
	// 反向对照：未登记的同类 URI 必须仍然无法映射，证明不是宽泛的前缀兜底。
	for _, uri := range []string{"/archive/not-a-real-op", "/plugin/unknownfeature/list", "/setting/not-a-real-setting"} {
		if got := firstMenuForURI(DefaultMenuGroups, uri); got != nil {
			t.Errorf("反向对照失败：未登记 URI %s 映射到了 %q", uri, got.Path)
		}
	}
}
