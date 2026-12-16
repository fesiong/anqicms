package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 站群修复回归测试（对应代码审查发现的 2 个 P2 + 若干 P3）。

// TestBatchDeleteDoesNotResurrectDeletedPlaceLlms 锁定：批量删除同组兄弟分站后，
// 已删分站的 llms.txt 不得被"刷新兄弟站"的收尾步骤重新写回磁盘。
func TestBatchDeleteDoesNotResurrectDeletedPlaceLlms(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	w := env.w
	oldPublic := w.PublicPath
	w.PublicPath = t.TempDir() + string(filepath.Separator)
	t.Cleanup(func() { w.PublicPath = oldPublic })
	oldPlaceCfg := w.PluginPlace
	w.PluginPlace = &config.PluginPlaceConfig{
		Open:        true,
		UrlType:     config.PlaceUrlTypeDirectory,
		SubsiteLLMs: true,
	}
	t.Cleanup(func() { w.PluginPlace = oldPlaceCfg })

	sibling := &model.Place{
		Title:       "湖里区广告投放",
		UrlToken:    "huli-llms-batch",
		BizId:       env.biz.Id,
		RegionId:    350206,
		Level:       3,
		ParentId:    env.place.ParentId,
		Status:      config.ContentStatusOK,
		PublishedAt: time.Now().Unix(),
	}
	if err := w.DB.Create(sibling).Error; err != nil {
		t.Fatalf("创建兄弟站失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", sibling.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	// 先把两份 llms.txt 都落盘，证明"删除前确实存在"。
	w.RefreshPlaceLlms(env.place)
	siblingPath := w.PlaceLlmsPath(sibling)
	if _, err := os.Stat(siblingPath); err != nil {
		t.Fatalf("删除前兄弟站 llms.txt 应已存在：%v", err)
	}

	deleted, err := w.BatchDeletePlaces(&request.PlaceBatchDeleteRequest{
		Regions: []uint{env.place.RegionId, sibling.RegionId},
		BizIds:  []uint{env.biz.Id},
		Confirm: true,
	})
	if err != nil {
		t.Fatalf("批量删除失败：%v", err)
	}
	if deleted.Deleted != 2 {
		t.Fatalf("应删除 2 个分站，实际 %d 个", deleted.Deleted)
	}
	for _, p := range []*model.Place{env.place, sibling} {
		path := w.PlaceLlmsPath(p)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("已删分站（id=%d）的 llms.txt 仍被写回：%s（stat err=%v）", p.Id, path, err)
		}
	}
}

// TestRefreshPlaceLlmsSkipsDeletedTarget 锁定 RefreshPlaceLlms 自身的存在性兜底：
// 传入已删除分站的旧对象时必须清掉文件，而不是按旧字段判"仍已发布"重新生成。
func TestRefreshPlaceLlmsSkipsDeletedTarget(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	w := env.w
	oldPublic := w.PublicPath
	w.PublicPath = t.TempDir() + string(filepath.Separator)
	t.Cleanup(func() { w.PublicPath = oldPublic })
	oldPlaceCfg := w.PluginPlace
	w.PluginPlace = &config.PluginPlaceConfig{
		Open:        true,
		UrlType:     config.PlaceUrlTypeDirectory,
		SubsiteLLMs: true,
	}
	t.Cleanup(func() { w.PluginPlace = oldPlaceCfg })

	w.RefreshPlaceLlms(env.place)
	path := w.PlaceLlmsPath(env.place)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("清理前 llms.txt 应存在：%v", err)
	}
	if err := w.DB.Unscoped().Where("`id` = ?", env.place.Id).Delete(&model.Place{}).Error; err != nil {
		t.Fatalf("删除分站失败：%v", err)
	}
	w.DeleteCachePlaces()
	// 仍传删除前的旧对象：模拟批量删除收尾时把旧快照当目标传入。
	w.RefreshPlaceLlms(env.place)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("已删除分站的 llms.txt 被 RefreshPlaceLlms 重新生成：%s（stat err=%v）", path, err)
	}
}

// TestPatchPlaceBizRecomputesParentAndBumpsVersion 锁定：PATCH 只改 biz_id（未传 region_id）时，
// 区县分站的 ParentId 按新业务线重算，且 ContentVersion 推进。
func TestPatchPlaceBizRecomputesParentAndBumpsVersion(t *testing.T) {
	w := newPlaceRegionTestSite(t)
	cityRegion, districtRegion := pickEnabledCityAndDistrict(t, w)
	mkBiz := func(tag string) *model.GeoBusiness {
		code := "fixbiz" + tag + time.Now().Format("150405")
		if len(code) > 30 {
			code = code[:30]
		}
		name := "修复测试业务线-" + tag
		biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
			Name:       &name,
			PinyinCode: &code,
			Keyword:    libraryPtr("修复测试"),
		})
		if err != nil {
			t.Skipf("创建测试业务线失败（跳过）：%v", err)
		}
		t.Cleanup(func() {
			_ = w.DB.Where("`id` = ?", biz.Id).Delete(&model.GeoBusiness{}).Error
		})
		return biz
	}
	bizA, bizB := mkBiz("a"), mkBiz("b")

	cityTokenA := "fix-city-a-" + time.Now().Format("150405")
	cityTitleA := "修复测试市站A"
	cityA, err := w.SavePlace(&request.PlaceRequest{
		Title: &cityTitleA, UrlToken: &cityTokenA, BizId: &bizA.Id, RegionId: &cityRegion.Id,
		SuppressPush: true, SuppressSitemap: true, SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("新建市级分站 A 失败：%v", err)
	}
	cleanupPlaceByTest(t, w, cityA)

	cityTokenB := "fix-city-b-" + time.Now().Format("150405")
	cityTitleB := "修复测试市站B"
	cityB, err := w.SavePlace(&request.PlaceRequest{
		Title: &cityTitleB, UrlToken: &cityTokenB, BizId: &bizB.Id, RegionId: &cityRegion.Id,
		SuppressPush: true, SuppressSitemap: true, SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("新建市级分站 B 失败：%v", err)
	}
	cleanupPlaceByTest(t, w, cityB)

	districtTitle := "修复测试区县站"
	districtToken := "fix-district-" + time.Now().Format("150405")
	district, err := w.SavePlace(&request.PlaceRequest{
		Title: &districtTitle, UrlToken: &districtToken, BizId: &bizA.Id, RegionId: &districtRegion.Id,
		SuppressPush: true, SuppressSitemap: true, SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("新建区县分站失败：%v", err)
	}
	cleanupPlaceByTest(t, w, district)
	if district.ParentId != cityA.Id {
		t.Fatalf("前置条件不满足：区县分站应挂在业务线 A 的市级站 %d 下，实际 %d", cityA.Id, district.ParentId)
	}
	beforeVersion := district.ContentVersion

	patched, err := w.SavePlace(&request.PlaceRequest{
		Id:               district.Id,
		BizId:            &bizB.Id,
		Partial:          true,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("PATCH biz_id 失败：%v", err)
	}
	if patched.BizId != bizB.Id {
		t.Errorf("BizId 未更新：期望 %d，实际 %d", bizB.Id, patched.BizId)
	}
	if patched.ParentId != cityB.Id {
		t.Errorf("改业务线后 ParentId 应重算为新业务线市级站 %d，实际 %d", cityB.Id, patched.ParentId)
	}
	if patched.Level != 2 {
		t.Errorf("区县分站层级应保持 2，实际 %d", patched.Level)
	}
	if patched.ContentVersion != beforeVersion+1 {
		t.Errorf("改业务线应推进 ContentVersion：前 %d，后 %d", beforeVersion, patched.ContentVersion)
	}
	var stored model.Place
	if err := w.DB.Where("`id` = ?", district.Id).First(&stored).Error; err != nil {
		t.Fatalf("读取分站失败：%v", err)
	}
	if stored.ParentId != cityB.Id {
		t.Errorf("库里的 parent_id 应为 %d，实际 %d", cityB.Id, stored.ParentId)
	}
}

// TestSaveGeoBusinessCreateExplicitDisabledKept 锁定：新建业务线显式传 status=0（停用）必须落库，
// 只有未传 status 时才默认启用。
func TestSaveGeoBusinessCreateExplicitDisabledKept(t *testing.T) {
	w := newZeroValueTestSite(t)
	code := "fixst" + time.Now().Format("150405")
	name := "停用新建测试业务线"
	zero := uint(0)
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       &name,
		PinyinCode: &code,
		Status:     &zero,
	})
	if err != nil {
		t.Skipf("创建测试业务线失败（跳过）：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", biz.Id).Delete(&model.GeoBusiness{}).Error
	})
	if biz.Status != 0 {
		t.Errorf("新建时显式传 status=0 应保留为停用，实际 %d", biz.Status)
	}
	var stored model.GeoBusiness
	if err := w.DB.Where("`id` = ?", biz.Id).First(&stored).Error; err != nil {
		t.Fatalf("读取业务线失败：%v", err)
	}
	if stored.Status != 0 {
		t.Errorf("库里的 status 应为 0，实际 %d", stored.Status)
	}

	defaultCode := "fixdf" + time.Now().Format("150405")
	defaultName := "默认启用测试业务线"
	def, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       &defaultName,
		PinyinCode: &defaultCode,
	})
	if err != nil {
		t.Fatalf("创建默认业务线失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", def.Id).Delete(&model.GeoBusiness{}).Error
	})
	if def.Status != 1 {
		t.Errorf("未传 status 时新建默认应为启用，实际 %d", def.Status)
	}
}

// TestSavePlaceThemeChangeBumpsVersion 锁定：改模板档位（theme/template）也会改变页面渲染结果，
// 必须推进 ContentVersion（让 ETag 与 HTML 缓存失效）。
func TestSavePlaceThemeChangeBumpsVersion(t *testing.T) {
	w := newPlaceRegionTestSite(t)
	suffix := time.Now().Format("150405")
	title := "主题档位测试站"
	token := "theme-up-" + suffix
	themeA := "theme-a"
	created, err := w.SavePlace(&request.PlaceRequest{
		Title:            &title,
		UrlToken:         &token,
		Theme:            &themeA,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("新建分站失败：%v", err)
	}
	cleanupPlaceByTest(t, w, created)

	themeB := "theme-b"
	changed, err := w.SavePlace(&request.PlaceRequest{
		Id:               created.Id,
		Theme:            &themeB,
		Partial:          true,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("改模板档位失败：%v", err)
	}
	if changed.Theme != themeB {
		t.Errorf("Theme 未更新：期望 %q，实际 %q", themeB, changed.Theme)
	}
	if changed.ContentVersion != created.ContentVersion+1 {
		t.Errorf("改模板档位应推进 ContentVersion：前 %d，后 %d", created.ContentVersion, changed.ContentVersion)
	}
	// 档位未变时不重复推进。
	same, err := w.SavePlace(&request.PlaceRequest{
		Id:               created.Id,
		Theme:            &themeB,
		Partial:          true,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("重复保存模板档位失败：%v", err)
	}
	if same.ContentVersion != changed.ContentVersion {
		t.Errorf("模板档位未变不应重复推进 ContentVersion：期望 %d，实际 %d",
			changed.ContentVersion, same.ContentVersion)
	}
}

// TestRemovePlaceSitemapShardsAcrossTypes 锁定：切换 sitemap 类型（xml ↔ txt）后，
// 旧类型的 sitemap-place-N.<旧类型> 分片也会被清理。
func TestRemovePlaceSitemapShardsAcrossTypes(t *testing.T) {
	w := newZeroValueTestSite(t)
	dir := t.TempDir() + string(filepath.Separator)
	oldPublic := w.PublicPath
	w.PublicPath = dir
	oldPluginSitemap := w.PluginSitemap
	w.PluginSitemap = &config.PluginSitemapConfig{Type: "txt"}
	t.Cleanup(func() {
		w.PublicPath = oldPublic
		w.PluginSitemap = oldPluginSitemap
	})
	names := []string{"sitemap-place-1.xml", "sitemap-place-2.txt", "sitemap-place-3.txt"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatalf("写测试分片失败：%v", err)
		}
	}
	if err := w.removePlaceSitemapShards(0); err != nil {
		t.Fatalf("清理分片失败：%v", err)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("切换类型后旧分片 %s 应被清理（stat err=%v）", name, err)
		}
	}
}

// TestBatchGenerateSyncsMultiLanguageSubSites（护栏）：批量建站成功后必须调用子站同步，
// 且同步函数遍历 MultiLanguage.SubSites 并在子站走 SavePlace。
func TestBatchGenerateSyncsMultiLanguageSubSites(t *testing.T) {
	srcBytes, err := os.ReadFile("placeBatch.go")
	if err != nil {
		t.Fatalf("读取 placeBatch.go 失败：%v", err)
	}
	src := string(srcBytes)
	for _, anchor := range []string{
		"w.createBatchPlaceInSubSites(place, item, theme, publish)",
		"func (w *Website) createBatchPlaceInSubSites(",
		"for _, sub := range w.MultiLanguage.SubSites",
		"subSite.SavePlace(subReq)",
	} {
		if !strings.Contains(src, anchor) {
			t.Errorf("批量建站多语言同步缺少必要接线：%q", anchor)
		}
	}
}

// TestRegionIndexCacheWorksWithFileCache 锁定：区域索引缓存在 FileCache（JSON）下仍能命中，
// 不会因缓存载荷丢失未导出字段而每次回源全表扫描。
func TestRegionIndexCacheWorksWithFileCache(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入区域种子失败：%v", err)
	}
	oldCache := w.Cache
	w.Cache = library.InitFileCache(filepath.Join(t.TempDir(), string(filepath.Separator)))
	t.Cleanup(func() { w.Cache = oldCache })
	w.DeleteCacheRegions()

	index := w.regionIndex()
	if index == nil || len(index.byId) == 0 {
		t.Fatal("区域索引为空")
	}
	var cachedRows []*model.GeoRegion
	if err := w.Cache.Get(geoRegionCacheKey, &cachedRows); err != nil {
		t.Fatalf("读取区域缓存失败：%v", err)
	}
	if len(cachedRows) == 0 {
		t.Fatal("区域缓存经 FileCache JSON 往返后为空（未导出字段丢失）")
	}
	second := w.regionIndex()
	if second == nil || len(second.byId) != len(index.byId) {
		t.Fatalf("FileCache 命中后的索引大小不一致：%d vs %d", len(second.byId), len(index.byId))
	}
}
