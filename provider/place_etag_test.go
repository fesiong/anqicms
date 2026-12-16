package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// B11 护栏：分站 ETag（R-623）、缓存元数据（R-626）与版本推进（R-625）。

func sha256Prefix8(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

func TestPlaceETagFormatAndRules(t *testing.T) {
	place := &model.Place{Id: 12, ContentVersion: 5, Level: 1, BizId: 3}
	want := fmt.Sprintf(`W/"12-5-%s"`, sha256Prefix8("/siming/article/1"))
	if got := PlaceETagFor(place, "/siming/article/1"); got != want {
		t.Fatalf("PlaceETagFor = %q, want %q", got, want)
	}
	// 同一 place + 同一 path 稳定
	if got := PlaceETagFor(place, "/siming/article/1"); got != want {
		t.Errorf("同一输入 ETag 不稳定：%q vs %q", got, want)
	}
	// 路径不同（查询串不同）→ 哈希不同
	if got := PlaceETagFor(place, "/siming/article/1?page=2"); got == want {
		t.Errorf("不同 query 的 ETag 不应相同：%q", got)
	}
	// 版本不同 → ETag 变化
	place.ContentVersion = 6
	if got := PlaceETagFor(place, "/siming/article/1"); got == want {
		t.Errorf("ContentVersion 变化后 ETag 未变：%q", got)
	}

	// 两种批量分站形态都输出 ETag
	for _, p := range []*model.Place{
		{Id: 1, ContentVersion: 1, Level: 1, BizId: 0},
		{Id: 2, ContentVersion: 1, Level: 0, BizId: 9},
	} {
		if PlaceETagFor(p, "/x") == "" {
			t.Errorf("批量分站 %+v 不应为空 ETag", p)
		}
	}

	// R-901：手工分站（Level=0 && BizId=0）不输出 ETag；nil 安全
	if got := PlaceETagFor(&model.Place{Id: 3, ContentVersion: 9}, "/x"); got != "" {
		t.Errorf("手工分站不应输出 ETag，实际 %q", got)
	}
	if got := PlaceETagFor(nil, "/x"); got != "" {
		t.Errorf("nil place 应返回空 ETag，实际 %q", got)
	}

	// R-625：content_version 为 0 时兜底取 UpdatedTime
	zero := &model.Place{Id: 4, Level: 1, BizId: 1, ContentVersion: 0, UpdatedTime: 1700000000}
	wantZero := fmt.Sprintf(`W/"4-1700000000-%s"`, sha256Prefix8("/siming"))
	if got := PlaceETagFor(zero, "/siming"); got != wantZero {
		t.Errorf("0 版本兜底 ETag = %q, want %q", got, wantZero)
	}
}

func TestPlaceCacheMetaSidecarAndStaleness(t *testing.T) {
	w := newZeroValueTestSite(t)
	oldCache := w.CachePath
	oldHtml := w.PluginHtmlCache
	oldPlace := w.PluginPlace
	oldHost := w.Host
	w.CachePath = t.TempDir() + string(filepath.Separator)
	w.Host = "example.com"
	w.PluginHtmlCache = &config.PluginHtmlCache{Open: true, ListCache: 3600, DetailCache: 3600}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: config.PlaceUrlTypeDirectory}
	t.Cleanup(func() {
		w.CachePath = oldCache
		w.Host = oldHost
		w.PluginHtmlCache = oldHtml
		w.PluginPlace = oldPlace
	})

	suffix := time.Now().UnixNano()
	place := &model.Place{
		Title:          fmt.Sprintf("ETag缓存测试-%d", suffix),
		UrlToken:       fmt.Sprintf("etag-meta-%d", suffix),
		Level:          1,
		BizId:          1,
		Status:         config.ContentStatusOK,
		PublishedAt:    time.Now().Unix(),
		ContentVersion: 2,
	}
	if err := w.DB.Create(place).Error; err != nil {
		t.Skipf("测试库无 places 表，跳过：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", place.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	reqPath := "/" + place.UrlToken
	if err := w.CachePlaceHtmlData(reqPath, "", false, []byte("<html>v1</html>"), "example.com", place); err != nil {
		t.Fatalf("写分站缓存失败：%v", err)
	}
	cacheFile := w.CachePath + "pc/" + place.UrlToken + "/index.html"
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("缓存文件未落盘：%v", err)
	}
	metaData, err := os.ReadFile(cacheFile + ".etag")
	if err != nil {
		t.Fatalf("元数据文件未落盘：%v", err)
	}
	var meta struct {
		PlaceId        uint  `json:"place_id"`
		ContentVersion int64 `json:"content_version"`
	}
	if err := json.Unmarshal(metaData, &meta); err != nil {
		t.Fatalf("元数据不是合法 JSON：%v", err)
	}
	if meta.PlaceId != place.Id || meta.ContentVersion != 2 {
		t.Fatalf("元数据内容 = %+v, want place_id=%d content_version=2", meta, place.Id)
	}
	if !w.placeCacheMetaValid(cacheFile) {
		t.Fatal("版本一致时元数据应视为有效")
	}

	// 走真实 LoadCachedHtml：元数据新鲜时命中缓存。
	app := iris.New()
	app.Get("/"+place.UrlToken, func(ctx iris.Context) {
		if data, ok := w.LoadCachedHtml(ctx); ok {
			_, _ = ctx.Write(data)
			return
		}
		ctx.StatusCode(http.StatusNotFound)
	})
	if err := app.Build(); err != nil {
		t.Fatalf("Build 失败：%v", err)
	}
	fetch := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+place.UrlToken, nil))
		return rec
	}
	if rec := fetch(); rec.Code != http.StatusOK || rec.Body.String() != "<html>v1</html>" {
		t.Fatalf("元数据新鲜时应命中缓存：code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 模拟版本已推进但缓存未被清理（只改库 + 清内存缓存）：
	// 元数据必须判定过期，LoadCachedHtml 回退为未命中并丢弃旧缓存。
	if err := w.DB.Model(&model.Place{}).Where("`id` = ?", place.Id).
		UpdateColumn("content_version", 3).Error; err != nil {
		t.Fatalf("更新测试版本失败：%v", err)
	}
	w.DeleteCachePlaces()
	if w.placeCacheMetaValid(cacheFile) {
		t.Fatal("分站版本前进后旧元数据仍被判有效：缓存会吐旧正文")
	}
	if rec := fetch(); rec.Code == http.StatusOK {
		t.Fatalf("元数据过期时 LoadCachedHtml 仍命中了旧缓存：%q", rec.Body.String())
	}

	// 重新写一份当前版本的缓存，再通过唯一写入口推进版本：
	// DB 加 1，同时清理缓存文件与元数据。
	place.ContentVersion = 3
	if err := w.CachePlaceHtmlData(reqPath, "", false, []byte("<html>v3</html>"), "example.com", place); err != nil {
		t.Fatalf("重写分站缓存失败：%v", err)
	}
	if err := w.BumpPlaceContentVersion(place.Id); err != nil {
		t.Fatalf("BumpPlaceContentVersion 失败：%v", err)
	}
	if _, err := os.Stat(cacheFile); !os.IsNotExist(err) {
		t.Errorf("版本推进后旧缓存文件仍存在：%v", err)
	}
	if _, err := os.Stat(cacheFile + ".etag"); !os.IsNotExist(err) {
		t.Errorf("版本推进后旧元数据仍存在：%v", err)
	}
	var reloaded model.Place
	if err := w.DB.Where("`id` = ?", place.Id).Take(&reloaded).Error; err != nil {
		t.Fatalf("重查分站失败：%v", err)
	}
	if reloaded.ContentVersion != 4 {
		t.Errorf("Bump 后 content_version = %d, want 4", reloaded.ContentVersion)
	}
}

func TestSavePlaceBumpsVersionOnlyOnContentChange(t *testing.T) {
	w := newZeroValueTestSite(t)
	oldCache := w.CachePath
	oldHtml := w.PluginHtmlCache
	oldPlace := w.PluginPlace
	w.CachePath = t.TempDir() + string(filepath.Separator)
	w.PluginHtmlCache = &config.PluginHtmlCache{Open: false}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: config.PlaceUrlTypeDirectory}
	t.Cleanup(func() {
		w.CachePath = oldCache
		w.PluginHtmlCache = oldHtml
		w.PluginPlace = oldPlace
	})

	suffix := time.Now().UnixNano()
	title := fmt.Sprintf("版本推进分站-%d", suffix)
	created, err := w.SavePlace(&request.PlaceRequest{
		Title:   library.Ptr(title),
		Content: library.Ptr("初始正文"),
		Status:  library.Ptr(uint(1)),
	})
	if err != nil {
		t.Skipf("测试库无 places 表或写入失败，跳过：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", created.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	versionOf := func() int64 {
		var p model.Place
		if err := w.DB.Where("`id` = ?", created.Id).Take(&p).Error; err != nil {
			t.Fatalf("重查分站失败：%v", err)
		}
		return p.ContentVersion
	}
	if created.ContentVersion != 0 {
		// 新建分站初值 0（R-625 的 0 值兜底在 ETag 侧处理）
		t.Logf("新建分站初始版本 = %d", created.ContentVersion)
	}
	baseVersion := versionOf()

	// 只改排序：不是 TDK/正文，不推进版本。
	if _, err := w.SavePlace(&request.PlaceRequest{
		Id:      created.Id,
		Sort:    library.Ptr(uint(7)),
		Partial: true,
	}); err != nil {
		t.Fatalf("PATCH 排序失败：%v", err)
	}
	if got := versionOf(); got != baseVersion {
		t.Errorf("只改排序不应推进版本：%d → %d", baseVersion, got)
	}

	// 改 TDK（标题）：推进 +1。
	if _, err := w.SavePlace(&request.PlaceRequest{
		Id:      created.Id,
		Title:   library.Ptr(title + "-新"),
		Partial: true,
	}); err != nil {
		t.Fatalf("PATCH 标题失败：%v", err)
	}
	if got := versionOf(); got != baseVersion+1 {
		t.Errorf("改标题后版本 = %d, want %d", got, baseVersion+1)
	}

	// 改正文：再推进 +1。
	if _, err := w.SavePlace(&request.PlaceRequest{
		Id:      created.Id,
		Content: library.Ptr("更新后的正文"),
		Partial: true,
	}); err != nil {
		t.Fatalf("PATCH 正文失败：%v", err)
	}
	if got := versionOf(); got != baseVersion+2 {
		t.Errorf("改正文后版本 = %d, want %d", got, baseVersion+2)
	}
}

func TestSaveArchiveBumpsBoundPlaceVersion(t *testing.T) {
	w := newZeroValueTestSite(t)
	oldCache := w.CachePath
	oldPlace := w.PluginPlace
	w.CachePath = t.TempDir() + string(filepath.Separator)
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: config.PlaceUrlTypeDirectory}
	t.Cleanup(func() {
		w.CachePath = oldCache
		w.PluginPlace = oldPlace
	})

	var category model.Category
	if err := w.DB.Where("`module_id` > 0").Order("id asc").Take(&category).Error; err != nil {
		// 空测试库没有现成分类：临时建一个关联到可用模型的分类，用完删掉。
		var module model.Module
		if err2 := w.DB.Where("`status` = ?", config.ContentStatusOK).Order("id asc").Take(&module).Error; err2 != nil {
			t.Skipf("测试库没有可用模型，跳过：%v", err2)
		}
		suffixCat := time.Now().UnixNano()
		category = model.Category{
			Title:    fmt.Sprintf("B11文章测试分类-%d", suffixCat),
			UrlToken: fmt.Sprintf("b11-archive-cat-%d", suffixCat),
			ModuleId: module.Id,
			Type:     config.CategoryTypeArchive,
			Status:   config.ContentStatusOK,
		}
		if err2 := w.DB.Create(&category).Error; err2 != nil {
			t.Skipf("创建临时分类失败，跳过：%v", err2)
		}
		t.Cleanup(func() {
			_ = w.DB.Unscoped().Where("`id` = ?", category.Id).Delete(&model.Category{}).Error
			w.DeleteCacheCategories()
		})
		w.DeleteCacheCategories()
	}

	suffix := time.Now().UnixNano()
	place := &model.Place{
		Title:          fmt.Sprintf("文章绑定推进测试-%d", suffix),
		UrlToken:       fmt.Sprintf("etag-archive-%d", suffix),
		Level:          1,
		BizId:          1,
		Status:         config.ContentStatusOK,
		PublishedAt:    time.Now().Unix(),
		ContentVersion: 1,
	}
	if err := w.DB.Create(place).Error; err != nil {
		t.Skipf("测试库无 places 表，跳过：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", place.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	title := fmt.Sprintf("绑定分站文章-%d", suffix)
	archive, err := w.SaveArchive(&request.Archive{
		Title:       title,
		CategoryId:  category.Id,
		CategoryIds: library.Ptr([]uint{category.Id}),
		PlaceId:     library.Ptr(place.Id),
	})
	if err != nil {
		t.Skipf("创建测试文章失败（跳过）：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Delete(&model.ArchiveData{}, archive.Id).Error
		_ = w.DB.Unscoped().Where("`id` = ?", archive.Id).Delete(&model.Archive{}).Error
		_ = w.DB.Unscoped().Where("`id` = ?", archive.Id).Delete(&model.ArchiveDraft{}).Error
		w.RemoveHtmlCache(w.GetUrl("archive", archive, 0))
	})

	versionOf := func() int64 {
		var p model.Place
		if err := w.DB.Where("`id` = ?", place.Id).Take(&p).Error; err != nil {
			t.Fatalf("重查分站失败：%v", err)
		}
		return p.ContentVersion
	}
	before := versionOf()

	// 编辑分站下文章（PATCH 标题）：该分站 content_version 必须推进，
	// 使分站页旧 ETag 失效、返回 200 + 新 ETag。
	if _, err := w.SaveArchive(&request.Archive{
		Id:    archive.Id,
		Title: title + "-改",
	}); err != nil {
		t.Fatalf("PATCH 绑定文章失败：%v", err)
	}
	if after := versionOf(); after != before+1 {
		t.Errorf("编辑分站下文章后分站版本 = %d, want %d", after, before+1)
	}
}

// TestCachePathTraversalRejected 护栏：缓存读写删路径必须落在 CachePath 根目录内。
func TestCachePathTraversalRejected(t *testing.T) {
	w := newZeroValueTestSite(t)
	oldCache := w.CachePath
	oldHtml := w.PluginHtmlCache
	oldPlace := w.PluginPlace
	root := t.TempDir() + string(filepath.Separator)
	w.CachePath = root
	w.PluginHtmlCache = &config.PluginHtmlCache{Open: true, ListCache: 3600, DetailCache: 3600}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: config.PlaceUrlTypeDirectory}
	t.Cleanup(func() {
		w.CachePath = oldCache
		w.PluginHtmlCache = oldHtml
		w.PluginPlace = oldPlace
	})

	if w.cachePathWithinRoot(root+"pc/index.html") != true {
		t.Fatal("缓存根目录内路径应通过包含性校验")
	}
	if w.cachePathWithinRoot(root+"pc/../../escape.html") != false {
		t.Fatal("向上越界的路径应被包含性校验拒绝")
	}
	if w.cachePathWithinRoot("/etc/passwd") != false {
		t.Fatal("根目录外的绝对路径应被包含性校验拒绝")
	}

	outside := filepath.Dir(filepath.Clean(root)) + "/b11-escape-target.html"
	_ = os.Remove(outside)
	_ = os.Remove(outside + ".etag")
	t.Cleanup(func() {
		_ = os.Remove(outside)
		_ = os.Remove(outside + ".etag")
	})

	badPath := "/../../b11-escape-target.html"
	if err := w.CacheHtmlData(badPath, "", false, []byte("escaped"), "example.com"); err == nil {
		t.Fatal("越界路径写缓存应返回错误")
	}
	place := &model.Place{Id: 7, ContentVersion: 1, Level: 1, BizId: 1}
	if err := w.CachePlaceHtmlData(badPath, "", false, []byte("escaped"), "example.com", place); err == nil {
		t.Fatal("越界路径写分站缓存应返回错误")
	}
	if _, err := os.Stat(outside); !os.IsNotExist(err) {
		t.Fatalf("越界缓存文件被写出：%v", err)
	}

	// 根目录外已有文件：元数据校验不得读取、清理不得删除。
	if err := os.WriteFile(outside, []byte("keep"), 0600); err != nil {
		t.Fatalf("准备根目录外文件失败：%v", err)
	}
	if w.placeCacheMetaValid(outside) {
		t.Fatal("根目录外路径的元数据校验应为 false")
	}
	w.dropStalePlaceCache(outside)
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("根目录外文件被清理逻辑删除：%v", err)
	}
}
