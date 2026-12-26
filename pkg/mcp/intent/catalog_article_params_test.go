package intent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
)

// archiveDetailSaveExcluded 是 POST /archive/detail 有、但 content_article 刻意不暴露的字段。
// to_language 在 request.Archive 里明确注释「当前保存流程不读取该字段」：
// 暴露它只会让模型以为写进去了，实际回执 ok 却什么都没发生。
var archiveDetailSaveExcluded = map[string]string{
	"to_language": "request.Archive 注释：当前保存流程不读取该字段",
}

// archiveListExcluded 是 GET /archive/list 的 id 字段：端点按逗号分隔字符串解析，
// 而意图层 id 是整数（get/save/publish/delete 用）；多 ID 过滤由 archive_ids→id 改名覆盖，
// 整数 id 也可按单值过滤（URL 参数会被字符串化）。
var archiveListExcluded = map[string]string{
	"id": "由 archive_ids 改名覆盖（逗号分隔字符串）；整数 id 亦可按单值过滤",
}

// archivePreferredRename 是列表专用、需优先于跨动作同名参数的改名项。
// 与 Compose 中「archive_ids 与 id 同时传时以 archive_ids 为准」保持一致。
var archivePreferredRename = map[string]bool{"archive_ids": true}

// resolvedCapParams 按 capEndpoint 的 Rename 把意图参数还原到端点字段名 → 类型。
// 优先级：列表专用改名参数（archive_ids→id）> 原名声明（images 优先于别名 logo）> 其它改名参数。
func resolvedCapParams(ep capEndpoint, declared map[string]ParamSpec) map[string]string {
	out := map[string]string{}
	put := func(name string, p ParamSpec) {
		target := name
		if to, renamed := ep.Rename[name]; renamed {
			target = to
		}
		if _, exists := out[target]; !exists {
			out[target] = p.Type
		}
	}
	for name, p := range declared {
		if _, renamed := ep.Rename[name]; renamed && archivePreferredRename[name] {
			put(name, p)
		}
	}
	for name, p := range declared {
		if _, renamed := ep.Rename[name]; !renamed {
			put(name, p)
		}
	}
	for name, p := range declared {
		if _, renamed := ep.Rename[name]; renamed && !archivePreferredRename[name] {
			put(name, p)
		}
	}
	return out
}

func archiveParamGaps(t *testing.T, declared map[string]ParamSpec, method, path string, ep capEndpoint, doc *smsCatalogDoc, excluded map[string]string) []string {
	t.Helper()
	want := smsCatalogParams(t, doc, method, path)
	got := resolvedCapParams(ep, declared)
	var gaps []string
	for name, wantType := range want {
		if _, skip := excluded[name]; skip {
			continue
		}
		gotType, ok := got[name]
		if !ok {
			gaps = append(gaps, name+"(缺失)")
			continue
		}
		if gotType != wantType {
			gaps = append(gaps, fmt.Sprintf("%s(类型 %s≠%s)", name, gotType, wantType))
		}
	}
	sort.Strings(gaps)
	return gaps
}

// TestContentArticleParamsCoverArchiveEndpoints 穷举校验 content_article 的声明参数
// 覆盖 save 与 list 落点端点的全部字段（含类型）。
//
// 背景：2026-12-25 实测发现模型反馈的 seo_title/keywords/description/extra 确实
// 无法经 MCP 写入——不是端点不支持，而是意图 Params 未声明，validateArgNames 直接报错。
// 仅补这 4 个还会留下 url_token/template/price/stock 等同类缺口，故按端点 schema 全量对齐。
func TestContentArticleParamsCoverArchiveEndpoints(t *testing.T) {
	doc := loadSmsCatalog(t)
	spec := mustSpec(t, "content_article")

	// 排除项必须仍真实存在于端点，否则排除表会随端点演进静默失效。
	detailParams := smsCatalogParams(t, doc, "POST", "/system/api/archive/detail")
	for name, reason := range archiveDetailSaveExcluded {
		if _, exists := detailParams[name]; !exists {
			t.Errorf("排除项 %s 已不在 /archive/detail 参数表中（%s），请清理排除表", name, reason)
		}
	}

	if gaps := archiveParamGaps(t, spec.Params, "POST", "/system/api/archive/detail",
		capEndpoints["archive_create"], doc, archiveDetailSaveExcluded); len(gaps) > 0 {
		t.Errorf("content_article.save 未完整覆盖 POST /archive/detail: %v", gaps)
	}
	if gaps := archiveParamGaps(t, spec.Params, "GET", "/system/api/archive/list",
		capEndpoints["archive_list"], doc, archiveListExcluded); len(gaps) > 0 {
		t.Errorf("content_article.list 未完整覆盖 GET /archive/list: %v", gaps)
	}
	// 排除项必须由对应的改名参数真正覆盖，不能靠排除表蒙混过关。
	if got := resolvedCapParams(capEndpoints["archive_list"], spec.Params)["id"]; got != "string" {
		t.Errorf("list 的 id 应由 archive_ids（string）改名覆盖，实际类型 %q", got)
	}

	// 反向对照：从副本里删掉字段，护栏必须变红；否则说明上面的核对在空转。
	removed := []string{"seo_title", "keywords", "description", "extra", "url_token", "price", "exact", "archive_ids"}
	shrunk := make(map[string]ParamSpec, len(spec.Params))
	for k, v := range spec.Params {
		shrunk[k] = v
	}
	for _, k := range removed {
		delete(shrunk, k)
	}
	gaps := archiveParamGaps(t, shrunk, "POST", "/system/api/archive/detail",
		capEndpoints["archive_create"], doc, archiveDetailSaveExcluded)
	gaps = append(gaps, archiveParamGaps(t, shrunk, "GET", "/system/api/archive/list",
		capEndpoints["archive_list"], doc, archiveListExcluded)...)
	for _, k := range removed {
		if k == "archive_ids" {
			continue
		}
		if !slices.Contains(gaps, k+"(缺失)") {
			t.Errorf("反向对照失败：删掉 %s 后护栏未报缺失（gaps=%v）", k, gaps)
		}
	}
	if got := resolvedCapParams(capEndpoints["archive_list"], shrunk)["id"]; got == "string" {
		t.Error("反向对照失败：删掉 archive_ids 后 list 的 id 覆盖检查仍为 string（护栏空转）")
	}
}

// TestContentArticleSavePassesAllFields 验证新增字段能原样抵达 /archive/detail，
// 且 list 专用参数不会在 save 时被静默透传。
func TestContentArticleSavePassesAllFields(t *testing.T) {
	var posted map[string]any
	inv := func(_ context.Context, name string, m map[string]any) (string, error) {
		if name != "api_invoke" {
			return `{"ok":true,"data":{"code":0,"msg":"","data":{"id":1882}}}`, nil
		}
		posted, _ = m["params"].(map[string]any)
		return `{"ok":true,"data":{"code":0,"msg":"","data":{"id":1882,"title":"T"}}}`, nil
	}
	extra := map[string]any{"author": map[string]any{"value": "张三"}}
	spec := mustSpec(t, "content_article")
	args := map[string]any{
		"action": "save", "id": 1882, "title": "T", "content": "C",
		"seo_title": "SEO标题", "keywords": "关键词", "description": "描述", "extra": extra,
		"url_token": "my-slug", "template": "detail.html", "archive_sort": 9,
		"images": []any{"https://a.com/1.png"}, "logo": "https://a.com/old.png",
		"price": 1999, "stock": 10, "product_type": 1, "place_id": 3,
		// status 不再放在这里：save 传非空 status 会直接报错（TestContentArticleSaveRejectsStatus），
		// 草稿/发布只用 draft。
		"page_size": 50, "exact": true, "recycle": true, "collect": true,
	}
	if _, err := spec.Compose(context.Background(), args, inv); err != nil {
		t.Fatalf("save 不应报错：%v", err)
	}
	if posted == nil {
		t.Fatal("未捕获到写请求")
	}
	for k, want := range map[string]any{
		"seo_title": "SEO标题", "keywords": "关键词", "description": "描述",
		"url_token": "my-slug", "template": "detail.html", "sort": 9,
		"price": 1999, "stock": 10, "product_type": 1, "place_id": 3,
	} {
		if fmt.Sprint(posted[k]) != fmt.Sprint(want) {
			t.Errorf("字段 %s 应透传为 %v，实际 %v", k, want, posted[k])
		}
	}
	if fmt.Sprint(posted["extra"]) != fmt.Sprint(extra) {
		t.Errorf("extra 应原样透传，实际 %#v", posted["extra"])
	}
	if got := fmt.Sprint(posted["images"]); !strings.Contains(got, "https://a.com/1.png") || strings.Contains(got, "old.png") {
		t.Errorf("images 应优先于 logo，实际 %#v", posted["images"])
	}
	for _, k := range []string{"archive_sort", "logo", "status", "page_size", "exact", "recycle", "collect"} {
		if _, ok := posted[k]; ok {
			t.Errorf("save 不应把 %s 透传给 /archive/detail", k)
		}
	}
}

// TestContentArticleListKeywordBeatsTitle 回归：keyword 与 title 同时传时
// 必须稳定以 keyword 为准。
//
// 两者在 capEndpoints["archive_list"].Rename 里都落到端点 title：
// keyword 改名过去，title 原名直通，invokeCapEndpoint 按 map 遍历顺序写入，
// 谁覆盖谁随机（2026-12-25 复审实测 300 次 223:77）。若没有显式的优先级处理，
// 本测试在 100 次调用里几乎必然命中一次反向结果。
func TestContentArticleListKeywordBeatsTitle(t *testing.T) {
	spec := mustSpec(t, "content_article")
	listOnce := func(args map[string]any) map[string]any {
		var sent map[string]any
		inv := func(_ context.Context, _ string, m map[string]any) (string, error) {
			sent, _ = m["params"].(map[string]any)
			return `{"ok":true,"data":{"total":0,"data":[]}}`, nil
		}
		if _, err := spec.Compose(context.Background(), args, inv); err != nil {
			t.Fatalf("list 不应报错：%v", err)
		}
		if sent == nil {
			t.Fatal("未捕获到 /archive/list 参数")
		}
		return sent
	}
	for i := 0; i < 100; i++ {
		sent := listOnce(map[string]any{
			"action": "list", "title": "标题哨兵", "keyword": "关键词哨兵",
		})
		if got := fmt.Sprint(sent["title"]); got != "关键词哨兵" {
			t.Fatalf("第 %d 次：keyword 与 title 同传时应以 keyword 为准，端点 title=%q", i, got)
		}
		if _, leaked := sent["keyword"]; leaked {
			t.Fatalf("keyword 应改名为端点 title，不应残留 keyword 键: %v", sent)
		}
	}
	// keyword 缺省时 title 仍然按原名生效（没有把 title 一刀切删掉）。
	sent := listOnce(map[string]any{"action": "list", "title": "仅标题"})
	if got := fmt.Sprint(sent["title"]); got != "仅标题" {
		t.Errorf("只传 title 时应直达端点 title，实际=%q", got)
	}
}

// TestContentArticlePublishRequiresStatus 回归：publish 缺 status 必须报错而不是
// 静默把文档转草稿。
//
// 端点 ArchiveStatusRequest.Status 是 uint，ReadJSON 缺省为 0；
// provider.UpdateArchiveStatus 对非 1 值会走「从正式表移到草稿表」分支。
// 以前意图层在缺 status 时只发 ids 并在回执写 unchanged——实际文档已被下架。
func TestContentArticlePublishRequiresStatus(t *testing.T) {
	spec := mustSpec(t, "content_article")
	called := false
	inv := func(_ context.Context, _ string, _ map[string]any) (string, error) {
		called = true
		return `{"ok":true,"data":{"code":0,"msg":"","data":null}}`, nil
	}
	_, err := spec.Compose(context.Background(), map[string]any{"action": "publish", "id": 7}, inv)
	if err == nil {
		t.Fatal("publish 缺 status 应报错，不能发出只带 ids 的请求")
	}
	if !errors.Is(err, ErrMissingParam) {
		t.Errorf("缺 status 应返回 ErrMissingParam，实际：%v", err)
	}
	if called {
		t.Error("缺 status 时不应发出任何端点请求（否则会静默下架）")
	}
	// 显式传 status 仍正常放行（行为不回退由既有 TestContentArticlePublishConvertsParams 覆盖）。
	if _, err := spec.Compose(context.Background(), map[string]any{"action": "publish", "id": 7, "status": "ok"}, inv); err != nil {
		t.Errorf("传了 status 应正常执行：%v", err)
	}
}

// articleSemanticAnchors 是压缩 content_article 参数描述时不得丢失的独有语义。
// 每条形如 {来源, 锚点, 原因}：来源为 "tool" 时查工具 Desc，否则查该参数的 Desc。
// 这些语义在压缩时最容易被当成「重复陈述」删掉，但删掉后模型就会填错值；
// 新增/改写描述时若确实要改措辞，同步更新锚点，不要直接放空护栏。
var articleSemanticAnchors = []struct {
	Source string
	Sub    string
	Why    string
}{
	{"tool", "?preview=true", "草稿 link 的预览参数"},
	{"tool", "moved_to_trash", "正式文档删除是移入回收站而非物理删除"},
	{"tool", "空串/空数组", "清空语义的通用说明"},
	{"extra", `{"value"`, "extra 的形状是 {字段名:{value:...}} 而非裸标量"},
	{"description", "250 字", "不传 description 时按正文自动截取 250 字"},
	{"logo", "images 优先", "logo 与 images 同时传时以 images 为准"},
	{"module_id", "0=按分类推导", "module_id=0 的推导语义"},
	{"place_id", "0=解绑", "place_id=0 解除城市站绑定"},
	{"parent_id", "0=根级", "parent_id=0 移到根级"},
	{"flag", "h=头条", "flag 字符码到中文含义的映射"},
	{"stock", "0=售罄", "stock=0 的语义"},
	{"archive_sort", "0=复位", "archive_sort=0 的复位语义"},
	{"sold_count", "仅显式传才写", "系统统计字段只在显式传入时写入"},
	{"order_by", "不会静默返回空列表", "非法排序列不会静默返回空列表"},
}

func articleMissingAnchors(desc string, params map[string]ParamSpec) []string {
	var missing []string
	for _, a := range articleSemanticAnchors {
		text := desc
		if a.Source != "tool" {
			text = params[a.Source].Desc
		}
		if !strings.Contains(text, a.Sub) {
			missing = append(missing, a.Source+":"+a.Sub)
		}
	}
	return missing
}

// TestContentArticleDescKeepsCompactedSemantics 防止压缩描述时把独有语义一起删掉。
func TestContentArticleDescKeepsCompactedSemantics(t *testing.T) {
	spec := mustSpec(t, "content_article")
	if missing := articleMissingAnchors(spec.Desc, spec.Params); len(missing) > 0 {
		t.Fatalf("content_article 描述丢失了关键语义: %v", missing)
	}

	// 反向对照 1：清掉三个参数的描述，对应锚点必须全部报缺失。
	shrunk := map[string]ParamSpec{}
	for k, v := range spec.Params {
		shrunk[k] = v
	}
	for _, k := range []string{"extra", "description", "logo"} {
		p := shrunk[k]
		p.Desc = "占位"
		shrunk[k] = p
	}
	missing := articleMissingAnchors(spec.Desc, shrunk)
	for _, want := range []string{`extra:{"value"`, "description:250 字", "logo:images 优先"} {
		if !slices.Contains(missing, want) {
			t.Errorf("反向对照失败：抹掉参数描述后未报缺失 %s（missing=%v）", want, missing)
		}
	}

	// 反向对照 2：清掉工具 Desc，工具级语义锚点必须报缺失。
	missing = articleMissingAnchors("", spec.Params)
	for _, want := range []string{"tool:?preview=true", "tool:moved_to_trash", "tool:空串/空数组"} {
		if !slices.Contains(missing, want) {
			t.Errorf("反向对照失败：清空工具 Desc 后未报缺失 %s（missing=%v）", want, missing)
		}
	}
}

// TestContentArticleSaveRejectsStatus 回归：save 显式带非空 status 必须报错。
//
// /archive/detail 完全不认 status 键（草稿/发布只能由 draft 控制）：过去这里
// 静默 delete 掉、端点照已发布写入，调用方以为 save+status=draft 存成了草稿
// （2026-12-25 复审发现）。按「不静默忽略」原则改为报错并指明改用 draft；
// 空串/未传仍视为未提供（不破坏只带可选字段的调用），且绝不能透传到端点。
func TestContentArticleSaveRejectsStatus(t *testing.T) {
	spec := mustSpec(t, "content_article")
	for _, v := range []any{"draft", "ok", "1", "0", "plan", 2, true} {
		called := false
		inv := func(_ context.Context, _ string, _ map[string]any) (string, error) {
			called = true
			return `{"ok":true,"data":{"code":0,"msg":"","data":{"id":1882,"title":"T"}}}`, nil
		}
		_, err := spec.Compose(context.Background(),
			map[string]any{"action": "save", "id": 1882, "title": "T", "status": v}, inv)
		if err == nil {
			t.Errorf("save status=%#v 应报错（不能静默忽略后按已发布写入）", v)
			continue
		}
		if !strings.Contains(err.Error(), "draft") {
			t.Errorf("save status=%#v 的错误应指明改用 draft，实际：%v", v, err)
		}
		if called {
			t.Errorf("save status=%#v 报错前不应发出任何端点请求", v)
		}
	}
	// 空串/空白/缺省视为未提供：正常保存，且不能把 status 透传出去。
	for _, args := range []map[string]any{
		{"action": "save", "id": 1882, "title": "T"},
		{"action": "save", "id": 1882, "title": "T", "status": "  "},
	} {
		var posted map[string]any
		inv := func(_ context.Context, _ string, m map[string]any) (string, error) {
			posted, _ = m["params"].(map[string]any)
			return `{"ok":true,"data":{"code":0,"msg":"","data":{"id":1882,"title":"T"}}}`, nil
		}
		if _, err := spec.Compose(context.Background(), args, inv); err != nil {
			t.Errorf("args=%v 不应报错：%v", args, err)
			continue
		}
		if posted == nil {
			t.Fatalf("args=%v 未捕获到写请求", args)
		}
		if _, ok := posted["status"]; ok {
			t.Errorf("args=%v save 不应把 status 透传给 /archive/detail，实际=%v", args, posted)
		}
	}
}

// TestContentArticleListBlankFilterDoesNotDropAlias 空串过滤参数不得连带删掉真实过滤。
//
// compose 原先按「键存在」判断优先级：archive_ids="" 会 delete(id)，keyword="" 会
// delete(title)——传了空串反而把唯一生效的过滤删掉，变成不带过滤查全表
// （2026-12-26 复审发现）。空串应视为未传：删掉空键本身、保留另一个过滤；
// 非空时优先级不变（archive_ids > id、keyword > title）。
func TestContentArticleListBlankFilterDoesNotDropAlias(t *testing.T) {
	spec := mustSpec(t, "content_article")
	sentFor := func(args map[string]any) map[string]any {
		t.Helper()
		var sent map[string]any
		inv := func(_ context.Context, _ string, m map[string]any) (string, error) {
			sent, _ = m["params"].(map[string]any)
			return `{"ok":true,"data":{"total":0,"data":[]}}`, nil
		}
		if _, err := spec.Compose(context.Background(), args, inv); err != nil {
			t.Fatalf("list 不应报错：%v", err)
		}
		if sent == nil {
			t.Fatal("未捕获到 /archive/list 参数")
		}
		return sent
	}
	// 空 archive_ids + 真实 id：id 必须留下
	got := sentFor(map[string]any{"action": "list", "archive_ids": "", "id": 7})
	if fmt.Sprint(got["id"]) != "7" {
		t.Errorf("archive_ids=\"\" 不应剔除 id 过滤，实际 id=%#v（params=%v）", got["id"], got)
	}
	if _, leaked := got["archive_ids"]; leaked {
		t.Errorf("空 archive_ids 不应透传，实际=%v", got)
	}
	// 空 keyword + 真实 title：title 必须留下（不能被改成空 title 覆盖）
	got = sentFor(map[string]any{"action": "list", "keyword": "", "title": "标题"})
	if fmt.Sprint(got["title"]) != "标题" {
		t.Errorf("keyword=\"\" 不应剔除 title 过滤，实际 title=%#v（params=%v）", got["title"], got)
	}
	if _, leaked := got["keyword"]; leaked {
		t.Errorf("空 keyword 不应透传，实际=%v", got)
	}
	// 反向：非空时仍保持原优先级
	got = sentFor(map[string]any{"action": "list", "archive_ids": "3,4", "id": 7})
	if fmt.Sprint(got["id"]) != "3,4" {
		t.Errorf("非空 archive_ids 应优先于 id，实际 id=%#v", got["id"])
	}
	got = sentFor(map[string]any{"action": "list", "keyword": "关键词", "title": "标题"})
	if fmt.Sprint(got["title"]) != "关键词" {
		t.Errorf("非空 keyword 应优先于 title，实际 title=%#v", got["title"])
	}
}
