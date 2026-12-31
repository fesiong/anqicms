package manageController

import (
	"os"
	"strings"
	"testing"
)

// canIssueSubSiteLogin 锁住票据签发条件：只有当前站点超管（adminId == 1），
// 且目标站点不是当前站点时才允许。非超管拿到任意目标站点票据（尤其默认站点 1）
// 都会直接变成超管会话。
func TestCanIssueSubSiteLogin(t *testing.T) {
	cases := []struct {
		name        string
		adminId     uint
		currentSite uint
		targetSite  uint
		want        bool
	}{
		{"非超管请求默认站点票据必须拒绝", 2, 1, 1, false},
		{"非超管请求其它站点票据必须拒绝", 2, 1, 2, false},
		{"未登录请求必须拒绝", 0, 1, 2, false},
		{"超管请求自己所在站点必须拒绝", 1, 1, 1, false},
		{"超管请求其它站点允许", 1, 1, 2, true},
		{"多语言主站超管请求子站点允许", 1, 2, 3, true},
		{"目标站点为 0 必须拒绝", 1, 1, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := canIssueSubSiteLogin(tc.adminId, tc.currentSite, tc.targetSite); got != tc.want {
				t.Fatalf("canIssueSubSiteLogin(%d,%d,%d)=%v, want %v",
					tc.adminId, tc.currentSite, tc.targetSite, got, tc.want)
			}
		})
	}
}

// 源码级护栏：LoginSubWebsite 必须先调用 canIssueSubSiteLogin 鉴权，
// 且早于查询目标站点/签发票据（GetWebsite、SignAdminSSO）。
// 反向对照：删掉守卫调用或在签发后调用，本测试都会失败。
func TestLoginSubWebsiteChecksCallerBeforeIssuingTicket(t *testing.T) {
	raw, err := os.ReadFile("website.go")
	if err != nil {
		t.Fatalf("读取 website.go 失败：%v", err)
	}
	src := string(raw)
	start := strings.Index(src, "func LoginSubWebsite(")
	if start < 0 {
		t.Fatal("未找到 LoginSubWebsite")
	}
	body := src[start:]
	if end := strings.Index(body[1:], "\nfunc "); end > 0 {
		body = body[:end+1]
	}
	guardAt := strings.Index(body, "canIssueSubSiteLogin(")
	if guardAt < 0 {
		t.Fatal("LoginSubWebsite 未调用 canIssueSubSiteLogin 校验调用者")
	}
	getAt := strings.Index(body, "provider.GetWebsite(")
	if getAt < 0 {
		t.Fatal("LoginSubWebsite 里找不到 provider.GetWebsite，断言已失效")
	}
	signAt := strings.Index(body, "provider.SignAdminSSO(")
	if signAt < 0 {
		t.Fatal("LoginSubWebsite 里找不到 provider.SignAdminSSO，断言已失效")
	}
	if guardAt > getAt || guardAt > signAt {
		t.Fatal("canIssueSubSiteLogin 必须在查询目标站点和签发票据之前调用")
	}
}
