package manageController

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// funcBody 取源码里某个顶层函数的函数体（到下一个顶层 func 之前）。
// 用真实文件文本做锚点，避免依赖行号。
func multilangFuncBody(src, name string) string {
	start := strings.Index(src, "func "+name+"(")
	if start < 0 {
		return ""
	}
	rest := src[start+1:]
	if end := strings.Index(rest, "\nfunc "); end >= 0 {
		return src[start : start+1+end]
	}
	return src[start:]
}

// TestMultiLangPrewarmHandlersGuardNilMainSite 是预缓存两个端点的源码级护栏。
//
// 子站点的父站未注册（升级中/已被删除）时 GetMainWebsite 返回 nil：
//   - 启动端点对 nil 调 .Async() 会直接 panic；
//   - 状态端点读 nil.Id 同样 panic。
//
// 同时锁住“没有任务”时的文案复用：不能返回空 msg 让前端只能显示空白。
func TestMultiLangPrewarmHandlersGuardNilMainSite(t *testing.T) {
	src, err := os.ReadFile("pluginMultiLang.go")
	if err != nil {
		t.Fatalf("读取源文件失败: %v", err)
	}
	text := string(src)

	check := func(source string) error {
		for _, fn := range []string{
			"PluginPrewarmMultiLangTranslateCache",
			"GetMultiLangCachePrewarmStatus",
		} {
			body := multilangFuncBody(source, fn)
			if body == "" {
				return fmt.Errorf("未找到 %s", fn)
			}
			if !strings.Contains(body, "mainSite == nil") {
				return fmt.Errorf("%s 缺少 mainSite == nil 守卫，子站父站缺失时会 nil panic", fn)
			}
		}
		status := multilangFuncBody(source, "GetMultiLangCachePrewarmStatus")
		if !strings.Contains(status, `Tr("ThereAreNoActiveTask")`) {
			return fmt.Errorf("状态端点没有任务时应复用 ThereAreNoActiveTask 文案，而不是返回空 msg")
		}
		if strings.Contains(source, "Translation cache pre-warming started") {
			return fmt.Errorf("启动端点的提示文案仍是硬编码英文，应复用 ctx.Tr")
		}
		return nil
	}

	if err := check(text); err != nil {
		t.Fatal(err)
	}
	// 反向对照 A：去掉第一处 nil 守卫，必须变红。
	if err := check(strings.Replace(text, "if mainSite == nil {", "if false {", 1)); err == nil {
		t.Fatal("反向对照未变红：nil 守卫被删掉后检查仍通过")
	}
	// 反向对照 B：把复用文案换回空串，必须变红。
	if err := check(strings.ReplaceAll(text, `Tr("ThereAreNoActiveTask")`, `""`)); err == nil {
		t.Fatal("反向对照未变红：空 msg 没有被文案检查拦住")
	}
}
