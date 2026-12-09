package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"
)

// 回收站的核心不变式：正常列表永远排除软删记录。
// 这两处是全局入口（导出、统计也走它们），漏一处就会让删除的数据继续出现在业务里。
func TestNormalListsExcludeSoftDeletedRecords(t *testing.T) {
	for _, tc := range []struct {
		file string
		fn   string
	}{
		{"order.go", "GetOrderList"},
		{"user.go", "GetUserList"},
	} {
		t.Run(tc.fn, func(t *testing.T) {
			fset := token.NewFileSet()
			parsed, err := parser.ParseFile(fset, tc.file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			fn := findMethodDecl(parsed, tc.fn)
			if fn == nil {
				t.Fatalf("找不到 %s，断言空转", tc.fn)
			}
			found := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					for _, arg := range call.Args {
						if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
							if lit.Value == "`deleted_at` = 0" || lit.Value == "\"`deleted_at` = 0\"" {
								found = true
							}
						}
					}
				}
				return true
			})
			if !found {
				t.Fatalf("%s 没有过滤 deleted_at = 0", tc.fn)
			}
		})
	}
}

// 批量 ID 归一化：去重、去 0，避免重复删除与空批次。
func TestRecycleIDs(t *testing.T) {
	got := recycleIDs([]uint{3, 0, 3, 9, 0})
	want := []uint{3, 9}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := recycleIDs(nil); len(got) != 0 {
		t.Fatalf("空批次应返回空，实际 %v", got)
	}
}
