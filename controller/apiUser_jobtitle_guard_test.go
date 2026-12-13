package controller

import (
	"os"
	"strings"
	"testing"
)

// 源码级护栏：前台「修改我的资料」接口不得写 users.job_title。
//
// job_title 会作为 author.jobTitle 进结构化数据，是 E-E-A-T 的资质信号。
// 前台接口如果透传它，任何注册用户都能把自己写成「首席专家 / 主任医师」，
// 等于给站点批量生产虚假资质 —— 而且不会报错，只会静默写库。
//
// 为什么不写成行为测试：ApiUpdateUserDetail 需要真实 iris 上下文与登录态注入，
// 成本高于收益；这里锁住的是「赋值存在且在调用之前」这一可观察事实。
//
// 反向对照：删掉 ApiUpdateUserDetail 里的 `req.JobTitle = nil`，本测试立即变红
// （TestApiUpdateUserDetailDropsJobTitle）；若把它挪到 UpdateUserInfo 之后，
// TestApiUpdateUserDetailDropsJobTitleBeforeSave 变红。
func TestApiUpdateUserDetailDropsJobTitle(t *testing.T) {
	body := readHandlerBody(t, "apiUser.go", "func ApiUpdateUserDetail(ctx iris.Context)")

	if !strings.Contains(body, "req.JobTitle = nil") {
		t.Fatalf("ApiUpdateUserDetail 必须显式丢弃 req.JobTitle（前台不能自封作者职务）：\n%s", body)
	}
	// 只允许这一处引用：出现两次通常意味着又把它读回去用了。
	if got := strings.Count(body, "req.JobTitle"); got != 1 {
		t.Errorf("req.JobTitle 在 ApiUpdateUserDetail 内应只出现 1 次（置 nil），实际 %d 次", got)
	}
}

func TestApiUpdateUserDetailDropsJobTitleBeforeSave(t *testing.T) {
	body := readHandlerBody(t, "apiUser.go", "func ApiUpdateUserDetail(ctx iris.Context)")

	drop := strings.Index(body, "req.JobTitle = nil")
	save := strings.Index(body, "UpdateUserInfo(")
	if drop < 0 {
		t.Fatalf("ApiUpdateUserDetail 缺 req.JobTitle = nil")
	}
	if save < 0 {
		t.Fatalf("ApiUpdateUserDetail 未调用 UpdateUserInfo，测试锚点失效")
	}
	if drop > save {
		t.Fatalf("req.JobTitle = nil 必须写在 UpdateUserInfo 之前，否则置空不生效")
	}
}

// 分销商自助接口复用同一个 UserRequest，同样不能让它成为写职务的后门。
// 反向对照：在 ApiUpdateRetailerInfo 里加一句 req.JobTitle 相关赋值，本测试变红。
func TestApiUpdateRetailerInfoDoesNotTouchJobTitle(t *testing.T) {
	body := readHandlerBody(t, "apiAgency.go", "func ApiUpdateRetailerInfo(ctx iris.Context)")

	if strings.Contains(body, "JobTitle") {
		t.Errorf("ApiUpdateRetailerInfo 不应触碰 job_title（前台接口只能读不能写）：\n%s", body)
	}
}

// readHandlerBody 截取从 signature 开始到下一个顶层 func 之前的源码。
func readHandlerBody(t *testing.T, file, signature string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", file, err)
	}
	src := string(b)
	start := strings.Index(src, signature)
	if start < 0 {
		t.Fatalf("%s 里找不到 %q（函数签名被改动？）", file, signature)
	}
	body := src[start:]
	if end := strings.Index(body[1:], "\nfunc "); end > 0 {
		body = body[:end+1]
	}
	return body
}
