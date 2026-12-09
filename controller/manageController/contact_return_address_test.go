package manageController

import (
	"go/ast"
	"testing"
)

// AGENTS.md 的既有教训：配置结构体加字段后，保存函数的手写赋值白名单
// 必须同步，否则 schema 里有、保存时被静默吞掉。
func TestSettingContactFormPersistsReturnAddress(t *testing.T) {
	fn := mustFindFunc(t, "setting.go", "SettingContactForm")
	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range assign.Lhs {
			if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "ReturnAddress" {
				found = true
			}
		}
		return true
	})
	if !found {
		t.Fatal("SettingContactForm 没有把 ReturnAddress 写回 currentSite.Contact")
	}
	if findSelector(fn, "SaveSettingValue") == "" {
		t.Fatal("断言空转：找不到 SaveSettingValue")
	}
}
