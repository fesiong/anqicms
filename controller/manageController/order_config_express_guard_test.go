package manageController

import (
	"go/ast"
	"testing"
)

// 订单配置走的是「手写赋值白名单」，不是整包覆盖。
// 新增字段若漏了白名单，schema 里有、保存时被静默吞掉（AGENTS.md 的既有教训）。
func TestOrderConfigFormPersistsExpressCompanies(t *testing.T) {
	fn := mustFindFunc(t, "pluginOrder.go", "PluginOrderConfigForm")

	assigned := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for _, lhs := range assign.Lhs {
			if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "ExpressCompanies" {
				assigned = true
			}
		}
		return true
	})
	if !assigned {
		t.Fatal("PluginOrderConfigForm 没有把 ExpressCompanies 写回 currentSite.PluginOrder")
	}

	// 反向对照：确认解析到的确实是订单配置保存函数。
	if findSelector(fn, "SaveSettingValue") == "" {
		t.Fatal("断言空转：找不到 SaveSettingValue")
	}
}
