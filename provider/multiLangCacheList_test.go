package provider

import (
	"os"
	"path/filepath"
	"testing"

	"kandaoni.com/anqicms/library"
)

// TestTranslateHtmlCachesSkipFailMark 证明失败冷却标记不会被当成页面缓存。
//
// 标记和页面缓存放在同一目录（缓存键 + ".fail"），而 GetTranslateHtmlCaches
// 是按目录列举的：不过滤就会多算数量，并在列表里露出 URI 为空的幽灵行。
// 反向对照：删掉 GetTranslateHtmlCaches 里的 isMultiLangFailMark 判断，
// total 会变成 3、列表里出现空 URI，断言立即变红。
func TestTranslateHtmlCachesSkipFailMark(t *testing.T) {
	cacheRoot := t.TempDir() + "/"
	w := &Website{CachePath: cacheRoot}
	langDir := filepath.Join(cacheRoot, "multiLang", "en")
	if err := os.MkdirAll(langDir, 0o755); err != nil {
		t.Fatal(err)
	}

	realUris := []string{"/a.html", "/b.html"}
	for _, uri := range realUris {
		path := filepath.Join(langDir, library.Md5(uri))
		if err := os.WriteFile(path, []byte(uri+"\n<html></html>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 用生产代码同一条路径造失败标记，避免测试自己发明文件名格式。
	markMultiLangTranslateFailed(multiLangFailMarkPath(filepath.Join(langDir, library.Md5("/c.html"))))

	caches, total := w.GetTranslateHtmlCaches("", "", 1, 20)
	if total != int64(len(realUris)) {
		t.Fatalf("total = %d, 期望 %d（.fail 不算缓存）", total, len(realUris))
	}
	if len(caches) != len(realUris) {
		t.Fatalf("列表条数 = %d, 期望 %d", len(caches), len(realUris))
	}
	for _, cache := range caches {
		if cache.Uri == "" {
			t.Fatalf("列表里出现了 URI 为空的幽灵行：%+v", *cache)
		}
		if cache.Lang != "en" {
			t.Fatalf("Lang = %q, 期望 en", cache.Lang)
		}
	}

	// 附带证明分页边界没有被 .fail 计数带偏：第 2 页必须为空。
	if page2, _ := w.GetTranslateHtmlCaches("", "", 2, 2); len(page2) != 0 {
		t.Fatalf("第 2 页应为空，实际 %d 条", len(page2))
	}
}
