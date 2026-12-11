package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
)

// 回收站的核心不变式：正常列表永远排除软删记录。
// 列表/详情/取消等入口统一走 recycled_at=0 过滤；导出与前台统计也必须各自过滤，漏一处就会让删除的数据继续出现在业务里。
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
							if lit.Value == "`recycled_at` = 0" || lit.Value == "\"`recycled_at` = 0\"" {
								found = true
							}
						}
					}
				}
				return true
			})
			if !found {
				t.Fatalf("%s 没有过滤 recycled_at = 0", tc.fn)
			}
		})
	}
}

// dao.go 的迁移收尾会无条件 DROP 所有模型的 deleted_at 列，并且
// `DELETE FROM table WHERE deleted_at is not null` 清一遍数据。
// 我们的软删列是 NOT NULL 的 bigint，叫 deleted_at 会让一轮版本迁移
// 把 orders/users 全表清空再删列。这里锁住列名不能回退。
func TestRecycleColumnDoesNotCollideWithMigrationCleanup(t *testing.T) {
	src, err := os.ReadFile("dao.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `DropColumn(table, "deleted_at")`) {
		t.Fatal("断言空转：dao.go 里找不到 deleted_at 清理逻辑")
	}
	for _, tc := range []struct {
		name  string
		model interface{}
	}{
		{"Order", model.Order{}},
		{"User", model.User{}},
	} {
		typ := reflect.TypeOf(tc.model)
		for i := 0; i < typ.NumField(); i++ {
			tag := typ.Field(i).Tag.Get("gorm")
			if strings.Contains(tag, "column:deleted_at") {
				t.Fatalf("%s.%s 用了 deleted_at 列，会被迁移清理并清空数据", tc.name, typ.Field(i).Name)
			}
		}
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
