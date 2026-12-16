package controller

import (
	"regexp"
	"strings"
	"testing"
)

// B15 护栏：PlacePage 的发布/到期状态机（R-920）。
//
// 状态机必须在 ETag 判定与读取 HTML 缓存之前执行：
//   - 未发布 / 停用 → 404；
//   - Gone（410）→ 直接返回 410，不渲染、不吐缓存；
//   - NoIndex → 200 + X-Robots-Tag: noindex, follow 并继续正常渲染；
//   - 存量手工分站（Level=0/BizId=0/PublishedAt=0）不能因 published_at 后加列被误判未发布（R-221）。

func checkPlacePageExpireGuard(src string) []string {
	var errs []string

	stateAt := strings.Index(src, "state := currentSite.PlacePublishState(place, now)")
	if stateAt < 0 {
		errs = append(errs, "PlacePage 没有对当前分站调用 PlacePublishState：发布/到期状态机未接入")
	}
	etagAt := strings.Index(src, "applyPlaceETag(")
	if etagAt < 0 {
		errs = append(errs, "PlacePage 找不到 applyPlaceETag：锚点失效")
	}
	cacheAt := strings.Index(src, "LoadCachedHtml(")
	if cacheAt < 0 {
		errs = append(errs, "PlacePage 找不到 LoadCachedHtml：锚点失效")
	}
	if stateAt >= 0 && etagAt >= 0 && stateAt > etagAt {
		errs = append(errs, "状态机必须在 ETag 判定之前执行（Gone/未发布不能先走 304）")
	}
	if stateAt >= 0 && cacheAt >= 0 && stateAt > cacheAt {
		errs = append(errs, "状态机必须在读取 HTML 缓存之前执行（否则 Gone 分站仍会吐出缓存页）")
	}
	if !strings.Contains(src, "switch state {") {
		errs = append(errs, "PlacePage 缺少按状态分派的 switch")
	}

	checks := []struct {
		pattern string
		why     string
	}{
		{
			`case provider\.PlaceStateUnpublished, provider\.PlaceStateDisabled:\s+NotFound\(ctx\)`,
			"未发布/停用分站必须走 NotFound（404）",
		},
		{
			`case provider\.PlaceStateGone:\s+ctx\.StatusCode\(config\.StatusGone\)\s+return`,
			"Gone 分站必须返回 410 并立即返回（不能继续渲染）",
		},
		{
			`case provider\.PlaceStateNoIndex:\s+ctx\.Header\("X-Robots-Tag", "noindex, follow"\)`,
			"NoIndex 分站必须输出 X-Robots-Tag: noindex, follow 且继续渲染",
		},
		{
			`place\.Level == 0 && place\.BizId == 0 && place\.PublishedAt == 0`,
			"缺少存量手工分站兼容：published_at=0 的历史手工分站会被整站 404（R-221）",
		},
	}
	for _, c := range checks {
		if !regexp.MustCompile(c.pattern).MatchString(src) {
			errs = append(errs, c.why)
		}
	}
	return errs
}

func TestPlacePageExpireStateGuard(t *testing.T) {
	src := readFuncSource(t, "place.go", "PlacePage")
	if errs := checkPlacePageExpireGuard(src); len(errs) > 0 {
		t.Fatalf("PlacePage 到期状态机接线异常：\n- %s", strings.Join(errs, "\n- "))
	}

	// 反向对照：逐项破坏实现，确认校验器都能变红（证明断言不是空转）。
	mutations := []struct {
		name string
		make func(string) string
	}{
		{
			name: "去掉状态机调用",
			make: func(s string) string {
				return strings.Replace(s, "state := currentSite.PlacePublishState(place, now)", "state := provider.PlaceStateNormal", 1)
			},
		},
		{
			name: "状态机挪到 ETag 判定之后",
			make: func(s string) string {
				return "applyPlaceETag(" + s
			},
		},
		{
			name: "去掉 X-Robots-Tag 头",
			make: func(s string) string {
				return strings.Replace(s, `ctx.Header("X-Robots-Tag", "noindex, follow")`, "", 1)
			},
		},
		{
			name: "Gone 返回错误状态码",
			make: func(s string) string {
				return strings.Replace(s, "ctx.StatusCode(config.StatusGone)", "ctx.StatusCode(200)", 1)
			},
		},
		{
			name: "去掉存量手工分站兼容",
			make: func(s string) string {
				return strings.Replace(s, "place.Level == 0 && place.BizId == 0 && place.PublishedAt == 0", "false", 1)
			},
		},
	}
	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			bad := m.make(src)
			if bad == src {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段，请同步更新断言")
			}
			if errs := checkPlacePageExpireGuard(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}
