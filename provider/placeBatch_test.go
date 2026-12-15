package provider

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// newBatchTestBusiness 建一条测试用业务线，返回后由测试自己清理。
func newBatchTestBusiness(t *testing.T, w *Website) *model.GeoBusiness {
	t.Helper()
	code := fmt.Sprintf("tbatch%d", time.Now().UnixNano()%1000000)
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       libraryPtr("批量测试业务-" + code),
		PinyinCode: &code,
		Keyword:    libraryPtr("批量测试"),
	})
	if err != nil {
		t.Skipf("创建测试业务线失败（跳过）：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", biz.Id).Delete(&model.GeoBusiness{}).Error
	})
	return biz
}

// libraryPtr 是取指针的小工具（测试里不想引 library 包）。
func libraryPtr[T any](v T) *T { return &v }

// countBatchPlaces 统计某个 (区域, 业务线) 组合下的分站数量。
func countBatchPlaces(t *testing.T, w *Website, regionId uint, bizId uint) int64 {
	t.Helper()
	var count int64
	w.DB.Model(&model.Place{}).
		Where("`region_id` = ? AND `biz_id` = ?", regionId, bizId).
		Count(&count)
	return count
}

// cleanupBatchPlaces 清掉测试建出来的分站。
func cleanupBatchPlaces(t *testing.T, w *Website, bizId uint) {
	t.Helper()
	_ = w.DB.Where("`biz_id` = ?", bizId).Delete(&model.Place{}).Error
	w.DeleteCachePlaces()
}

// TestBatchGenerateDryRunDoesNotWrite 锁定「预览不落库」。
//
// DryRun 是批量建站向导的第一步：用户要先看清要建哪些站、地址长什么样。
// 预览就写库的话，用户点"取消"也已经建出一堆站了。
func TestBatchGenerateDryRunDoesNotWrite(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	before := countBatchPlaces(t, w, 350203, biz.Id)

	result, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350200, 350203}, // 厦门市 + 思明区
		BizIds:  []uint{biz.Id},
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("批量预览失败：%v", err)
	}
	if result.WillCreate != 2 {
		t.Errorf("预览应列出 2 个待建分站，实际 %d 个", result.WillCreate)
	}
	if len(result.Items) != 2 {
		t.Fatalf("预览清单应有 2 条，实际 %d 条", len(result.Items))
	}
	for _, item := range result.Items {
		if item.UrlToken == "" {
			t.Errorf("预览清单里的分站 %s 没有地址", item.RegionName)
		}
		if item.PlaceId != 0 {
			t.Errorf("预览不该产生分站 id，实际 %d", item.PlaceId)
		}
	}
	// 市级在前、区县级在后：区县级要挂到市级分站下
	if result.Items[0].Level != 1 || result.Items[1].Level != 2 {
		t.Errorf("预览清单顺序不对（应先市级后区县级）：%d/%d",
			result.Items[0].Level, result.Items[1].Level)
	}
	if after := countBatchPlaces(t, w, 350203, biz.Id); after != before {
		t.Errorf("预览写库了：思明区分站数从 %d 变成 %d", before, after)
	}
}

// TestBatchGenerateIsIdempotent 锁定幂等键 (region_id, biz_id)。
//
// 幂等是批量建站的安全网：向导重跑一次、用户手抖点两遍，
// 都不能建出两份一样的分站。
func TestBatchGenerateIsIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	first, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350200, 350203},
		BizIds:  []uint{biz.Id},
	})
	if err != nil {
		t.Fatalf("首次批量建站失败：%v", err)
	}
	if first.Created != 2 {
		t.Fatalf("首次应新建 2 个分站，实际 %d 个（失败：%v）", first.Created, first.Failed)
	}

	second, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350200, 350203},
		BizIds:  []uint{biz.Id},
	})
	if err != nil {
		t.Fatalf("二次批量建站失败：%v", err)
	}
	if second.Created != 0 {
		t.Errorf("二次运行不该新建分站，实际新建 %d 个：幂等键失效", second.Created)
	}
	if second.Skipped != 2 {
		t.Errorf("二次运行应跳过 2 个，实际 %d 个", second.Skipped)
	}
	// 反向对照：幂等检查若失效，这里会出现 4 个分站
	if count := countBatchPlaces(t, w, 350203, biz.Id); count != 1 {
		t.Errorf("思明区分站数应为 1，实际 %d：幂等没生效", count)
	}
	if count := countBatchPlaces(t, w, 350200, biz.Id); count != 1 {
		t.Errorf("厦门市分站数应为 1，实际 %d：幂等没生效", count)
	}
}

// TestBatchGenerateUpgradesAmbiguousPinyin 锁定拼音重名的地址升级。
//
// 全国有 297 处同拼音区县（北京/长春都有"朝阳区"）。
// 直接用短拼音会让两个城市抢同一个子域名，必须升级成带父级的形式。
func TestBatchGenerateUpgradesAmbiguousPinyin(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	result, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{110105, 220104}, // 北京朝阳区 + 长春朝阳区
		BizIds:  []uint{biz.Id},
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("批量预览失败：%v", err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("应有 2 条清单，实际 %d 条", len(result.Items))
	}
	first, second := result.Items[0], result.Items[1]
	if first.UrlToken == second.UrlToken {
		t.Fatalf("两个同名区县算出了同一个地址 %q：子域名会撞车", first.UrlToken)
	}
	if !strings.Contains(first.UrlToken, "zhaoyang") || !strings.Contains(second.UrlToken, "zhaoyang") {
		t.Errorf("升级后的地址应保留区县拼音：%q / %q", first.UrlToken, second.UrlToken)
	}
	// 升级后必须带上父级拼音才能区分开
	if !strings.Contains(first.UrlToken, "beijing") {
		t.Errorf("北京朝阳区的地址应带父级拼音 beijing，实际 %q", first.UrlToken)
	}
	if !strings.Contains(second.UrlToken, "changchun") {
		t.Errorf("长春朝阳区的地址应带父级拼音 changchun，实际 %q", second.UrlToken)
	}
}

// TestBatchGenerateSingleFailureDoesNotStopBatch 锁定「失败不中断整批」。
//
// 一站失败（这里用非法地址模拟）不能带倒整批 —— 几百个站的批次里，
// 因为一个站失败就全部回滚，用户只能反复重试。
func TestBatchGenerateSingleFailureDoesNotStopBatch(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	plan := &batchPlan{
		items: []*response.PlaceBatchItem{
			{RegionId: 350200, RegionName: "厦门市", BizId: biz.Id, BizName: biz.Name,
				UrlToken: "xiamen-" + biz.PinyinCode, Level: 1},
			{RegionId: 350203, RegionName: "思明区", BizId: biz.Id, BizName: biz.Name,
				UrlToken: "非法 地址", Level: 2},
		},
	}
	result := &response.PlaceBatchResult{}
	w.executeBatchPlaces(plan, &request.PlaceBatchGenerateRequest{BizIds: []uint{biz.Id}}, result, nil)

	if result.Created != 1 {
		t.Errorf("应新建 1 个分站，实际 %d 个（失败组 %d 个）", result.Created, len(result.Failed))
	}
	if len(result.Failed) != 1 {
		t.Fatalf("应有 1 条失败记录，实际 %d 条", len(result.Failed))
	}
	if result.Failed[0].RegionId != 350203 {
		t.Errorf("失败记录应指向出错的区域 350203，实际 %d", result.Failed[0].RegionId)
	}
	if result.Failed[0].Error == "" {
		t.Error("失败记录必须带错误原因：否则用户不知道为什么少了一个站")
	}
}

// TestBatchGenerateRejectsWholeBatchOnBadToken 锁定「整批拒绝」。
//
// 地址非法（保留字/非法字符）时必须整批拒绝并点名，而不是建一半：
// 建一半的结果是"有的站有链接、有的站没有"，比全批失败更难收拾。
func TestBatchGenerateRejectsWholeBatchOnBadToken(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	// 自定义一个拼音含非法字符的区域（模拟用户手填的脏数据）
	badRegion, err := w.SaveGeoRegion(&request.GeoRegionRequest{
		ParentId: 350200,
		Name:     libraryPtr("测试脏数据区"),
		Pinyin:   libraryPtr("bad token"),
	})
	if err != nil {
		t.Fatalf("创建测试区域失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", badRegion.Id).Delete(&model.GeoRegion{}).Error
		w.DeleteCacheRegions()
	})

	before := countBatchPlaces(t, w, 350200, biz.Id)
	_, err = w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350200, badRegion.Id},
		BizIds:  []uint{biz.Id},
	})
	if err == nil {
		t.Fatal("地址非法时应当整批拒绝，实际却返回成功")
	}
	if !strings.Contains(err.Error(), "测试脏数据区") {
		t.Errorf("拒绝原因应点名出问题的区域，实际：%v", err)
	}
	if after := countBatchPlaces(t, w, 350200, biz.Id); after != before {
		t.Errorf("整批拒绝却写库了：厦门市分站数从 %d 变成 %d", before, after)
	}
}

// TestBatchGenerateRejectsDisabledRegion 锁定「停用区域整批拒绝」。
//
// 停用语义（R-307）：不能静默跳过 —— 用户以为建好了，实际少建了。
func TestBatchGenerateRejectsDisabledRegion(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	region := w.GetRegionById(350203)
	if region == nil {
		t.Skip("区域库没有思明区，跳过")
	}
	oldStatus := region.Status
	if err := w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", region.Id).
		Update("status", 2).Error; err != nil {
		t.Fatalf("停用区域失败：%v", err)
	}
	w.DeleteCacheRegions()
	defer func() {
		_ = w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", region.Id).Update("status", oldStatus).Error
		w.DeleteCacheRegions()
	}()

	_, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350203},
		BizIds:  []uint{biz.Id},
	})
	if err == nil {
		t.Fatal("区域停用时应当整批拒绝")
	}
	if !strings.Contains(err.Error(), "思明区") {
		t.Errorf("拒绝原因应点名区域，实际：%v", err)
	}
}

// TestBatchGenerateNoFalseParentWarning 锁定「上级分站在本批内时不报假警告」。
//
// 批量向导常常一次选「厦门市 + 思明区」：市级分站建好后区县会正确挂上去，
// 预览阶段却因为市级分站"还不存在"而报"没有找到市级分站" —— 假警告会让
// 用户以为区县要变独立站。
func TestBatchGenerateNoFalseParentWarning(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	result, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350200, 350203},
		BizIds:  []uint{biz.Id},
		DryRun:  true,
	})
	if err != nil {
		t.Fatalf("批量预览失败：%v", err)
	}
	for _, warning := range result.Warnings {
		if strings.Contains(warning, "思明区") && strings.Contains(warning, "市级分站") {
			t.Errorf("市级分站就在本批里，不该报假警告：%s", warning)
		}
	}
}

// TestBatchGenerateLinksDistrictToCityPlace 锁定「区县挂到本批新建的市级分站下」。
//
// 层级关系是站群的骨架：区县分站找不到上级就会变成一堆独立站，
// 枢纽页与互链都失去意义。
func TestBatchGenerateLinksDistrictToCityPlace(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	result, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350200, 350203},
		BizIds:  []uint{biz.Id},
	})
	if err != nil {
		t.Fatalf("批量建站失败：%v", err)
	}
	if result.Created != 2 {
		t.Fatalf("应新建 2 个分站，实际 %d 个", result.Created)
	}
	var cityId, districtId uint
	for _, item := range result.Items {
		if item.Level == 1 {
			cityId = item.PlaceId
		} else {
			districtId = item.PlaceId
			if item.ParentHint != cityId {
				t.Errorf("区县分站的上级应是本批新建的市级分站（id=%d），实际 %d", cityId, item.ParentHint)
			}
		}
	}
	if cityId == 0 || districtId == 0 {
		t.Fatalf("分站 id 不对：市级=%d 区县级=%d", cityId, districtId)
	}
	// 库里的 parent_id 也要对（不是只回显）
	var place model.Place
	if err := w.DB.Where("`id` = ?", districtId).First(&place).Error; err != nil {
		t.Fatalf("读取区县级分站失败：%v", err)
	}
	if place.ParentId != cityId {
		t.Errorf("库里的 parent_id 应为 %d，实际 %d", cityId, place.ParentId)
	}
}

// TestBatchDeletePreviewThenDelete 锁定「先预览、再确认删除」。
//
// 批量删除是破坏性操作：预览阶段必须一个都不能删。
func TestBatchDeletePreviewThenDelete(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)
	defer cleanupBatchPlaces(t, w, biz.Id)

	created, err := w.BatchGeneratePlaces(&request.PlaceBatchGenerateRequest{
		Regions: []uint{350203},
		BizIds:  []uint{biz.Id},
	})
	if err != nil {
		t.Fatalf("批量建站失败：%v", err)
	}
	if created.Created != 1 {
		t.Fatalf("应新建 1 个分站，实际 %d 个", created.Created)
	}

	preview, err := w.BatchDeletePlaces(&request.PlaceBatchDeleteRequest{
		Regions: []uint{350203},
		BizIds:  []uint{biz.Id},
	})
	if err != nil {
		t.Fatalf("批量删除预览失败：%v", err)
	}
	if preview.Deleted != 0 {
		t.Errorf("预览阶段不应删除任何分站，实际删了 %d 个", preview.Deleted)
	}
	if count := countBatchPlaces(t, w, 350203, biz.Id); count != 1 {
		t.Errorf("预览后分站应还在，实际数量 %d", count)
	}

	deleted, err := w.BatchDeletePlaces(&request.PlaceBatchDeleteRequest{
		Regions: []uint{350203},
		BizIds:  []uint{biz.Id},
		Confirm: true,
	})
	if err != nil {
		t.Fatalf("批量删除失败：%v", err)
	}
	if deleted.Deleted != 1 {
		t.Errorf("确认后应删除 1 个分站，实际 %d 个", deleted.Deleted)
	}
	if count := countBatchPlaces(t, w, 350203, biz.Id); count != 0 {
		t.Errorf("删除后分站应消失，实际还有 %d 个", count)
	}
}
