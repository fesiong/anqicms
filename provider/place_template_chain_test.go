package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
)

// readFuncSourceByName 提取指定文件里某个函数的源码文本（go/ast）。
func readFuncSourceByName(t *testing.T, file string, funcName string) string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 %s 失败：%v", file, err)
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName {
			continue
		}
		start := fset.Position(fn.Pos()).Offset
		end := fset.Position(fn.End()).Offset
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读取 %s 失败：%v", file, err)
		}
		return string(data[start:end])
	}
	t.Fatalf("%s 里找不到函数 %s，断言失效", file, funcName)
	return ""
}

// readTypeSourceByName 提取指定文件里某个类型声明（struct）的源码文本。
func readTypeSourceByName(t *testing.T, file string, typeName string) string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 %s 失败：%v", file, err)
	}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		for _, spec := range gen.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != typeName {
				continue
			}
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("读取 %s 失败：%v", file, err)
			}
			return string(data[fset.Position(ts.Pos()).Offset:fset.Position(ts.End()).Offset])
		}
	}
	t.Fatalf("%s 里找不到类型 %s，断言失效", file, typeName)
	return ""
}

// TestPlaceTemplateChainLivesInOnePlace 锁定「分站模板优先级链只有一份」。
//
// 这条链此前在 controller/place.go 与 provider/htmlCache.go 各写了一遍：
// 直出页面用一份，静态缓存用另一份。两份一旦漂移，直出与缓存就会渲染不同模板，
// 而且只在命中缓存时显形（刷新一下页面样式就变了），极难排查。
//
// 因此：链必须只存在于 provider.ResolvePlaceTemplate，两个调用点都不得再内联。
func TestPlaceTemplateChainLivesInOnePlace(t *testing.T) {
	chain := readFuncSourceByName(t, "place.go", "ResolvePlaceTemplate")

	// 链本身必须包含三段判定，缺一段就说明优先级被改坏了。
	for _, marker := range []string{
		"place/detail-%d.html", // 单分站专属模板
		"GetPlaceTemplate",     // 继承上级模板
		"place/detail.html",    // 默认模板
	} {
		if !strings.Contains(chain, marker) {
			t.Errorf("ResolvePlaceTemplate 缺少判定 %q，优先级链不完整", marker)
		}
	}
	// 显式指定的模板必须优先级最高（放在专属模板判定之前）。
	if !strings.Contains(chain, "place.Template") {
		t.Error("ResolvePlaceTemplate 没有处理后台显式指定的模板")
	}

	// 两个调用点都不得再内联优先级链。
	callSites := []struct {
		file string
		fn   string
	}{
		{"../controller/place.go", "PlacePage"},
		{"htmlCache.go", "BuildSinglePlaceCache"},
	}
	for _, c := range callSites {
		src := readFuncSourceByName(t, c.file, c.fn)
		if !strings.Contains(src, "ResolvePlaceTemplate(") {
			t.Errorf("%s 的 %s 没有调用 ResolvePlaceTemplate：模板优先级链被复制成两份，直出页与缓存页可能渲染不同模板", c.file, c.fn)
		}
		if strings.Contains(src, "place/detail-%d.html") {
			t.Errorf("%s 的 %s 又内联了一份模板优先级链，必须收敛到 provider.ResolvePlaceTemplate", c.file, c.fn)
		}
	}
}

// TestResolvePlaceTemplatePriority 验证优先级链的实际行为。
func TestResolvePlaceTemplatePriority(t *testing.T) {
	w := &Website{}

	exists := func(name string) bool { return name == "place/detail-7.html" }

	// 1、后台显式指定模板优先，且不做存在性校验（不存在时由调用方守卫转 404）
	got := w.ResolvePlaceTemplate(&model.Place{Id: 7, Template: "place/custom.html"}, func(string) bool { return false })
	if got != "place/custom.html" {
		t.Errorf("显式模板优先级失效，得到 %q", got)
	}

	// 2、单分站专属模板次之
	got = w.ResolvePlaceTemplate(&model.Place{Id: 7}, exists)
	if got != "place/detail-7.html" {
		t.Errorf("应命中 place/detail-7.html，得到 %q", got)
	}

	// 3、都不命中时落到默认模板（ParentId=0 时不会查库）
	got = w.ResolvePlaceTemplate(&model.Place{Id: 7}, func(string) bool { return false })
	if got != "place/detail.html" {
		t.Errorf("应回落到默认模板 place/detail.html，得到 %q", got)
	}

	// 4、nil 分站不得 panic
	got = w.ResolvePlaceTemplate(nil, exists)
	if got != "place/detail.html" {
		t.Errorf("nil 分站应返回默认模板，得到 %q", got)
	}
}
