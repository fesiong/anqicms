package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 资质与社交账号（users.credentials / users.social_profiles）会直接进 JSON-LD 的
// author.hasCredential / author.sameAs。这批测试锁住三件事：
//
//  1. 落库前归一 —— 空行与行尾 \r 必须去掉，否则结构化数据里会出现一条空资质、
//     或一条带 \r 的假链接（校验器只报「无效值」，不会告诉你是哪一行）；
//  2. PATCH（UpdateAll=false）未传时保持原值 —— 否则改个昵称就把资质清空；
//  3. 显式传空串才清空 —— 后台需要「撤掉资质」的能力。
//
// 反向对照：去掉 SaveUserInfo 里的 normalizeAuthorLines 调用，
// TestSaveUserInfoNormalizesAuthorLines 立即变红（"一级建造师\n\n\n注册安全工程师" != "一级建造师\n注册安全工程师"）。
func TestSaveUserInfoNormalizesAuthorLines(t *testing.T) {
	w := newZeroValueTestSite(t)

	userName := fmt.Sprintf("author_fields_%d", time.Now().UnixNano())
	created, err := w.SaveUserInfo(&request.UserRequest{
		UserName: userName,
		// 首尾空白、空行、CRLF 各来一份：后台从别的系统粘贴时就是这么脏。
		Credentials:    library.Ptr("  一级建造师 \n\n\r\n 注册安全工程师  \n"),
		SocialProfiles: library.Ptr("https://github.com/zhangsan\r\n\r\nhttps://example.com/people/zhangsan"),
	})
	if err != nil {
		t.Fatalf("新建用户失败：%v", err)
	}
	defer func() { _ = w.DB.Unscoped().Delete(&model.User{}, created.Id).Error }()

	if want := "一级建造师\n注册安全工程师"; created.Credentials != want {
		t.Errorf("credentials 应去空行并裁空白后存库，期望 %q，实际 %q", want, created.Credentials)
	}
	if want := "https://github.com/zhangsan\nhttps://example.com/people/zhangsan"; created.SocialProfiles != want {
		t.Errorf("social_profiles 应去空行与 \\r 后存库，期望 %q，实际 %q", want, created.SocialProfiles)
	}

	// PATCH 只改真实姓名：两份文本都必须保留。
	patched, err := w.SaveUserInfo(&request.UserRequest{
		Id:       created.Id,
		RealName: library.Ptr("资质测试"),
	})
	if err != nil {
		t.Fatalf("PATCH 用户失败：%v", err)
	}
	if patched.Credentials != created.Credentials {
		t.Errorf("PATCH 未传 credentials 应保持原值，实际 %q", patched.Credentials)
	}
	if patched.SocialProfiles != created.SocialProfiles {
		t.Errorf("PATCH 未传 social_profiles 应保持原值，实际 %q", patched.SocialProfiles)
	}

	// 显式空串：后台撤掉资质（连同社交账号）。
	cleared, err := w.SaveUserInfo(&request.UserRequest{
		Id:             created.Id,
		Credentials:    library.Ptr(""),
		SocialProfiles: library.Ptr("  \n \n"),
	})
	if err != nil {
		t.Fatalf("清空作者资质失败：%v", err)
	}
	if cleared.Credentials != "" {
		t.Errorf("显式传空串应清空 credentials，实际 %q", cleared.Credentials)
	}
	// 只有空白行的输入也等于清空：不能把它们原样存成一堆空行。
	if cleared.SocialProfiles != "" {
		t.Errorf("只有空白的 social_profiles 应存成空串，实际 %q", cleared.SocialProfiles)
	}
}

// 老库没有这两列时，写入会报 1054 而不是静默丢字段。
// 这里直接验证补列函数能识别「已存在」并返回 nil（真实补列在初始化时跑过）。
func TestEnsureUserAuthorColumnsIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)

	if err := w.ensureUserAuthorColumns(); err != nil {
		t.Fatalf("重复调用补列应幂等，实际报错：%v", err)
	}
	for _, column := range []string{"credentials", "social_profiles"} {
		if !w.DB.Migrator().HasColumn(&model.User{}, column) {
			t.Fatalf("users.%s 列不存在（写入会报 1054）", column)
		}
	}
	// 列宽必须与 gorm tag 一致：写短了会被静默截断，读出来是半条资质。
	var columns []struct {
		ColumnName string `gorm:"column:COLUMN_NAME"`
		DataLength int64  `gorm:"column:CHARACTER_MAXIMUM_LENGTH"`
	}
	if err := w.DB.Raw(
		"SELECT COLUMN_NAME, CHARACTER_MAXIMUM_LENGTH FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME IN ('credentials','social_profiles')").
		Scan(&columns).Error; err != nil {
		t.Fatalf("读取列宽失败：%v", err)
	}
	lengths := map[string]int64{}
	for _, column := range columns {
		lengths[column.ColumnName] = column.DataLength
	}
	if lengths["credentials"] != 500 {
		t.Errorf("users.credentials 列宽 = %d, want 500（与 gorm tag 一致）", lengths["credentials"])
	}
	if lengths["social_profiles"] != 1000 {
		t.Errorf("users.social_profiles 列宽 = %d, want 1000（与 gorm tag 一致）", lengths["social_profiles"])
	}
}
