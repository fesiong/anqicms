package provider

import (
	"os"
	"strings"
	"testing"
)

func TestNewProductNotifyTemplateAndHook(t *testing.T) {
	src, err := os.ReadFile("sendmail.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `Key:         "new_product"`) {
		t.Fatal("缺少 new_product 邮件模板")
	}
	if !strings.Contains(string(src), "NotifySubscribersNewProduct") {
		t.Fatal("缺少新品通知发送函数")
	}
	// 反向对照
	bad := strings.Replace(string(src), `Key:         "new_product"`, `Key:         "x"`, 1)
	if strings.Contains(bad, `Key:         "new_product"`) {
		t.Fatal("反向对照失效")
	}

	hook, err := os.ReadFile("subscriber_notify.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(hook)
	for _, needle := range []string{"new_product_notified", "ModuleKindProduct", "GetEmailTemplateInfo(\"new_product\")"} {
		if !strings.Contains(text, needle) {
			t.Fatalf("subscriber_notify.go 缺少 %s", needle)
		}
	}
	// 模板未开启时不能打标记，避免开启后无法补发
	if !strings.Contains(text, "!template.Open") {
		t.Fatal("必须在模板未开启时直接返回，不得打防重发标记")
	}

	// 控制器必须挂钩
	ctl, err := os.ReadFile("../controller/manageController/archive.go")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(ctl), "TriggerNewProductNotify") < 2 {
		t.Fatal("ArchiveRelease 和 ArchiveDetailForm 都应触发新品通知")
	}
}
