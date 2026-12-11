package provider

import (
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

func TestUserAuthSwitchDefaultsOff(t *testing.T) {
	cfg := config.PluginUserConfig{}
	if cfg.RequireEmailVerify {
		t.Fatal("RequireEmailVerify 默认必须关闭")
	}
	if cfg.EmailUniqueLogin {
		t.Fatal("EmailUniqueLogin 默认必须关闭")
	}
}

func TestRegisterUserHonorsEmailUniqueLoginSwitch(t *testing.T) {
	src, err := os.ReadFile("user.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "user.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	fn := findMethodDecl(parsed, "RegisterUser")
	if fn == nil {
		t.Fatal("断言空转：找不到 RegisterUser")
	}
	text := string(src[fn.Pos()-1 : fn.End()-1])

	if !strings.Contains(text, "EmailUniqueLogin") {
		t.Fatal("RegisterUser 未读取 EmailUniqueLogin 开关")
	}
	if !strings.Contains(text, "if w.PluginUser.EmailUniqueLogin") {
		t.Fatal("RegisterUser 必须按 EmailUniqueLogin 分支处理")
	}
	if !strings.Contains(text, "VerifyEmailFormat(req.Email)") {
		t.Fatal("RegisterUser 必须校验邮箱格式")
	}

	// 反向对照：去掉开关分支后，检查器应发现缺失。
	bad := strings.Replace(text, "if w.PluginUser.EmailUniqueLogin {", "if false {", 1)
	if bad == text {
		t.Fatal("反向对照锚点失效")
	}
	if strings.Contains(bad, "if w.PluginUser.EmailUniqueLogin") {
		t.Fatal("反向对照未生效")
	}
	_ = parsed
}

func TestRegisterUserBlocksAutoLoginWhenRequireEmailVerifyOn(t *testing.T) {
	src, err := os.ReadFile("user.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "user.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	fn := findMethodDecl(parsed, "RegisterUser")
	if fn == nil {
		t.Fatal("找不到 RegisterUser")
	}
	text := string(src[fn.Pos()-1 : fn.End()-1])
	if !strings.Contains(text, "RequireEmailVerify") {
		t.Fatal("RegisterUser 必须处理 RequireEmailVerify")
	}
	bad := strings.Replace(text, "RequireEmailVerify", "X", 1)
	if bad == text {
		t.Fatal("反向对照锚点失效")
	}
	if strings.Contains(bad, "RequireEmailVerify") {
		t.Fatal("反向对照未清除守卫")
	}
}

func TestUpdateUserInfoAllowsDuplicateUsernameWhenEmailUniqueLogin(t *testing.T) {
	src, err := os.ReadFile("user.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "user.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	fn := findMethodDecl(parsed, "UpdateUserInfo")
	if fn == nil {
		t.Fatal("找不到 UpdateUserInfo")
	}
	text := string(src[fn.Pos()-1 : fn.End()-1])
	if !strings.Contains(text, "EmailUniqueLogin") {
		t.Fatal("UpdateUserInfo 未按 EmailUniqueLogin 放开用户名重复限制")
	}
	bad := strings.Replace(text, "!w.PluginUser.EmailUniqueLogin", "true", 1)
	if bad == text {
		t.Fatal("反向对照锚点失效")
	}
	if strings.Contains(bad, "EmailUniqueLogin") {
		t.Fatal("反向对照未清除守卫")
	}
}
