package manageController

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

func readFuncSourceForTest(t *testing.T, file, funcName string) string {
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

// TestSaveSubscriberCategorySyncsSequenceAfterExplicitID 锁定：订阅分类在
// req.Id > 0 但库里不存在时会按传入主键新建；PostgreSQL 的 serial 序列不会
// 随显式 ID 前移，保存后必须补同步，否则下一次自增新增分类会撞主键 23505。
func TestSaveSubscriberCategorySyncsSequenceAfterExplicitID(t *testing.T) {
	src := readFuncSourceForTest(t, "pluginSubscriber.go", "SaveSubscriberCategory")
	call := `provider.SyncSequenceAfterExplicitID(currentSite.DB, "subscriber_categories")`
	if !strings.Contains(src, call) {
		t.Fatalf("SaveSubscriberCategory 缺少显式 ID 新建后的序列同步调用：%s", call)
	}
	// 反向对照：删掉调用后，同一个校验必须判红。
	if strings.Contains(strings.Replace(src, call, "noop", 1), call) {
		t.Fatal("反向对照失败：删掉同步调用后护栏仍然通过")
	}
}
