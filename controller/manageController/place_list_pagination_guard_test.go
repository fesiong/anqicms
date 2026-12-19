package manageController

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// 护栏：PluginPlaceList 不得在循环里逐行调 GetRegionById/GetRegionPath，
// 区域名/路径与模板继承标签必须走 provider 的批量填充入口 FillPlaceDisplayMeta。
// 同时锁住分页模式判定（Query().Has 存在性判断）与分页查询入口 ListPlacesPage。

// placeListForbiddenLookups 是禁止在 PluginPlaceList 内直接调用的逐行查询方法。
var placeListForbiddenLookups = map[string]bool{
	"GetRegionById": true,
	"GetRegionPath": true,
}

// scanPlaceListCalls 解析函数源码，收集选择器调用名。
func scanPlaceListCalls(t *testing.T, funcSrc string) map[string]int {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "pluginPlace.go", "package manageController\n"+funcSrc, 0)
	if err != nil {
		t.Fatalf("解析 PluginPlaceList 失败：%v", err)
	}
	calls := map[string]int{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		calls[sel.Sel.Name]++
		return true
	})
	return calls
}

func TestPlaceListNoPerRowRegionLookup(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PluginPlaceList"]
	if !ok {
		t.Fatal("PluginPlaceList 不存在")
	}
	calls := scanPlaceListCalls(t, body)

	for name := range placeListForbiddenLookups {
		if calls[name] > 0 {
			t.Errorf("PluginPlaceList 不应逐行调用 %s（区域名/路径必须走批量填充）", name)
		}
	}
	if calls["FillPlaceDisplayMeta"] == 0 {
		t.Error("PluginPlaceList 未调用 FillPlaceDisplayMeta 批量填充展示字段")
	}
	if calls["ListPlacesPageWithCount"] == 0 {
		t.Error("PluginPlaceList 未调用 ListPlacesPageWithCount 分页查询入口（exact 计数口径）")
	}

	// 反向对照：合成源码里出现被禁止的逐行查询必须被抓到（防扫描空转）。
	bad := `func PluginPlaceList(ctx iris.Context) {
	r := currentSite.GetRegionById(1)
	p := currentSite.GetRegionPath(1)
	_ = r
	_ = p
}`
	badCalls := scanPlaceListCalls(t, bad)
	if badCalls["GetRegionById"] != 1 || badCalls["GetRegionPath"] != 1 {
		t.Fatalf("反向对照失效：合成的逐行查询未被识别，calls=%v", badCalls)
	}

	// 正向对照：批量填充入口本身不应被当成违规调用。
	good := `func PluginPlaceList(ctx iris.Context) {
	currentSite.FillPlaceDisplayMeta(places, "d", "i")
}`
	goodCalls := scanPlaceListCalls(t, good)
	for name := range placeListForbiddenLookups {
		if goodCalls[name] > 0 {
			t.Fatalf("正向对照失效：批量填充被误判为违规调用 %s", name)
		}
	}
}

func TestPlaceListPaginationModeDetection(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PluginPlaceList"]
	if !ok {
		t.Fatal("PluginPlaceList 不存在")
	}
	// 分页模式必须按 query 键存在性判定（Has），不能用 URLParamIntDefault 的默认值区分。
	for _, want := range []string{`query.Has("page")`, `query.Has("page_size")`} {
		if !strings.Contains(body, want) {
			t.Errorf("PluginPlaceList 缺少分页存在性判断 %s", want)
		}
	}
}
