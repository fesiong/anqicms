package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// TestSaveUserInfoRemark 锁住后台备注（users.remark）的保存语义：
//
//  1. 新建保存备注并裁掉首尾空白；
//  2. PATCH 未传 remark 时保持原值（不能被其它字段的保存顺手清掉）；
//  3. 显式传空串才清空；
//  4. 模型默认 JSON 不输出 remark（避免前台接口泄出内部备注），
//     后台接口通过 AdminRemark 投影。
//
// 反向对照：去掉 SaveUserInfo 里的 library.Assign(&user.Remark, ...)，
// 第 1 条立即变红（库里 remark 为空串）。
func TestSaveUserInfoRemark(t *testing.T) {
	w := newZeroValueTestSite(t)

	userName := fmt.Sprintf("user_remark_%d", time.Now().UnixNano())
	created, err := w.SaveUserInfo(&request.UserRequest{
		UserName: userName,
		Remark:   library.Ptr("  VIP 客户，已核对身份证  "),
	})
	if err != nil {
		t.Fatalf("新建用户失败：%v", err)
	}
	defer func() { _ = w.DB.Unscoped().Delete(&model.User{}, created.Id).Error }()

	if want := "VIP 客户，已核对身份证"; created.Remark != want {
		t.Errorf("remark 应 trim 后存库，期望 %q，实际 %q", want, created.Remark)
	}

	// PATCH 只改真实姓名：remark 必须保留。
	patched, err := w.SaveUserInfo(&request.UserRequest{
		Id:       created.Id,
		RealName: library.Ptr("备注测试"),
	})
	if err != nil {
		t.Fatalf("PATCH 用户失败：%v", err)
	}
	if patched.Remark != created.Remark {
		t.Errorf("PATCH 未传 remark 应保持原值，实际 %q", patched.Remark)
	}

	// 模型默认 JSON 不得带 remark；后台投影字段才带。
	raw, _ := json.Marshal(patched)
	if strings.Contains(string(raw), "VIP 客户") {
		t.Errorf("默认 JSON 不应包含 remark（前台接口会泄露内部备注）：%s", raw)
	}
	patched.AdminRemark = patched.Remark
	adminRaw, _ := json.Marshal(patched)
	if !strings.Contains(string(adminRaw), `"remark":"VIP 客户，已核对身份证"`) {
		t.Errorf("后台投影 JSON 应包含 remark：%s", adminRaw)
	}

	// 显式传空串：清空备注。
	cleared, err := w.SaveUserInfo(&request.UserRequest{
		Id:     created.Id,
		Remark: library.Ptr("   "),
	})
	if err != nil {
		t.Fatalf("清空 remark 失败：%v", err)
	}
	if cleared.Remark != "" {
		t.Errorf("显式传空串应清空 remark，实际 %q", cleared.Remark)
	}
}

// 老库没有 users.remark 列时写入会报 1054；补列函数必须幂等且列宽与 gorm tag 一致。
func TestEnsureUserRemarkColumnIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)

	if err := w.ensureUserRemarkColumn(); err != nil {
		t.Fatalf("重复调用补列应幂等，实际报错：%v", err)
	}
	if !w.DB.Migrator().HasColumn(&model.User{}, "remark") {
		t.Fatal("users.remark 列不存在（后台保存用户会报 1054）")
	}
	var length int64
	if err := w.DB.Raw(
		"SELECT CHARACTER_MAXIMUM_LENGTH FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'remark'").
		Row().Scan(&length); err != nil {
		t.Fatalf("读取列宽失败：%v", err)
	}
	if length != 500 {
		t.Errorf("users.remark 列宽 = %d, want 500（与 gorm tag 一致）", length)
	}
}
