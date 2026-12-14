package geo

import (
	"encoding/xml"
	"fmt"
	"strings"
)

// sitemapURLSet 是 sitemap.xml 的 urlset 结构。
type sitemapURLSet struct {
	XMLName xml.Name `xml:"urlset"`
	URLs    []struct {
		Loc     string `xml:"loc"`
		Lastmod string `xml:"lastmod"`
	} `xml:"url"`
}

// sitemapIndex 是 sitemap 索引结构。
type sitemapIndex struct {
	XMLName  xml.Name `xml:"sitemapindex"`
	Sitemaps []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

// Sitemap 是解析结果。
type Sitemap struct {
	// Tried 记录所有尝试过的地址（含 robots 里声明的），报告里保留。
	Tried []string
	// URL 是实际取到内容的地址。
	URL string
	// IsIndex 表示这是 sitemap 索引。
	IsIndex bool
	// URLs 是页面地址；索引文件里为空，子 sitemap 地址在 Children。
	URLs     []string
	Children []string
	// Count 是声明的条目总数（URL 或子 sitemap）。
	Count int
	// Err 记录解析失败原因（拿到 200 但内容不是 sitemap）。
	Err string
}

// ParseSitemap 解析 sitemap 内容，自动区分 XML urlset、sitemapindex 与纯文本。
//
// 只展开一层索引：嵌套索引在真实站点里极少，无限递归反而会给审计引入
// 「一个恶意/错误的 sitemap 指向自己」的死循环风险。
func ParseSitemap(body []byte) (*Sitemap, error) {
	content := strings.TrimSpace(string(body))
	if content == "" {
		return nil, fmt.Errorf("sitemap 内容为空")
	}
	s := &Sitemap{}

	if strings.HasPrefix(content, "<?xml") || strings.HasPrefix(content, "<urlset") || strings.HasPrefix(content, "<sitemapindex") {
		if strings.Contains(content, "<sitemapindex") {
			var idx sitemapIndex
			if err := xml.Unmarshal([]byte(content), &idx); err != nil {
				return nil, fmt.Errorf("sitemap 索引解析失败：%v", err)
			}
			s.IsIndex = true
			for _, item := range idx.Sitemaps {
				if loc := strings.TrimSpace(item.Loc); loc != "" {
					s.Children = append(s.Children, loc)
				}
			}
			s.Count = len(s.Children)
			return s, nil
		}
		var set sitemapURLSet
		if err := xml.Unmarshal([]byte(content), &set); err != nil {
			return nil, fmt.Errorf("sitemap 解析失败：%v", err)
		}
		for _, item := range set.URLs {
			if loc := strings.TrimSpace(item.Loc); loc != "" {
				s.URLs = append(s.URLs, loc)
			}
		}
		s.Count = len(s.URLs)
		if s.Count == 0 {
			return nil, fmt.Errorf("sitemap 里没有 <loc> 条目")
		}
		return s, nil
	}

	// 纯文本 sitemap：一行一个绝对地址，忽略空行与注释。
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if !strings.HasPrefix(line, "http://") && !strings.HasPrefix(line, "https://") {
			continue
		}
		s.URLs = append(s.URLs, line)
	}
	s.Count = len(s.URLs)
	if s.Count == 0 {
		return nil, fmt.Errorf("文本 sitemap 里没有有效地址")
	}
	return s, nil
}

// SitemapCandidates 返回要尝试的 sitemap 地址：robots 声明的优先，
// 然后是站点根下的 sitemap.xml、sitemap.txt 与站点目录下的同名文件。
func SitemapCandidates(baseURL string, robots *Robots) []string {
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, u)
	}
	if robots != nil {
		for _, s := range robots.Sitemaps {
			add(s)
		}
	}
	base := strings.TrimRight(baseURL, "/")
	hostRoot := base
	if idx := strings.Index(base, "://"); idx > 0 {
		rest := base[idx+3:]
		if slash := strings.Index(rest, "/"); slash > 0 {
			hostRoot = base[:idx+3+slash]
		}
	}
	add(hostRoot + "/sitemap.xml")
	add(hostRoot + "/sitemap.txt")
	add(base + "/sitemap.xml")
	add(base + "/sitemap.txt")
	return out
}
