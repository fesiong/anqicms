package manageController

import (
	"go/ast"
	"testing"
)

// TestSaveStatisticSettingUsesLockedUpdate 锁住统计配置保存走 provider 的统一临界区：
// handler 不得自行无锁替换 PluginStatistics 指针、另行生成密钥或二次写库。
// 反向对照：恢复旧实现（直接 `w2.PluginStatistics = &req` + EnsureStatisticSecret
// + SaveSettingValue）后本断言立刻变红。
func TestSaveStatisticSettingUsesLockedUpdate(t *testing.T) {
	fn := mustFindFunc(t, "pluginStatistic.go", "SaveStatisticSetting")
	var hasUpdate, hasMerge bool
	var forbidden []string
	forbiddenNames := map[string]bool{
		"PluginStatistics":      true,
		"EnsureStatisticSecret": true,
		"SaveSettingValue":      true,
	}
	ast.Inspect(fn, func(n ast.Node) bool {
		se, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch {
		case se.Sel.Name == "UpdateStatisticSetting":
			hasUpdate = true
		case se.Sel.Name == "MergeJSONPayload":
			hasMerge = true
		case forbiddenNames[se.Sel.Name]:
			forbidden = append(forbidden, se.Sel.Name)
		}
		return true
	})
	if !hasMerge {
		t.Fatal("SaveStatisticSetting 应使用 MergeJSONPayload 部分更新 —— 断言前提不成立")
	}
	if !hasUpdate {
		t.Fatal("SaveStatisticSetting 必须调用 provider.UpdateStatisticSetting 在站点级锁内完成读-改-写")
	}
	if len(forbidden) > 0 {
		t.Fatalf("SaveStatisticSetting 不应直接操作 %v（无锁替换指针/额外生成密钥/重复写库）", forbidden)
	}
}
