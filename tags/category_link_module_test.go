package tags

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
)

// 回归：保留 ed79c58b 的能力——模板可传 moduleId 指定分类链接生成到哪个模块；
// 同时标签不得把渲染期字段写回共享缓存（缓存对象被所有请求共用）。
//
// 默认模板 case：parentId=item.Id 时筛选会被父分类模块纠正，但链接前缀
// 仍由显式 moduleId 决定；因此默认模板必须传与父分类一致的 moduleId=2，
// 否则产品分类会生成 /news/zuan-chuang（canonical 仍是 /products/...）。
func TestCategoryListModuleIdOverridePreservedAndCacheClean(t *testing.T) {
	_ = pongo2.RegisterTag("categoryList", TagCategoryListParser)

	w := newCategoryLinkTestSite(t, config.RewriteStringMode1, newCategoryLinkTestCats())

	tpl, err := pongo2.FromString(`{% categoryList subCategories with moduleId="1" parentId=3 %}{% for inner in subCategories %}{{ inner.Link }}{% endfor %}{% endcategoryList %}`)
	if err != nil {
		t.Fatalf("解析模板失败：%v", err)
	}
	out, err := tpl.Execute(pongo2.Context{"website": w})
	if err != nil {
		t.Fatalf("执行模板失败：%v", err)
	}
	wantOverride := "http://127.0.0.1:8001/news/zuan-chuang"
	if got := strings.TrimSpace(out); got != wantOverride {
		t.Fatalf("moduleId 指定模块的链接能力未保留：got %q, want %q", got, wantOverride)
	}

	// 共享缓存里的分类对象不能被本次渲染污染。
	cached := w.GetCategoryFromCache(8)
	if cached == nil {
		t.Fatal("分类缓存丢失")
	}
	if cached.ModuleId != 2 {
		t.Fatalf("缓存中的分类 ModuleId 被污染：got %d, want 2", cached.ModuleId)
	}
	if strings.Contains(cached.Link, "/news/") {
		t.Fatalf("缓存中的分类 Link 被污染：%q", cached.Link)
	}

	// 后续不带 moduleId 的请求必须仍得到分类自身模块的链接。
	tpl2, err := pongo2.FromString(`{% categoryList subCategories with parentId=3 %}{% for inner in subCategories %}{{ inner.Link }}{% endfor %}{% endcategoryList %}`)
	if err != nil {
		t.Fatalf("解析模板失败：%v", err)
	}
	out2, err := tpl2.Execute(pongo2.Context{"website": w})
	if err != nil {
		t.Fatalf("执行模板失败：%v", err)
	}
	wantOwn := "http://127.0.0.1:8001/products/zuan-chuang"
	if got := strings.TrimSpace(out2); got != wantOwn {
		t.Fatalf("缓存被污染后影响了后续请求：got %q, want %q", got, wantOwn)
	}
}

// 不传 moduleId（或传分类自身模块）时按分类自身模块生成链接，两种伪静态模式都成立。
func TestCategoryListLinkUsesCategoryOwnModule(t *testing.T) {
	_ = pongo2.RegisterTag("categoryList", TagCategoryListParser)

	cases := []struct {
		name string
		mode int
		want string
	}{
		{name: "命名模式1", mode: config.RewriteStringMode1, want: "http://127.0.0.1:8001/products/zuan-chuang"},
		{name: "数字模式", mode: config.RewriteNumberMode, want: "http://127.0.0.1:8001/products/8"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newCategoryLinkTestSite(t, tc.mode, newCategoryLinkTestCats())
			tpl, err := pongo2.FromString(`{% categoryList subCategories with moduleId="2" parentId=3 %}{% for inner in subCategories %}{{ inner.Link }}{% endfor %}{% endcategoryList %}`)
			if err != nil {
				t.Fatalf("解析模板失败：%v", err)
			}
			out, err := tpl.Execute(pongo2.Context{"website": w})
			if err != nil {
				t.Fatalf("执行模板失败：%v", err)
			}
			if got := strings.TrimSpace(out); got != tc.want {
				t.Fatalf("分类链接错误：got %q, want %q", got, tc.want)
			}
			cached := w.GetCategoryFromCache(8)
			if cached == nil || cached.ModuleId != 2 || strings.Contains(cached.Link, "/news/") {
				t.Fatalf("缓存中的分类被污染：%+v", cached)
			}
		})
	}
}

// categoryDetail 同样保留 moduleId 指定模块的能力，且不写回共享缓存。
func TestCategoryDetailModuleIdOverridePreservedAndCacheClean(t *testing.T) {
	_ = pongo2.RegisterTag("categoryDetail", TagCategoryDetailParser)

	w := newCategoryLinkTestSite(t, config.RewriteStringMode1, newCategoryLinkTestCats())

	tpl, err := pongo2.FromString(`{% categoryDetail with name="Link" id=8 moduleId="1" %}`)
	if err != nil {
		t.Fatalf("解析模板失败：%v", err)
	}
	out, err := tpl.Execute(pongo2.Context{"website": w})
	if err != nil {
		t.Fatalf("执行模板失败：%v", err)
	}
	if got, want := strings.TrimSpace(out), "http://127.0.0.1:8001/news/zuan-chuang"; got != want {
		t.Fatalf("categoryDetail 的 moduleId 指定模块能力未保留：got %q, want %q", got, want)
	}
	cached := w.GetCategoryFromCache(8)
	if cached == nil || cached.ModuleId != 2 || strings.Contains(cached.Link, "/news/") {
		t.Fatalf("categoryDetail 污染了缓存：%+v", cached)
	}

	tpl2, err := pongo2.FromString(`{% categoryDetail with name="Link" id=8 %}`)
	if err != nil {
		t.Fatalf("解析模板失败：%v", err)
	}
	out2, err := tpl2.Execute(pongo2.Context{"website": w})
	if err != nil {
		t.Fatalf("执行模板失败：%v", err)
	}
	if got, want := strings.TrimSpace(out2), "http://127.0.0.1:8001/products/zuan-chuang"; got != want {
		t.Fatalf("categoryDetail 未传 moduleId 时链接错误：got %q, want %q", got, want)
	}
}

func newCategoryLinkTestCats() []*model.Category {
	return []*model.Category{
		{Id: 3, ModuleId: 2, ParentId: 0, Title: "机械设备", UrlToken: "device", Type: config.CategoryTypeArchive, Status: config.ContentStatusOK, HasChildren: true},
		{Id: 8, ModuleId: 2, ParentId: 3, Title: "钻床", UrlToken: "zuan-chuang", Type: config.CategoryTypeArchive, Status: config.ContentStatusOK},
	}
}

func newCategoryLinkTestSite(t *testing.T, mode int, cats []*model.Category) *provider.Website {
	t.Helper()
	w := &provider.Website{
		Id:            987100,
		DB:            &gorm.DB{},
		Cache:         library.InitTransientCache(),
		System:        &config.SystemConfig{BaseUrl: "http://127.0.0.1:8001"},
		Content:       &config.ContentConfig{MaxLimit: 100},
		PluginRewrite: &config.PluginRewriteConfig{Mode: mode},
		PluginStorage: &config.PluginStorageConfig{},
		MultiLanguage: &config.PluginMultiLangConfig{},
	}
	modules := []model.Module{
		{Id: 1, Name: "文章模块", UrlToken: "news", Kind: "article", Status: config.ContentStatusOK},
		{Id: 2, Name: "产品模块", UrlToken: "products", Kind: "product", Status: config.ContentStatusOK},
	}
	if err := w.Cache.Set("modules", modules, 0); err != nil {
		t.Fatalf("写入模块缓存失败：%v", err)
	}
	if err := w.Cache.Set("categories", cats, 0); err != nil {
		t.Fatalf("写入分类缓存失败：%v", err)
	}
	return w
}
