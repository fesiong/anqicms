package provider

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// TestRegionSeedsCityCoordinates 锁定种子里的市级坐标完整性：
// 地级市/直辖市级节点必须带成对经纬度且在合法范围内（区县靠父链继承，不带坐标）。
func TestRegionSeedsCityCoordinates(t *testing.T) {
	seed, err := config.RegionSeeds()
	if err != nil {
		t.Fatalf("读取区域种子失败：%v", err)
	}
	cityCount := 0
	byId := make(map[int]config.RegionSeedItem, len(seed.Regions))
	for _, r := range seed.Regions {
		byId[r.Id] = r
		isCityNode := r.Level == 2 || (r.Level == 1 && r.IsCity == 1)
		if !isCityNode {
			continue
		}
		cityCount++
		if r.Latitude == 0 || r.Longitude == 0 {
			t.Errorf("市级节点 %s（id=%d）缺少坐标：lat=%v lng=%v", r.Name, r.Id, r.Latitude, r.Longitude)
			continue
		}
		if r.Latitude < -90 || r.Latitude > 90 {
			t.Errorf("市级节点 %s 纬度越界：%v", r.Name, r.Latitude)
		}
		if r.Longitude < -180 || r.Longitude > 180 {
			t.Errorf("市级节点 %s 经度越界：%v", r.Name, r.Longitude)
		}
	}
	if cityCount < 300 {
		t.Fatalf("市级节点只有 %d 个，种子坐标覆盖异常", cityCount)
	}
	xiamen, ok := byId[350200]
	if !ok {
		t.Fatal("种子里找不到厦门市（350200）")
	}
	if math.Abs(xiamen.Latitude-24.479627) > 0.01 || math.Abs(xiamen.Longitude-118.08891) > 0.01 {
		t.Errorf("厦门市坐标异常：lat=%v lng=%v", xiamen.Latitude, xiamen.Longitude)
	}
}

// TestSaveGeoRegionCoordinatesPatchAndValidation 锁定坐标/时区的 PATCH 语义与范围校验，
// 并证明校验失败不会污染缓存里的区域对象。
func TestSaveGeoRegionCoordinatesPatchAndValidation(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	suffix := time.Now().UnixNano()
	name := fmt.Sprintf("坐标测试区域%d", suffix%100000000)
	lat, lng, tz := 24.479627, 118.08891, "Asia/Shanghai"
	created, err := w.SaveGeoRegion(&request.GeoRegionRequest{
		Name:      &name,
		Latitude:  &lat,
		Longitude: &lng,
		Timezone:  &tz,
	})
	if err != nil {
		t.Fatalf("创建带坐标区域失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", created.Id).Delete(&model.GeoRegion{}).Error
		w.DeleteCacheRegions()
	})
	if created.Latitude != lat || created.Longitude != lng || created.Timezone != tz {
		t.Fatalf("创建返回的坐标不对：%+v", created)
	}

	// PATCH 只改名称，未传的坐标必须保持原值。
	newName := name + "-改名"
	updated, err := w.SaveGeoRegion(&request.GeoRegionRequest{Id: created.Id, Name: &newName})
	if err != nil {
		t.Fatalf("只改名称失败：%v", err)
	}
	if updated.Latitude != lat || updated.Longitude != lng || updated.Timezone != tz {
		t.Fatalf("只改名称把坐标改没了：lat=%v lng=%v tz=%q", updated.Latitude, updated.Longitude, updated.Timezone)
	}
	var row model.GeoRegion
	if err := w.DB.Where("`id` = ?", created.Id).Take(&row).Error; err != nil {
		t.Fatalf("读取落库行失败：%v", err)
	}
	if row.Latitude != lat || row.Longitude != lng || row.Timezone != tz {
		t.Fatalf("坐标未正确落库：%+v", row)
	}

	// 越界/非法时区必须拒绝，且不能把缓存里的原值改坏。
	badLat := 90.0001
	if _, err := w.SaveGeoRegion(&request.GeoRegionRequest{Id: created.Id, Latitude: &badLat}); err == nil {
		t.Error("纬度 90.0001 应被拒绝")
	}
	badLng := -180.5
	if _, err := w.SaveGeoRegion(&request.GeoRegionRequest{Id: created.Id, Longitude: &badLng}); err == nil {
		t.Error("经度 -180.5 应被拒绝")
	}
	badTZ := "Mars/Olympus"
	if _, err := w.SaveGeoRegion(&request.GeoRegionRequest{Id: created.Id, Timezone: &badTZ}); err == nil {
		t.Error("非法时区应被拒绝")
	}
	cached := w.GetRegionById(created.Id)
	if cached == nil {
		t.Fatal("区域从缓存消失")
	}
	if cached.Latitude != lat || cached.Longitude != lng || cached.Timezone != tz || cached.Name != newName {
		t.Fatalf("校验失败后缓存被污染：%+v", cached)
	}

	// 显式 0 与空串视为清空。
	zero := 0.0
	empty := ""
	cleared, err := w.SaveGeoRegion(&request.GeoRegionRequest{
		Id:        created.Id,
		Latitude:  &zero,
		Longitude: &zero,
		Timezone:  &empty,
	})
	if err != nil {
		t.Fatalf("清空坐标失败：%v", err)
	}
	if cleared.Latitude != 0 || cleared.Longitude != 0 || cleared.Timezone != "" {
		t.Fatalf("显式 0/空串未清空坐标：%+v", cleared)
	}
}

// TestRegionCoordinatesInheritsFromParent 锁定「叶子优先、父链兜底」的继承规则。
func TestRegionCoordinatesInheritsFromParent(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	suffix := time.Now().UnixNano()
	parentName := fmt.Sprintf("坐标继承父区%d", suffix%100000000)
	childName := fmt.Sprintf("坐标继承子区%d", (suffix+1)%100000000)
	lat, lng, tz := 24.479627, 118.08891, "Asia/Shanghai"
	parent, err := w.SaveGeoRegion(&request.GeoRegionRequest{
		Name: &parentName, Latitude: &lat, Longitude: &lng, Timezone: &tz,
	})
	if err != nil {
		t.Fatalf("创建父区域失败：%v", err)
	}
	child, err := w.SaveGeoRegion(&request.GeoRegionRequest{Name: &childName, ParentId: parent.Id})
	if err != nil {
		_ = w.DB.Where("`id` = ?", parent.Id).Delete(&model.GeoRegion{}).Error
		t.Fatalf("创建子区域失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", child.Id).Delete(&model.GeoRegion{}).Error
		_ = w.DB.Where("`id` = ?", parent.Id).Delete(&model.GeoRegion{}).Error
		w.DeleteCacheRegions()
	})

	gotLat, gotLng, gotTZ := w.RegionCoordinates(child.Id)
	if gotLat != lat || gotLng != lng || gotTZ != tz {
		t.Fatalf("子区域应继承父区域坐标/时区：lat=%v lng=%v tz=%q", gotLat, gotLng, gotTZ)
	}

	// 子区域自己填了坐标后，叶子优先于父级。
	ownLat, ownLng, ownTZ := 25.0, 119.0, "Asia/Tokyo"
	if _, err := w.SaveGeoRegion(&request.GeoRegionRequest{
		Id: child.Id, Latitude: &ownLat, Longitude: &ownLng, Timezone: &ownTZ,
	}); err != nil {
		t.Fatalf("更新子区域坐标失败：%v", err)
	}
	gotLat, gotLng, gotTZ = w.RegionCoordinates(child.Id)
	if gotLat != ownLat || gotLng != ownLng || gotTZ != ownTZ {
		t.Fatalf("叶子坐标应优先于父级：lat=%v lng=%v tz=%q", gotLat, gotLng, gotTZ)
	}
}

// TestBackfillRegionSeedCoordinatesOnlyFillsEmpty 锁定老站坐标回填：
// 空坐标按种子补齐，已有自定义坐标不被覆盖。
func TestBackfillRegionSeedCoordinatesOnlyFillsEmpty(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	city1 := w.GetRegionById(350200) // 厦门市（种子带坐标）
	city2 := w.GetRegionById(350100) // 福州市
	if city1 == nil || city2 == nil {
		t.Skip("测试库没有厦门市/福州市种子，跳过")
	}
	if _, err := w.BackfillRegionSeedCoordinates(); err != nil {
		t.Fatalf("首次回填失败：%v", err)
	}
	seed, err := config.RegionSeeds()
	if err != nil {
		t.Fatalf("读取种子失败：%v", err)
	}
	var wantLat, wantLng float64
	for _, r := range seed.Regions {
		if r.Id == 350200 {
			wantLat, wantLng = r.Latitude, r.Longitude
			break
		}
	}
	if wantLat == 0 || wantLng == 0 {
		t.Fatal("种子里厦门市缺少坐标")
	}

	var old1, old2 model.GeoRegion
	if err := w.DB.Where("`id` = ?", 350200).Take(&old1).Error; err != nil {
		t.Fatalf("读取厦门市行失败：%v", err)
	}
	if err := w.DB.Where("`id` = ?", 350100).Take(&old2).Error; err != nil {
		t.Fatalf("读取福州市行失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", 350200).
			Updates(map[string]interface{}{"latitude": old1.Latitude, "longitude": old1.Longitude}).Error
		_ = w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", 350100).
			Updates(map[string]interface{}{"latitude": old2.Latitude, "longitude": old2.Longitude}).Error
		w.DeleteCacheRegions()
	})

	// 厦门市清空、福州市写入自定义坐标，模拟「老站空坐标 + 用户改过的坐标」。
	if err := w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", 350200).
		Updates(map[string]interface{}{"latitude": 0, "longitude": 0}).Error; err != nil {
		t.Fatalf("清空厦门市坐标失败：%v", err)
	}
	const customLat, customLng = 12.345678, 56.789012
	if err := w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", 350100).
		Updates(map[string]interface{}{"latitude": customLat, "longitude": customLng}).Error; err != nil {
		t.Fatalf("写入福州市自定义坐标失败：%v", err)
	}
	w.DeleteCacheRegions()

	updated, err := w.BackfillRegionSeedCoordinates()
	if err != nil {
		t.Fatalf("回填失败：%v", err)
	}
	if updated != 1 {
		t.Errorf("应只回填 1 条空坐标，实际 %d", updated)
	}
	got1 := w.GetRegionById(350200)
	if got1 == nil || got1.Latitude != wantLat || got1.Longitude != wantLng {
		t.Fatalf("厦门市空坐标未按种子回填：%+v", got1)
	}
	got2 := w.GetRegionById(350100)
	if got2 == nil || got2.Latitude != customLat || got2.Longitude != customLng {
		t.Fatalf("福州市自定义坐标被回填覆盖：%+v", got2)
	}
}

// TestBatchPlaceRequestInheritsRegionCoordinates 锁定批量建站的新分站会带出区域坐标。
func TestBatchPlaceRequestInheritsRegionCoordinates(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	if _, err := w.BackfillRegionSeedCoordinates(); err != nil {
		t.Fatalf("回填坐标失败：%v", err)
	}
	if w.GetRegionById(350203) == nil || w.GetRegionById(350200) == nil {
		t.Skip("测试库没有厦门市区划种子，跳过")
	}
	wantLat, wantLng, _ := w.RegionCoordinates(350200)
	if wantLat == 0 || wantLng == 0 {
		t.Fatal("厦门市种子坐标缺失")
	}

	// 思明区本身不带坐标，应沿父链继承厦门市坐标。
	req := w.batchPlaceRequest(&response.PlaceBatchItem{
		RegionId:   350203,
		RegionName: "思明区",
		BizId:      1,
		BizName:    "测试业务",
		UrlToken:   "siming-test",
		Level:      2,
	}, "", false)
	if req.Latitude == nil || req.Longitude == nil {
		t.Fatal("批量建站请求没有继承区域坐标")
	}
	if math.Abs(*req.Latitude-wantLat) > 1e-6 || math.Abs(*req.Longitude-wantLng) > 1e-6 {
		t.Errorf("继承坐标 = %v,%v，期望 %v,%v", *req.Latitude, *req.Longitude, wantLat, wantLng)
	}

	// 没有关联区域的清单项不应凭空带坐标。
	empty := w.batchPlaceRequest(&response.PlaceBatchItem{RegionId: 0, BizId: 1}, "", false)
	if empty.Latitude != nil || empty.Longitude != nil {
		t.Errorf("无区域的分站不应带坐标：lat=%v lng=%v", empty.Latitude, empty.Longitude)
	}
}

// TestPlaceJsonLdGeoCoordinatesFallbackAndOverride 锁定分站 JSON-LD 的坐标优先级：
// 分站自身坐标 → 所属区域继承坐标。
func TestPlaceJsonLdGeoCoordinatesFallbackAndOverride(t *testing.T) {
	env := newPlaceJsonLdTestEnv(t)
	w := env.w
	if _, err := w.BackfillRegionSeedCoordinates(); err != nil {
		t.Fatalf("回填坐标失败：%v", err)
	}
	regionLat, regionLng, _ := w.RegionCoordinates(env.place.RegionId)
	if regionLat == 0 || regionLng == 0 {
		t.Fatal("测试分站所属区域缺少坐标，无法验证 JSON-LD 回退链")
	}
	canonical := "https://jsonld.example.com/siming-jsonld-geo/"
	node := w.buildPlaceLocalBusinessJsonLd(env.place, canonical)
	geo, ok := node["geo"].(iris.Map)
	if !ok {
		t.Fatalf("分站 JSON-LD 缺少 geo 节点：%#v", node)
	}
	if geo["@type"] != "GeoCoordinates" {
		t.Errorf("geo.@type = %v, want GeoCoordinates", geo["@type"])
	}
	gotLat, _ := geo["latitude"].(float64)
	gotLng, _ := geo["longitude"].(float64)
	if math.Abs(gotLat-regionLat) > 1e-6 || math.Abs(gotLng-regionLng) > 1e-6 {
		t.Errorf("geo 未回落到区域坐标：got=%v,%v want=%v,%v", gotLat, gotLng, regionLat, regionLng)
	}

	// 分站自身填了坐标时优先使用分站坐标。
	oldLat, oldLng := env.place.Latitude, env.place.Longitude
	t.Cleanup(func() {
		env.place.Latitude, env.place.Longitude = oldLat, oldLng
	})
	env.place.Latitude, env.place.Longitude = 31.2304, 121.4737
	node = w.buildPlaceLocalBusinessJsonLd(env.place, canonical)
	geo, ok = node["geo"].(iris.Map)
	if !ok {
		t.Fatalf("分站坐标覆盖后缺少 geo 节点：%#v", node)
	}
	if geo["latitude"] != 31.2304 || geo["longitude"] != 121.4737 {
		t.Errorf("分站自身坐标未优先：geo=%#v", geo)
	}
}
