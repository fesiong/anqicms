package config

import (
	"os"
	"strings"
	"testing"
)

// 回收站页面路径同时是管理员分组权限 KEY（AGENTS.md 的既有教训）：
// 前端加路由但这里不登记，分组权限就永远勾不上。
func TestRecycleMenuPathsRegistered(t *testing.T) {
	src, err := os.ReadFile("menu.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	for _, want := range []string{`Path:     "/plugin/commerce/order/recycle"`, `Path:     "/plugin/commerce/user/recycle"`} {
		if !strings.Contains(text, want) {
			t.Errorf("config/menu.go 缺少菜单 %s", want)
		}
	}
	if !strings.Contains(text, "DefaultMenuGroups") {
		t.Fatal("断言空转：找不到默认菜单组")
	}
}
