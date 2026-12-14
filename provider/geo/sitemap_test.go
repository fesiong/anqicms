package geo

import "testing"

// TestParseSitemapXML 验证 urlset 解析与空条目的处理。
// 反向对照：把 Count 改成固定值或去掉 TrimSpace，断言会变红。
func TestParseSitemapXML(t *testing.T) {
	body := `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>https://example.com/</loc></url>
  <url><loc> https://example.com/a </loc></url>
  <url><loc></loc></url>
</urlset>`
	doc, err := ParseSitemap([]byte(body))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if doc.IsIndex {
		t.Fatal("urlset 不该被判成索引")
	}
	if doc.Count != 2 {
		t.Fatalf("有效条目应为 2，实际 %d（空 loc 必须丢弃）", doc.Count)
	}
	if doc.URLs[1] != "https://example.com/a" {
		t.Fatalf("loc 应去掉首尾空白，实际 %q", doc.URLs[1])
	}
}

// TestParseSitemapIndex 验证索引文件只收集子 sitemap。
func TestParseSitemapIndex(t *testing.T) {
	body := `<?xml version="1.0" encoding="UTF-8"?>
<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <sitemap><loc>https://example.com/s1.xml</loc></sitemap>
  <sitemap><loc>https://example.com/s2.xml</loc></sitemap>
</sitemapindex>`
	doc, err := ParseSitemap([]byte(body))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if !doc.IsIndex {
		t.Fatal("sitemapindex 应被判成索引")
	}
	if len(doc.Children) != 2 || len(doc.URLs) != 0 {
		t.Fatalf("索引应只收集子 sitemap，实际 children=%v urls=%v", doc.Children, doc.URLs)
	}
}

// TestParseSitemapText 验证纯文本 sitemap。
func TestParseSitemapText(t *testing.T) {
	body := "https://example.com/\n# 注释\n\nhttps://example.com/a\nnot-a-url\n"
	doc, err := ParseSitemap([]byte(body))
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if doc.Count != 2 {
		t.Fatalf("文本 sitemap 应取到 2 条，实际 %d", doc.Count)
	}
}

// TestParseSitemapRejectsGarbage 保证「拿到 200 但不是 sitemap」被判成错误，
// 而不是当成空 sitemap 通过。反向对照：把最后那个 error 改成 return 空 doc，本测试变红。
func TestParseSitemapRejectsGarbage(t *testing.T) {
	if _, err := ParseSitemap([]byte("<html><body>404</body></html>")); err == nil {
		t.Fatal("非 sitemap 内容应返回错误")
	}
	if _, err := ParseSitemap([]byte("")); err == nil {
		t.Fatal("空内容应返回错误")
	}
}

// TestSitemapCandidatesOrder 验证 robots 声明的 sitemap 优先。
func TestSitemapCandidatesOrder(t *testing.T) {
	robots := ParseRobots("Sitemap: https://example.com/custom.xml\n")
	got := SitemapCandidates("https://example.com/blog", robots)
	if len(got) == 0 || got[0] != "https://example.com/custom.xml" {
		t.Fatalf("robots 声明的 sitemap 应排第一位，实际 %v", got)
	}
	// 根目录候选必须存在（子目录部署也不能只试子目录）。
	found := false
	for _, u := range got {
		if u == "https://example.com/sitemap.xml" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应包含根目录 sitemap.xml，实际 %v", got)
	}
}
