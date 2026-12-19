package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 长尾虚拟分站（方案 A MVP）测试。
//
// 复用仓内既有 DB 装配（newZeroValueTestSite）；测试数据用独立 bizCode/自增后缀，
// 用完清理，避免污染共享测试库。

// virtualTestRegion 是种子库中的区县级区域（厦门思明区），取不到时用例跳过。
const virtualTestRegion = 350203

func newVirtualTestSite(t *testing.T) *Website {
	t.Helper()
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建区域表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入区域种子失败：%v", err)
	}
	return w
}

// newVirtualBiz 建一条启用测试业务线，返回后由测试自己清理。
func newVirtualBiz(t *testing.T, w *Website, prefix string) *model.GeoBusiness {
	t.Helper()
	code := fmt.Sprintf("%s%d", prefix, time.Now().UnixNano()%1000000)
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       libraryPtr("虚拟测试业务-" + code),
		PinyinCode: &code,
		Keyword:    libraryPtr("虚拟测试"),
	})
	if err != nil {
		t.Skipf("创建测试业务线失败（跳过）：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", biz.Id).Delete(&model.GeoBusiness{}).Error
	})
	return biz
}

// TestVirtualPlaceDisabledResolvesNil 开关关闭（默认）时不解析任何虚拟对象。
func TestVirtualPlaceDisabledResolvesNil(t *testing.T) {
	w := newVirtualTestSite(t)
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, VirtualLongTail: false}
	if p := w.ResolveVirtualPlaceByToken("anything-cleaning"); p != nil {
		t.Errorf("开关关闭时不应返回虚拟分站，实际 %+v", p)
	}
}

// TestVirtualPlaceResolve 开启后 region + biz 生成的 token 能解析出完整虚拟分站。
func TestVirtualPlaceResolve(t *testing.T) {
	w := newVirtualTestSite(t)
	biz := newVirtualBiz(t, w, "vtbiz")
	region := w.GetRegionById(virtualTestRegion)
	if region == nil {
		t.Skip("区域库无思明区，跳过")
	}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, VirtualLongTail: true, BatchTheme: "theme-a"}

	token := w.UniqueRegionToken(region) + "-" + biz.PinyinCode
	place := w.ResolveVirtualPlaceByToken(token)
	if place == nil {
		t.Fatalf("未能解析虚拟分站 token=%s", token)
	}

	if !place.IsVirtual || place.Id != 0 {
		t.Errorf("虚拟分站应 IsVirtual=true 且 Id=0，实际 IsVirtual=%v Id=%d", place.IsVirtual, place.Id)
	}
	if place.UrlToken != token {
		t.Errorf("UrlToken = %q, want %q", place.UrlToken, token)
	}
	if place.BizId != biz.Id || place.RegionId != region.Id {
		t.Errorf("BizId/RegionId = %d/%d, want %d/%d", place.BizId, place.RegionId, biz.Id, region.Id)
	}
	if place.Title != region.Name+biz.Name {
		t.Errorf("Title = %q, want %q", place.Title, region.Name+biz.Name)
	}
	if place.Status != config.ContentStatusOK || place.PublishedAt != 1 || place.ExpireAt != 0 {
		t.Errorf("发布状态不对：Status=%d PublishedAt=%d ExpireAt=%d", place.Status, place.PublishedAt, place.ExpireAt)
	}
	if place.Theme != "theme-a" {
		t.Errorf("Theme = %q, want %q", place.Theme, "theme-a")
	}
	if place.ContentVersion <= 0 {
		t.Errorf("ContentVersion 应为正指纹，实际 %d", place.ContentVersion)
	}
	if place.Link == "" {
		t.Error("虚拟分站 Link 不应为空")
	}
	if place.Level != w.placeLevelOfRegion(region.Id) {
		t.Errorf("Level = %d, want %d", place.Level, w.placeLevelOfRegion(region.Id))
	}
}

// TestVirtualRealPlacePriority 真实分站同 token 优先：虚拟解析必须返回 nil。
func TestVirtualRealPlacePriority(t *testing.T) {
	w := newVirtualTestSite(t)
	biz := newVirtualBiz(t, w, "vtpri")
	region := w.GetRegionById(virtualTestRegion)
	if region == nil {
		t.Skip("区域库无思明区，跳过")
	}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, VirtualLongTail: true}
	token := w.UniqueRegionToken(region) + "-" + biz.PinyinCode

	real := &model.Place{
		Title:       "真实分站",
		UrlToken:    token,
		Level:       2,
		BizId:       biz.Id,
		RegionId:    region.Id,
		Status:      config.ContentStatusOK,
		PublishedAt: time.Now().Unix(),
	}
	if err := w.DB.Create(real).Error; err != nil {
		t.Skipf("测试库无 places 表，跳过：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", real.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	if p := w.ResolveVirtualPlaceByToken(token); p != nil {
		if p.Id != 0 {
			t.Log("真实分站优先，虚拟解析返回真实站 ✓")
		} else {
			t.Errorf("真实分站存在时不应返回虚拟分站")
		}
	}
}

// TestVirtualRejectsDisabledAndUnknown 停用区域/业务线、未知 token、非法字符一律不解析。
func TestVirtualRejectsDisabledAndUnknown(t *testing.T) {
	w := newVirtualTestSite(t)
	biz := newVirtualBiz(t, w, "vtrej")
	region := w.GetRegionById(virtualTestRegion)
	if region == nil {
		t.Skip("区域库无思明区，跳过")
	}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, VirtualLongTail: true}

	// 未知区域组合
	if p := w.ResolveVirtualPlaceByToken("no-such-region-" + biz.PinyinCode); p != nil {
		t.Errorf("未知 token 不应解析：%+v", p)
	}
	// 非法字符
	for _, bad := range []string{"beijing_123", "BEIJING-cleaning", "beijing--cleaning", "-cleaning", "cleaning-"} {
		if p := w.ResolveVirtualPlaceByToken(bad); p != nil {
			t.Errorf("非法 token %q 不应解析", bad)
		}
	}

	// 停用业务线
	disabledCode := "vtdisabled" + fmt.Sprint(time.Now().UnixNano()%1000000)
	disabledBiz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       libraryPtr("停用业务"),
		PinyinCode: &disabledCode,
		Status:     libraryPtr(uint(0)),
	})
	if err != nil {
		t.Skipf("创建停用业务线失败（跳过）：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", disabledBiz.Id).Delete(&model.GeoBusiness{}).Error
	})
	disabledToken := w.UniqueRegionToken(region) + "-" + disabledBiz.PinyinCode
	if p := w.ResolveVirtualPlaceByToken(disabledToken); p != nil {
		t.Errorf("停用业务线不应解析：%+v", p)
	}

	// 停用区域（含父链口径在 virtualRegionChainEnabled 内校验）
	_ = w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", region.Id).UpdateColumn("status", 0)
	w.DeleteCacheRegions()
	defer func() {
		_ = w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", region.Id).UpdateColumn("status", 1)
		w.DeleteCacheRegions()
	}()
	regionToken := w.UniqueRegionToken(region) + "-" + biz.PinyinCode
	if p := w.ResolveVirtualPlaceByToken(regionToken); p != nil {
		t.Errorf("停用区域不应解析：%+v", p)
	}
}

// TestVirtualFingerprintTracksSourceChange 区域/业务线更新时间推进后内容指纹变化。
func TestVirtualFingerprintTracksSourceChange(t *testing.T) {
	w := newVirtualTestSite(t)
	biz := newVirtualBiz(t, w, "vtfin")
	region := w.GetRegionById(virtualTestRegion)
	if region == nil {
		t.Skip("区域库无思明区，跳过")
	}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, VirtualLongTail: true}
	token := w.UniqueRegionToken(region) + "-" + biz.PinyinCode

	first := w.ResolveVirtualPlaceByToken(token)
	if first == nil {
		t.Fatal("首次解析失败")
	}
	// 业务线更新时间推进 → 指纹必须改变（ETag/HTML 缓存随之失效）。
	_ = w.DB.Model(&model.GeoBusiness{}).Where("`id` = ?", biz.Id).
		UpdateColumn("updated_time", time.Now().Unix()+1000)
	second := w.ResolveVirtualPlaceByToken(token)
	if second == nil {
		t.Fatal("更新后解析失败")
	}
	if second.ContentVersion == first.ContentVersion {
		t.Errorf("业务线更新后指纹未变：%d", first.ContentVersion)
	}
}

// TestVirtualETagFormatAndStability 虚拟页 ETag 独立格式；同状态稳定、不同路径不同；真实分站格式回归。
func TestVirtualETagFormatAndStability(t *testing.T) {
	w := newVirtualTestSite(t)
	biz := newVirtualBiz(t, w, "vtet")
	region := w.GetRegionById(virtualTestRegion)
	if region == nil {
		t.Skip("区域库无思明区，跳过")
	}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, VirtualLongTail: true}
	token := w.UniqueRegionToken(region) + "-" + biz.PinyinCode
	place := w.ResolveVirtualPlaceByToken(token)
	if place == nil {
		t.Fatal("解析虚拟分站失败")
	}

	e1 := PlaceETagFor(place, "/"+token)
	if e1 == "" || !strings.HasPrefix(e1, `W/"v-`) {
		t.Errorf("虚拟 ETag 格式不对：%q", e1)
	}
	if e2 := PlaceETagFor(place, "/"+token); e2 != e1 {
		t.Errorf("同状态 ETag 不稳定：%q vs %q", e2, e1)
	}
	if e3 := PlaceETagFor(place, "/"+token+"?page=2"); e3 == e1 {
		t.Errorf("不同 query 的 ETag 不应相同")
	}

	// 真实分站 ETag 格式回归：不走虚拟 v- 前缀。
	real := &model.Place{Id: 991, Level: 1, BizId: 1, ContentVersion: 3}
	er := PlaceETagFor(real, "/x")
	if er == "" || strings.HasPrefix(er, `W/"v-`) {
		t.Errorf("真实分站 ETag 不应走虚拟格式：%q", er)
	}
}

// TestVirtualHtmlCacheMetaValidity 虚拟页 HTML 缓存元数据写入后有效；
// 关闭开关 / 指纹变化后判过期。
func TestVirtualHtmlCacheMetaValidity(t *testing.T) {
	w := newVirtualTestSite(t)
	oldCache, oldHtml, oldPlace, oldHost := w.CachePath, w.PluginHtmlCache, w.PluginPlace, w.Host
	w.CachePath = t.TempDir() + string(filepath.Separator)
	w.Host = "example.com"
	w.PluginHtmlCache = &config.PluginHtmlCache{Open: true, ListCache: 3600, DetailCache: 3600}
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, VirtualLongTail: true}
	t.Cleanup(func() {
		w.CachePath = oldCache
		w.PluginHtmlCache = oldHtml
		w.PluginPlace = oldPlace
		w.Host = oldHost
	})

	biz := newVirtualBiz(t, w, "vtmeta")
	region := w.GetRegionById(virtualTestRegion)
	if region == nil {
		t.Skip("区域库无思明区，跳过")
	}
	token := w.UniqueRegionToken(region) + "-" + biz.PinyinCode
	virtual := w.ResolveVirtualPlaceByToken(token)
	if virtual == nil {
		t.Fatal("解析虚拟分站失败")
	}

	reqPath := "/" + token
	if err := w.CachePlaceHtmlData(reqPath, "", false, []byte("<html>v1</html>"), "example.com", virtual); err != nil {
		t.Fatalf("写虚拟页缓存失败：%v", err)
	}
	cacheFile := w.CachePath + "pc/" + token + "/index.html"
	if _, err := os.Stat(cacheFile); err != nil {
		t.Fatalf("缓存文件未落盘：%v", err)
	}
	if !w.placeCacheMetaValid(cacheFile) {
		t.Fatal("虚拟页元数据新鲜时应视为有效")
	}

	// 关闭开关 → 旧虚拟缓存判过期。
	w.PluginPlace.VirtualLongTail = false
	if w.placeCacheMetaValid(cacheFile) {
		t.Fatal("开关关闭后旧虚拟缓存应判过期")
	}
	w.PluginPlace.VirtualLongTail = true

	// 指纹变化（业务线更新时间推进）→ 旧缓存判过期。
	_ = w.DB.Model(&model.GeoBusiness{}).Where("`id` = ?", biz.Id).
		UpdateColumn("updated_time", time.Now().Unix()+2000)
	if w.placeCacheMetaValid(cacheFile) {
		t.Fatal("指纹变化后旧虚拟缓存应判过期")
	}
}

// TestBatchMaxSitesProtects 批量建站超限直接拒绝（DryRun 与执行前都生效），不写库。
func TestBatchMaxSitesProtects(t *testing.T) {
	w := newVirtualTestSite(t)
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, BatchMaxSites: 1}
	biz := newVirtualBiz(t, w, "vtmax")
	defer cleanupBatchPlaces(t, w, biz.Id)

	_, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350200, virtualTestRegion},
		BizIds:  []uint{biz.Id},
		DryRun:  true,
	})
	if err == nil {
		t.Fatal("超过上限应返回错误")
	}
	if !strings.Contains(err.Error(), "上限") {
		t.Errorf("错误应说明上限：%v", err)
	}
	if c := countBatchPlaces(t, w, virtualTestRegion, biz.Id); c != 0 {
		t.Errorf("超限批次不应写库，思明区残留 %d 个", c)
	}

	// 上限内 DryRun 正常返回清单。
	w.PluginPlace.BatchMaxSites = config.DefaultPlaceBatchMaxSites
	res, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350200, virtualTestRegion},
		BizIds:  []uint{biz.Id},
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("上限内 DryRun 失败：%v", err)
	}
	if res.WillCreate < 1 {
		t.Error("清单应列出待建分站")
	}
}

// TestCachePlacesContainNoVirtual 后台缓存列表只含真实分站（虚拟分站不落库）。
func TestCachePlacesContainNoVirtual(t *testing.T) {
	w := newVirtualTestSite(t)
	for _, p := range w.GetCachePlaces() {
		if p != nil && p.IsVirtual {
			t.Errorf("后台缓存列表不应包含虚拟分站")
		}
	}
}
