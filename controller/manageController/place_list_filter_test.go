package manageController

import (
	"strings"
	"testing"
)

// R-326：分站列表必须支持 biz_id / region_id / level / status / published 筛选，
// 且筛选模式下不再构建树（否则子节点会因父节点被筛掉而丢失）。
func checkPlaceListFilters(body string) []string {
	var errs []string
	for _, marker := range []string{
		"ctx.URLParamIntDefault(\"id\"",
		"tx = tx.Where(dialect.Q(tx, \"`id` = ?\"), id)",
		"id > 0 || title != \"\"",
		"ctx.URLParamIntDefault(\"biz_id\"",
		"ctx.URLParamIntDefault(\"region_id\"",
		"tx = tx.Where(dialect.Q(tx, \"`biz_id` = ?\"), bizId)",
		"tx = tx.Where(dialect.Q(tx, \"`region_id` = ?\"), regionId)",
		"tx = tx.Where(dialect.Q(tx, \"`parent_id` = ?\"), parentId)",
		"tx = tx.Where(dialect.Q(tx, \"`level` = ?\"), level)",
		"tx = tx.Where(dialect.Q(tx, \"`status` = ?\"), status)",
		"tx = tx.Where(dialect.Q(tx, \"`published_at` > 0\"))",
		"tx = tx.Where(dialect.Q(tx, \"`published_at` = 0\"))",
		"parseOptionalIntParam",
		"if !paged && hasFilter {",
		"showType = config.CategoryShowTypeList",
	} {
		if !strings.Contains(body, marker) {
			errs = append(errs, "缺少实现片段："+marker)
		}
	}
	return errs
}

func TestPlaceListSupportsStationFilters(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PluginPlaceList"]
	if !ok {
		t.Fatal("PluginPlaceList 不存在")
	}
	if errs := checkPlaceListFilters(body); len(errs) > 0 {
		t.Fatalf("PluginPlaceList 筛选实现不完整：\n- %s", strings.Join(errs, "\n- "))
	}

	mutations := []struct {
		name     string
		old, new string
	}{
		{"去掉按ID查询", `tx = tx.Where(dialect.Q(tx, "` + "`id`" + ` = ?"), id)`, ""},
		{"去掉业务线筛选", `tx = tx.Where(dialect.Q(tx, "` + "`biz_id`" + ` = ?"), bizId)`, ""},
		{"去掉区域筛选", `tx = tx.Where(dialect.Q(tx, "` + "`region_id`" + ` = ?"), regionId)`, ""},
		{"去掉层级筛选", `tx = tx.Where(dialect.Q(tx, "` + "`level`" + ` = ?"), level)`, ""},
		{"去掉发布状态筛选", `tx = tx.Where(dialect.Q(tx, "` + "`published_at`" + ` = 0"))`, ""},
		{"筛选时不切列表模式", "showType = config.CategoryShowTypeList", ""},
	}
	for _, m := range mutations {
		t.Run("反向对照-"+m.name, func(t *testing.T) {
			bad := strings.Replace(body, m.old, m.new, 1)
			if bad == body {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段")
			}
			if errs := checkPlaceListFilters(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}
