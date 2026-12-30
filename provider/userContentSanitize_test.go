package provider

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"kandaoni.com/anqicms/request"
)

func TestSanitizeMemberHTMLRemovesActiveContent(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		mustNot  []string
		mustHave []string
		exact    string
	}{
		{
			name:  "javascript iframe 整段丢弃",
			in:    `<p>hi</p><iframe src="javascript:alert(1)"></iframe><p>bye</p>`,
			exact: `<p>hi</p><p>bye</p>`,
		},
		{
			name:  "data iframe 整段丢弃",
			in:    `<p>a</p><iframe src="data:text/html,<script>alert(1)</script>"></iframe>`,
			exact: `<p>a</p>`,
		},
		{
			name:  "控制字符混淆的 javascript iframe 丢弃",
			in:    "<iframe src=\"java\tscript:alert(1)\"></iframe><p>ok</p>",
			exact: `<p>ok</p>`,
		},
		{
			name:  "srcdoc-only iframe 丢弃",
			in:    `<iframe srcdoc="<script>alert(1)</script>"></iframe><p>ok</p>`,
			exact: `<p>ok</p>`,
		},
		{
			name:     "安全 iframe 去掉 srcdoc 后保留",
			in:       `<iframe src="https://player.bilibili.com/player.html?bvid=BV1xx" srcdoc="<script>alert(1)</script>"></iframe>`,
			mustNot:  []string{"srcdoc", "alert(1)"},
			mustHave: []string{`<iframe src="https://player.bilibili.com/player.html?bvid=BV1xx">`, `</iframe>`},
		},
		{
			name:  "正常 https iframe 原样保留",
			in:    `<iframe src="https://player.bilibili.com/player.html?bvid=BV1xx" width="100%" height="480" allowfullscreen="true"></iframe>`,
			exact: `<iframe src="https://player.bilibili.com/player.html?bvid=BV1xx" width="100%" height="480" allowfullscreen="true"></iframe>`,
		},
		{
			name:  "协议相对与站内相对 iframe 保留",
			in:    `<iframe src="//player.bilibili.com/x"></iframe><iframe src="/embed/local"></iframe>`,
			exact: `<iframe src="//player.bilibili.com/x"></iframe><iframe src="/embed/local"></iframe>`,
		},
		{
			name:     "事件属性被删除",
			in:       `<p><img src="https://x.test/a.png" onerror="alert(1)"></p>`,
			mustNot:  []string{"onerror", "alert(1)"},
			mustHave: []string{`<img src="https://x.test/a.png">`},
		},
		{
			name:  "script 元素连同内容删除",
			in:    `<p>a</p><script>alert(1)</script><p>b</p>`,
			exact: `<p>a</p><p>b</p>`,
		},
		{
			name:    "自闭合 javascript iframe 不绕过，后续危险属性不泄漏",
			in:      `<iframe src="javascript:alert(1)"/><img src=x onerror=alert(1)>`,
			mustNot: []string{"<iframe", "onerror", "javascript:", "alert(1)"},
		},
		{
			name:    "自闭合 javascript iframe 后的 rawtext 标记不再原样漏出",
			in:      `<p>a</p><iframe src="javascript:alert(1)"/><script>alert(2)</script><p>b</p>`,
			exact:   `<p>a</p>`,
			mustNot: []string{"<script", "alert(2)", "onerror"},
		},
		{
			name:    "自闭合 script 标签同样丢弃 rawtext 内容",
			in:      `<p>a</p><script/>alert(1)</script><p>b</p>`,
			exact:   `<p>a</p><p>b</p>`,
			mustNot: []string{"<script", "alert(1)"},
		},
		{
			name:  "自闭合 data iframe 不绕过",
			in:    `<p>a</p><iframe src="data:text/html,<script>alert(1)</script>"/><p>b</p>`,
			exact: `<p>a</p>`,
		},
		{
			name:  "丢弃 embed 只删标签，不吞掉后续正文",
			in:    `<p>before</p><embed src="https://player.example/x"><p>after</p>`,
			exact: `<p>before</p><p>after</p>`,
		},
		{
			name:  "丢弃自闭合 embed 不吞掉后续正文",
			in:    `<p>a</p><embed src="https://player.example/x"/><p>b</p>`,
			exact: `<p>a</p><p>b</p>`,
		},
		{
			name:  "丢弃 meta/link/base 只删标签，不吞掉后续正文",
			in:    `<p>a</p><meta charset="utf-8"><link rel="stylesheet" href="https://x.test/a.css"><base href="https://x.test/"><p>b</p>`,
			exact: `<p>a</p><p>b</p>`,
		},
		{
			name:  "自闭合 object 仍按成对元素丢弃内容",
			in:    `<p>a</p><object data="x"/>fallback<script>alert(1)</script></object><p>b</p>`,
			exact: `<p>a</p><p>b</p>`,
		},
		{
			name:     "javascript href 被删除（含实体编码）",
			in:       `<a href="java&#x73;cript:alert(1)">x</a>`,
			mustNot:  []string{"javascript", "alert(1)"},
			mustHave: []string{`<a>x</a>`},
		},
		{
			name:     "data HTML 链接被删除，data 图片保留",
			in:       `<a href="data:text/html,<script>alert(1)</script>">x</a><img src="data:image/png;base64,AAA">`,
			mustNot:  []string{"data:text/html", "alert(1)"},
			mustHave: []string{`<a>x</a>`, `<img src="data:image/png;base64,AAA">`},
		},
		{
			name:  "普通正文格式不变",
			in:    `<p class="x">你好 &amp; <strong>世界</strong></p>`,
			exact: `<p class="x">你好 &amp; <strong>世界</strong></p>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeMemberHTML(tc.in)
			if tc.exact != "" && got != tc.exact {
				t.Fatalf("SanitizeMemberHTML(%q) = %q, want %q", tc.in, got, tc.exact)
			}
			for _, bad := range tc.mustNot {
				if strings.Contains(got, bad) {
					t.Fatalf("输出仍包含危险片段 %q：%q", bad, got)
				}
			}
			for _, want := range tc.mustHave {
				if !strings.Contains(got, want) {
					t.Fatalf("输出缺少 %q：%q", want, got)
				}
			}
		})
	}
}

// TestSanitizeMemberHTMLForeignContentRawtext 覆盖 SVG/MathML 外来内容里
// rawtext/RCDATA 误判：tokenizer 按标签名把 <style>/<title> 内容当纯文本复制，
// 浏览器在 SVG 里却会把 <img>/<script>/<svg onload> 解析成真实元素并执行。
// 反向对照：回退到只按 token 过滤的实现，下面这些用例会原样输出、测试变红。
func TestSanitizeMemberHTMLForeignContentRawtext(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		exact string
	}{
		{
			name:  "svg style 内嵌 img onerror 整段丢弃",
			in:    `<svg><style><img src=x onerror="document.body.setAttribute('data-pwn','1')"></style></svg>`,
			exact: ``,
		},
		{
			name:  "svg title 内嵌 img onerror 整段丢弃",
			in:    `<svg><title><img src=x onerror="alert(1)"></title></svg>`,
			exact: ``,
		},
		{
			name:  "svg style 内嵌 script 整段丢弃",
			in:    `<svg><style><script>alert(1)</script></style></svg>`,
			exact: ``,
		},
		{
			name:  "svg style 内嵌 svg onload 整段丢弃",
			in:    `<svg><style><svg onload="alert(1)"></style></svg>`,
			exact: ``,
		},
		{
			name:  "svg style 内嵌 javascript 链接 整段丢弃",
			in:    `<svg><style><a href="javascript:alert(1)">x</a></style></svg>`,
			exact: ``,
		},
		{
			name:  "大写 SVG STYLE 同样丢弃",
			in:    `<SVG><STYLE><IMG SRC=x ONERROR="alert(1)"></STYLE></SVG>`,
			exact: ``,
		},
		{
			name:  "svg 与前后正文互不影响",
			in:    `<p>before</p><svg><style><img src=x onerror=alert(1)></style></svg><p>after</p>`,
			exact: `<p>before</p><p>after</p>`,
		},
		{
			name:  "自闭合 svg 只删标签，后续 img 照常清洗",
			in:    `<p>a</p><svg/><img src=x onerror=alert(1)><p>b</p>`,
			exact: `<p>a</p><img src="x"><p>b</p>`,
		},
		{
			name:  "math 内嵌 style rawtext 整段丢弃",
			in:    `<math><mtext><style><img src=x onerror=alert(1)></style></mtext></math>`,
			exact: ``,
		},
		{
			name:  "普通 style 元素保持原样（HTML 命名空间内浏览器同样按 rawtext 解析）",
			in:    `<p>ok</p><style>p{color:red}</style>`,
			exact: `<p>ok</p><style>p{color:red}</style>`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeMemberHTML(tc.in)
			if got != tc.exact {
				t.Fatalf("SanitizeMemberHTML(%q) = %q, want %q", tc.in, got, tc.exact)
			}
			for _, bad := range []string{"onerror", "onload", "javascript:", "<svg", "<SVG", "<math", "<script"} {
				if strings.Contains(got, bad) {
					t.Fatalf("输出仍包含危险片段 %q：%q", bad, got)
				}
			}
		})
	}
}

// TestSanitizeMemberHTMLTokenConcatenationFallback 覆盖 token 删除后拼接出
// 新标签的情况：token 路径会产出未清洗的 <img onerror>，DOM 复核必须拦住并
// 退回转义输出。
func TestSanitizeMemberHTMLTokenConcatenationFallback(t *testing.T) {
	in := `<<script></script>img src=x onerror=alert(1)>`
	got := SanitizeMemberHTML(in)
	if strings.Contains(got, "<img") || strings.Contains(got, "onerror=\"") || strings.Contains(got, "<script") {
		t.Fatalf("拼接出的标签未被兜底拦住：%q", got)
	}
	if !strings.Contains(got, "&lt;img") {
		t.Fatalf("期望按文本转义输出，得到：%q", got)
	}
}

func TestCollectUserPublishTargetsCoversEveryPersistedCategory(t *testing.T) {
	empty := []uint{}
	multi := []uint{2, 4}

	cases := []struct {
		name     string
		req      *request.Archive
		existing []uint
		want     []uint
	}{
		{
			name: "category_ids 显式空数组时 category_id 仍必须校验（绕过场景）",
			req:  &request.Archive{CategoryId: 7, CategoryIds: &empty},
			want: []uint{7},
		},
		{
			name: "未知 id 且没有任何栏目时目标为空（由调用方拒绝）",
			req:  &request.Archive{Id: 900000001, CategoryIds: &empty},
			want: []uint{},
		},
		{
			name:     "更新已有文档未传栏目时校验库内原栏目",
			req:      &request.Archive{Id: 5},
			existing: []uint{3},
			want:     []uint{3},
		},
		{
			name:     "更新已有文档时请求栏目与库内原栏目都纳入校验",
			req:      &request.Archive{Id: 5, CategoryId: 7, CategoryIds: &empty},
			existing: []uint{3},
			want:     []uint{3, 7},
		},
		{
			name: "多分类请求",
			req:  &request.Archive{CategoryIds: &multi},
			want: []uint{2, 4},
		},
		{
			name: "只有 category_id",
			req:  &request.Archive{CategoryId: 7},
			want: []uint{7},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CollectUserPublishTargets(tc.req, tc.existing)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("CollectUserPublishTargets() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestPublishArchiveAsUserGuardsSecurityInvariants 钉住入口处的防线顺序：
// 先清洗正文、再校验目标文档归属（id 由请求体任意指定）、再汇总全部栏目
// （含 category_id 与库内原栏目）、目标为空直接拒绝，最后才做授权校验并 SaveArchive。
// 反向对照：把任一步删掉/挪到 SaveArchive 之后，本测试变红。
func TestPublishArchiveAsUserGuardsSecurityInvariants(t *testing.T) {
	raw, err := os.ReadFile("userGroupPublish.go")
	if err != nil {
		t.Fatalf("读取 userGroupPublish.go 失败：%v", err)
	}
	src := string(raw)
	start := strings.Index(src, "func (w *Website) PublishArchiveAsUser(")
	if start < 0 {
		t.Fatal("未找到 PublishArchiveAsUser")
	}
	body := src[start:]
	if end := strings.Index(body[1:], "\nfunc "); end > 0 {
		body = body[:end+1]
	}

	sanitize := strings.Index(body, "SanitizeMemberHTML(req.Content)")
	ownership := strings.Index(body, "checkMemberArchiveOwnership(")
	collect := strings.Index(body, "CollectUserPublishTargets(")
	reject := strings.Index(body, `if len(targets) == 0`)
	check := strings.Index(body, "checkUserPublishCategories(group, targets)")
	save := strings.Index(body, "w.SaveArchive(req)")
	anchors := []struct {
		name string
		idx  int
	}{
		{"SanitizeMemberHTML(req.Content)", sanitize},
		{"checkMemberArchiveOwnership", ownership},
		{"CollectUserPublishTargets(", collect},
		{"len(targets) == 0 拒绝", reject},
		{"checkUserPublishCategories", check},
		{"w.SaveArchive(req)", save},
	}
	for _, a := range anchors {
		if a.idx < 0 {
			t.Fatalf("PublishArchiveAsUser 缺少关键步骤 %s", a.name)
		}
	}
	if sanitize > save {
		t.Fatal("正文清洗必须在 SaveArchive 之前")
	}
	if ownership > collect || ownership > check || ownership > save {
		t.Fatal("归属校验必须在栏目汇总/授权校验与 SaveArchive 之前（否则会先泄漏/写入他人文档）")
	}
	if collect > check || reject > check || check > save {
		t.Fatal("栏目汇总与空目标拒绝必须在授权校验之前，且授权校验在 SaveArchive 之前")
	}
}
