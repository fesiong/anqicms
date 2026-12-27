package graphql

import (
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/lib/pq"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// ---------------------------------------------------------------------------
// C（P2）：共享缓存污染
//
// GetCategoriesFromCache / GetCategoryFromCache 返回的是共享缓存切片里的指针
// （library/memoryCache.go 的 Get 只复制切片头，元素指针是共享的）。
// 拿到指针后就地改字段，于是所有其它消费者（REST 接口、模板标签、
// 其它 GraphQL 查询）看到的都是被改过的对象。
//
// 修复口径：一律先做结构体拷贝再改。
// ---------------------------------------------------------------------------

// seedCategories 把分类写进共享缓存。
func seedCategories(t *testing.T, site *provider.Website, categories ...*model.Category) {
	t.Helper()
	if err := site.Cache.Set("categories", categories, 600); err != nil {
		t.Fatalf("写入分类缓存失败：%v", err)
	}
}

// cachedCategory 从共享缓存里读回某个分类（模拟「另一个入口」）。
func cachedCategory(t *testing.T, site *provider.Website, id uint) *model.Category {
	t.Helper()
	category := site.GetCategoryFromCache(id)
	if category == nil {
		t.Fatalf("共享缓存里没有分类 %d", id)
	}
	return category
}

// TestApiGetCategoryDoesNotPolluteSharedCache ApiGetCategory 不得改写共享缓存。
//
// 反向对照：把 provider/apiService.go 里 ApiGetCategory 的
// 「category = CloneCategory(category)」删掉 → 渲染过的正文 / 算出来的 Thumb
// 会写回缓存，本用例立刻变红。
func TestApiGetCategoryDoesNotPolluteSharedCache(t *testing.T) {
	site, _ := newListSite(t)
	original := "# 原始标题\n\n原始正文"
	category := &model.Category{
		Id:      1,
		Title:   "栏目",
		Status:  config.ContentStatusOK,
		Type:    config.CategoryTypeArchive,
		Content: original,
		Logo:    "logo.png",
		Images:  pq.StringArray{"a.png"},
	}
	seedCategories(t, site, category)

	// 第一次：走会渲染内容、改 Thumb 的路径
	got, err := site.ApiGetCategory(&request.ApiCategoryRequest{Id: 1, Render: true})
	if err != nil {
		t.Fatalf("ApiGetCategory 失败：%v", err)
	}
	// 返回的内容必须仍然是渲染过的（不能为了不污染缓存而放弃渲染）
	if got.Content == original {
		t.Fatalf("返回的内容应当是渲染过的，实际 %q", got.Content)
	}
	if got.Thumb == "" {
		t.Fatal("返回的条目应当算出 Thumb")
	}

	// 第二次：从另一个入口读同一个栏目 → 必须拿到原始值
	again := cachedCategory(t, site, 1)
	if again.Content != original {
		t.Fatalf("共享缓存里的正文被污染了：期望 %q，实际 %q", original, again.Content)
	}
	if again.Thumb != "" {
		t.Fatalf("共享缓存里的 Thumb 被污染了：%q", again.Thumb)
	}
	if again.Logo != "logo.png" {
		t.Fatalf("共享缓存里的 Logo 被污染了：%q", again.Logo)
	}
	if len(again.Images) != 1 || again.Images[0] != "a.png" {
		t.Fatalf("共享缓存里的 Images 被污染了：%v", again.Images)
	}
}

// TestApiGetCategoriesDoesNotPolluteSharedCache ApiGetCategories 不得改写共享缓存。
//
// 反向对照：把 ApiGetCategories 里的「item := CloneCategory(categoryList[i])」
// 改回就地改（categoryList[i].GetThumb(...) 等）→ GetThumb 会把共享缓存里的
// Images / Logo 加前缀，本用例立刻变红。
func TestApiGetCategoriesDoesNotPolluteSharedCache(t *testing.T) {
	site, _ := newListSite(t)
	category := &model.Category{
		Id:     2,
		Title:  "栏目",
		Status: config.ContentStatusOK,
		Type:   config.CategoryTypeArchive,
		Logo:   "logo.png",
		Images: pq.StringArray{"a.png"},
	}
	seedCategories(t, site, category)

	list, _ := site.ApiGetCategories(&request.ApiCategoryListRequest{})
	if len(list) != 1 {
		t.Fatalf("应当返回 1 个栏目，实际 %d", len(list))
	}
	// 返回的条目必须照样算出了 Thumb / Link
	if list[0].Thumb == "" {
		t.Fatal("返回的条目应当算出 Thumb")
	}
	if list[0].Link == "" {
		t.Fatal("返回的条目应当算出 Link")
	}

	again := cachedCategory(t, site, 2)
	if again.Thumb != "" {
		t.Fatalf("共享缓存里的 Thumb 被污染了：%q", again.Thumb)
	}
	if again.Logo != "logo.png" {
		t.Fatalf("共享缓存里的 Logo 被污染了：%q", again.Logo)
	}
	if len(again.Images) != 1 || again.Images[0] != "a.png" {
		t.Fatalf("共享缓存里的 Images 被污染了：%v", again.Images)
	}
}

// TestResolvePagesDoesNotPolluteSharedCache resolvePages 不得改写共享缓存。
//
// 反向对照：把 resolvePages 里的「item := provider.CloneCategory(pageList[i])」
// 改回就地改 → Thumb / Images 被写回缓存，本用例立刻变红。
func TestResolvePagesDoesNotPolluteSharedCache(t *testing.T) {
	site, _ := newListSite(t)
	category := &model.Category{
		Id:     7,
		Title:  "单页",
		Status: config.ContentStatusOK,
		Type:   config.CategoryTypePage,
		Logo:   "logo.png",
		Images: pq.StringArray{"a.png"},
	}
	seedCategories(t, site, category)

	result, err := resolvePages(graphql.ResolveParams{
		Args: map[string]interface{}{},
		Info: graphql.ResolveInfo{
			RootValue: map[string]interface{}{"site": site},
		},
	})
	if err != nil {
		t.Fatalf("resolvePages 失败：%v", err)
	}
	list, ok := result.([]*model.Category)
	if !ok || len(list) != 1 {
		t.Fatalf("resolvePages 应当返回 1 个页面，实际 %#v", result)
	}
	// 返回的条目必须照样算出了 Link / Thumb
	if list[0].Link == "" {
		t.Fatal("返回的页面应当算出 Link")
	}
	if list[0].Thumb == "" {
		t.Fatal("返回的页面应当算出 Thumb")
	}

	again := cachedCategory(t, site, 7)
	if again.Thumb != "" {
		t.Fatalf("共享缓存里的 Thumb 被污染了：%q", again.Thumb)
	}
	if again.Logo != "logo.png" {
		t.Fatalf("共享缓存里的 Logo 被污染了：%q", again.Logo)
	}
	if len(again.Images) != 1 || again.Images[0] != "a.png" {
		t.Fatalf("共享缓存里的 Images 被污染了：%v", again.Images)
	}
}

// TestCloneCategoryCopiesImages CloneCategory 必须连 Images 切片一起复制。
//
// model.Category.GetThumb 会就地改 Images[i]（拼 storageUrl 前缀），
// 只做结构体浅拷贝的话底层数组还是共享的。
func TestCloneCategoryCopiesImages(t *testing.T) {
	category := &model.Category{
		Id:     1,
		Images: pq.StringArray{"a.png", "b.png"},
	}
	clone := provider.CloneCategory(category)
	if clone == category {
		t.Fatal("CloneCategory 必须返回新的指针")
	}
	clone.Images[0] = "changed.png"
	if category.Images[0] != "a.png" {
		t.Fatalf("CloneCategory 必须复制 Images 切片，实际原对象的 Images 被改了：%v", category.Images)
	}
}
