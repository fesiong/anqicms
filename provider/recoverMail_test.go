package provider

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

// S-01：旧版默认购物车召回模板（{{item.Title}}）升级时按全文精确匹配替换为新默认；
// 自定义模板不改写；重复执行幂等。
func TestMigrateStoredRecoverCartTemplate(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(&model.Setting{}); err != nil {
		t.Fatalf("auto migrate settings: %v", err)
	}
	newContent := defaultRecoverCartEmailContent()
	if newContent == legacyRecoverCartEmailContent || !strings.Contains(newContent, "{{item.Archive.Title}}") {
		t.Fatalf("新默认模板应为 item.Archive.Title，实际：%q", newContent)
	}

	writeSetting := func(templates []config.EmailTemplate) {
		raw, _ := json.Marshal(config.PluginSendmail{Templates: templates})
		if err := db.Save(&model.Setting{Key: SendmailSettingKey, Value: string(raw)}).Error; err != nil {
			t.Fatalf("save setting: %v", err)
		}
	}
	readTemplates := func() []config.EmailTemplate {
		var s model.Setting
		if err := db.Where("`key` = ?", SendmailSettingKey).Take(&s).Error; err != nil {
			t.Fatalf("read setting: %v", err)
		}
		var payload config.PluginSendmail
		if err := json.Unmarshal([]byte(s.Value), &payload); err != nil {
			t.Fatalf("unmarshal setting: %v", err)
		}
		return payload.Templates
	}

	// 1) 旧默认模板全文匹配 -> 替换
	writeSetting([]config.EmailTemplate{
		{Key: "recover_abandoned_cart", Content: legacyRecoverCartEmailContent, Open: true},
		{Key: "other", Content: "keep me"},
	})
	if err := migrateStoredRecoverCartTemplate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	templates := readTemplates()
	if templates[0].Content != newContent {
		t.Fatalf("旧默认模板未被替换")
	}
	if templates[1].Content != "keep me" {
		t.Fatalf("其它模板被改写：%q", templates[1].Content)
	}
	// 2) 幂等
	if err := migrateStoredRecoverCartTemplate(db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if got := readTemplates()[0].Content; got != newContent {
		t.Fatalf("重复执行后模板变化")
	}

	// 3) 自定义模板不改写
	custom := "自定义模板 {{item.Title}} 不替换"
	writeSetting([]config.EmailTemplate{{Key: "recover_abandoned_cart", Content: custom}})
	if err := migrateStoredRecoverCartTemplate(db); err != nil {
		t.Fatalf("migrate custom: %v", err)
	}
	if got := readTemplates()[0].Content; got != custom {
		t.Fatalf("自定义模板被覆盖：%q", got)
	}
}

// S-01：购物车召回只发给有效非空邮箱；空邮箱/用户不存在/时间窗外不发信、不 panic。
func TestCheckCartAndOrdersRecipients(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	for _, m := range []interface{}{&model.User{}, &model.Cart{}, &model.Archive{}, &model.ArchiveSku{}, &model.ArchiveProduct{}} {
		if err := db.AutoMigrate(m); err != nil {
			t.Fatalf("auto migrate: %v", err)
		}
	}
	now := time.Now().Unix()
	// 用户1：有效邮箱；用户2：空邮箱；用户3：有效邮箱但购物车不在时间窗
	users := []*model.User{
		{Id: 1, UserName: "u1", Email: "u1@example.com"},
		{Id: 2, UserName: "u2", Email: ""},
		{Id: 3, UserName: "u3", Email: "u3@example.com"},
	}
	for _, u := range users {
		if err := db.Create(u).Error; err != nil {
			t.Fatalf("create user: %v", err)
		}
	}
	archive := &model.Archive{Id: 11, Title: "测试商品A", Price: 100}
	if err := db.Create(archive).Error; err != nil {
		t.Fatalf("create archive: %v", err)
	}
	// Delay=3600 -> closeStamp=now-3600，窗口 [now-7200, now-3600)
	mkCart := func(uid int64, ts int64) {
		c := &model.Cart{UserId: uid, ArchiveId: 11, Quantity: 2, OriginPrice: 100}
		if err := db.Create(c).Error; err != nil {
			t.Fatalf("create cart: %v", err)
		}
		if err := db.Model(&model.Cart{}).Where("id = ?", c.Id).UpdateColumn("created_time", ts).Error; err != nil {
			t.Fatalf("update cart time: %v", err)
		}
	}
	mkCart(1, now-5000)
	mkCart(2, now-5000)
	mkCart(3, now-100000) // 窗外

	tmpl := config.EmailTemplate{Key: "recover_abandoned_cart", Open: true, Delay: 3600, Subject: "cart", Content: "{% for item in cart.Items %}{{item.Archive.Title}} x{{item.Quantity}}{% endfor %}"}
	var sent []string
	var bodies []string
	w := &Website{
		Id:            1,
		DB:            db,
		Cache:         library.InitMemoryCache(),
		System:        &config.SystemConfig{SiteName: "t", BaseUrl: "https://example.com"},
		Content:       &config.ContentConfig{},
		PluginStorage: &config.PluginStorageConfig{},
		PluginOrder:   &config.PluginOrderConfig{},
		PluginSendmail: &config.PluginSendmail{
			Account:   "sender@example.com",
			Templates: []config.EmailTemplate{tmpl},
		},
		PluginUser:    &config.PluginUserConfig{},
		MultiLanguage: &config.PluginMultiLangConfig{},
		PluginRewrite: &config.PluginRewriteConfig{},
		sendMailHook: func(subject, content string, attach *library.Attachment, recipients ...string) error {
			sent = append(sent, recipients...)
			bodies = append(bodies, content)
			return nil
		},
	}
	w.sendMailHook = func(subject, content string, attach *library.Attachment, recipients ...string) error {
		sent = append(sent, recipients...)
		bodies = append(bodies, content)
		return nil
	}
	w.CheckCartAndOrders()
	if len(sent) != 1 || sent[0] != "u1@example.com" {
		t.Fatalf("只应向有效邮箱 u1 发送，实际收件人：%v", sent)
	}
	if len(bodies) == 0 || !strings.Contains(bodies[0], "测试商品A") || !strings.Contains(bodies[0], "x2") {
		t.Fatalf("邮件内容应包含商品标题与数量，实际：%v", bodies)
	}
}
