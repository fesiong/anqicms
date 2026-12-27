package graphql

import (
	"database/sql/driver"
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// ---------------------------------------------------------------------------
// C（P2）：共享缓存污染 —— 文章侧
//
// 栏目侧已经有 provider.CloneCategory 的护栏（cache_pollution_test.go），
// 文章侧此前是**裸的**：provider/apiService.go 的 ApiGetArchives 会就地改写
// GetArchiveList 返回的对象（Password / HasPassword / Content / Extra /
// Options / Skus / Link …），而 GetArchiveList 的不分页分支返回的正是
// 共享缓存里的那批指针（library/memoryCache.go 的 Get 只复制切片头，
// 元素指针是共享的）。
//
// 后果：一次 GraphQL 列表查询会把共享缓存里的文章改成「正文已渲染、
// 密码标记已清空」的样子，之后所有别的消费者（REST 接口、模板标签、
// 其它 GraphQL 查询）读到的都是被污染过的对象。
//
// 修复口径：ApiGetArchives 先 cloneArchives 再改。
// 本文件锁住「共享缓存里的文章不得被改写」这条不变量。
// ---------------------------------------------------------------------------

// archiveContentFixture 存在 archive_data 表里的正文（markdown）。
const archiveContentFixture = "# 原始标题\n\n原始正文"

// withArchiveContent 让假驱动真的返回 archive_data 的正文行。
//
// ApiGetArchives 的正文来自独立的 archive_data 表（model.ArchiveData），
// 假驱动默认对这张表返回空行，于是 archives[i].Content 永远是 "" ——
// 那样就看不出缓存有没有被污染。这里补上正文行。
func withArchiveContent(d *fakeSQL, content string) {
	inner := d.rows
	d.rows = func(query string, args []driver.NamedValue) (*fakeRows, error) {
		lowered := strings.ToLower(query)
		if strings.Contains(lowered, "from `archive_data`") {
			values := make([]driver.Value, 0, len(args))
			for _, a := range args {
				values = append(values, a.Value)
			}
			ids := argInts(lowered, values, "`id` in (")
			out := make([][]driver.Value, 0, len(ids))
			for _, id := range ids {
				out = append(out, []driver.Value{id, content})
			}
			return &fakeRows{columns: []string{"id", "content"}, data: out}, nil
		}
		return inner(query, args)
	}
}

// cachedArchives 从共享缓存里读回 articles 分支缓存的那批文章。
//
// 用 GetArchiveList 复刻 ApiGetArchives 的调用参数（同样的 order / limit /
// 不分页），命中的是同一个缓存条目，返回的就是缓存里的那批指针 ——
// 相当于「另一个入口」读同一份缓存。
//
// 返回的 extraQueries 是这次读取新增的 SQL 条数：0 表示命中缓存。
func cachedArchives(t *testing.T, site *provider.Website, d *fakeSQL) ([]*model.Archive, int) {
	t.Helper()
	before := len(d.sqlLog())
	archives, _, err := site.GetArchiveList(nil, "archives.`created_time` desc", 0, 10)
	if err != nil {
		t.Fatalf("GetArchiveList 失败：%v", err)
	}
	return archives, len(d.sqlLog()) - before
}

// TestApiGetArchivesDoesNotPolluteSharedCache ApiGetArchives 不得改写共享缓存里的文章。
//
// 反向对照：把 provider/apiService.go 里 ApiGetArchives 的
// 「archives = cloneArchives(archives)」删掉 → 渲染过的正文会写回缓存，
// 本用例立刻变红（缓存里的正文变成 HTML）。
func TestApiGetArchivesDoesNotPolluteSharedCache(t *testing.T) {
	site, d := newListSite(t)
	withArchiveContent(d, archiveContentFixture)

	req := &request.ApiArchiveListRequest{
		Type:        "list", // 不分页 → 走 GetArchiveList 的缓存分支
		Limit:       10,
		ShowContent: true,
		Render:      true,
	}

	// 第一次（冷）：从库里取 → 写进共享缓存 → 渲染正文
	got, _ := site.ApiGetArchives(req)
	if len(got) == 0 {
		t.Fatal("应当返回文章")
	}
	// 返回的内容必须确实是渲染过的（不能为了不污染缓存而放弃渲染）
	if !strings.Contains(got[0].Content, "<p>") {
		t.Fatalf("返回的正文应当是渲染过的，实际 %q", got[0].Content)
	}

	// 第二个入口：从共享缓存里读同一批文章
	cached, extra := cachedArchives(t, site, d)
	if extra != 0 {
		t.Fatalf("对照组前提不成立：第二个入口没有命中共享缓存（新增 %d 条 SQL），"+
			"读到的可能不是缓存里的对象", extra)
	}
	if len(cached) != len(got) {
		t.Fatalf("缓存里的文章数 %d 与返回的 %d 不一致", len(cached), len(got))
	}
	// 共享缓存里的正文不得被渲染后的 HTML 覆盖
	for i := range cached {
		if cached[i].Content != "" {
			t.Fatalf("共享缓存里的正文被污染了：第 %d 篇实际 %q", i, cached[i].Content)
		}
	}
}

// TestGraphQLArchivesDoNotPolluteSharedCache GraphQL 端点这一层同样不得污染缓存。
//
// 这是用户真正能碰到的路径：一次 GET/POST 风格的 GraphQL 列表查询，
// 之后所有别的消费者都读到被改写过的文章。
//
// 反向对照：同上一条（cloneArchives 被删掉 → 本用例变红）。
func TestGraphQLArchivesDoNotPolluteSharedCache(t *testing.T) {
	site, d := newListSite(t)
	withArchiveContent(d, archiveContentFixture)
	// resolver 的 render 取自 Content.Editor == "markdown"
	site.Content.Editor = "markdown"

	result := runGraphQL(t, site, `{archives(type:"list",limit:10,show_content:true){items{id content}}}`, 0)
	if len(result.Errors) > 0 {
		t.Fatalf("查询不应报错：%v", result.Errors)
	}
	items := itemList(t, result, "archives")
	if len(items) == 0 {
		t.Fatal("应当返回文章")
	}
	first, ok := items[0].(map[string]interface{})
	if !ok {
		t.Fatalf("列表项不是对象：%#v", items[0])
	}
	if content, _ := first["content"].(string); !strings.Contains(content, "<p>") {
		t.Fatalf("返回的正文应当是渲染过的，实际 %q", content)
	}

	// 另一个入口从共享缓存读同一批文章
	cached, extra := cachedArchives(t, site, d)
	if extra != 0 {
		t.Fatalf("对照组前提不成立：第二个入口没有命中共享缓存（新增 %d 条 SQL）", extra)
	}
	for i := range cached {
		if cached[i].Content != "" {
			t.Fatalf("共享缓存里的正文被污染了：第 %d 篇实际 %q", i, cached[i].Content)
		}
	}
}
