package provider

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// 批量建站不绑定业务线（biz_ids 为空）测试。
//
// 语义：每个区域生成 1 个 biz_id=0、biz_name=""、title=区域名的分站，
// url_token 用区域唯一拼音 token，幂等键 (region_id, 0)，区县挂到同批市级
// biz_id=0 分站下；手工分站不能被误当父级/已存在组合。

const (
	batchZeroCityRegion     = 350200 // 厦门市
	batchZeroDistrictRegion = 350203 // 思明区
)

// skipIfZeroBizBatchPlacesExist 避免共享测试库里已有无业务线批次分站时互相干扰。
func skipIfZeroBizBatchPlacesExist(t *testing.T, w *Website, regions []uint) {
	t.Helper()
	var n int64
	if err := w.DB.Model(&model.Place{}).
		Where("`biz_id` = 0 AND `region_id` IN ? AND `level` > 0", regions).
		Count(&n).Error; err != nil {
		t.Skipf("无法检查共享测试库，跳过：%v", err)
	}
	if n > 0 {
		t.Skipf("测试库已存在无业务线批次分站（%d 个），跳过以免干扰存量数据", n)
	}
}

func cleanupPlaceIds(t *testing.T, w *Website, ids []uint) {
	t.Helper()
	for _, id := range ids {
		if id > 0 {
			_ = w.DB.Where("`id` = ?", id).Delete(&model.Place{}).Error
		}
	}
	w.DeleteCachePlaces()
}

func countZeroBizBatchPlaces(t *testing.T, w *Website, regionId uint) int64 {
	t.Helper()
	var n int64
	w.DB.Model(&model.Place{}).
		Where("`region_id` = ? AND `biz_id` = 0 AND `level` > 0", regionId).
		Count(&n)
	return n
}

func collectPlaceIds(items []*response.PlaceBatchItem) []uint {
	ids := make([]uint, 0, len(items))
	for _, item := range items {
		if item != nil && item.PlaceId > 0 {
			ids = append(ids, item.PlaceId)
		}
	}
	return ids
}

func TestResolveBatchBusinessesAllowsEmpty(t *testing.T) {
	w := newZeroValueTestSite(t)
	for _, ids := range [][]uint{nil, {}, {0}, {0, 0}} {
		bizs, err := w.resolveBatchBusinesses(ids)
		if err != nil {
			t.Errorf("resolveBatchBusinesses(%v) 返回错误：%v", ids, err)
		}
		if len(bizs) != 0 {
			t.Errorf("resolveBatchBusinesses(%v) 应返回空列表，实际 %d 条", ids, len(bizs))
		}
	}
}

func TestBatchItemLabelWithoutBusiness(t *testing.T) {
	if got := batchItemLabel(&response.PlaceBatchItem{RegionName: "思明区", BizName: ""}); got != "思明区" {
		t.Errorf("无业务线 current 文案 = %q，期望 只含区域名 思明区", got)
	}
	if got := batchItemLabel(&response.PlaceBatchItem{RegionName: "思明区", BizName: "保洁"}); got != "思明区·保洁" {
		t.Errorf("带业务线 current 文案 = %q，期望 思明区·保洁", got)
	}
}

func TestBatchFailureItemKeepsZeroBizId(t *testing.T) {
	w := newZeroValueTestSite(t)
	plan := &batchPlan{items: []*response.PlaceBatchItem{
		{RegionId: batchZeroDistrictRegion, RegionName: "思明区", BizId: 0, BizName: "",
			UrlToken: "非法 地址", Level: 2},
	}}
	result := &response.PlaceBatchResult{}
	w.executeBatchPlaces(plan, &request.PlaceBatchGenerateRequest{}, result, nil)
	if len(result.Failed) != 1 {
		t.Fatalf("应有 1 条失败记录，实际 %d 条", len(result.Failed))
	}
	if result.Failed[0].BizId != 0 || result.Failed[0].RegionId != batchZeroDistrictRegion {
		t.Errorf("失败项应保留 biz_id=0 与区域 %d，实际 biz=%d region=%d",
			batchZeroDistrictRegion, result.Failed[0].BizId, result.Failed[0].RegionId)
	}
	if result.Failed[0].Error == "" {
		t.Error("失败项必须带错误原因")
	}
}

func TestBatchGenerateWithoutBusinessDryRunAndExecute(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	regions := []uint{batchZeroCityRegion, batchZeroDistrictRegion}
	skipIfZeroBizBatchPlacesExist(t, w, regions)

	city := w.GetRegionById(batchZeroCityRegion)
	district := w.GetRegionById(batchZeroDistrictRegion)
	if city == nil || district == nil {
		t.Skip("区域库缺少种子区域（厦门市/思明区），跳过")
	}
	wantCityToken := w.VerifyPlaceUrlToken(w.UniqueRegionToken(city), 0)
	wantDistrictToken := w.VerifyPlaceUrlToken(w.UniqueRegionToken(district), 0)

	// dry-run：不落库、每区域 1 个、biz_id=0/biz_name 空、token 用区域唯一 token
	preview, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: regions,
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("无业务线 dry-run 失败：%v", err)
	}
	if preview.WillCreate != 2 || len(preview.Items) != 2 {
		t.Fatalf("dry-run 应列出 2 个分站，实际 will_create=%d items=%d", preview.WillCreate, len(preview.Items))
	}
	if preview.Skipped != 0 {
		t.Errorf("dry-run 不应跳过，实际 skipped=%d", preview.Skipped)
	}
	if len(preview.Warnings) > 0 {
		t.Errorf("同批包含市级时不应产生父级警告，实际：%v", preview.Warnings)
	}
	if preview.Items[0].Level != 1 || preview.Items[1].Level != 2 {
		t.Errorf("清单顺序应先市级后区县：%d/%d", preview.Items[0].Level, preview.Items[1].Level)
	}
	for _, item := range preview.Items {
		if item.BizId != 0 || item.BizName != "" {
			t.Errorf("无业务线分站应 biz_id=0/biz_name 空，实际 %d/%q", item.BizId, item.BizName)
		}
		if item.PlaceId != 0 {
			t.Errorf("dry-run 不应产生 PlaceId，实际 %d", item.PlaceId)
		}
	}
	if preview.Items[0].UrlToken != wantCityToken {
		t.Errorf("市级 token = %q，期望区域唯一 token %q", preview.Items[0].UrlToken, wantCityToken)
	}
	if preview.Items[1].UrlToken != wantDistrictToken {
		t.Errorf("区县 token = %q，期望区域唯一 token %q", preview.Items[1].UrlToken, wantDistrictToken)
	}
	if countZeroBizBatchPlaces(t, w, batchZeroCityRegion) != 0 ||
		countZeroBizBatchPlaces(t, w, batchZeroDistrictRegion) != 0 {
		t.Fatal("dry-run 写库了")
	}

	// 实际执行
	var createdIds []uint
	t.Cleanup(func() { cleanupPlaceIds(t, w, createdIds) })
	result, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{Regions: regions})
	if err != nil {
		t.Fatalf("无业务线批量建站失败：%v", err)
	}
	createdIds = collectPlaceIds(result.Items)
	if result.Created != 2 || len(result.Failed) != 0 {
		t.Fatalf("应新建 2 个分站且无失败，实际 created=%d failed=%v", result.Created, result.Failed)
	}

	var cityPlace, districtPlace model.Place
	for _, item := range result.Items {
		if item.Level == 1 {
			if err := w.DB.Where("`id` = ?", item.PlaceId).First(&cityPlace).Error; err != nil {
				t.Fatalf("读取市级分站失败：%v", err)
			}
		} else {
			if err := w.DB.Where("`id` = ?", item.PlaceId).First(&districtPlace).Error; err != nil {
				t.Fatalf("读取区县分站失败：%v", err)
			}
		}
	}
	if cityPlace.Id == 0 || districtPlace.Id == 0 {
		t.Fatalf("未找到市级/区县分站：city=%d district=%d", cityPlace.Id, districtPlace.Id)
	}
	// 标题直接用区域名；biz_id=0；token 用区域唯一 token；level 按区域层级
	if cityPlace.Title != city.Name {
		t.Errorf("市级标题 = %q，期望区域名 %q", cityPlace.Title, city.Name)
	}
	if districtPlace.Title != district.Name {
		t.Errorf("区县标题 = %q，期望区域名 %q", districtPlace.Title, district.Name)
	}
	if cityPlace.BizId != 0 || districtPlace.BizId != 0 {
		t.Errorf("biz_id 应为 0，实际 city=%d district=%d", cityPlace.BizId, districtPlace.BizId)
	}
	if cityPlace.Level != 1 || districtPlace.Level != 2 {
		t.Errorf("level 不对：city=%d district=%d", cityPlace.Level, districtPlace.Level)
	}
	if cityPlace.UrlToken != wantCityToken || districtPlace.UrlToken != wantDistrictToken {
		t.Errorf("token 不对：city=%q(期望 %q) district=%q(期望 %q)",
			cityPlace.UrlToken, wantCityToken, districtPlace.UrlToken, wantDistrictToken)
	}
	if districtPlace.ParentId != cityPlace.Id {
		t.Errorf("区县应挂到同批无业务线市级分站 %d，实际 parent_id=%d", cityPlace.Id, districtPlace.ParentId)
	}
	for _, item := range result.Items {
		if item.Level == 2 && item.ParentHint != cityPlace.Id {
			t.Errorf("执行结果区县 ParentHint=%d，期望 %d", item.ParentHint, cityPlace.Id)
		}
	}
	// 坐标继承仍生效（区域有坐标时写入）
	if cityPlace.Timezone == "" && city.Timezone != "" {
		t.Errorf("市级分站应继承区域时区 %q", city.Timezone)
	}
}

func TestBatchGenerateWithoutBusinessIdempotentAndManualExcluded(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	regions := []uint{batchZeroCityRegion, batchZeroDistrictRegion}
	skipIfZeroBizBatchPlacesExist(t, w, regions)

	// 手工分站干扰：region_id=0 的手工站，以及 region_id>0 但 level=0 的手工站。
	// 两者都不能被算进幂等组合，也不能被当成区县站的父级。
	manualZero := createPlaceRow(t, w, func(p *model.Place) {
		p.BizId = 0
		p.RegionId = 0
		p.Level = 0
		p.Title = "手工分站-无区域"
	})
	manualCity := createPlaceRow(t, w, func(p *model.Place) {
		p.BizId = 0
		p.RegionId = batchZeroCityRegion
		p.Level = 0
		p.Title = "手工分站-厦门"
	})
	pairs := w.existingBatchPairs()
	if _, ok := pairs[batchPairKey(0, 0)]; ok {
		t.Error("existingBatchPairs 不应包含 region_id=0 的手工分站组合")
	}
	if _, ok := pairs[batchPairKey(batchZeroCityRegion, 0)]; ok {
		t.Error("existingBatchPairs 不应把 level=0 的手工分站当成批次分站")
	}
	if _, ok := pairs[batchPairKey(batchZeroDistrictRegion, 0)]; ok {
		t.Error("存在的手工分站不应占用区县的无业务线批次组合")
	}

	var createdIds []uint
	t.Cleanup(func() { cleanupPlaceIds(t, w, createdIds) })

	first, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{Regions: regions})
	if err != nil {
		t.Fatalf("首次无业务线批量建站失败：%v", err)
	}
	createdIds = collectPlaceIds(first.Items)
	if first.Created != 2 {
		t.Fatalf("首次应新建 2 个分站，实际 %d（failed=%v）", first.Created, first.Failed)
	}
	// 区县父级应是批次市级分站，而不是 level=0 的手工分站
	var cityPlace, districtPlace model.Place
	for _, item := range first.Items {
		if item.Level == 1 {
			_ = w.DB.Where("`id` = ?", item.PlaceId).First(&cityPlace).Error
		} else {
			_ = w.DB.Where("`id` = ?", item.PlaceId).First(&districtPlace).Error
		}
	}
	if districtPlace.ParentId != cityPlace.Id {
		t.Errorf("区县父级应为批次市级 %d，实际 %d（手工站 %d）", cityPlace.Id, districtPlace.ParentId, manualCity.Id)
	}
	if districtPlace.ParentId == manualCity.Id || districtPlace.ParentId == manualZero.Id {
		t.Error("区县分站被误挂到了手工分站下")
	}

	// 幂等：existingBatchPairs 覆盖已存在的无业务线批次分站
	pairs = w.existingBatchPairs()
	if id, ok := pairs[batchPairKey(batchZeroCityRegion, 0)]; !ok || id != cityPlace.Id {
		t.Errorf("existingBatchPairs 应包含无业务线批次组合 %d:0 → %d，实际 %v", batchZeroCityRegion, cityPlace.Id, pairs)
	}
	if id, ok := pairs[batchPairKey(batchZeroDistrictRegion, 0)]; !ok || id != districtPlace.Id {
		t.Errorf("existingBatchPairs 应包含无业务线批次组合 %d:0 → %d，实际 %v", batchZeroDistrictRegion, districtPlace.Id, pairs)
	}
	second, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{Regions: regions})
	if err != nil {
		t.Fatalf("二次无业务线批量建站失败：%v", err)
	}
	if second.Created != 0 || second.Skipped != 2 {
		t.Errorf("二次应新建 0 跳过 2，实际 created=%d skipped=%d", second.Created, second.Skipped)
	}
	if got := countZeroBizBatchPlaces(t, w, batchZeroCityRegion); got != 1 {
		t.Errorf("厦门市无业务线批次分站数 = %d，期望 1", got)
	}
	if got := countZeroBizBatchPlaces(t, w, batchZeroDistrictRegion); got != 1 {
		t.Errorf("思明区无业务线批次分站数 = %d，期望 1", got)
	}
}

func TestBatchGenerateWithoutBusinessMixedWithBusinessBatch(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	regions := []uint{batchZeroCityRegion, batchZeroDistrictRegion}
	skipIfZeroBizBatchPlacesExist(t, w, regions)

	biz := newBatchTestBusiness(t, w)
	t.Cleanup(func() { cleanupBatchPlaces(t, w, biz.Id) })
	// 参数化的业务线也要求唯一（避免共享库残留同组合）
	var existingBiz int64
	w.DB.Model(&model.Place{}).
		Where("`region_id` IN ? AND `biz_id` = ?", regions, biz.Id).
		Count(&existingBiz)
	if existingBiz > 0 {
		t.Skipf("测试库已存在业务线 %d 的批次分站，跳过", biz.Id)
	}

	var zeroCreatedIds []uint
	t.Cleanup(func() { cleanupPlaceIds(t, w, zeroCreatedIds) })

	zeroRes, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{Regions: regions})
	if err != nil {
		t.Fatalf("无业务线批量建站失败：%v", err)
	}
	zeroCreatedIds = collectPlaceIds(zeroRes.Items)
	if zeroRes.Created != 2 {
		t.Fatalf("无业务线应新建 2 个，实际 %d（failed=%v）", zeroRes.Created, zeroRes.Failed)
	}

	bizRes, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: regions,
		BizIds:  []uint{biz.Id},
	})
	if err != nil {
		t.Fatalf("带业务线批量建站失败：%v", err)
	}
	if bizRes.Created != 2 || len(bizRes.Failed) != 0 {
		t.Fatalf("带业务线应新建 2 个，实际 created=%d failed=%v", bizRes.Created, bizRes.Failed)
	}

	var zeroCity, zeroDistrict, bizCity, bizDistrict model.Place
	for _, item := range zeroRes.Items {
		if item.Level == 1 {
			_ = w.DB.Where("`id` = ?", item.PlaceId).First(&zeroCity).Error
		} else {
			_ = w.DB.Where("`id` = ?", item.PlaceId).First(&zeroDistrict).Error
		}
	}
	for _, item := range bizRes.Items {
		if item.Level == 1 {
			_ = w.DB.Where("`id` = ?", item.PlaceId).First(&bizCity).Error
		} else {
			_ = w.DB.Where("`id` = ?", item.PlaceId).First(&bizDistrict).Error
		}
	}
	if zeroCity.Id == 0 || zeroDistrict.Id == 0 || bizCity.Id == 0 || bizDistrict.Id == 0 {
		t.Fatalf("分站未全部建立：zero=%d/%d biz=%d/%d", zeroCity.Id, zeroDistrict.Id, bizCity.Id, bizDistrict.Id)
	}
	// 两批 URL 不冲突：无业务线用区域唯一 token，带业务线用 {区域token}-{业务码}
	if zeroCity.UrlToken == bizCity.UrlToken || zeroDistrict.UrlToken == bizDistrict.UrlToken {
		t.Errorf("带/不带业务线的 URL token 冲突：%q/%q，%q/%q",
			zeroCity.UrlToken, bizCity.UrlToken, zeroDistrict.UrlToken, bizDistrict.UrlToken)
	}
	if bizCity.UrlToken != w.VerifyPlaceUrlToken(zeroCity.UrlToken+"-"+biz.PinyinCode, 0) &&
		!strings.HasPrefix(bizCity.UrlToken, zeroCity.UrlToken+"-"+biz.PinyinCode) {
		t.Errorf("带业务线市级 token = %q，期望前缀 %q", bizCity.UrlToken, zeroCity.UrlToken+"-"+biz.PinyinCode)
	}
	if zeroCity.Title != "厦门市" || bizCity.Title != "厦门市"+biz.Name {
		t.Errorf("标题不对：zero=%q biz=%q（期望 厦门市 / 厦门市+%s）", zeroCity.Title, bizCity.Title, biz.Name)
	}
	// 父子关系互不串线
	if zeroDistrict.ParentId != zeroCity.Id {
		t.Errorf("无业务线区县父级 = %d，期望 %d", zeroDistrict.ParentId, zeroCity.Id)
	}
	if bizDistrict.ParentId != bizCity.Id {
		t.Errorf("带业务线区县父级 = %d，期望 %d", bizDistrict.ParentId, bizCity.Id)
	}
	if zeroDistrict.ParentId == bizCity.Id || bizDistrict.ParentId == zeroCity.Id {
		t.Error("带/不带业务线批次的父子关系串线了")
	}
	if countZeroBizBatchPlaces(t, w, batchZeroCityRegion) != 1 ||
		countZeroBizBatchPlaces(t, w, batchZeroDistrictRegion) != 1 {
		t.Error("无业务线批次分站数量异常")
	}
}
