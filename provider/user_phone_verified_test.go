package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// TestSaveUserInfoPhoneVerified 锁住后台编辑用户时 phone_verified 的维护规则：
//
//  1. 后台新建/填写的手机号默认未验证；
//  2. 管理员只改其它字段（号码与区号不变）时，已有的已验证状态必须保留；
//  3. 后台改动手机号或区号后，原验证状态失效（返回未验证，需要重新短信验证）。
//
// 反向对照：去掉 SaveUserInfo 里按号码变化重置 PhoneVerified 的分支，
// 第 3 条立即变红（改号后仍显示已验证）。
func TestSaveUserInfoPhoneVerified(t *testing.T) {
	w := newZeroValueTestSite(t)

	userName := fmt.Sprintf("user_verify_%d", time.Now().UnixNano())
	created, err := w.SaveUserInfo(&request.UserRequest{
		UserName:     userName,
		Phone:        library.Ptr("13800138000"),
		PhoneCountry: library.Ptr("86"),
	})
	if err != nil {
		t.Fatalf("新建用户失败：%v", err)
	}
	defer func() { _ = w.DB.Unscoped().Delete(&model.User{}, created.Id).Error }()

	if created.PhoneVerified {
		t.Error("后台手工新建带手机号的用户默认应为未验证")
	}

	// 模拟短信验证通过后的状态。
	if err := w.DB.Model(&model.User{}).Where("id = ?", created.Id).
		UpdateColumn("phone_verified", true).Error; err != nil {
		t.Fatalf("造已验证状态失败：%v", err)
	}

	// 只改备注（号码不变）：已验证状态保留。
	same, err := w.SaveUserInfo(&request.UserRequest{
		Id:           created.Id,
		UserName:     userName,
		Phone:        library.Ptr("13800138000"),
		PhoneCountry: library.Ptr("86"),
		Remark:       library.Ptr("只改备注"),
		UpdateAll:    true,
	})
	if err != nil {
		t.Fatalf("保存备注失败：%v", err)
	}
	if !same.PhoneVerified {
		t.Error("手机号与区号未变时，已验证状态不应被清掉")
	}

	// 改手机号：验证状态失效。
	changed, err := w.SaveUserInfo(&request.UserRequest{
		Id:           created.Id,
		UserName:     userName,
		Phone:        library.Ptr("13800138001"),
		PhoneCountry: library.Ptr("86"),
		UpdateAll:    true,
	})
	if err != nil {
		t.Fatalf("修改手机号失败：%v", err)
	}
	if changed.PhoneVerified {
		t.Error("后台改手机号后应重置为未验证")
	}
}

// TestRegisterUserPhoneVerifiedFlag RegisterUser 只有在内部标记 PhoneVerified=true
// （已通过短信验证码）时才把手机号标为已验证；普通注册填手机号不算已验证。
func TestRegisterUserPhoneVerifiedFlag(t *testing.T) {
	w := newZeroValueTestSite(t)

	ts := time.Now().UnixNano()
	phoneA := fmt.Sprintf("139%08d", ts%100000000)
	verified, err := w.RegisterUser(&request.ApiRegisterRequest{
		UserName:        fmt.Sprintf("reg_verified_%d", ts),
		Password:        "123456",
		Phone:           phoneA,
		PhoneCountry:    "86",
		PhoneNormalized: true,
		PhoneVerified:   true,
	})
	if err != nil {
		t.Fatalf("注册已验证手机号用户失败：%v", err)
	}
	defer func() { _ = w.DB.Unscoped().Delete(&model.User{}, verified.Id).Error }()
	if !verified.PhoneVerified {
		t.Error("PhoneVerified=true 注册时手机号应标记为已验证")
	}

	phoneB := fmt.Sprintf("137%08d", ts%100000000)
	unverified, err := w.RegisterUser(&request.ApiRegisterRequest{
		UserName:        fmt.Sprintf("reg_unverified_%d", ts),
		Password:        "123456",
		Phone:           phoneB,
		PhoneCountry:    "86",
		PhoneNormalized: true,
	})
	if err != nil {
		t.Fatalf("注册未验证手机号用户失败：%v", err)
	}
	defer func() { _ = w.DB.Unscoped().Delete(&model.User{}, unverified.Id).Error }()
	if unverified.PhoneVerified {
		t.Error("普通注册填写的手机号不应标记为已验证")
	}
}

// 老库缺 users.phone_verified 列时必须补列且幂等。
func TestEnsureUserPhoneVerifiedColumnIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)

	if err := w.ensureUserPhoneVerifiedColumn(); err != nil {
		t.Fatalf("补列应幂等，实际报错：%v", err)
	}
	if !w.DB.Migrator().HasColumn(&model.User{}, "phone_verified") {
		t.Fatal("users.phone_verified 列不存在")
	}
}
