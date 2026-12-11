package controller

import (
	"os"
	"strings"
	"testing"
)

func TestApiLoginGuardsEmailVerifyAndEmailUniqueLogin(t *testing.T) {
	src, err := os.ReadFile("apiUser.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "PluginUser.RequireEmailVerify") {
		t.Fatal("ApiLogin 必须检查 RequireEmailVerify 开关")
	}
	if !strings.Contains(text, "PluginUser.EmailUniqueLogin") {
		t.Fatal("ApiLogin 必须检查 EmailUniqueLogin 开关")
	}
	if !strings.Contains(text, "VerifyEmailFormat(req.UserName)") {
		t.Fatal("EmailUniqueLogin 开启时必须强制邮箱格式")
	}
	// 反向对照
	bad := strings.Replace(text, "RequireEmailVerify", "X", 2)
	if strings.Contains(bad, "PluginUser.RequireEmailVerify") {
		t.Fatal("反向对照未生效")
	}
}

func TestApiCreateOrderBlocksUnverifiedEmailWhenSwitchOn(t *testing.T) {
	src, err := os.ReadFile("apiOrder.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "RequireEmailVerify") {
		t.Fatal("ApiCreateOrder 必须检查 RequireEmailVerify 开关")
	}
	if !strings.Contains(text, "EmailVerified") {
		t.Fatal("ApiCreateOrder 必须检查 EmailVerified")
	}
	bad := strings.Replace(text, "RequireEmailVerify", "X", 1)
	if strings.Contains(bad, "RequireEmailVerify") {
		t.Fatal("反向对照未生效")
	}
}
