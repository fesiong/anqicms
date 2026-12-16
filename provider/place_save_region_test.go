package provider

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// B16 补全护栏：R-227 详情页修改 region_id 时重算 Level/ParentId、推进 ContentVersion，
// 且不允许把分站指向停用/不存在的区域。

func newPlaceRegionTestSite(t *testing.T) *Website {
	t.Helper()
	w := newZeroValueTestSite(t)

	oldPlace := w.PluginPlace
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: config.PlaceUrlTypeDirectory}
	oldHost := w.Host
	w.Host = "www.example.com"
	oldBase, oldFront := w.System.BaseUrl, w.System.FrontUrl
	w.System.BaseUrl = "https://www.example.com"
	w.System.FrontUrl = ""
	oldPublic, oldCache := w.PublicPath, w.CachePath
	dir := t.TempDir() + string(filepath.Separator)
	w.PublicPath, w.CachePath = dir, dir
	t.Cleanup(func() {
		w.PluginPlace = oldPlace
		w.Host = oldHost
		w.System.BaseUrl, w.System.FrontUrl = oldBase, oldFront
		w.PublicPath, w.CachePath = oldPublic, oldCache
		w.DeleteCachePlaces()
	})
	return w
}

// pickEnabledCityAndDistrict 取一对启用的「市 + 下级区县」区域，找不到则跳过。
func pickEnabledCityAndDistrict(t *testing.T, w *Website) (*model.GeoRegion, *model.GeoRegion) {
	t.Helper()
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	var cities []*model.GeoRegion
	if err := w.DB.Where("`level` = 2 AND `status` = 1 AND `id` < 1000000").
		Order("`id` asc").Limit(100).Find(&cities).Error; err != nil {
		t.Skipf("读取区域库失败，跳过：%v", err)
	}
	for _, city := range cities {
		var district model.GeoRegion
		err := w.DB.Where("`parent_id` = ? AND `level` = 3 AND `status` = 1", city.Id).
			Order("`id` asc").Take(&district).Error
		if err == nil {
			return city, &district
		}
	}
	t.Skip("测试库没有可用的「市 + 区县」区域种子，跳过")
	return nil, nil
}

func cleanupPlaceByTest(t *testing.T, w *Website, place *model.Place) {
	t.Helper()
	if place == nil || place.Id == 0 {
		return
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", place.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
}

func TestSavePlaceRegionDerivesLevelAndParent(t *testing.T) {
	w := newPlaceRegionTestSite(t)
	cityRegion, districtRegion := pickEnabledCityAndDistrict(t, w)
	suffix := time.Now().UnixNano()
	bizId := uint(suffix%100000) + 810000

	cityTitle := fmt.Sprintf("区域测试市站-%d", suffix)
	cityToken := fmt.Sprintf("region-city-%d", suffix)
	cityPlace, err := w.SavePlace(&request.PlaceRequest{
		Title:            &cityTitle,
		UrlToken:         &cityToken,
		BizId:            &bizId,
		RegionId:         &cityRegion.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("新建市级分站失败：%v", err)
	}
	cleanupPlaceByTest(t, w, cityPlace)
	if cityPlace.Level != 1 {
		t.Errorf("市级区域（level=2）对应分站层级应为 1，实际 %d", cityPlace.Level)
	}
	if cityPlace.ParentId != 0 {
		t.Errorf("市级分站不应有上级分站，实际 parent_id=%d", cityPlace.ParentId)
	}

	districtTitle := fmt.Sprintf("区域测试区县站-%d", suffix)
	districtToken := fmt.Sprintf("region-district-%d", suffix)
	districtPlace, err := w.SavePlace(&request.PlaceRequest{
		Title:            &districtTitle,
		UrlToken:         &districtToken,
		BizId:            &bizId,
		RegionId:         &districtRegion.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("新建区县分站失败：%v", err)
	}
	cleanupPlaceByTest(t, w, districtPlace)
	if districtPlace.Level != 2 {
		t.Errorf("区县区域（level=3）对应分站层级应为 2，实际 %d", districtPlace.Level)
	}
	if districtPlace.ParentId != cityPlace.Id {
		t.Errorf("区县分站上级应为同业务线的市级分站 %d，实际 %d", cityPlace.Id, districtPlace.ParentId)
	}

	// 同城换区县：RegionId 变化必须推进 ContentVersion，Level/ParentId 随之重算。
	var altDistrict model.GeoRegion
	err = w.DB.Where("`parent_id` = ? AND `level` = 3 AND `status` = 1 AND `id` <> ?",
		cityRegion.Id, districtRegion.Id).Order("`id` asc").Take(&altDistrict).Error
	if err != nil {
		t.Skip("测试城市没有第二个启用区县，跳过换区验证")
	}
	beforeVersion := districtPlace.ContentVersion
	changed, err := w.SavePlace(&request.PlaceRequest{
		Id:               districtPlace.Id,
		RegionId:         &altDistrict.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("修改区县分站区域失败：%v", err)
	}
	if changed.RegionId != altDistrict.Id {
		t.Errorf("RegionId 未更新：期望 %d，实际 %d", altDistrict.Id, changed.RegionId)
	}
	if changed.Level != 2 || changed.ParentId != cityPlace.Id {
		t.Errorf("换区后层级/上级未重算：level=%d parent=%d（期望 2 / %d）",
			changed.Level, changed.ParentId, cityPlace.Id)
	}
	if changed.ContentVersion != beforeVersion+1 {
		t.Errorf("改区域应推进 ContentVersion：前 %d，后 %d", beforeVersion, changed.ContentVersion)
	}

	// 同一区域再保存（非内容字段不变）不应重复推进版本。
	same, err := w.SavePlace(&request.PlaceRequest{
		Id:               districtPlace.Id,
		RegionId:         &altDistrict.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("同区域保存失败：%v", err)
	}
	if same.ContentVersion != beforeVersion+1 {
		t.Errorf("同区域且内容未变不应推进 ContentVersion：期望 %d，实际 %d",
			beforeVersion+1, same.ContentVersion)
	}

	// 清空区域退回手工站：Level/ParentId 归零，并推进版本。
	var zero uint
	cleared, err := w.SavePlace(&request.PlaceRequest{
		Id:               districtPlace.Id,
		RegionId:         &zero,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("清空区域失败：%v", err)
	}
	if cleared.RegionId != 0 || cleared.Level != 0 || cleared.ParentId != 0 {
		t.Errorf("清空区域后应重置 region_id/level/parent_id，实际 %d/%d/%d",
			cleared.RegionId, cleared.Level, cleared.ParentId)
	}
	if cleared.ContentVersion != beforeVersion+2 {
		t.Errorf("清空区域应推进 ContentVersion：期望 %d，实际 %d",
			beforeVersion+2, cleared.ContentVersion)
	}
}

func TestSavePlaceRejectsDisabledOrMissingRegion(t *testing.T) {
	w := newPlaceRegionTestSite(t)
	cityRegion, districtRegion := pickEnabledCityAndDistrict(t, w)
	suffix := time.Now().UnixNano()

	// 停用测试区县区域，验证「区域已停用」的场景。
	oldStatus := districtRegion.Status
	if err := w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", districtRegion.Id).
		Update("status", 2).Error; err != nil {
		t.Fatalf("停用测试区域失败：%v", err)
	}
	w.DeleteCacheRegions()
	defer func() {
		_ = w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", districtRegion.Id).
			Update("status", oldStatus).Error
		w.DeleteCacheRegions()
	}()

	// ① 新建分站指向停用区域必须被拒绝。
	badTitle := fmt.Sprintf("停用区域测试站-%d", suffix)
	badToken := fmt.Sprintf("region-disabled-%d", suffix)
	if _, err := w.SavePlace(&request.PlaceRequest{
		Title:            &badTitle,
		UrlToken:         &badToken,
		RegionId:         &districtRegion.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	}); err == nil || !strings.Contains(err.Error(), "区域不存在或已停用") {
		t.Fatalf("新建分站指向停用区域应被拒绝，实际 err=%v", err)
	}

	// ② 新建分站指向不存在的区域必须被拒绝。
	missingId := uint(999999999)
	if _, err := w.SavePlace(&request.PlaceRequest{
		Title:            &badTitle,
		UrlToken:         &badToken,
		RegionId:         &missingId,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	}); err == nil || !strings.Contains(err.Error(), "区域不存在或已停用") {
		t.Fatalf("新建分站指向不存在区域应被拒绝，实际 err=%v", err)
	}

	// ③ 存量分站：不能改指向停用区域；但保持原区域不变时仍可改标题。
	okTitle := fmt.Sprintf("区域未变测试站-%d", suffix)
	okToken := fmt.Sprintf("region-ok-%d", suffix)
	place, err := w.SavePlace(&request.PlaceRequest{
		Title:            &okTitle,
		UrlToken:         &okToken,
		RegionId:         &cityRegion.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("新建启用区域分站失败：%v", err)
	}
	cleanupPlaceByTest(t, w, place)

	newTitle := fmt.Sprintf("改地名-%d", suffix)
	if _, err := w.SavePlace(&request.PlaceRequest{
		Id:               place.Id,
		RegionId:         &districtRegion.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	}); err == nil || !strings.Contains(err.Error(), "区域不存在或已停用") {
		t.Fatalf("修改分站指向停用区域应被拒绝，实际 err=%v", err)
	}
	updated, err := w.SavePlace(&request.PlaceRequest{
		Id:               place.Id,
		Title:            &newTitle,
		RegionId:         &cityRegion.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("区域未变时改标题不应被拒绝：%v", err)
	}
	if updated.Title != newTitle {
		t.Errorf("区域未变时标题应更新为 %q，实际 %q", newTitle, updated.Title)
	}

	// ④ 存量分站原本就指向一个后来停用的区域：不改区域也能保存。
	disabledPlace := &model.Place{
		Title:    fmt.Sprintf("原停用区站-%d", suffix),
		UrlToken: fmt.Sprintf("region-legacy-disabled-%d", suffix),
		RegionId: districtRegion.Id,
		Level:    2,
		Status:   config.ContentStatusOK,
	}
	if err := w.DB.Create(disabledPlace).Error; err != nil {
		t.Fatalf("创建存量停用区域分站失败：%v", err)
	}
	cleanupPlaceByTest(t, w, disabledPlace)
	legacyTitle := fmt.Sprintf("存量改标题-%d", suffix)
	saved, err := w.SavePlace(&request.PlaceRequest{
		Id:               disabledPlace.Id,
		Title:            &legacyTitle,
		RegionId:         &districtRegion.Id,
		SuppressPush:     true,
		SuppressSitemap:  true,
		SuppressSiblings: true,
	})
	if err != nil {
		t.Fatalf("区域未变（原区域已停用）时应允许保存其它字段：%v", err)
	}
	if saved.Title != legacyTitle {
		t.Errorf("标题应更新为 %q，实际 %q", legacyTitle, saved.Title)
	}
	if saved.Level != 2 {
		t.Errorf("区域未变时层级应保持 2，实际 %d", saved.Level)
	}
}
