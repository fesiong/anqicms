package provider

import (
	"encoding/json"
	"errors"
	"log"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// legacyRecoverCartEmailContent 是 3.9.1 及之前内置的「购物车召回」默认模板内容。
// 旧模板引用 {{item.Title}}，但 cart.Items 实际是 []*model.Cart，标题位于 item.Archive.Title，
// 导致旧默认模板发出去的邮件商品标题为空。升级时按全文精确匹配迁移，避免覆盖管理员自定义内容。
const legacyRecoverCartEmailContent = `Hi {{user.UserName}}, 

It looks like you were interested in some products but didn't complete your purchase. Your shopping cart is waiting for you with the following items:

Items in Cart:
{% for item in cart.Items %}
- {{item.Title}} x{{item.Quantity}} ({{priceFormat(item.Price)}} each)
{% endfor %}

Total: {{priceFormat(cart.Amount)}}

These items might sell out soon, so we recommend completing your purchase quickly to avoid disappointment.

[Return to Cart]({{url|safe}})

We've also included a special discount code valid for the next 24 hours to thank you for your interest.

Sincerely,
The {% system with name="SiteName" %} Team`

func defaultRecoverCartEmailContent() string {
	for _, tmpl := range DefaultEmailTemplates {
		if tmpl.Key == "recover_abandoned_cart" {
			return tmpl.Content
		}
	}
	return ""
}

// migrateStoredRecoverCartTemplate 幂等地把库中保存的旧版默认购物车召回模板替换为新默认模板。
// 只有原文与旧默认模板完全一致时才替换；自定义模板不改写。重复执行第二次匹配不到旧全文即 no-op。
func migrateStoredRecoverCartTemplate(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&model.Setting{}) {
		return nil
	}
	var setting model.Setting
	err := db.Model(&model.Setting{}).Where(dialect.Of(db).QuoteIdent("key")+" = ?", SendmailSettingKey).Take(&setting).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	if setting.Value == "" {
		return nil
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(setting.Value), &payload); err != nil {
		log.Printf("migrateStoredRecoverCartTemplate: invalid sendmail setting json: %v", err)
		return nil
	}
	templatesRaw, ok := payload["templates"]
	if !ok {
		return nil
	}
	var templates []map[string]json.RawMessage
	if err := json.Unmarshal(templatesRaw, &templates); err != nil {
		log.Printf("migrateStoredRecoverCartTemplate: invalid templates json: %v", err)
		return nil
	}
	newContent := defaultRecoverCartEmailContent()
	if newContent == "" || newContent == legacyRecoverCartEmailContent {
		return nil
	}
	changed := false
	for i := range templates {
		var key, content string
		if raw, ok := templates[i]["key"]; ok {
			_ = json.Unmarshal(raw, &key)
		}
		if key != "recover_abandoned_cart" {
			continue
		}
		if raw, ok := templates[i]["content"]; ok {
			_ = json.Unmarshal(raw, &content)
		}
		if content != legacyRecoverCartEmailContent {
			continue
		}
		encoded, err := json.Marshal(newContent)
		if err != nil {
			return err
		}
		templates[i]["content"] = encoded
		changed = true
		break
	}
	if !changed {
		return nil
	}
	newTemplates, err := json.Marshal(templates)
	if err != nil {
		return err
	}
	payload["templates"] = newTemplates
	out, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := db.Model(&model.Setting{}).Where(dialect.Of(db).QuoteIdent("key")+" = ?", SendmailSettingKey).UpdateColumn("value", string(out)).Error; err != nil {
		return err
	}
	log.Printf("migrateStoredRecoverCartTemplate: upgraded stored recover_abandoned_cart template")
	return nil
}
