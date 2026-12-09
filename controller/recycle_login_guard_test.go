package controller

import (
	"os"
	"strings"
	"testing"
)

// 需求 #15：客户进回收站后禁止登录。所有登录平台最终都汇到 ApiLogin，
// 在这里拦截一处即可覆盖密码/短信/微信/Google，别在每个 LoginViaXxx 里各写一遍。
func TestApiLoginRejectsSoftDeletedUser(t *testing.T) {
	src, err := os.ReadFile("apiUser.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "user.RecycledAt > 0") {
		t.Fatal("ApiLogin 必须拦截 RecycledAt > 0 的用户")
	}
	if !strings.Contains(text, "func ApiLogin(ctx iris.Context)") {
		t.Fatal("断言空转：找不到 ApiLogin")
	}
	if strings.Index(text, "user.RecycledAt > 0") > strings.Index(text, "user.Status != config.UserStatusActive") {
		t.Fatal("软删拦截必须排在状态检查之前，否则分支永远走不到")
	}
}
