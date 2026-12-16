package manageController

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestHtmlCacheHandlersDetachRequestContext 护栏：静态缓存的后台 goroutine 不能直接复用请求 ctx。
//
// 实测踩过（2026-11-19 / 2026-12-15）：handler 用 `go w2.BuildCategoryCache(ctx)` 触发构建，
// handler 返回后请求 context 被 cancel、iris ctx 也会被回池复用；模板渲染第一步就因
// context canceled 退出，分页数恒为 0，列表页只生成第一页。修法是 handler 返回前
// 同步调用 NewCacheTaskContext(ctx) 脱钩，再把 renderCtx 交给 goroutine。
//
// 反向对照：若 goroutine 里重新出现 `BuildXxxCache(ctx)`，rawCtxCall 正则会命中；
// 若把 NewCacheTaskContext 挪到 go func 内部，顺序断言会失败。
func TestHtmlCacheHandlersDetachRequestContext(t *testing.T) {
	src, err := os.ReadFile("pluginHtmlCache.go")
	if err != nil {
		t.Fatalf("读取源文件失败: %v", err)
	}
	text := string(src)
	rawCtxCall := regexp.MustCompile(`Build[A-Za-z]*Cache\(ctx\b`)
	needsRenderCtx := regexp.MustCompile(`Build(?:Html|Module|Category|Tag|TagIndex)Cache\(`)
	checked := 0
	for _, fn := range []string{
		"PluginHtmlCacheBuild",
		"PluginHtmlCacheBuildIndex",
		"PluginHtmlCacheBuildCategory",
		"PluginHtmlCacheBuildArchive",
		"PluginHtmlCacheBuildTag",
	} {
		i := strings.Index(text, "func "+fn+"(")
		if i < 0 {
			t.Errorf("未找到 %s", fn)
			continue
		}
		j := strings.Index(text[i+1:], "\nfunc ")
		if j < 0 {
			j = len(text) - i
		}
		body := text[i : i+j]
		if rawCtxCall.MatchString(body) {
			t.Errorf("%s 仍把请求 ctx 传给 Build*Cache（goroutine 里请求生命周期已结束）", fn)
		}
		if !needsRenderCtx.MatchString(body) {
			// 首页 / 详情页构建函数本身不接收 ctx（BuildIndexCache/BuildArchiveCache），
			// 不需要脱钩上下文，自然也不存在回池复用问题。
			continue
		}
		ctxCall := strings.Index(body, "NewCacheTaskContext(ctx)")
		goStart := strings.Index(body, "go func()")
		if ctxCall < 0 {
			t.Errorf("%s 缺少 NewCacheTaskContext(ctx) 同步脱钩", fn)
			continue
		}
		if goStart >= 0 && ctxCall > goStart {
			t.Errorf("%s 的 NewCacheTaskContext 必须在启动 goroutine 之前同步调用", fn)
		}
		checked++
	}
	if checked != 3 {
		t.Fatalf("只检查到 %d 个需要 ctx 的构建入口，期望 3 个，护栏已失效", checked)
	}
}
