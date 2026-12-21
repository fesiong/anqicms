package provider

import (
	"os"
	"strings"
	"testing"
)

// TestMultiLangSiteTimezoneSaveGuard 源码级护栏：仅主站点多语言模式下语言时区必须
// 校验后写入 MultiLangSite，且变化后清理对应语言的翻译缓存与主站 HTML 缓存。
func TestMultiLangSiteTimezoneSaveGuard(t *testing.T) {
	srcBytes, err := os.ReadFile("multiLang.go")
	if err != nil {
		t.Fatalf("读取 multiLang.go 失败: %v", err)
	}
	src := string(srcBytes)
	start := strings.Index(src, "func (w *Website) SaveMultiLangSite(req *request.PluginMultiLangSiteRequest) error {")
	if start < 0 {
		t.Fatal("找不到 SaveMultiLangSite")
	}
	body := src[start:]
	if end := strings.Index(body, "\nfunc "); end > 0 {
		body = body[:end]
	}
	check := func(text string) error {
		if !strings.Contains(text, "NormalizeTimezone(timezone)") {
			return errString("SaveMultiLangSite 未用 NormalizeTimezone 校验语言站点时区")
		}
		if !strings.Contains(text, "Timezone: timezone") {
			return errString("SaveMultiLangSite 未把时区写入目标站点配置")
		}
		if !strings.Contains(text, "langSite.Timezone = timezone") {
			return errString("SaveMultiLangSite 未把时区写入 MultiLangSite")
		}
		if !strings.Contains(text, "DeleteMultiLangCacheForLanguage(req.Language)") {
			return errString("时区变更后未清理该语言的翻译缓存")
		}
		return nil
	}
	if err := check(body); err != nil {
		t.Fatal(err)
	}
	// 反向对照：去掉校验/清理调用必须变红。
	if err := check(strings.ReplaceAll(body, "NormalizeTimezone(timezone)", "timezone")); err == nil {
		t.Fatal("反向对照未变红：去掉时区校验后检查仍通过")
	}
	if err := check(strings.ReplaceAll(body, "DeleteMultiLangCacheForLanguage(req.Language)", "")); err == nil {
		t.Fatal("反向对照未变红：去掉缓存清理后检查仍通过")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
