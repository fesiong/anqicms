package manageController

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestMultiLangSiteTimezoneListAndRegisterGuard 源码级护栏：
//  1. 列表接口返回的语言站点必须带 timezone（来自 GetMultiLangSites）；
//  2. stampToDate 模板函数必须注册为上下文感知版本，否则单站点多语言时区不生效。
func TestMultiLangSiteTimezoneListAndRegisterGuard(t *testing.T) {
	providerSrc, err := os.ReadFile("../../provider/multiLang.go")
	if err != nil {
		t.Fatalf("读取 provider/multiLang.go 失败: %v", err)
	}
	bootSrc, err := os.ReadFile("../../bootstrap.go")
	if err != nil {
		t.Fatalf("读取 bootstrap.go 失败: %v", err)
	}
	check := func(multiLangSrc, bootstrapSrc string) error {
		if !strings.Contains(multiLangSrc, "Timezone:     subTimezone,") {
			return fmt.Errorf("GetMultiLangSites 单站点模式未返回语言时区")
		}
		if !strings.Contains(multiLangSrc, "Timezone:     mainTimezone,") {
			return fmt.Errorf("GetMultiLangSites 未返回主站点时区")
		}
		if !strings.Contains(bootstrapSrc, `pugEngine.AddFunc("stampToDate", tags.TemplateTimestampToDate)`) {
			return fmt.Errorf("stampToDate 未注册上下文感知版本 tags.TemplateTimestampToDate")
		}
		return nil
	}
	if err := check(string(providerSrc), string(bootSrc)); err != nil {
		t.Fatal(err)
	}
	// 反向对照：去掉语言时区回填/换回旧注册，必须变红。
	if err := check(strings.Replace(string(providerSrc), "Timezone:     subTimezone,", "", 1), string(bootSrc)); err == nil {
		t.Fatal("反向对照未变红：去掉语言时区回填后检查仍通过")
	}
	if err := check(string(providerSrc), strings.Replace(string(bootSrc),
		`pugEngine.AddFunc("stampToDate", tags.TemplateTimestampToDate)`,
		`pugEngine.AddFunc("stampToDate", tags.TimestampToDate)`, 1)); err == nil {
		t.Fatal("反向对照未变红：stampToDate 换回非上下文版本后检查仍通过")
	}
}
