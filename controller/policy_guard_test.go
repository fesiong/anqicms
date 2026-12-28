package controller

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

type policyErr string

func (e policyErr) Error() string { return string(e) }

func errPolicy(msg string) error { return policyErr(msg) }

func policyBlockText(b *ast.BlockStmt) string {
	var buf bytes.Buffer
	_ = printer.Fprint(&buf, token.NewFileSet(), b)
	return buf.String()
}

func policyParseFunc(t *testing.T, file, funcName, src string) *ast.FuncDecl {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, "package controller\n"+src, 0)
	if err != nil {
		t.Fatalf("解析 %s 源码失败: %v", funcName, err)
	}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == funcName {
			return fd
		}
	}
	t.Fatalf("源码里找不到 %s", funcName)
	return nil
}

func policyCallPos(fn *ast.FuncDecl, name string) token.Pos {
	pos := token.Pos(0)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
			if pos == 0 || call.Pos() < pos {
				pos = call.Pos()
			}
		}
		return true
	})
	return pos
}

func policyFindIf(fn *ast.FuncDecl, condFragment string) *ast.IfStmt {
	var found *ast.IfStmt
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if s, ok := n.(*ast.IfStmt); ok && found == nil && strings.Contains(s11ExprText(s.Cond), condFragment) {
			found = s
		}
		return true
	})
	return found
}

// S-10：ApiRegister 的协议校验必须位于短信校验与建号之前，并且写入同意时间/版本。
func TestApiRegisterAgreementGuard(t *testing.T) {
	check := func(t *testing.T, src string) error {
		fn := policyParseFunc(t, "apiUser.go", "ApiRegister", src)
		gate := policyFindIf(fn, "RegisterAgreementOpen")
		if gate == nil {
			return errPolicy("缺少 RegisterAgreementOpen 门禁")
		}
		body := policyBlockText(gate.Body)
		for _, want := range []string{"GetRegisterAgreement", "!req.AgreeTerms", "req.AgreedTermsAt", "req.AgreedTermsVersion"} {
			if !strings.Contains(body, want) {
				return errPolicy("协议门禁缺少 " + want)
			}
		}
		if verify := policyCallPos(fn, "VerifySmsCode"); verify != 0 && verify < gate.End() {
			return errPolicy("协议门禁必须在 VerifySmsCode 之前")
		}
		if reg := policyCallPos(fn, "RegisterUser"); reg != 0 && reg < gate.End() {
			return errPolicy("协议门禁必须在 RegisterUser 之前")
		}
		return nil
	}
	realSrc := readFuncSource(t, "apiUser.go", "ApiRegister")
	if err := check(t, realSrc); err != nil {
		t.Fatalf("真实源码护栏失败: %v", err)
	}
	bad := `func ApiRegister(ctx iris.Context) {
		if currentSite.PluginSms != nil && currentSite.PluginSms.Provider != "" {
			_ = currentSite.VerifySmsCode("86", "138", sms.SceneRegister, req.Code)
		}
		user, _ := currentSite.RegisterUser(&req)
		if currentSite.PluginUser != nil && currentSite.PluginUser.RegisterAgreementOpen {
			info, err := currentSite.GetRegisterAgreement()
			if err != nil || !req.AgreeTerms {
				return
			}
			req.AgreedTermsAt = 1
			req.AgreedTermsVersion = info.Version
		}
		_ = user
	}`
	if err := check(t, bad); err == nil {
		t.Fatal("反向对照失败：协议门禁排在 RegisterUser 之后仍判绿")
	}
}

// S-11：ApiAddSubscriber 的订阅验证码校验必须位于邮箱校验/查重落库之前。
func TestApiAddSubscriberCaptchaGuard(t *testing.T) {
	check := func(t *testing.T, src string) error {
		fn := policyParseFunc(t, "api.go", "ApiAddSubscriber", src)
		gate := policyFindIf(fn, "SubscriberCaptcha")
		if gate == nil {
			return errPolicy("缺少 SubscriberCaptcha 门禁")
		}
		body := policyBlockText(gate.Body)
		if !strings.Contains(body, "Store.Verify") {
			return errPolicy("验证码门禁未调用 Store.Verify")
		}
		if !strings.Contains(body, "VerificationCodeIsIncorrect") {
			return errPolicy("验证码错误文案不是复用既有键")
		}
		if verifyEmail := policyCallPos(fn, "VerifyEmailFormat"); verifyEmail != 0 && verifyEmail < gate.End() {
			return errPolicy("验证码门禁必须在邮箱格式校验之前")
		}
		if save := policyCallPos(fn, "SaveSubscriber"); save != 0 && save < gate.End() {
			return errPolicy("验证码门禁必须在 SaveSubscriber 之前")
		}
		return nil
	}
	realSrc := readFuncSource(t, "api.go", "ApiAddSubscriber")
	if err := check(t, realSrc); err != nil {
		t.Fatalf("真实源码护栏失败: %v", err)
	}
	bad := `func ApiAddSubscriber(ctx iris.Context) {
		if !currentSite.VerifyEmailFormat(req.Email) {
			return
		}
		_, _ = currentSite.SaveSubscriber(&req)
		if currentSite.Safe != nil && currentSite.Safe.SubscriberCaptcha == 1 {
			if !Store.Verify(req.CaptchaId, req.Captcha, true) {
				_ = ctx.Tr("VerificationCodeIsIncorrect")
				return
			}
		}
	}`
	if err := check(t, bad); err == nil {
		t.Fatal("反向对照失败：验证码校验排在落库之后仍判绿")
	}
}

func TestApiSystemInjectsRegisterAgreement(t *testing.T) {
	src := readFuncSource(t, "apiTag.go", "ApiSystem")
	if !strings.Contains(src, `settings["register_agreement"] = agreement`) || !strings.Contains(src, "GetRegisterAgreement()") {
		t.Fatal("ApiSystem 必须注入 register_agreement（始终返回该键）")
	}
}

func TestCaptchaEnabled(t *testing.T) {
	cases := []struct {
		name string
		cfg  *config.SafeConfig
		want bool
	}{
		{"nil", nil, false},
		{"both off", &config.SafeConfig{}, false},
		{"captcha on", &config.SafeConfig{Captcha: 1}, true},
		{"subscriber captcha on", &config.SafeConfig{SubscriberCaptcha: 1}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := captchaEnabled(tc.cfg); got != tc.want {
				t.Fatalf("captchaEnabled=%v want %v", got, tc.want)
			}
		})
	}
}
func TestGenerateCaptchaUsesSharedCondition(t *testing.T) {
	src := readFuncSource(t, "common.go", "GenerateCaptcha")
	if !strings.Contains(src, "captchaEnabled(safeSetting)") {
		t.Fatal("GenerateCaptcha 必须使用 captchaEnabled（兼容仅开启订阅验证码的站点）")
	}
	// 反向对照：旧条件不包含订阅验证码门禁，必须能被识别
	oldCond := strings.Replace(src, "captchaEnabled(safeSetting)", "safeSetting == nil || safeSetting.Captcha != 1", 1)
	if strings.Contains(oldCond, "captchaEnabled(safeSetting)") {
		t.Fatal("反向对照失效：未找到待替换条件")
	}
}
