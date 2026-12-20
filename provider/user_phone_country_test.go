package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// TestSaveUserInfoPhoneCountry 锁住后台添加/编辑用户时区号的保存语义：
//
//  1. 新建保存 phone_country（带 + 号/空格会归一成纯数字）；
//  2. PATCH 未传 phone_country 时保持原值；
//  3. 全量表单清空/未传时回落默认 86（与列默认值一致，不能存成空串）；
//  4. 非法区号（非数字 / 0 开头 / 超过 4 位）必须拒绝，避免脏值让短信链路报错。
//
// 反向对照：去掉 SaveUserInfo 里的 library.Assign(&user.PhoneCountry, ...)，
// 第 1 条立即变红（库里 phone_country 仍为空/86）。
func TestSaveUserInfoPhoneCountry(t *testing.T) {
	w := newZeroValueTestSite(t)

	userName := fmt.Sprintf("user_country_%d", time.Now().UnixNano())
	created, err := w.SaveUserInfo(&request.UserRequest{
		UserName:     userName,
		Phone:        library.Ptr("13800138000"),
		PhoneCountry: library.Ptr(" +852 "),
	})
	if err != nil {
		t.Fatalf("新建用户失败：%v", err)
	}
	defer func() { _ = w.DB.Unscoped().Delete(&model.User{}, created.Id).Error }()

	if created.PhoneCountry != "852" {
		t.Errorf("phone_country 应归一为纯数字 852，实际 %q", created.PhoneCountry)
	}

	// PATCH 只改真实姓名：区号必须保持 852。
	patched, err := w.SaveUserInfo(&request.UserRequest{
		Id:       created.Id,
		RealName: library.Ptr("区号测试"),
	})
	if err != nil {
		t.Fatalf("PATCH 用户失败：%v", err)
	}
	if patched.PhoneCountry != "852" {
		t.Errorf("PATCH 未传 phone_country 应保持原值，实际 %q", patched.PhoneCountry)
	}

	// 全量表单显式清空（或未传）→ 回落默认 86，不落空串。
	cleared, err := w.SaveUserInfo(&request.UserRequest{
		Id:           created.Id,
		UserName:     userName,
		PhoneCountry: library.Ptr(""),
		UpdateAll:    true,
	})
	if err != nil {
		t.Fatalf("清空区号失败：%v", err)
	}
	if cleared.PhoneCountry != "86" {
		t.Errorf("空 phone_country 应回落 86，实际 %q", cleared.PhoneCountry)
	}

	// 非法区号必须拒绝，且不能写坏库里的原值。
	for _, bad := range []string{"abc", "086", "12345"} {
		if _, err := w.SaveUserInfo(&request.UserRequest{
			Id:           created.Id,
			PhoneCountry: library.Ptr(bad),
		}); err == nil {
			t.Errorf("非法区号 %q 应报错，实际保存成功", bad)
		}
	}
	var reloaded model.User
	if err := w.DB.Where("id = ?", created.Id).Take(&reloaded).Error; err != nil {
		t.Fatalf("读回用户失败：%v", err)
	}
	if reloaded.PhoneCountry != "86" {
		t.Errorf("非法区号被写入后库内值应保持 86，实际 %q", reloaded.PhoneCountry)
	}
}
