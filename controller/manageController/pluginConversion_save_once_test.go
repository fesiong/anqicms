package manageController

import (
	"go/ast"
	"testing"
)

// TestSaveConversionSettingSavesOnce 锁住「转化配置保存只写库一次」：
// provider.SaveConversionSetting 已同步注册表站点副本与当前站点内存配置，
// handler 不得再对 GetWebsite(id) 重复整包保存（旧实现会写两次库并吞掉第二次错误）。
// 反向对照：恢复那段 w2.SaveConversionSetting 后本断言计数为 2，立刻变红。
func TestSaveConversionSettingSavesOnce(t *testing.T) {
	fn := mustFindFunc(t, "pluginConversion.go", "SaveConversionSetting")
	calls := 0
	hasMerge := false
	ast.Inspect(fn, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
			if node.Name == "mergeConversionConfig" {
				hasMerge = true
			}
		case *ast.SelectorExpr:
			if node.Sel.Name == "SaveConversionSetting" {
				calls++
			}
		}
		return true
	})
	if !hasMerge {
		t.Fatal("SaveConversionSetting 应使用 mergeConversionConfig —— 断言前提不成立")
	}
	if calls != 1 {
		t.Fatalf("SaveConversionSetting 调用次数 = %d, want 1（重复整包写库且吞错）", calls)
	}
}
