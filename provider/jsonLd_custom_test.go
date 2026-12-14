package provider

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// 自定义 JSON-LD 的入口校验：能解析、顶层是对象/数组才放行，其余一律回落自动生成。
// 反向对照：去掉顶层的 map/array 判定，TestRenderCustomJsonLdRejectsInvalid 的
// 「顶层字符串/数字」两条立即变红（它们会被当成合法文档输出）。
func TestRenderCustomJsonLdRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"非法 JSON", `{"@type": "Article",`},
		{"空串", "   "},
		{"顶层字符串", `"just a string"`},
		{"顶层数字", `42`},
		{"顶层 null", `null`},
		{"超长", `{"@type":"Article","name":"` + strings.Repeat("x", jsonLdCustomMaxSize) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderCustomJsonLd(tc.raw, nil); got != "" {
				t.Fatalf("应拒绝并返回空串（回落自动生成），实际输出 %q", got)
			}
		})
	}
}

func TestRenderCustomJsonLdAcceptsObjectAndArray(t *testing.T) {
	obj := renderCustomJsonLd(`{"@type":"Article","headline":"标题"}`, nil)
	if obj == "" {
		t.Fatal("合法对象应被接受")
	}
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(obj), &m); err != nil {
		t.Fatalf("输出不是合法 JSON：%v", err)
	}
	if m["@type"] != "Article" {
		t.Fatalf("@type 应保留，实际 %v", m["@type"])
	}

	arr := renderCustomJsonLd(`[{"@type":"Article"},{"@type":"BreadcrumbList"}]`, nil)
	if arr == "" {
		t.Fatal("顶层数组应被接受")
	}
	var list []interface{}
	if err := json.Unmarshal([]byte(arr), &list); err != nil {
		t.Fatalf("数组输出不是合法 JSON：%v", err)
	}
	if len(list) != 2 {
		t.Fatalf("数组应保留 2 个节点，实际 %d", len(list))
	}
}

// 真实 XSS 面：JSON-LD 原样插进 <script>，字符串里出现 </script> 就能跳出标签。
// 重新 MarshalIndent 默认 HTML 转义，`<` 变 \u003c。反向对照：改用
// json.Encoder + SetEscapeHTML(false) 输出，本测试立即变红。
func TestRenderCustomJsonLdEscapesScriptBreakout(t *testing.T) {
	got := renderCustomJsonLd(`{"@type":"Article","name":"</script><script>alert(1)</script>"}`, nil)
	if got == "" {
		t.Fatal("合法 JSON 不应被拒绝")
	}
	if strings.Contains(got, "</script") || strings.Contains(got, "<script") {
		t.Fatalf("输出仍含可跳出 <script> 的片段：%s", got)
	}
	if !strings.Contains(got, `\u003c`) {
		t.Fatalf("应把 < 转义成 \\u003c，实际：%s", got)
	}
}

// 变量替换必须发生在解析后的字符串值上：值里带引号/换行也不能破坏 JSON。
// 反向对照：改成对 raw 做 strings.ReplaceAll，这里 Unmarshal 会失败。
func TestRenderCustomJsonLdTokenInjectionKeepsJSONValid(t *testing.T) {
	tokens := map[string]string{
		"{archive.title}": `他说"你好"，然后
换行`,
		"{archive.url}": "https://example.com/a/1",
	}
	raw := `{"@type":"Article","headline":"{archive.title}","url":"{archive.url}","about":"{unknown.token}"}`
	out := renderCustomJsonLd(raw, tokens)
	if out == "" {
		t.Fatal("应输出结果")
	}

	var m map[string]interface{}
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("替换后不是合法 JSON：%v\n%s", err, out)
	}
	if m["headline"] != tokens["{archive.title}"] {
		t.Fatalf("headline = %q, want %q", m["headline"], tokens["{archive.title}"])
	}
	if m["url"] != tokens["{archive.url}"] {
		t.Fatalf("url = %v", m["url"])
	}
	// 未知 token 原样保留，便于用户发现自己写错了。
	if m["about"] != "{unknown.token}" {
		t.Fatalf("未知 token 应原样保留，实际 %v", m["about"])
	}
}

// 只暴露真实字段；raw 里没有 {author.*} 时不去查用户表（tokens 里也就不会有 author）。
func TestJsonLdCustomTokensOnlyRealFields(t *testing.T) {
	w := &Website{
		System:       &config.SystemConfig{SiteName: "示例站", BaseUrl: "https://example.com"},
		Contact:      &config.ContactConfig{},
		PluginJsonLd: &config.PluginJsonLdConfig{Author: "站点小编", AuthorJobTitle: "主编"},
	}
	archive := &model.Archive{
		Title:       "304 不锈钢管",
		Description: "描述",
		Keywords:    "不锈钢,管材",
		CreatedTime: 1700000000,
		UpdatedTime: 1700000100,
		CategoryId:  7,
	}
	category := &model.Category{Id: 7, Title: "管材"}
	webInfo := &response.WebInfo{PageName: "archiveDetail", Title: "页面标题", CanonicalUrl: "https://example.com/a/1"}

	tokens := w.jsonLdCustomTokens(`{"a":"{archive.title}"}`, archive, nil, category, webInfo)
	if tokens["{archive.title}"] != "304 不锈钢管" {
		t.Errorf("archive.title = %q", tokens["{archive.title}"])
	}
	if tokens["{archive.category}"] != "管材" || tokens["{category.title}"] != "管材" {
		t.Errorf("分类 token 缺失：%v", tokens["{archive.category}"])
	}
	if tokens["{site.name}"] != "示例站" {
		t.Errorf("site.name = %q", tokens["{site.name}"])
	}
	if _, ok := tokens["{author.name}"]; ok {
		t.Error("raw 未使用 {author.*} 时不应构建作者 token（避免多余查询）")
	}

	// 用了 {author.*} 才回落全站作者（archive.UserId=0，查不到真实用户）。
	withAuthor := w.jsonLdCustomTokens(`{"author":"{author.name}"}`, archive, nil, category, webInfo)
	if withAuthor["{author.name}"] != "站点小编" {
		t.Errorf("author.name 应回落全站作者，实际 %q", withAuthor["{author.name}"])
	}
	if withAuthor["{author.job_title}"] != "主编" {
		t.Errorf("author.job_title 应回落全站职务，实际 %q", withAuthor["{author.job_title}"])
	}
}

// 前台投稿不能写自定义 JSON-LD：它会整页替换站点输出的结构化数据，
// 透传等于让用户自己声明品牌/评价/FAQ，且不报错。
// 反向对照：删掉 PublishArchiveAsUser 里的 req.JsonLd = nil，本测试变红。
func TestPublishArchiveAsUserDropsCustomJsonLd(t *testing.T) {
	b, err := os.ReadFile("userGroupPublish.go")
	if err != nil {
		t.Fatalf("读取 userGroupPublish.go 失败：%v", err)
	}
	src := string(b)
	start := strings.Index(src, "func (w *Website) PublishArchiveAsUser(")
	if start < 0 {
		t.Fatal("未找到 PublishArchiveAsUser")
	}
	body := src[start:]
	if end := strings.Index(body[1:], "\nfunc "); end > 0 {
		body = body[:end+1]
	}

	drop := strings.Index(body, "req.JsonLd = nil")
	save := strings.Index(body, "w.SaveArchive(req)")
	if drop < 0 {
		t.Fatalf("前台投稿必须丢弃 req.JsonLd：\n%s", body)
	}
	if save < 0 {
		t.Fatal("未找到 SaveArchive 锚点，测试失效")
	}
	if drop > save {
		t.Fatal("req.JsonLd = nil 必须写在 SaveArchive 之前")
	}
}

// 适用范围：archive 详情、分类列表（archiveList）、单页（pageDetail，category 的 Type=3）。
// 反向对照：删掉 buildCustomJsonLd 里任意一个 case，对应子用例立即变红。
func TestBuildCustomJsonLdCoversArchiveCategoryAndPage(t *testing.T) {
	w := &Website{}
	canonical := "https://example.com/a/1"

	archive := &model.Archive{Title: "文章", JsonLd: `{"@type":"Article","headline":"{archive.title}"}`}
	category := &model.Category{Id: 7, Title: "管材", JsonLd: `{"@type":"CollectionPage","name":"{category.title}"}`}
	page := &model.Category{Id: 9, Title: "关于我们", JsonLd: `{"@type":"AboutPage","name":"{page.title}"}`}

	cases := []struct {
		name    string
		view    map[string]interface{}
		info    *response.WebInfo
		wantSub string
	}{
		{
			name:    "文章详情",
			view:    map[string]interface{}{"archive": archive, "category": category},
			info:    &response.WebInfo{PageName: "archiveDetail", CanonicalUrl: canonical},
			wantSub: `"headline": "文章"`,
		},
		{
			name:    "分类列表",
			view:    map[string]interface{}{"category": category},
			info:    &response.WebInfo{PageName: "archiveList", CanonicalUrl: canonical},
			wantSub: `"name": "管材"`,
		},
		{
			name:    "单页",
			view:    map[string]interface{}{"page": page},
			info:    &response.WebInfo{PageName: "pageDetail", CanonicalUrl: canonical},
			wantSub: `"name": "关于我们"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := w.buildCustomJsonLd(tc.view, tc.info)
			if got == "" {
				t.Fatalf("%s 应输出自定义 JSON-LD", tc.name)
			}
			if !strings.Contains(got, tc.wantSub) {
				t.Fatalf("%s 输出缺少 %q：%s", tc.name, tc.wantSub, got)
			}
		})
	}

	// 模块首页没有 json_ld 列，不能凭空输出。
	if got := w.buildCustomJsonLd(map[string]interface{}{"category": category},
		&response.WebInfo{PageName: "archiveIndex"}); got != "" {
		t.Fatalf("archiveIndex 不应输出自定义 JSON-LD，实际 %s", got)
	}
}

// 接线：GetJsonLd 必须先用自定义 JSON-LD，且在自动生成之前返回。
// 反向对照：把这行删掉或挪到生成之后，本测试变红。
func TestGetJsonLdPrefersCustomBeforeAutoBuild(t *testing.T) {
	b, err := os.ReadFile("jsonLd.go")
	if err != nil {
		t.Fatalf("读取 jsonLd.go 失败：%v", err)
	}
	src := string(b)
	start := strings.Index(src, "func (w *Website) GetJsonLd(ctx iris.Context) string {")
	if start < 0 {
		t.Fatal("未找到 GetJsonLd")
	}
	body := src[start:]
	if end := strings.Index(body[1:], "\nfunc "); end > 0 {
		body = body[:end+1]
	}

	custom := strings.Index(body, "w.buildCustomJsonLd(viewData, webInfo)")
	auto := strings.Index(body, "w.buildArchiveDetailJsonLd(")
	if custom < 0 {
		t.Fatal("GetJsonLd 未接入自定义 JSON-LD")
	}
	if auto < 0 {
		t.Fatal("未找到自动生成的锚点，测试失效")
	}
	if custom > auto {
		t.Fatal("自定义 JSON-LD 必须在自动生成之前返回，否则等于没生效")
	}
}
