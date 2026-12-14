package controller

import (
	"strings"
	"testing"
)

// 源码级护栏：前台「修改我的资料」接口不得写作者资质与社交账号。
//
// users.credentials / users.social_profiles 会作为 author.hasCredential /
// author.sameAs 进结构化数据，和 job_title 一样是「这个人凭什么可信」的信号。
// 前台接口若透传，任何注册用户都能给自己挂「一级建造师」「某某协会会员」，
// 并把别人的主页写成自己的 sameAs —— 等于开放自助认证，且不会报错。
//
// 反向对照：删掉 ApiUpdateUserDetail 里的 req.Credentials = nil，
// 本测试第一条断言立即变红。
func TestApiUpdateUserDetailDropsAuthorCredentialFields(t *testing.T) {
	body := readHandlerBody(t, "apiUser.go", "func ApiUpdateUserDetail(ctx iris.Context)")

	for _, field := range []string{"req.Credentials = nil", "req.SocialProfiles = nil"} {
		if !strings.Contains(body, field) {
			t.Fatalf("ApiUpdateUserDetail 必须显式丢弃 %s（前台不能自填资质）：\n%s", field, body)
		}
	}
	// 每处只允许出现一次：出现两次通常意味着又被读回去用了。
	for _, name := range []string{"req.Credentials", "req.SocialProfiles"} {
		if got := strings.Count(body, name); got != 1 {
			t.Errorf("%s 在 ApiUpdateUserDetail 内应只出现 1 次（置 nil），实际 %d 次", name, got)
		}
	}
}

func TestApiUpdateUserDetailDropsAuthorCredentialBeforeSave(t *testing.T) {
	body := readHandlerBody(t, "apiUser.go", "func ApiUpdateUserDetail(ctx iris.Context)")

	save := strings.Index(body, "UpdateUserInfo(")
	if save < 0 {
		t.Fatalf("ApiUpdateUserDetail 未调用 UpdateUserInfo，测试锚点失效")
	}
	for _, field := range []string{"req.Credentials = nil", "req.SocialProfiles = nil"} {
		drop := strings.Index(body, field)
		if drop < 0 {
			t.Fatalf("ApiUpdateUserDetail 缺 %s", field)
		}
		if drop > save {
			t.Fatalf("%s 必须写在 UpdateUserInfo 之前，否则清空不生效", field)
		}
	}
}

// 分销商自助接口复用同一个 UserRequest，同样不能成为写资质的后门。
// 反向对照：在 ApiUpdateRetailerInfo 里加一句 req.Credentials 相关赋值，本测试变红。
func TestApiUpdateRetailerInfoDoesNotTouchAuthorFields(t *testing.T) {
	body := readHandlerBody(t, "apiAgency.go", "func ApiUpdateRetailerInfo(ctx iris.Context)")

	for _, name := range []string{"Credentials", "SocialProfiles"} {
		if strings.Contains(body, name) {
			t.Errorf("ApiUpdateRetailerInfo 不应触碰 %s（前台接口只能读不能写）：\n%s", name, body)
		}
	}
}
