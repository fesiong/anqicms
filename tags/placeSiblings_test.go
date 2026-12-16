package tags

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"kandaoni.com/anqicms/provider"
)

// B12 护栏：placeSiblings 模板标签（R-701 / R-704 / R-706）。
//
// 锁三件事：
//  1. 标签能被 pongo2 解析（含 endplaceSiblings 配对），错误配对必须报错；
//  2. 没有站点/没有分站数据时输出空且不报错（R-704「无数据输出空」）；
//  3. Execute 接线：名单走 PlaceSiblingPlaces、Link 由 GetUrl 现算并写入模板变量。

func newPlaceSiblingsTestSet(t *testing.T) *pongo2.TemplateSet {
	t.Helper()
	if err := pongo2.RegisterTag("placeSiblings", TagPlaceSiblingsParser); err != nil {
		t.Fatalf("注册 placeSiblings 标签失败：%v", err)
	}
	return pongo2.NewSet("place-siblings-test", pongo2.DefaultLoader)
}

func TestPlaceSiblingsTagParsesAndHandlesEmptyData(t *testing.T) {
	set := newPlaceSiblingsTestSet(t)

	tpl, err := set.FromString(`{% placeSiblings siblings %}{% if siblings %}GRID{% else %}EMPTY{% endif %}{% endplaceSiblings %}`)
	if err != nil {
		t.Fatalf("placeSiblings 标签解析失败：%v", err)
	}

	// 没有站点（或站点未连库）：Execute 提前返回，不 panic、不报错、不输出 grid。
	out, err := tpl.Execute(pongo2.Context{})
	if err != nil {
		t.Fatalf("placeSiblings 标签执行失败：%v", err)
	}
	if out != "" {
		t.Fatalf("无站点数据时应输出空，实际 %q", out)
	}

	// 站点存在但未初始化（DB 为 nil）：同样输出空且不报错。
	out, err = tpl.Execute(pongo2.Context{"website": &provider.Website{}})
	if err != nil {
		t.Fatalf("未初始化站点执行 placeSiblings 失败：%v", err)
	}
	if out != "" {
		t.Fatalf("未初始化站点应输出空，实际 %q", out)
	}

	// 反向对照：结束标签名字不匹配必须解析失败，证明配对检查不是空转。
	if _, err := set.FromString(`{% placeSiblings siblings %}x{% endplaceSiblings wrong %}`); err == nil {
		t.Fatal("endplaceSiblings 名字不匹配时应该解析失败")
	}
	if _, err := set.FromString(`{% placeSiblings siblings %}x`); err == nil {
		t.Fatal("缺少 endplaceSiblings 时应该解析失败")
	}
}

func checkPlaceSiblingsExecuteWiring(src string) []string {
	need := []string{
		"currentSite.PlaceSiblingPlaces(place)",
		"currentSite.GetUrl(provider.PatternPlace",
		"tmpPlace.Link =",
		"ctx.Private[node.name] = resultList",
		"node.wrapper.Execute(ctx, writer)",
	}
	var missing []string
	for _, needle := range need {
		if !strings.Contains(src, needle) {
			missing = append(missing, needle)
		}
	}
	return missing
}

func TestPlaceSiblingsTagExecuteWiring(t *testing.T) {
	src := readTagFuncSource(t, "placeSiblings.go", "Execute")
	if missing := checkPlaceSiblingsExecuteWiring(src); len(missing) > 0 {
		t.Fatalf("placeSiblings.Execute 接线缺失：%v（互链 grid 会缺链接或模板体不渲染）", missing)
	}

	// 反向对照：删掉 Link 赋值与模板体执行后，同一个检查函数必须报缺失。
	bad := strings.Replace(src, "tmpPlace.Link =", "tmpPlace.Title =", 1)
	if bad == src {
		t.Fatal("反向对照锚点失效：找不到 tmpPlace.Link 赋值")
	}
	bad = strings.Replace(bad, "node.wrapper.Execute(ctx, writer)", "// wrapper skipped", 1)
	if strings.Contains(bad, "node.wrapper.Execute(ctx, writer)") {
		t.Fatal("反向对照锚点失效：找不到 wrapper.Execute 调用")
	}
	if missing := checkPlaceSiblingsExecuteWiring(bad); len(missing) != 2 {
		t.Fatalf("反向对照失效：期望报告 2 处缺失，实际 %v", missing)
	}
}

// readTagFuncSource 提取 tags 包内指定函数的源码文本（同包测试辅助）。
func readTagFuncSource(t *testing.T, file, funcName string) string {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", file, err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 %s 失败：%v", file, err)
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName {
			continue
		}
		return string(src[fset.Position(fn.Pos()).Offset:fset.Position(fn.End()).Offset])
	}
	t.Fatalf("%s 中找不到函数 %s", file, funcName)
	return ""
}
