package manageController

import (
	"os"
	"strings"
	"testing"
)

// TestSettingSystemFormTimezoneGuard 源码级护栏：
//  1. 保存前必须用 provider.NormalizeTimezone 校验/规范化时区，非法值不能落库；
//  2. 必须把 req.Timezone 写回 currentSite.System；
//  3. 必须在落库成功后调用 provider.ApplyTimezone，让全局时区（time.Local / cron）立即生效。
func TestSettingSystemFormTimezoneGuard(t *testing.T) {
	srcBytes, err := os.ReadFile("setting.go")
	if err != nil {
		t.Fatalf("读取 setting.go 失败: %v", err)
	}
	body := settingSystemFormBody(t, srcBytes)
	validate := strings.Index(body, "provider.NormalizeTimezone(req.Timezone)")
	assign := strings.Index(body, "currentSite.System.Timezone = req.Timezone")
	save := strings.Index(body, "currentSite.SaveSettingValue(provider.SystemSettingKey, currentSite.System)")
	apply := strings.Index(body, "provider.ApplyTimezone(currentSite.System.Timezone)")

	if validate < 0 {
		t.Fatal("SettingSystemForm 未调用 provider.NormalizeTimezone 校验时区")
	}
	if assign < 0 {
		t.Fatal("SettingSystemForm 未写回 currentSite.System.Timezone（保存会被静默丢弃）")
	}
	if apply < 0 {
		t.Fatal("SettingSystemForm 未调用 provider.ApplyTimezone，时区保存后不会全局生效")
	}
	if !(validate < assign && assign < save && save < apply) {
		t.Fatalf("调用顺序不对：校验=%d 赋值=%d 落库=%d 应用=%d（应 校验→赋值→落库→应用）", validate, assign, save, apply)
	}
}

// settingSystemFormBody 截取 SettingSystemForm 函数体源码，避免把其它函数里的同名调用算进来。
func settingSystemFormBody(t *testing.T, src []byte) string {
	t.Helper()
	text := string(src)
	start := strings.Index(text, "func SettingSystemForm(ctx iris.Context) {")
	if start < 0 {
		t.Fatal("找不到 SettingSystemForm 函数")
	}
	rest := text[start:]
	// 函数内没有嵌套的顶层 func，下一个 "\nfunc " 即最近函数起点。
	end := strings.Index(rest, "\nfunc ")
	if end < 0 {
		return rest
	}
	return rest[:end]
}
