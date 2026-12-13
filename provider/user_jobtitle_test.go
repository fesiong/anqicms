package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 职务（users.job_title）会直接进 JSON-LD 的 author.jobTitle，是 E-E-A-T 的资质信号。
// 这批测试锁住三件事：
//
//  1. 存库前必须 trim —— 后台表单容易带首尾空格，`"高级工程师 "` 原样进结构化数据；
//  2. PATCH（UpdateAll=false）未传时保持原值 —— 否则改个昵称就把职务静默清空；
//  3. 显式传空串才清空 —— 后台确实需要「撤掉职务」的能力。
//
// 反向对照：删掉 SaveUserInfo 里的 JobTitle trim，第一条断言立即变红（"  高级工程师  " != "高级工程师"）。
func TestSaveUserInfoTrimsJobTitle(t *testing.T) {
	w := newZeroValueTestSite(t)

	userName := fmt.Sprintf("jt_user_%d", time.Now().UnixNano())
	created, err := w.SaveUserInfo(&request.UserRequest{
		UserName: userName,
		JobTitle: library.Ptr("  高级工程师  "),
	})
	if err != nil {
		t.Fatalf("新建用户失败：%v", err)
	}
	defer func() { _ = w.DB.Unscoped().Delete(&model.User{}, created.Id).Error }()

	if created.JobTitle != "高级工程师" {
		t.Errorf("job_title 应 trim 后存库，期望 %q，实际 %q", "高级工程师", created.JobTitle)
	}

	// PATCH 只改真实姓名：job_title 必须保留。
	patched, err := w.SaveUserInfo(&request.UserRequest{
		Id:       created.Id,
		RealName: library.Ptr("职务测试"),
	})
	if err != nil {
		t.Fatalf("PATCH 用户失败：%v", err)
	}
	if patched.JobTitle != "高级工程师" {
		t.Errorf("PATCH 未传 job_title 应保持原值，实际 %q", patched.JobTitle)
	}

	// 显式空串：后台撤掉职务。
	cleared, err := w.SaveUserInfo(&request.UserRequest{
		Id:       created.Id,
		JobTitle: library.Ptr(""),
	})
	if err != nil {
		t.Fatalf("清空 job_title 失败：%v", err)
	}
	if cleared.JobTitle != "" {
		t.Errorf("显式传空串应清空 job_title，实际 %q", cleared.JobTitle)
	}
}
