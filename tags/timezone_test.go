package tags

import (
	"testing"
	"time"

	"github.com/flosch/pongo2/v6"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

// TestTemplateTimestampToDateUsesWebsiteTimezone 验证模板 stampToDate 会跟随当前渲染
// 站点副本的时区（仅主站点多语言模式按语言区分时区的关键出口）。
func TestTemplateTimestampToDateUsesWebsiteTimezone(t *testing.T) {
	ts := time.Date(2026, 1, 1, 20, 0, 0, 0, time.UTC).Unix() // 上海 2026-01-02 04:00 / 纽约 2026-01-01 15:00
	site := &provider.Website{
		Id:     1,
		System: &config.SystemConfig{Timezone: "America/New_York"},
	}
	execCtx := &pongo2.ExecutionContext{Public: pongo2.Context{"website": site}}

	if got := TemplateTimestampToDate(execCtx, ts, "2006-01-02 15:04"); got != "2026-01-01 15:00" {
		t.Fatalf("模板 stampToDate 未使用站点时区: got=%q", got)
	}
	// 反向对照：换成上海站点必须得到不同结果，证明不是偶然命中。
	site.System.Timezone = "Asia/Shanghai"
	if got := TemplateTimestampToDate(execCtx, ts, "2006-01-02 15:04"); got != "2026-01-02 04:00" {
		t.Fatalf("切换站点时区后结果未变化: got=%q", got)
	}
	// 没有 website 上下文时回落进程时区，不 panic。
	if got := TemplateTimestampToDate(&pongo2.ExecutionContext{Public: pongo2.Context{}}, ts, "2006-01-02"); got == "" {
		t.Fatal("无 website 上下文时不应返回空串")
	}
}
