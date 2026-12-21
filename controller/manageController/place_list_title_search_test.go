package manageController

import (
	"strings"
	"testing"
)

// 分站列表 title 搜索的大表降级口径（与 archive 列表一致）：
// places 行数估算 > 5,000,000 时改为前缀匹配 title%，否则保持 %title% 模糊匹配。
// 分页 / 非分页 / 筛选模式共用同一个 ops 闭包，title 条件必须只有一处。

func TestPlaceTitleLikePatternThreshold(t *testing.T) {
	cases := []struct {
		name string
		rows int64
		want string
	}{
		{"空表", 0, "%厦门%"},
		{"小表", 1024, "%厦门%"},
		{"阈值下界", placeTitlePrefixThreshold - 1, "%厦门%"},
		{"恰好等于阈值", placeTitlePrefixThreshold, "%厦门%"},
		{"超过阈值", placeTitlePrefixThreshold + 1, "厦门%"},
		{"远超阈值", placeTitlePrefixThreshold * 2, "厦门%"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := placeTitleLikePattern("厦门", c.rows); got != c.want {
				t.Errorf("placeTitleLikePattern(rows=%d) = %q，期望 %q", c.rows, got, c.want)
			}
		})
	}
}

func TestResolvePlaceTitleLikePatternUsesExplainCount(t *testing.T) {
	const wantSQL = "SELECT id FROM places"

	// 小表：调用估算 SQL，返回前后模糊
	var gotSQL string
	small := resolvePlaceTitleLikePattern("思明", func(sql string) int64 {
		gotSQL = sql
		return 100
	})
	if gotSQL != wantSQL {
		t.Errorf("估算 SQL = %q，期望 %q（与 archive 同款固定 SQL）", gotSQL, wantSQL)
	}
	if small != "%思明%" {
		t.Errorf("小表匹配模式 = %q，期望 %%思明%%", small)
	}

	// 大表：同一 SQL，返回前缀匹配
	large := resolvePlaceTitleLikePattern("思明", func(sql string) int64 {
		if sql != wantSQL {
			t.Fatalf("估算 SQL = %q，期望 %q", sql, wantSQL)
		}
		return placeTitlePrefixThreshold + 1
	})
	if large != "思明%" {
		t.Errorf("大表匹配模式 = %q，期望 思明%%", large)
	}
}

func TestResolvePlaceTitleLikePatternEmptyAndNil(t *testing.T) {
	called := false
	countFn := func(string) int64 {
		called = true
		return placeTitlePrefixThreshold + 1
	}
	if got := resolvePlaceTitleLikePattern("", countFn); got != "%%" {
		t.Errorf("空标题模式 = %q，期望 %%%%", got)
	}
	if called {
		t.Error("空标题不应触发 EXPLAIN 估算查询")
	}
	if got := resolvePlaceTitleLikePattern("厦门", nil); got != "%厦门%" {
		t.Errorf("countFn 为空时模式 = %q，期望 %%厦门%%", got)
	}
}

func checkPlaceTitleSearch(body string) []string {
	var errs []string
	if !strings.Contains(body, "resolvePlaceTitleLikePattern(title, getPlaceRowsEstimate)") {
		errs = append(errs, "title 搜索未通过 resolvePlaceTitleLikePattern + getPlaceRowsEstimate 生成 LIKE 模式")
	}
	if !strings.Contains(body, `currentSite.GetExplainCount("SELECT id FROM places")`) {
		errs = append(errs, "缺少 currentSite.GetExplainCount(\"SELECT id FROM places\") 表量估算")
	}
	if !strings.Contains(body, "if !placeRowsEstimated {") {
		errs = append(errs, "places 表行数估算未做请求内复用（title 阈值与 total 估算应共用一次 EXPLAIN）")
	}
	if strings.Contains(body, `"%"+title+"%"`) {
		errs = append(errs, "仍残留直接拼接的模糊匹配 %title%")
	}
	if n := strings.Count(body, "`title` like ?"); n != 1 {
		errs = append(errs, "title 条件必须只有一处（分页/非分页/筛选共用），实际出现次数与预期不符")
	}
	if n := strings.Count(body, "GetExplainCount("); n != 1 {
		errs = append(errs, "GetExplainCount 调用次数异常（表量估算应请求内复用，只调用一次）")
	}
	return errs
}

func TestPlaceListTitleSearchUsesLargeTableFallback(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PluginPlaceList"]
	if !ok {
		t.Fatal("PluginPlaceList 不存在")
	}
	if errs := checkPlaceTitleSearch(body); len(errs) > 0 {
		t.Fatalf("PluginPlaceList title 搜索实现不符合大表降级口径：\n- %s", strings.Join(errs, "\n- "))
	}

	// 反向对照：改回原来的无条件模糊匹配必须被抓到。
	mutations := []struct {
		name string
		old  string
		new  string
	}{
		{
			"改回无条件模糊匹配",
			`like := resolvePlaceTitleLikePattern(title, getPlaceRowsEstimate)
			tx = tx.Where(dialect.Like(tx, "` + "`title`" + ` like ?"), like)`,
			`tx = tx.Where(dialect.Q(tx, "` + "`title`" + ` like ?"), "%"+title+"%")`,
		},
		{
			"去掉 GetExplainCount",
			`currentSite.GetExplainCount("SELECT id FROM places")`,
			`0`,
		},
		{
			"取消表量估算缓存",
			"if !placeRowsEstimated {",
			"if true {",
		},
	}
	for _, m := range mutations {
		t.Run("反向对照-"+m.name, func(t *testing.T) {
			bad := strings.Replace(body, m.old, m.new, 1)
			if bad == body {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段")
			}
			if errs := checkPlaceTitleSearch(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}

func checkPlaceListExactCount(body string) []string {
	var errs []string
	for _, want := range []string{
		`ctx.URLParamBoolDefault("exact", false)`,
		"ListPlacesPageWithCount(ops, page, pageSize, exact,",
		`"exact":     exactOut,`,
	} {
		if !strings.Contains(body, want) {
			errs = append(errs, "缺少 exact 计数接入片段："+want)
		}
	}
	return errs
}

// 分站列表 total 口径对齐 archive：支持 exact 参数，分页响应返回 exact 字段，
// 非精确估算复用同一份表量估算器。
func TestPlaceListExactCountWiring(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PluginPlaceList"]
	if !ok {
		t.Fatal("PluginPlaceList 不存在")
	}
	if errs := checkPlaceListExactCount(body); len(errs) > 0 {
		t.Fatalf("PluginPlaceList exact 计数实现不完整：\n- %s", strings.Join(errs, "\n- "))
	}
	mutations := []struct {
		name     string
		old, new string
	}{
		{"去掉 exact 参数解析", `exact := ctx.URLParamBoolDefault("exact", false)`, `exact := false`},
		{"回退到纯精确分页", "ListPlacesPageWithCount(ops, page, pageSize, exact,", "ListPlacesPage(ops, page, pageSize, exact,"},
		{"响应去掉 exact 字段", `"exact":     exactOut,`, ""},
	}
	for _, m := range mutations {
		t.Run("反向对照-"+m.name, func(t *testing.T) {
			bad := strings.Replace(body, m.old, m.new, 1)
			if bad == body {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段")
			}
			if errs := checkPlaceListExactCount(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}
