package controller

import (
	"strings"
	"testing"
)

// retailerInfoHandlerViolations 检查 ApiGetRetailerInfo 源码是否满足三条不变量：
//  1. 未识别到登录用户时直接按未登录拒绝（路由漏挂中间件时 fail closed）；
//  2. 读自己与读他人两条路径都经过 provider.SanitizePublicUser 脱敏；
//  3. 读他人时只允许分销员，且不把原始 model.User 直接放进响应。
func retailerInfoHandlerViolations(src string) []string {
	var violations []string
	if !strings.Contains(src, "provider.SanitizePublicUser(user, true)") {
		violations = append(violations, "读自己路径未经过 provider.SanitizePublicUser(user, true)")
	}
	if !strings.Contains(src, "provider.SanitizePublicUser(user, false)") {
		violations = append(violations, "读他人路径未经过 provider.SanitizePublicUser(user, false)")
	}
	if !strings.Contains(src, "IsRetailer != 1") {
		violations = append(violations, "读他人路径未校验 IsRetailer 分销员身份")
	}
	if !strings.Contains(src, "StatusNoLogin") {
		violations = append(violations, "缺少 userId==0 时的未登录拒绝分支")
	}
	if strings.Contains(src, `"data": user,`) {
		violations = append(violations, "响应直接返回了原始 user 记录")
	}
	return violations
}

// 锁住 2026-12-31 报告的 /api/retailer/info 未授权读取全部会员资料：
// 路由挂 middleware.UserAuth 由 route/retailer_guard_test.go 锁定，
// 这里锁 handler 自身不能把完整记录交给匿名或其它会员。
func TestApiGetRetailerInfoNeverReturnsRawUser(t *testing.T) {
	src := readFuncSource(t, "apiAgency.go", "ApiGetRetailerInfo")
	if violations := retailerInfoHandlerViolations(src); len(violations) > 0 {
		t.Fatalf("ApiGetRetailerInfo 不满足隐私约束：%s", strings.Join(violations, "；"))
	}

	// 反向对照：逐条改坏后护栏必须报出对应问题。
	cases := []struct {
		name    string
		mutate  func(string) string
		wantSub string
	}{
		{
			name: "去掉读他人脱敏",
			mutate: func(s string) string {
				return strings.ReplaceAll(s, "provider.SanitizePublicUser(user, false)", "user")
			},
			wantSub: "读他人路径未经过 provider.SanitizePublicUser(user, false)",
		},
		{
			name:    "去掉读自己脱敏",
			mutate:  func(s string) string { return strings.ReplaceAll(s, "provider.SanitizePublicUser(user, true)", "user") },
			wantSub: "读自己路径未经过 provider.SanitizePublicUser(user, true)",
		},
		{
			name:    "去掉分销员校验",
			mutate:  func(s string) string { return strings.ReplaceAll(s, "IsRetailer != 1", "false") },
			wantSub: "读他人路径未校验 IsRetailer 分销员身份",
		},
		{
			name:    "去掉未登录拒绝",
			mutate:  func(s string) string { return strings.ReplaceAll(s, "StatusNoLogin", "StatusFailed") },
			wantSub: "缺少 userId==0 时的未登录拒绝分支",
		},
	}
	for _, c := range cases {
		mutated := c.mutate(src)
		if mutated == src {
			t.Fatalf("反向对照「%s」未生效：源码里找不到待改坏的片段", c.name)
		}
		found := false
		for _, v := range retailerInfoHandlerViolations(mutated) {
			if strings.Contains(v, c.wantSub) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("反向对照「%s」未生效：期望报出「%s」，实际 %v", c.name, c.wantSub, retailerInfoHandlerViolations(mutated))
		}
	}
}
