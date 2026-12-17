package provider

import (
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
)

// TestBackupDesignDataMaxLimitMatchesDoc 锁定备份条数上限与 controller 备注一致。
//
// design.go 的 BackupDesignData 备注写"最多备份前500条"，实现必须是同一个数，
// 否则注释与行为漂移（历史上一度是注释 500 / 代码 200）。
func TestBackupDesignDataMaxLimitMatchesDoc(t *testing.T) {
	src := readFuncSourceByName(t, "design.go", "BackupDesignData")
	if !strings.Contains(src, "var maxLimit = 500") {
		t.Error("BackupDesignData 的 maxLimit 必须是 500，与 controller 备注一致")
	}
	docFile := "../controller/manageController/design.go"
	docData, err := os.ReadFile(docFile)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", docFile, err)
	}
	if !strings.Contains(string(docData), "BackupDesignData 备份指定模板的演示数据（最多备份前500条") {
		t.Error("controller 的 BackupDesignData 备注必须写 500条，与实现一致")
	}
}

// TestBackupDesignDataIncludesStationGroup 锁定模板演示包必须带上城市分站站群数据。
//
// BackupDesignData 是模板演示数据（data.db）的唯一出口，漏写任何一类，
// 装了模板的站点就看不到站群效果。四类缺一不可：
//   - places：分站本体，且不能按 status 过滤（批量建站默认草稿态）；
//   - geoBusinesses：业务线，TDK 模板挂在它上面；
//   - geoRegions：区域引用子集（通过 selectBackupGeoRegions 取）；
//   - placePublishTasks：定量发布任务配置。
func TestBackupDesignDataIncludesStationGroup(t *testing.T) {
	src := readFuncSourceByName(t, "design.go", "BackupDesignData")
	for _, entry := range []string{
		`writeDataToZip("places"`,
		`writeDataToZip("geoBusinesses"`,
		`writeDataToZip("geoRegions"`,
		`writeDataToZip("placePublishTasks"`,
		"selectBackupGeoRegions(allRegions, places)",
	} {
		if !strings.Contains(src, entry) {
			t.Errorf("BackupDesignData 缺少 %s：演示包会漏掉站群数据", entry)
		}
	}

	// places 的查询不得再带 status 过滤：草稿态分站也是站群的一部分。
	placesIdx := strings.Index(src, "var places []model.Place")
	if placesIdx < 0 {
		t.Fatal("BackupDesignData 里找不到 places 查询")
	}
	placesStmt := src[placesIdx:]
	// 只取到 Find(&places) 为止，别把后面业务线的 status 过滤算进来。
	if end := strings.Index(placesStmt, "Find(&places)"); end > 0 {
		placesStmt = placesStmt[:end]
	}
	if strings.Contains(placesStmt, "`status` = 1") {
		t.Errorf("places 查询不得过滤 status——批量建的草稿分站必须进演示包：%s", strings.TrimSpace(placesStmt))
	}
}

// TestPublishTaskBackupConfigExcludesRuntimeState 锁定发布任务进演示包的配置视图。
//
// 游标（LastPlaceId）、发布计数、质检统计都是运行时状态，
// 一旦进演示包就会把源站进度带到目标站点。配置视图只能有六个字段。
func TestPublishTaskBackupConfigExcludesRuntimeState(t *testing.T) {
	src := readTypeSourceByName(t, "design.go", "backupPlacePublishTaskConfig")
	for _, field := range []string{
		"Id", "Name", "BizId", "PublishTime", "DailyCount", "Status",
	} {
		if !strings.Contains(src, field) {
			t.Errorf("backupPlacePublishTaskConfig 缺少配置字段 %s", field)
		}
	}
	for _, runtime := range []string{
		"TotalPublished", "LastPlaceId", "LastPublishTime", "ErrorCount",
		"QualityChecked", "QualityRejected", "RejectReasons",
	} {
		if strings.Contains(src, runtime) {
			t.Errorf("backupPlacePublishTaskConfig 含运行时字段 %s：会把源站进度带进演示包", runtime)
		}
	}
	if !strings.Contains(src, "json:\"id\"") || !strings.Contains(src, "json:\"status\"") {
		t.Error("backupPlacePublishTaskConfig 缺 json tag，恢复侧无法反序列化")
	}
}

// TestRestoreDesignDataWiresStationGroup 锁定恢复侧的对称分支与缓存清理。
//
// restoreSingleData 的 else 分支把未知 entry 当附件写盘，
// 所以备份侧每加一个 entry，这里必须有对应分支，否则会生成垃圾文件。
func TestRestoreDesignDataWiresStationGroup(t *testing.T) {
	src := readFuncSourceByName(t, "design.go", "restoreSingleData")
	for _, entry := range []string{
		`name == "geoBusinesses"`,
		`name == "geoRegions"`,
		`name == "placePublishTasks"`,
		`name == "places"`,
		`Table("place_publish_tasks")`, // 自定义结构体必须显式指定表名
	} {
		if !strings.Contains(src, entry) {
			t.Errorf("restoreSingleData 缺少 %s：恢复时会把该 entry 当附件写盘", entry)
		}
	}

	// places 恢复后必须清分站缓存，否则子域名解析仍读旧数据。
	placesIdx := strings.Index(src, `name == "places"`)
	placesBlock := src[placesIdx:]
	if end := strings.Index(placesBlock, `name == "geoBusinesses"`); end > 0 {
		placesBlock = placesBlock[:end]
	}
	if !strings.Contains(placesBlock, "DeleteCachePlaces()") {
		t.Error("places 恢复分支没有清分站缓存，子域名解析会读到旧数据")
	}

	regionsIdx := strings.Index(src, `name == "geoRegions"`)
	regionsBlock := src[regionsIdx:]
	if end := strings.Index(regionsBlock, `name == "placePublishTasks"`); end > 0 {
		regionsBlock = regionsBlock[:end]
	}
	if !strings.Contains(regionsBlock, "DeleteCacheRegions()") {
		t.Error("geoRegions 恢复分支没有清区域索引缓存，TDK 会用到旧区域名")
	}
}

// TestSelectBackupGeoRegions 锁定区域引用子集的纯逻辑：只带被引用的区域 + 完整父链，
// 无关区域不带，重复引用去重，脏数据成环不死循环。
func TestSelectBackupGeoRegions(t *testing.T) {
	// id: 1(省) → 2(市) → 3(区)；4 是无关省；5→6→5 是人为造的环。
	all := []model.GeoRegion{
		{Id: 1, Name: "省", ParentId: 0},
		{Id: 2, Name: "市", ParentId: 1},
		{Id: 3, Name: "区", ParentId: 2},
		{Id: 4, Name: "无关省", ParentId: 0},
		{Id: 5, Name: "环A", ParentId: 6},
		{Id: 6, Name: "环B", ParentId: 5},
	}
	places := []model.Place{
		{RegionId: 3},
		{RegionId: 2}, // 与 3 共享父链，用于验证去重
		{RegionId: 0}, // 手工分站，无区域
		{RegionId: 5}, // 成环，必须截断而不是死循环
	}

	got := selectBackupGeoRegions(all, places)
	ids := make(map[uint]bool, len(got))
	for _, r := range got {
		if ids[r.Id] {
			t.Errorf("区域 %d 重复出现", r.Id)
		}
		ids[r.Id] = true
	}
	for _, want := range []uint{1, 2, 3, 5, 6} {
		if !ids[want] {
			t.Errorf("缺少被引用的区域/祖先 %d（父链不完整会让 TDK 继承断链）", want)
		}
	}
	if ids[4] {
		t.Error("带了无关区域 4：演示包应尽量小")
	}

	// 空引用：一条都没有时返回空，方便调用方判断要不要写 zip entry。
	if got := selectBackupGeoRegions(all, []model.Place{{RegionId: 0}}); len(got) != 0 {
		t.Errorf("无区域引用时应返回空，实际 %d 条", len(got))
	}
}
