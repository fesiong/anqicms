package view

import (
	"os"
	"strings"
	"testing"
)

// 旧实现把 ctx.FullRequestURI() 拼进信标 query 再插进 HTML：CDN 缓存命中时
// 所有访客共用首次回源的 URL。新实现只能注入运行时脚本，不得在模板渲染期
// 写入任何请求路径。
func TestDjangoInjectsRuntimeTrackerNotBakedPath(t *testing.T) {
	src, err := os.ReadFile("django.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, "// 运行时事件统计脚本")
	if start < 0 {
		t.Fatal("未找到运行时统计注入片段（护栏锚点失效）")
	}
	area := text[start:]
	if end := strings.Index(area, "exData := &RenderData{"); end > 0 {
		area = area[:end]
	}
	required := []string{
		"/api/stats/tracker.js?v=4",
		"currentSite.GetStatisticSetting()",
		"data-type=",
		"data-id=",
		"statisticSetting.ConsentBanner",
		"data-consent-banner=",
		"statisticSetting.ConsentBannerText",
		"data-consent-banner-text=",
		"stdhtml.EscapeString(statisticSetting.ConsentBannerText)",
		// P3：完整横幅管理 + 跨域 linker 属性走统一构建器。
		"provider.BuildStatBannerAttrs(statisticSetting)",
		"provider.BuildStatLinkerAttrs(currentSite)",
	}
	for _, fragment := range required {
		if !strings.Contains(area, fragment) {
			t.Errorf("注入片段缺少 %q\n%s", fragment, area)
		}
	}
	forbidden := []string{
		`query.Set("path"`,
		"ctx.FullRequestURI()",
		`al.src = "/api/log?`,
		"library.GetSpider",
		"/api/stats/tracker.js?v=1",
		// 横幅文案必须转义后输出，不能直接拼进属性。
		`" data-consent-banner-text=\"" + statisticSetting.ConsentBannerText`,
	}
	for _, fragment := range forbidden {
		if strings.Contains(area, fragment) {
			t.Errorf("注入片段仍包含渲染期路径/UA 分支或未转义属性 %q", fragment)
		}
	}
	// 反向对照：旧片段确实会被下面两条规则判红，证明护栏不是空转。
	old := `query.Set("path", ctx.FullRequestURI())` + "\n" + `al.src = "/api/log?"`
	if !strings.Contains(old, `query.Set("path"`) || !strings.Contains(old, `al.src = "/api/log?`) {
		t.Fatal("反向对照失效")
	}
	if strings.Contains(area, "query.Set(\"path\"") {
		t.Fatal("反向对照失败")
	}
}
