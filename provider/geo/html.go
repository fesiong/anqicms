package geo

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// PageInfo 是一页的解析特征，供各检查项消费。
type PageInfo struct {
	URL         string
	StatusCode  int
	ContentType string
	Bytes       int
	Title       string
	Lang        string
	H1          []string
	H2          []string
	H3          []string
	Text        string
	Paragraphs  []string
	WordCount   int

	ListCount        int
	OrderedListCount int
	TableCount       int
	DlCount          int

	ImgTotal   int
	ImgWithAlt int

	InternalLinks []string
	ExternalLinks []string
	SemanticTags  map[string]int

	HasBreadcrumb bool
	PublishedAt   string
	UpdatedAt     string
	AuthorText    string

	JsonLd       []JsonLdEntity
	JsonLdIssues []JsonLdIssue

	NumberMentions  int
	QuestionHeading int
	HeadingTotal    int

	HasFaq   bool
	HasHowTo bool

	MixedContent int
	Hreflang     []string
}

var (
	// 事实密度用的单位/时间词。只数「数字 + 单位」与日期形态，
	// 纯数字（如页码、编号）不算事实。
	reFactUnit = regexp.MustCompile(`\d+\s*(mm|cm|m|km|kg|g|mg|ml|l|w|kw|v|a|℃|°c|%|元|万元|亿元|天|小时|分钟|秒|年|个月|人|家|项|台|次)`)
	reDate     = regexp.MustCompile(`\d{4}\s*[-年/]\s*\d{1,2}\s*[-月/]\s*\d{1,2}`)
	// 问句特征词：中文问句不一定带问号。
	reQuestion = regexp.MustCompile(`(怎么|如何|为什么|为何|什么|哪些|哪个|哪里|是否|多少|多久|能不能|可不可以|吗$|呢$|\?$|？$)`)
)

// ParsePage 把 HTML 解析成 PageInfo。
//
// 正文抽取顺序 article → main → body，并剔除 nav/header/footer/aside/script/style：
// 不剔除的话导航文案会把「事实密度」「问句标题」这些指标整体拉偏。
func ParsePage(f Fetched) *PageInfo {
	info := &PageInfo{
		URL:         f.URL,
		StatusCode:  f.StatusCode,
		ContentType: f.ContentType,
		Bytes:       len(f.Body),
		SemanticTags: map[string]int{
			"header": 0, "nav": 0, "main": 0, "article": 0, "footer": 0, "aside": 0,
		},
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(f.Body))
	if err != nil {
		return info
	}

	// JSON-LD 必须在清理 DOM 之前抽取。
	info.JsonLd, info.JsonLdIssues = ExtractJsonLd(f.URL, f.Body)
	for _, e := range info.JsonLd {
		if hasType(e, "FAQPage") {
			info.HasFaq = true
		}
		if hasType(e, "HowTo") {
			info.HasHowTo = true
		}
	}

	info.Title = strings.TrimSpace(doc.Find("title").First().Text())
	if lang, ok := doc.Find("html").Attr("lang"); ok {
		info.Lang = strings.TrimSpace(lang)
	}
	doc.Find("link[rel=alternate][hreflang]").Each(func(_ int, s *goquery.Selection) {
		if v, ok := s.Attr("hreflang"); ok && strings.TrimSpace(v) != "" {
			info.Hreflang = append(info.Hreflang, strings.TrimSpace(v))
		}
	})

	doc.Find("h1").Each(func(_ int, s *goquery.Selection) {
		if t := normalizeText(s.Text()); t != "" {
			info.H1 = append(info.H1, t)
		}
	})
	doc.Find("h2").Each(func(_ int, s *goquery.Selection) {
		if t := normalizeText(s.Text()); t != "" {
			info.H2 = append(info.H2, t)
			info.HeadingTotal++
			if reQuestion.MatchString(t) {
				info.QuestionHeading++
			}
		}
	})
	doc.Find("h3").Each(func(_ int, s *goquery.Selection) {
		if t := normalizeText(s.Text()); t != "" {
			info.H3 = append(info.H3, t)
			info.HeadingTotal++
			if reQuestion.MatchString(t) {
				info.QuestionHeading++
			}
		}
	})

	info.ImgTotal = doc.Find("img").Length()
	doc.Find("img").Each(func(_ int, s *goquery.Selection) {
		alt, _ := s.Attr("alt")
		if strings.TrimSpace(alt) != "" {
			info.ImgWithAlt++
		}
		if src, ok := s.Attr("src"); ok && strings.HasPrefix(strings.TrimSpace(src), "http://") {
			info.MixedContent++
		}
	})

	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		href = strings.TrimSpace(href)
		switch {
		case href == "", strings.HasPrefix(href, "#"), strings.HasPrefix(href, "javascript:"):
			return
		case strings.HasPrefix(href, "http://"), strings.HasPrefix(href, "https://"):
			info.ExternalLinks = append(info.ExternalLinks, href)
		case strings.HasPrefix(href, "//"):
			info.ExternalLinks = append(info.ExternalLinks, href)
		default:
			info.InternalLinks = append(info.InternalLinks, href)
		}
	})

	for tag := range info.SemanticTags {
		info.SemanticTags[tag] = doc.Find(tag).Length()
	}

	// 面包屑：可视结构或 BreadcrumbList 结构化数据任一即可。
	info.HasBreadcrumb = doc.Find(".breadcrumb, .crumbs, [class*=breadcrumb], nav[aria-label*=readcrumb i]").Length() > 0
	for _, e := range info.JsonLd {
		if hasType(e, "BreadcrumbList") {
			info.HasBreadcrumb = true
		}
		if info.PublishedAt == "" {
			info.PublishedAt = jsonLdString(e.Data, "datePublished")
		}
		if info.UpdatedAt == "" {
			info.UpdatedAt = jsonLdString(e.Data, "dateModified")
		}
	}

	// 时间兜底：<time datetime> 与常见 meta。
	if info.PublishedAt == "" {
		if v, ok := doc.Find("meta[property='article:published_time']").Attr("content"); ok {
			info.PublishedAt = strings.TrimSpace(v)
		}
	}
	if info.UpdatedAt == "" {
		if v, ok := doc.Find("meta[property='article:modified_time']").Attr("content"); ok {
			info.UpdatedAt = strings.TrimSpace(v)
		}
	}
	if info.PublishedAt == "" {
		doc.Find("time[datetime]").EachWithBreak(func(_ int, s *goquery.Selection) bool {
			if v, ok := s.Attr("datetime"); ok && strings.TrimSpace(v) != "" {
				info.PublishedAt = strings.TrimSpace(v)
				return false
			}
			return true
		})
	}

	info.AuthorText = extractAuthorText(doc)

	// 正文：article → main → body，并剔除干扰区块。
	var content *goquery.Selection
	if doc.Find("article").Length() > 0 {
		content = doc.Find("article").First()
	} else if doc.Find("main").Length() > 0 {
		content = doc.Find("main").First()
	} else {
		content = doc.Find("body").First()
	}
	if content != nil && content.Length() > 0 {
		clone := content.Clone()
		clone.Find("script, style, noscript, nav, header, footer, aside, form").Remove()
		clone.Find("br").Each(func(_ int, s *goquery.Selection) { s.ReplaceWithHtml("\n") })
		clone.Find("p, div, li, tr, h1, h2, h3, h4").Each(func(_ int, s *goquery.Selection) {
			s.AppendHtml("\n")
		})
		raw := clone.Text()
		info.Text = normalizeText(raw)
		info.WordCount = countWords(info.Text)

		clone.Find("p").Each(func(_ int, s *goquery.Selection) {
			if t := normalizeText(s.Text()); len([]rune(t)) >= 10 {
				info.Paragraphs = append(info.Paragraphs, t)
			}
		})
		info.ListCount = clone.Find("ul").Length() + clone.Find("ol").Length()
		info.OrderedListCount = clone.Find("ol").Length()
		info.TableCount = clone.Find("table").Length()
		info.DlCount = clone.Find("dl").Length()
	}
	if len(info.Paragraphs) > 0 {
		info.NumberMentions = countFacts(strings.Join(info.Paragraphs, "\n"))
	} else {
		info.NumberMentions = countFacts(info.Text)
	}
	return info
}

// ParseHTML 解析一段正文 HTML（编辑器里的文章片段），复用整页的抽取逻辑。
//
// 显式包一层 <article>：文章片段通常没有 article/main，ParsePage 会退回到
// body 再剔除 nav/header/footer。包一层能保证「剔除导航区」的规则对片段同样生效，
// 否则编辑器带进来的页头页脚会把事实密度、问句标题这些指标整体拉偏。
func ParseHTML(html string) *PageInfo {
	body := "<!doctype html><html><body><article>" + html + "</article></body></html>"
	return ParsePage(Fetched{
		URL:         "about:blank",
		StatusCode:  200,
		ContentType: "text/html",
		Body:        []byte(body),
	})
}

// ContentLead 是一节小标题与其后的首个段落。
type ContentLead struct {
	Heading string
	Lead    string
}

// ContentOutline 是文章的「导语 + 各 H2 首段」结构。
//
// 单独抽这个而不是从 PageInfo.H2/Paragraphs 拼：那两份数组各自存在，
// 但**丢失了先后顺序**，无法回答「这个 H2 下面的第一段是什么」——
// 而「H2 下首段是不是背景铺陈」正是发布检查要看的东西。
type ContentOutline struct {
	Lead     string        // 第一个 H2 之前的首个段落（没有就是空）
	Sections []ContentLead // 每个 H2 及其后首个段落
}

// ParseOutline 按文档顺序抽 H2 与紧随其后的段落。
//
// 跳过不足 10 字的段落：那通常是图注、编者按或空段落，
// 拿它判断「首段是否背景铺陈」会把正常文章误报。
func ParseOutline(html string) ContentOutline {
	var out ContentOutline
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		return out
	}
	doc.Find("h2, p").Each(func(_ int, s *goquery.Selection) {
		text := normalizeText(s.Text())
		if goquery.NodeName(s) == "h2" {
			if text != "" {
				out.Sections = append(out.Sections, ContentLead{Heading: text})
			}
			return
		}
		if len([]rune(text)) < 10 {
			return
		}
		if len(out.Sections) == 0 {
			if out.Lead == "" {
				out.Lead = text
			}
			return
		}
		last := &out.Sections[len(out.Sections)-1]
		if last.Lead == "" {
			last.Lead = text
		}
	})
	return out
}

func extractAuthorText(doc *goquery.Document) string {
	selectors := []string{
		"[rel=author]", ".author", ".article-author", "[class*=author]",
		"[itemprop=author]", "[class*=writer]",
	}
	for _, sel := range selectors {
		if node := doc.Find(sel).First(); node.Length() > 0 {
			if t := normalizeText(node.Text()); t != "" && len([]rune(t)) <= 60 {
				return t
			}
		}
	}
	return ""
}

var (
	reSpace = regexp.MustCompile(`[ \t\r\f\v]+`)
	reBlank = regexp.MustCompile(`\n{2,}`)
)

// normalizeText 压平空白但保留段落分隔，避免把整页粘成一行。
func normalizeText(s string) string {
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = reSpace.ReplaceAllString(s, " ")
	s = reBlank.ReplaceAllString(s, "\n")
	return strings.TrimSpace(s)
}

// countWords 按「CJK 字符 + 拉丁词」估算字数。
func countWords(s string) int {
	cjk := 0
	latin := 0
	inLatin := false
	for _, r := range s {
		switch {
		case r >= 0x4E00 && r <= 0x9FFF:
			cjk++
			inLatin = false
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			if !inLatin {
				latin++
				inLatin = true
			}
		default:
			inLatin = false
		}
	}
	return cjk + latin
}

// countFacts 统计「数字+单位」与日期形态的出现次数（事实密度代理指标）。
func countFacts(s string) int {
	return len(reFactUnit.FindAllString(s, -1)) + len(reDate.FindAllString(s, -1))
}

// parseFloatSafe 给经纬度/坐标类字段用。
func parseFloatSafe(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
