package controller

import (
	"errors"
	"regexp"
	"testing"
)

// 2026-12-31 修复的未授权登录漏洞（GET /api/verify/email）：
//   - 旧实现 `verifyCode := CodeCache.Get(email, ...); if verifyCode != code` 在
//     未发码（Get 返回空串）且请求 code 为空时「空 == 空」直接放行，签发任意会员 token；
//     且 Get(clear=true) 在比较前就删条目，发过真码也会被一次错码请求清掉。
//   - 缓存键用原始入参 email，而查用户用归一化小写邮箱，大小写/首尾空格变体对不上。
//
// 修复后：校验统一走 CodeCache.Verify（空码拒绝、错码不消费、成功才按 clear 消费），
// 发信端与校验端都用归一化邮箱作 key。下面的检查器同时喂真实源码与合成坏源码，
// 做反向对照（坏源码必红、恢复绿），防止护栏空转。

// verifyEmailGuardError 返回第一条不满足的约束；nil 表示通过。
func verifyEmailGuardError(src string) error {
	// 不得再出现手工 Get + == 比较（空码漏洞的形态）。
	if regexp.MustCompile(`CodeCache\.Get\(`).MatchString(src) {
		return errors.New("仍在使用 CodeCache.Get 手工比较验证码：空码与空串相等会放行")
	}
	if !regexp.MustCompile(`CodeCache\.Verify\(\s*codeKey\s*,\s*code\s*,\s*state\s*!=\s*"reset"\s*\)`).MatchString(src) {
		return errors.New("必须通过 CodeCache.Verify(codeKey, code, state != \"reset\") 校验")
	}
	if !regexp.MustCompile(`codeKey\s*:=\s*provider\.NormalizeEmail\(`).MatchString(src) {
		return errors.New("codeKey 必须来自 provider.NormalizeEmail（与发信端同一归一化口径）")
	}
	return nil
}

func TestVerifyEmailRejectsEmptyCode(t *testing.T) {
	src := readFuncSource(t, "apiUser.go", "ApiVerifyEmail")
	if err := verifyEmailGuardError(src); err != nil {
		t.Fatalf("真实源码护栏失败：%v", err)
	}
	// 关键锚点复核：state=reset 仍须保留验证码，供后续重置提交消费。
	mustContain(t, src, `state\s*!=\s*"reset"`,
		"state=reset 必须保留验证码（其余 state 校验通过后才一次性消费）")

	// 反向对照 1：旧漏洞形态（Get + == 比较）必须被同一检查器判红。
	badLegacy := `func ApiVerifyEmail(ctx iris.Context) {
		email := ctx.URLParam("email")
		code := ctx.URLParam("code")
		verifyCode := library.CodeCache.Get(email, state != "reset")
		if verifyCode != code {
			return
		}
		user.Token = currentSite.GetUserAuthToken(user.Id, true)
	}`
	if err := verifyEmailGuardError(badLegacy); err == nil {
		t.Fatal("反向对照失败：旧漏洞形态未被判红")
	}

	// 反向对照 2：改了 Verify 但继续用原始 email 作 key（大小写变体仍可能绕过）也必须判红。
	badRawKey := `func ApiVerifyEmail(ctx iris.Context) {
		email := ctx.URLParam("email")
		code := ctx.URLParam("code")
		if !library.CodeCache.Verify(email, code, state != "reset") {
			return
		}
	}`
	if err := verifyEmailGuardError(badRawKey); err == nil {
		t.Fatal("反向对照失败：未归一化的 codeKey 未被判红")
	}

	// 恢复绿
	if err := verifyEmailGuardError(src); err != nil {
		t.Fatalf("恢复绿失败：%v", err)
	}
}

// 发信端必须与校验端使用同一归一化邮箱作验证码缓存 key，否则会出现
// 「用户按邮件里的真码输入反而 InvalidToken、空码反而通过」。
func TestSendVerifyEmailUsesNormalizedCodeKey(t *testing.T) {
	src := readFuncSource(t, "../provider/sendmail.go", "SendVerifyEmail")

	if !regexp.MustCompile(`CodeCache\.Generate\(\s*normalizeEmail\(user\.Email\)\s*\)`).MatchString(src) {
		t.Fatal("SendVerifyEmail 必须以 normalizeEmail(user.Email) 作为验证码缓存 key")
	}
	// 反向对照：未归一化的 key 写法必须不满足同一锚点。
	bad := `verifyCode := library.CodeCache.Generate(user.Email)`
	if regexp.MustCompile(`CodeCache\.Generate\(\s*normalizeEmail\(user\.Email\)\s*\)`).MatchString(bad) {
		t.Fatal("反向对照失败：未归一化的 key 仍命中锚点")
	}
}

// 密码重置同样以归一化邮箱为 key（发码在 SendVerifyEmail，校验/消费在 ApiResetUserPassword）。
func TestResetPasswordUsesNormalizedCodeKey(t *testing.T) {
	src := readFuncSource(t, "apiUser.go", "ApiResetUserPassword")

	mustContain(t, src, `emailKey\s*:=\s*provider\.NormalizeEmail\(req\.Email\)`,
		"重置密码校验必须以归一化邮箱为 key")
	mustContain(t, src, `CodeCache\.Verify\(\s*emailKey\s*,\s*req\.Code`,
		"必须以归一化邮箱 key 校验验证码")
	mustContain(t, src, `CodeCache\.Delete\(\s*emailKey\s*\)`,
		"改密成功后必须以同一归一化 key 消费验证码")
}
