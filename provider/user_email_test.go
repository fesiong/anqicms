package provider

import (
	"strings"
	"sync"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

func testSite() *Website {
	return &Website{
		Id:            1,
		System:        &config.SystemConfig{SiteName: "t", BaseUrl: "https://example.com"},
		PluginStorage: &config.PluginStorageConfig{},
		PluginUser:    &config.PluginUserConfig{},
		PluginSendmail: &config.PluginSendmail{
			Account: "sender@example.com",
		},
		MultiLanguage: &config.PluginMultiLangConfig{},
		PluginRewrite: &config.PluginRewriteConfig{},
	}
}

// S-02：资料接口不允许直接改邮箱或清空邮箱；归一化后一致视为无变化。
func TestUpdateUserInfoEmailRequiresVerification(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := ensureUserEmailKeySchema(db); err != nil {
		t.Fatal(err)
	}
	user := &model.User{UserName: "alice", Email: "A@Example.com", EmailVerified: true, GroupId: 1}
	if err := db.Create(user).Error; err != nil {
		t.Fatal(err)
	}
	w := testSite()
	w.DB = db

	// 改成其它邮箱 -> 拒绝且不改库
	newEmail := "b@example.com"
	if err := w.UpdateUserInfo(user.Id, &request.UserRequest{Email: &newEmail}); err == nil {
		t.Fatal("应拒绝直接改绑邮箱")
	}
	// 清空邮箱 -> 拒绝
	empty := ""
	if err := w.UpdateUserInfo(user.Id, &request.UserRequest{Email: &empty}); err == nil {
		t.Fatal("已填写邮箱不允许清空")
	}
	var got model.User
	if err := db.Where("id = ?", user.Id).Take(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Email != "A@Example.com" || !got.EmailVerified {
		t.Fatalf("邮箱不应被修改：%+v", got)
	}
	// 原样回传 / 大小写归一后一致 -> 允许并保留原值
	same := "a@example.com"
	intro := "hello"
	if err := w.UpdateUserInfo(user.Id, &request.UserRequest{Email: &same, Introduce: &intro}); err != nil {
		t.Fatalf("归一化一致应允许保存其它资料：%v", err)
	}
	if err := db.Where("id = ?", user.Id).Take(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Introduce != "hello" || normalizeEmail(got.Email) != "a@example.com" {
		t.Fatalf("其它字段应保存成功：%+v", got)
	}
}

// S-02：管理员 SaveUserInfo 改邮箱重置验证位；未改保持；EmailUniqueLogin 开启时允许重名；重复邮箱被拒。
func TestSaveUserInfoEmailRules(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := ensureUserEmailKeySchema(db); err != nil {
		t.Fatal(err)
	}
	u1 := &model.User{UserName: "alice", Email: "alice@example.com", EmailVerified: true, GroupId: 1}
	u2 := &model.User{UserName: "bob", Email: "bob@example.com", EmailVerified: true, GroupId: 1}
	if err := db.Create(u1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(u2).Error; err != nil {
		t.Fatal(err)
	}
	w := testSite()
	w.DB = db

	// 管理员改邮箱 -> 重置 email_verified
	newEmail := "alice2@example.com"
	if _, err := w.SaveUserInfo(&request.UserRequest{Id: u1.Id, Email: &newEmail}); err != nil {
		t.Fatalf("改邮箱失败：%v", err)
	}
	var got model.User
	if err := db.Where("id = ?", u1.Id).Take(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Email != newEmail || got.EmailVerified {
		t.Fatalf("改邮箱后应重置验证状态：%+v", got)
	}
	// 未改邮箱 -> 保持已验证
	got.EmailVerified = true
	if err := db.Model(&model.User{}).Where("id = ?", u1.Id).UpdateColumn("email_verified", true).Error; err != nil {
		t.Fatal(err)
	}
	sameEmail := newEmail
	if _, err := w.SaveUserInfo(&request.UserRequest{Id: u1.Id, Email: &sameEmail}); err != nil {
		t.Fatalf("重复提交相同邮箱不应报错：%v", err)
	}
	if err := db.Where("id = ?", u1.Id).Take(&got).Error; err != nil {
		t.Fatal(err)
	}
	if !got.EmailVerified {
		t.Fatal("未改邮箱时不应重置验证状态")
	}
	// 改成他人邮箱 -> 被拒
	dupEmail := "bob@example.com"
	if _, err := w.SaveUserInfo(&request.UserRequest{Id: u1.Id, Email: &dupEmail}); err == nil {
		t.Fatal("应拒绝改成他人已用邮箱")
	}
	// 开启 EmailUniqueLogin 后允许重名
	w.PluginUser.EmailUniqueLogin = true
	u3 := &model.User{UserName: "bob", Email: "bob2@example.com", GroupId: 1}
	if err := db.Create(u3).Error; err != nil {
		t.Fatalf("EmailUniqueLogin 开启时同名用户应能创建：%v", err)
	}
	u4Name := "bob"
	if _, err := w.SaveUserInfo(&request.UserRequest{UserName: u4Name, Email: strPtr("bob3@example.com"), UpdateAll: true, GroupId: uintPtr(1), Status: intPtr(1)}); err != nil {
		t.Fatalf("EmailUniqueLogin 开启时管理员保存同名用户不应被拒：%v", err)
	}
}

func strPtr(s string) *string { return &s }
func uintPtr(v uint) *uint    { return &v }
func intPtr(v int) *int       { return &v }

// S-02：改绑邮箱两步验证流程（发码 -> 错码 -> 正确码）；同邮箱/重复邮箱/频控/超次。
func TestChangeEmailFlow(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	if err := ensureUserEmailKeySchema(db); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	resetChangeEmailStateForTest()
	u1 := &model.User{UserName: "alice", Email: "old@example.com", EmailVerified: true, GroupId: 1}
	u2 := &model.User{UserName: "bob", Email: "used@example.com", GroupId: 1}
	if err := db.Create(u1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(u2).Error; err != nil {
		t.Fatal(err)
	}
	w := testSite()
	w.DB = db
	tmpl := config.EmailTemplate{Key: "register", Open: true, Subject: "code", Content: "code={{code}}"}
	w.PluginSendmail.Templates = []config.EmailTemplate{tmpl}
	var lastRecipients []string
	var lastBody string
	w.sendMailHook = func(subject, content string, attach *library.Attachment, recipients ...string) error {
		lastRecipients = append([]string(nil), recipients...)
		lastBody = content
		return nil
	}
	extractCode := func() string {
		i := strings.Index(lastBody, "code=")
		if i < 0 {
			t.Fatalf("邮件内容没有验证码：%q", lastBody)
		}
		rest := strings.TrimSpace(lastBody[i+5:])
		end := 0
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		return rest[:end]
	}

	// 同邮箱
	if err := w.SendChangeEmailCode(u1.Id, "OLD@example.com"); err == nil {
		t.Fatal("同邮箱应被拒")
	}
	// 他人已用邮箱
	if err := w.SendChangeEmailCode(u1.Id, "used@example.com"); err == nil {
		t.Fatal("已被他人使用的邮箱应被拒")
	}
	// 正常发码
	if err := w.SendChangeEmailCode(u1.Id, "new@example.com"); err != nil {
		t.Fatalf("发码失败：%v", err)
	}
	if len(lastRecipients) != 1 || lastRecipients[0] != "new@example.com" {
		t.Fatalf("收件人应为新邮箱：%v", lastRecipients)
	}
	code := extractCode()
	// 60 秒频控
	if err := w.SendChangeEmailCode(u1.Id, "new2@example.com"); err == nil {
		t.Fatal("60 秒内重复发码应被拒")
	}
	// 错码不改库
	if _, err := w.ConfirmChangeEmail(u1.Id, "new@example.com", "000000"); err == nil {
		t.Fatal("错误验证码应被拒")
	}
	var got model.User
	if err := db.Where("id = ?", u1.Id).Take(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Email != "old@example.com" || !got.EmailVerified {
		t.Fatalf("确认前邮箱不应变化：%+v", got)
	}
	// 正确码
	updated, err := w.ConfirmChangeEmail(u1.Id, "new@example.com", code)
	if err != nil {
		t.Fatalf("确认改绑失败：%v", err)
	}
	if updated == nil || updated.Email != "new@example.com" || !updated.EmailVerified {
		t.Fatalf("确认后邮箱与验证状态错误：%+v", updated)
	}
	if err := db.Where("id = ?", u1.Id).Take(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.Email != "new@example.com" || !got.EmailVerified {
		t.Fatalf("库里邮箱未更新：%+v", got)
	}
	// 验证码已消费，重用失败
	if _, err := w.ConfirmChangeEmail(u1.Id, "new@example.com", code); err == nil {
		t.Fatal("已消费的验证码应失效")
	}
}

// S-02：错误尝试 5 次后验证码作废。
func TestChangeEmailAttemptsLimit(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := ensureUserEmailKeySchema(db); err != nil {
		t.Fatal(err)
	}
	resetChangeEmailStateForTest()
	u := &model.User{UserName: "alice", Email: "old@example.com", GroupId: 1}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	w := testSite()
	w.DB = db
	w.PluginSendmail.Templates = []config.EmailTemplate{{Key: "register", Open: true, Subject: "code", Content: "code={{code}}"}}
	var body string
	w.sendMailHook = func(subject, content string, attach *library.Attachment, recipients ...string) error {
		body = content
		return nil
	}
	if err := w.SendChangeEmailCode(u.Id, "new@example.com"); err != nil {
		t.Fatal(err)
	}
	i := strings.Index(body, "code=")
	rest := strings.TrimSpace(body[i+5:])
	end := 0
	for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
		end++
	}
	code := rest[:end]
	for n := 0; n < 5; n++ {
		if _, err := w.ConfirmChangeEmail(u.Id, "new@example.com", "111111"); err == nil {
			t.Fatalf("第 %d 次错码应失败", n+1)
		}
	}
	// 即使给出正确码也应失败（尝试次数耗尽，缓存作废）
	if _, err := w.ConfirmChangeEmail(u.Id, "new@example.com", code); err == nil {
		t.Fatal("超过 5 次错误后验证码应作废")
	}
}

// S-02：并发创建同一邮箱只成功一个，另一个返回「该邮箱已被注册」。
func TestUserEmailUniqueConcurrentCreate(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	if err := ensureUserEmailKeySchema(db); err != nil {
		t.Fatal(err)
	}
	w := testSite()
	w.DB = db
	w.PluginUser.EmailUniqueLogin = true
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			u := &model.User{
				UserName: "u" + string(rune('a'+idx)),
				Email:    "same@example.com",
				GroupId:  1,
				Status:   1,
			}
			errs[idx] = w.createUserWithPhoneGuard(u)
		}(i)
	}
	wg.Wait()
	success, failed := 0, 0
	for _, err := range errs {
		if err == nil {
			success++
		} else {
			failed++
			if err.Error() != w.Tr("TheEmailHasBeenRegistered") {
				t.Fatalf("冲突错误应映射为邮箱已注册，实际：%v", err)
			}
		}
	}
	if success != 1 || failed != 1 {
		t.Fatalf("并发应一成一败：success=%d failed=%d errs=%v", success, failed, errs)
	}
	var count int64
	db.Model(&model.User{}).Where("email = ?", "same@example.com").Count(&count)
	if count != 1 {
		t.Fatalf("库中同邮箱用户应只有 1 个，实际 %d", count)
	}
}

// S-02：邮箱唯一约束迁移——生成列+唯一索引、大小写/空白归一冲突、空邮箱可并存、
// 重复预检跳过且不阻断、清理后自动补建、幂等。
func TestEnsureUserEmailKeySchema(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(&model.User{}); err != nil {
		t.Fatal(err)
	}
	// 先造历史重复数据（此时还没有唯一索引）
	dups := []*model.User{
		{UserName: "d1", Email: "Dup@Example.com"},
		{UserName: "d2", Email: " dup@example.com "},
		{UserName: "e1", Email: ""},
		{UserName: "e2", Email: "   "},
	}
	for _, u := range dups {
		if err := db.Create(u).Error; err != nil {
			t.Fatalf("create dup user: %v", err)
		}
	}
	// 预检命中重复：跳过建索引但不报错
	if err := ensureUserEmailKeySchema(db); err != nil {
		t.Fatalf("重复数据不应阻断迁移：%v", err)
	}
	d := dialect.Of(db)
	idxExists, err := d.IndexExists(db, "users", userEmailKeyIndex)
	if err != nil {
		t.Fatal(err)
	}
	if idxExists {
		t.Fatal("存在重复邮箱时不应创建唯一索引")
	}
	if !db.Migrator().HasColumn(&model.User{}, userEmailKeyColumn) {
		t.Fatal("email_key 生成列应已补建")
	}
	// 清理重复后再执行：自动补建唯一索引
	if err := db.Where("id = ?", dups[1].Id).Delete(&model.User{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := ensureUserEmailKeySchema(db); err != nil {
		t.Fatalf("清理后补建失败：%v", err)
	}
	idxExists, err = d.IndexExists(db, "users", userEmailKeyIndex)
	if err != nil || !idxExists {
		t.Fatalf("清理重复后应创建唯一索引：exists=%v err=%v", idxExists, err)
	}
	unique, err := d.IndexIsUnique(db, "users", userEmailKeyIndex)
	if err != nil || !unique {
		t.Fatalf("索引应为唯一索引：unique=%v err=%v", unique, err)
	}
	// 幂等
	if err := ensureUserEmailKeySchema(db); err != nil {
		t.Fatalf("重复执行应幂等：%v", err)
	}
	// 空邮箱可继续并存
	if err := db.Create(&model.User{UserName: "e3", Email: ""}).Error; err != nil {
		t.Fatalf("空邮箱应允许多个用户并存：%v", err)
	}
	// 仅大小写/空白不同的邮箱不能并存
	err = db.Create(&model.User{UserName: "d3", Email: "DUP@example.com"}).Error
	if err == nil {
		t.Fatal("大小写归一后相同的邮箱应被唯一索引拒绝")
	}
	if err := mapUserEmailUniqueErr(&Website{}, err); err == nil || err.Error() == "" {
		t.Fatal("唯一冲突应被映射为业务错误")
	}
}
