package provider

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

func newTestSitemapSite(dir, kind string) *Website {
	return &Website{
		PublicPath:    dir + string(os.PathSeparator),
		PluginSitemap: &config.PluginSitemapConfig{Type: kind},
	}
}

// TestSitemapSaveIsAtomic 覆盖原子替换：内容完整、权限可读、无临时文件残留。
func TestSitemapSaveIsAtomic(t *testing.T) {
	for _, kind := range []string{"xml", "txt"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			w := newTestSitemapSite(dir, kind)
			path := filepath.Join(dir, "sitemap."+kind)
			if err := os.WriteFile(path, []byte("old-content"), 0644); err != nil {
				t.Fatal(err)
			}

			g := NewSitemapGenerator(w, path, "https://example.com", false)
			g.AddLoc("https://example.com/a", "", nil)
			g.AddLoc("https://example.com/b", "", nil)
			if err := g.Save(); err != nil {
				t.Fatal(err)
			}

			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "xml" {
				if !strings.HasPrefix(string(data), xml.Header) {
					t.Fatalf("缺少 XML 声明: %q", data)
				}
				if !strings.Contains(string(data), "<loc>https://example.com/a</loc>") {
					t.Fatalf("条目缺失: %q", data)
				}
			} else if string(data) != "https://example.com/a\r\nhttps://example.com/b" {
				t.Fatalf("txt 内容不符: %q", data)
			}

			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm != 0644 {
				t.Fatalf("文件权限 = %o, want 644", perm)
			}

			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.Contains(entry.Name(), ".tmp-") {
					t.Fatalf("残留临时文件: %s", entry.Name())
				}
			}
		})
	}
}

// TestSitemapIndexSaveIsAtomic 覆盖 sitemap 索引：半截 sitemapindex 会让搜索引擎
// 连子 sitemap 都找不到，所以同样必须整体替换。
func TestSitemapIndexSaveIsAtomic(t *testing.T) {
	dir := t.TempDir()
	w := newTestSitemapSite(dir, "xml")
	path := filepath.Join(dir, "sitemap.xml")

	g := NewSitemapIndexGenerator(w, "xml", path, "https://example.com", false)
	g.AddIndex("https://example.com/sitemap-archive-1.xml")
	if err := g.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), xml.Header) ||
		!strings.Contains(string(data), "<loc>https://example.com/sitemap-archive-1.xml</loc>") {
		t.Fatalf("索引内容不完整: %q", data)
	}
}

// TestSitemapSaveKeepsOldFileWhenDirNotWritable 是「先清空再写」的区分点：
// 目录不可写时，原子实现建临时文件就失败、旧文件原样保留；
// 旧的 O_TRUNC 直写仍能截断并写成功（截断已有文件不需要目录写权限），
// 于是这条用例在旧实现上会红。
func TestSitemapSaveKeepsOldFileWhenDirNotWritable(t *testing.T) {
	dir := t.TempDir()
	w := newTestSitemapSite(dir, "xml")
	path := filepath.Join(dir, "sitemap.xml")
	old := []byte("<old/>")
	if err := os.WriteFile(path, old, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })

	g := NewSitemapGenerator(w, path, "https://example.com", false)
	g.AddLoc("https://example.com/a", "", nil)
	if err := g.Save(); err == nil {
		t.Fatal("目录不可写时 Save 应返回错误（否则说明退回了直写目标文件）")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(old) {
		t.Fatalf("写入失败后旧文件被改动: %q", data)
	}
}
