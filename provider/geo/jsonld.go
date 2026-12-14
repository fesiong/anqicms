package geo

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// JsonLdEntity 是从页面里抽出的一个实体（@graph 会被摊平）。
type JsonLdEntity struct {
	PageURL string
	Types   []string
	Raw     string
	Data    map[string]interface{}
}

// JsonLdIssue 是一条结构化数据问题。
type JsonLdIssue struct {
	PageURL string
	Type    string
	Message string
}

// ExtractJsonLd 抽取页面里所有 application/ld+json 块并摊平 @graph。
//
// 三个必须处理的现实情况：
//  1. 一个 <script> 里放 @graph，包含多个实体；
//  2. @type 可能是数组（["Organization","LocalBusiness"]）；
//  3. JSON 里混入模板引擎残留（如 "{{ }}"）导致整块不可解析 —— 这类必须
//     单独记成问题，而不是静默跳过，否则「有 JSON-LD」会假通过。
func ExtractJsonLd(pageURL string, body []byte) ([]JsonLdEntity, []JsonLdIssue) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, []JsonLdIssue{{PageURL: pageURL, Message: "HTML 无法解析：" + err.Error()}}
	}
	var entities []JsonLdEntity
	var issues []JsonLdIssue
	doc.Find(`script[type="application/ld+json"]`).Each(func(_ int, sel *goquery.Selection) {
		raw := strings.TrimSpace(sel.Text())
		if raw == "" {
			return
		}
		var parsed interface{}
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			issues = append(issues, JsonLdIssue{
				PageURL: pageURL,
				Message: "JSON-LD 无法解析（" + truncate(err.Error(), 120) + "）",
			})
			return
		}
		entities = append(entities, flattenJsonLd(pageURL, raw, parsed)...)
	})
	return entities, issues
}

// flattenJsonLd 把任意顶层结构摊平成实体列表。
func flattenJsonLd(pageURL, raw string, parsed interface{}) []JsonLdEntity {
	var out []JsonLdEntity
	add := func(data map[string]interface{}) {
		types := jsonLdTypes(data["@type"])
		out = append(out, JsonLdEntity{PageURL: pageURL, Types: types, Raw: raw, Data: data})
	}
	switch v := parsed.(type) {
	case map[string]interface{}:
		if graph, ok := v["@graph"].([]interface{}); ok {
			for _, item := range graph {
				if m, ok := item.(map[string]interface{}); ok {
					add(m)
				}
			}
			// @graph 之外还有字段时，自身也可能是一个实体（带 @type 才收）。
			if _, hasType := v["@type"]; hasType {
				add(v)
			}
			return out
		}
		add(v)
	case []interface{}:
		for _, item := range v {
			if m, ok := item.(map[string]interface{}); ok {
				add(m)
			}
		}
	}
	return out
}

func jsonLdTypes(v interface{}) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []interface{}:
		var out []string
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// articleFamily 是 Article 族类型。BlogPosting 不带 "Article" 后缀，
// 只按后缀判断会漏掉最常见的博客文章类型（G-04/G-26 会误判）。
var articleFamily = map[string]bool{
	"Article": true, "BlogPosting": true, "NewsArticle": true,
	"ScholarlyArticle": true, "TechArticle": true, "Report": true,
}

// hasType 判断实体是否为某类型；want=Article 时按族判断。
func hasType(e JsonLdEntity, want string) bool {
	for _, t := range e.Types {
		if t == want {
			return true
		}
		if want == "Article" && articleFamily[t] {
			return true
		}
	}
	return false
}

// ValidateJsonLd 按实体类型校验必填字段，返回问题清单。
//
// 只校验「缺失/空值」这类确定性问题，不判断内容质量：内容质量归人工判读。
func ValidateJsonLd(entities []JsonLdEntity) []JsonLdIssue {
	var issues []JsonLdIssue
	for _, e := range entities {
		switch {
		case hasType(e, "Organization") || hasType(e, "LocalBusiness"):
			requireField(&issues, e, "Organization", "name")
			requireField(&issues, e, "Organization", "url")
			requireField(&issues, e, "Organization", "logo")
		case hasType(e, "Person"):
			requireField(&issues, e, "Person", "name")
		case hasType(e, "Article"):
			requireField(&issues, e, "Article", "headline")
			requireField(&issues, e, "Article", "datePublished")
			requireField(&issues, e, "Article", "author")
		case hasType(e, "Product"):
			requireField(&issues, e, "Product", "name")
			requireField(&issues, e, "Product", "image")
		case hasType(e, "FAQPage"):
			requireField(&issues, e, "FAQPage", "mainEntity")
		case hasType(e, "BreadcrumbList"):
			requireField(&issues, e, "BreadcrumbList", "itemListElement")
		}
	}
	return issues
}

func requireField(issues *[]JsonLdIssue, e JsonLdEntity, typ, field string) {
	v, ok := e.Data[field]
	if !ok || isEmptyJsonLdValue(v) {
		*issues = append(*issues, JsonLdIssue{
			PageURL: e.PageURL,
			Type:    typ,
			Message: fmt.Sprintf("%s 缺少必填字段 %s", typ, field),
		})
	}
}

func isEmptyJsonLdValue(v interface{}) bool {
	switch val := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(val) == ""
	case []interface{}:
		return len(val) == 0
	case map[string]interface{}:
		return len(val) == 0
	}
	return false
}

// jsonLdString 取字符串字段（用于把实体字段喂给一致性检查）。
func jsonLdString(data map[string]interface{}, key string) string {
	if v, ok := data[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// jsonLdAddressText 把 PostalAddress 拼成可比较的一行文本。
func jsonLdAddressText(data map[string]interface{}) string {
	addr, ok := data["address"].(map[string]interface{})
	if !ok {
		return ""
	}
	var parts []string
	for _, key := range []string{"streetAddress", "addressLocality", "addressRegion", "postalCode", "addressCountry"} {
		if s := jsonLdString(addr, key); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

// jsonLdStringList 取字符串数组（sameAs 等）。
func jsonLdStringList(data map[string]interface{}, key string) []string {
	switch v := data[key].(type) {
	case string:
		if v != "" {
			return []string{v}
		}
	case []interface{}:
		var out []string
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
