package geo

import "testing"

// TestExtractJsonLdGraph 验证 @graph 摊平与 @type 数组。
//
// 反向对照：把 flattenJsonLd 里 @graph 分支删掉，实体数会从 3 变 1，断言变红。
func TestExtractJsonLdGraph(t *testing.T) {
	html := `<html><head>
<script type="application/ld+json">
{"@context":"https://schema.org","@graph":[
  {"@type":"Organization","name":"示例公司","url":"https://x.com","logo":"https://x.com/l.png"},
  {"@type":["WebSite","CreativeWork"],"name":"站点"}
]}
</script>
<script type="application/ld+json">
{"@type":"BreadcrumbList","itemListElement":[]}
</script>
</head><body></body></html>`

	entities, issues := ExtractJsonLd("https://x.com/", []byte(html))
	if len(issues) != 0 {
		t.Fatalf("不应有解析问题：%v", issues)
	}
	if len(entities) != 3 {
		t.Fatalf("@graph 摊平后应有 3 个实体，实际 %d", len(entities))
	}
	found := false
	for _, e := range entities {
		if hasType(e, "WebSite") && hasType(e, "CreativeWork") {
			found = true
		}
	}
	if !found {
		t.Fatal("@type 为数组时两个类型都要识别")
	}
}

// TestExtractJsonLdBADBlockIsReported 保证坏 JSON 块被记成问题而不是静默跳过。
// 静默跳过会让「首页有 JSON-LD」假通过（G-04 会判 pass）。
// 反向对照：把 issues 收集删掉（continue 不 append），本测试变红。
func TestExtractJsonLdBADBlockIsReported(t *testing.T) {
	html := `<html><head>
<script type="application/ld+json">{"@type":"Organization",}</script>
</head><body></body></html>`
	entities, issues := ExtractJsonLd("https://x.com/", []byte(html))
	if len(entities) != 0 {
		t.Fatalf("坏块不应产出实体，实际 %d", len(entities))
	}
	if len(issues) != 1 {
		t.Fatalf("坏块必须记一条问题，实际 %d", len(issues))
	}
}

// TestValidateJsonLdRequiredFields 验证按类型的必填校验。
func TestValidateJsonLdRequiredFields(t *testing.T) {
	entities := []JsonLdEntity{
		{PageURL: "/a", Types: []string{"Organization"}, Data: map[string]interface{}{
			"@type": "Organization", "name": "示例", "url": "https://x.com",
		}},
		{PageURL: "/b", Types: []string{"BlogPosting"}, Data: map[string]interface{}{
			"@type": "BlogPosting", "headline": "标题",
		}},
	}
	issues := ValidateJsonLd(entities)
	var orgLogo, articleDate, articleAuthor bool
	for _, issue := range issues {
		switch issue.Message {
		case "Organization 缺少必填字段 logo":
			orgLogo = true
		case "Article 缺少必填字段 datePublished":
			articleDate = true
		case "Article 缺少必填字段 author":
			articleAuthor = true
		}
	}
	if !orgLogo || !articleDate || !articleAuthor {
		t.Fatalf("必填校验漏项：logo=%v datePublished=%v author=%v（issues=%v）",
			orgLogo, articleDate, articleAuthor, issues)
	}
}

// TestJsonLdAddressText 验证地址拼接顺序，供 G-24 一致性比对用。
func TestJsonLdAddressText(t *testing.T) {
	data := map[string]interface{}{
		"address": map[string]interface{}{
			"streetAddress": "人民路 1 号", "addressLocality": "杭州",
			"addressRegion": "浙江", "postalCode": "310000", "addressCountry": "CN",
		},
	}
	want := "人民路 1 号 杭州 浙江 310000 CN"
	if got := jsonLdAddressText(data); got != want {
		t.Fatalf("地址拼接 = %q, want %q", got, want)
	}
}
