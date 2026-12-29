package provider

import (
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

// 这组护栏针对「详情标签的数据源必须带齐自定义字段」。
//
// 分站（place）踩过的坑：缓存查询 Omit("content", "extra") 后，模板里的
// placeDetail 取 Extra/Content 静默变成空值。分类与标签走的是另一条链：
//   - 分类：GetCacheCategories 全列查询（没有 Omit），categoryDetail/pageDetail 直接用；
//   - 标签：tagDetail 每次 GetTagContentById 直查 DB，不经过缓存。
// 本用例把这两条链的数据完整性钉死，避免日后有人照搬分站的「大字段瘦身」
// 给分类缓存加 Omit，categoryDetail / pageDetail 跟着静默失效。

func newDetailFieldGuardSite(t *testing.T) *Website {
	t.Helper()
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(&model.Category{}, &model.Tag{}, &model.TagContent{}); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	return &Website{
		Id:              1,
		DB:              db,
		Cache:           library.InitTransientCache(),
		System:          &config.SystemConfig{SiteName: "detail-guard", BaseUrl: "https://guard.test"},
		Content:         &config.ContentConfig{},
		PluginStorage:   &config.PluginStorageConfig{},
		PluginRewrite:   &config.PluginRewriteConfig{},
		MultiLanguage:   &config.PluginMultiLangConfig{},
		PluginSitemap:   &config.PluginSitemapConfig{},
		PluginHtmlCache: &config.PluginHtmlCache{},
	}
}

func TestCategoryCacheKeepsContentAndExtra(t *testing.T) {
	w := newDetailFieldGuardSite(t)
	now := time.Now().UnixNano()
	cat := &model.Category{
		Title:    "分类缓存护栏",
		UrlToken: fmt.Sprintf("cat-guard-%d", now),
		ModuleId: 1,
		Type:     config.CategoryTypeArchive,
		Status:   config.ContentStatusOK,
		Content:  "分类正文",
		Extra:    model.ExtraData{"cat_hotline": "400-111-2222"},
	}
	if err := w.DB.Create(cat).Error; err != nil {
		t.Fatalf("create category: %v", err)
	}

	// 分类缓存是模板 categoryDetail / pageDetail 的唯一数据源，必须带齐大字段。
	w.DeleteCacheCategories()
	cached := w.GetCategoryFromCache(cat.Id)
	if cached == nil {
		t.Fatal("分类缓存未命中新建分类")
	}
	if cached.Content != "分类正文" {
		t.Errorf("分类缓存丢了 content，实际 %q", cached.Content)
	}
	if got, _ := cached.Extra["cat_hotline"].(string); got != "400-111-2222" {
		t.Errorf("分类缓存丢了 extra，实际 %v", cached.Extra)
	}

	// 后台列表用的 GetCategories 是另一个入口，Omit 掉大字段是刻意的；
	// 如果哪天有人把这两条链合并，这里会提醒重新评估模板侧的影响。
	list, err := w.GetCategories(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("`id` = ?", cat.Id)
	}, 0, config.CategoryShowTypeList)
	if err != nil {
		t.Fatalf("GetCategories: %v", err)
	}
	if len(list) == 0 {
		t.Fatal("GetCategories 未命中新建分类")
	}
	if list[0].Extra != nil {
		t.Errorf("GetCategories（后台列表入口）预期省略 extra，实际 %v", list[0].Extra)
	}
}

func TestTagContentExtraReadable(t *testing.T) {
	w := newDetailFieldGuardSite(t)
	now := time.Now().UnixNano()
	tag := &model.Tag{
		Title:       "标签护栏",
		UrlToken:    fmt.Sprintf("tag-guard-%d", now),
		FirstLetter: "B",
		Status:      config.ContentStatusOK,
	}
	if err := w.DB.Create(tag).Error; err != nil {
		t.Fatalf("create tag: %v", err)
	}
	content := &model.TagContent{
		Id:      tag.Id,
		Content: "标签正文",
		Extra:   model.ExtraData{"tag_note": "标签自定义字段"},
	}
	if err := w.DB.Create(content).Error; err != nil {
		t.Fatalf("create tag content: %v", err)
	}

	gotTag, err := w.GetTagById(tag.Id)
	if err != nil {
		t.Fatalf("GetTagById: %v", err)
	}
	if gotTag == nil || gotTag.Id != tag.Id {
		t.Fatal("GetTagById 未命中新建标签")
	}
	gotContent, err := w.GetTagContentById(tag.Id)
	if err != nil {
		t.Fatalf("GetTagContentById: %v", err)
	}
	if gotContent.Content != "标签正文" {
		t.Errorf("标签正文丢失，实际 %q", gotContent.Content)
	}
	if got, _ := gotContent.Extra["tag_note"].(string); got != "标签自定义字段" {
		t.Errorf("标签自定义字段丢失，实际 %v", gotContent.Extra)
	}
}
