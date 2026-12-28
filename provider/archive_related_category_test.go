package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

type archiveRelatedEnv struct {
	w           *Website
	articleCat  *model.Category
	productCat  *model.Category
	offCat      *model.Category
	articleOnly *model.Category
}

func newArchiveRelatedEnv(t *testing.T) *archiveRelatedEnv {
	t.Helper()
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(
		&model.Archive{}, &model.ArchiveDraft{}, &model.ArchiveData{}, &model.ArchiveCategory{},
		&model.ArchiveFlag{}, &model.ArchiveProduct{}, &model.Category{}, &model.Module{}, &model.Tag{},
	); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	w := &Website{
		Id:               1,
		DB:               db,
		Cache:            library.InitTransientCache(),
		System:           &config.SystemConfig{SiteName: "test", BaseUrl: "https://shop.test"},
		Content:          &config.ContentConfig{},
		PluginRewrite:    &config.PluginRewriteConfig{},
		MultiLanguage:    &config.PluginMultiLangConfig{},
		PluginStorage:    &config.PluginStorageConfig{},
		PluginTitleImage: &config.PluginTitleImageConfig{},
		PluginHtmlCache:  &config.PluginHtmlCache{},
		PluginAnchor:     &config.PluginAnchorConfig{},
		PluginFulltext:   &config.PluginFulltextConfig{},
		PluginSitemap:    &config.PluginSitemapConfig{},
		PluginUser:       &config.PluginUserConfig{},
	}
	articleMod := &model.Module{Name: "article", Kind: model.ModuleKindArticle, Status: 1}
	productMod := &model.Module{Name: "product", Kind: model.ModuleKindProduct, Status: 1}
	if err := db.Create(articleMod).Error; err != nil {
		t.Fatalf("create article module: %v", err)
	}
	if err := db.Create(productMod).Error; err != nil {
		t.Fatalf("create product module: %v", err)
	}
	now := time.Now().UnixNano()
	mkCat := func(title string, moduleId uint, status uint) *model.Category {
		cat := &model.Category{
			Title: title, ModuleId: moduleId, Type: config.CategoryTypeArchive,
			Status: status, UrlToken: fmt.Sprintf("cat-%d", now),
		}
		now++
		if err := db.Create(cat).Error; err != nil {
			t.Fatalf("create category: %v", err)
		}
		return cat
	}
	return &archiveRelatedEnv{
		w:           w,
		articleCat:  mkCat("Article Cat", articleMod.Id, config.ContentStatusOK),
		productCat:  mkCat("Product Cat", productMod.Id, config.ContentStatusOK),
		offCat:      mkCat("Off Product Cat", productMod.Id, 0),
		articleOnly: mkCat("Wrong Module", articleMod.Id, config.ContentStatusOK),
	}
}

func archiveRelatedDBValue(t *testing.T, w *Website, table string, id int64) uint {
	t.Helper()
	var v uint
	if err := w.DB.Table(table).Select("related_category_id").Where("id = ?", id).Scan(&v).Error; err != nil {
		t.Fatalf("read %s.related_category_id: %v", table, err)
	}
	return v
}

func TestSaveArchiveRelatedCategoryRoundTrip(t *testing.T) {
	e := newArchiveRelatedEnv(t)
	w := e.w
	title := fmt.Sprintf("related-%d", time.Now().UnixNano())
	productId := e.productCat.Id

	created, err := w.SaveArchive(&request.Archive{
		Title:             title,
		CategoryId:        e.articleCat.Id,
		CategoryIds:       library.Ptr([]uint{e.articleCat.Id}),
		Content:           "body",
		RelatedCategoryId: library.Ptr(productId),
		Draft:             true,
	})
	if err != nil {
		t.Fatalf("save draft failed: %v", err)
	}
	if created.RelatedCategoryId != productId {
		t.Fatalf("returned related=%d want %d", created.RelatedCategoryId, productId)
	}
	if got := archiveRelatedDBValue(t, w, "archive_drafts", created.Id); got != productId {
		t.Fatalf("draft row related=%d want %d", got, productId)
	}

	// 发布（不传 related 指针 = 保持原值）
	published, err := w.SaveArchive(&request.Archive{Id: created.Id, Draft: false})
	if err != nil {
		t.Fatalf("publish failed: %v", err)
	}
	if published.RelatedCategoryId != productId {
		t.Fatalf("published related=%d want %d", published.RelatedCategoryId, productId)
	}
	if got := archiveRelatedDBValue(t, w, "archives", created.Id); got != productId {
		t.Fatalf("archive row related=%d want %d", got, productId)
	}

	// 撤回（保存为草稿）后仍在
	if _, err := w.SaveArchive(&request.Archive{Id: created.Id, Draft: true}); err != nil {
		t.Fatalf("withdraw failed: %v", err)
	}
	if got := archiveRelatedDBValue(t, w, "archive_drafts", created.Id); got != productId {
		t.Fatalf("withdrawn draft related=%d want %d", got, productId)
	}

	// 显式 0 清空
	if _, err := w.SaveArchive(&request.Archive{Id: created.Id, RelatedCategoryId: library.Ptr(uint(0)), Draft: true}); err != nil {
		t.Fatalf("clear related failed: %v", err)
	}
	if got := archiveRelatedDBValue(t, w, "archive_drafts", created.Id); got != 0 {
		t.Fatalf("cleared related=%d want 0", got)
	}
}

func TestSaveArchiveRelatedCategoryRejectsInvalid(t *testing.T) {
	e := newArchiveRelatedEnv(t)
	w := e.w
	title := fmt.Sprintf("related-invalid-%d", time.Now().UnixNano())
	created, err := w.SaveArchive(&request.Archive{
		Title:             title,
		CategoryId:        e.articleCat.Id,
		CategoryIds:       library.Ptr([]uint{e.articleCat.Id}),
		Content:           "body",
		RelatedCategoryId: library.Ptr(e.productCat.Id),
		Draft:             true,
	})
	if err != nil {
		t.Fatalf("save draft failed: %v", err)
	}
	badIds := []uint{0, 999999, e.articleOnly.Id, e.offCat.Id}
	for _, bad := range badIds {
		if bad == 0 {
			continue // 0 是合法清空
		}
		if _, err := w.SaveArchive(&request.Archive{Id: created.Id, RelatedCategoryId: library.Ptr(bad), Draft: true}); err == nil {
			t.Fatalf("related category %d should be rejected", bad)
		}
		if got := archiveRelatedDBValue(t, w, "archive_drafts", created.Id); got != e.productCat.Id {
			t.Fatalf("rejected update changed value to %d", got)
		}
	}
}

func TestArchiveRelatedCategoryJSONField(t *testing.T) {
	raw, err := json.Marshal(model.Archive{RelatedCategoryId: 42})
	if err != nil {
		t.Fatalf("marshal archive: %v", err)
	}
	if !strings.Contains(string(raw), `"related_category_id":42`) {
		t.Fatalf("archive JSON missing related_category_id: %s", raw)
	}
}
