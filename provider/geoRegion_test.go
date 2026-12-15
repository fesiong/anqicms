package provider

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// TestRegionSeedsAreSelfConsistent 锁定内置区域种子自身的完整性。
//
// 种子一旦出现父链断裂或层级错乱，批量建站就会建出"没有市"的区县分站，
// 而这类问题在后台看列表完全正常，只有前台 TDK 才是乱的。
func TestRegionSeedsAreSelfConsistent(t *testing.T) {
	seed, err := config.RegionSeeds()
	if err != nil {
		t.Fatalf("读取区域种子失败：%v", err)
	}
	if len(seed.Regions) < 1000 {
		t.Fatalf("区域种子只有 %d 条，明显不完整（省市县应有数千条）", len(seed.Regions))
	}

	byId := make(map[int]config.RegionSeedItem, len(seed.Regions))
	for _, r := range seed.Regions {
		if _, dup := byId[r.Id]; dup {
			t.Fatalf("区域种子 id 重复：%d", r.Id)
		}
		byId[r.Id] = r
	}

	levels := map[int]int{}
	for _, r := range seed.Regions {
		levels[r.Level]++
		if r.Name == "" {
			t.Errorf("区域种子存在空名称（id=%d）", r.Id)
		}
		if r.ParentId == 0 {
			if r.Level != 1 {
				t.Errorf("根节点 %s 的层级应为 1，实际 %d", r.Name, r.Level)
			}
			continue
		}
		parent, ok := byId[r.ParentId]
		if !ok {
			t.Errorf("区域 %s（id=%d）的父节点 %d 不存在，父链断裂", r.Name, r.Id, r.ParentId)
			continue
		}
		if parent.Level >= r.Level {
			t.Errorf("区域 %s（level=%d）的父节点 %s（level=%d）层级不高于它，父子层级错乱",
				r.Name, r.Level, parent.Name, parent.Level)
		}
	}
	if levels[1] < 20 {
		t.Errorf("省级条目只有 %d 条，明显不完整", levels[1])
	}
	if levels[3] < 2000 {
		t.Errorf("区县级条目只有 %d 条，明显不完整", levels[3])
	}
}

// TestRegionPinyinStripsAdminSuffix 锁定区域短拼音口径。
//
// 分站子域名用的是短拼音（siming-xiamen），不是全拼带行政后缀（simingqu）。
// 口径错了会导致子域名变成 "simingqu-jdxjd"，与对标形态不符。
//
// 注意：这里只测非多音字。内置拼音库对多音字取默认读音（厦门→shamen），
// 种子数据里的拼音是用多音字正确的字典离线生成后随种子走的（见下一个测试）。
func TestRegionPinyinStripsAdminSuffix(t *testing.T) {
	cases := map[string]string{
		"思明区": "siming",
		"海淀区": "haidian",
		"武义县": "wuyi",
		"玄武区": "xuanwu",
	}
	for name, want := range cases {
		got, abbr := regionPinyin(name)
		if got != want {
			t.Errorf("区域 %q 的短拼音期望 %q，实际 %q", name, want, got)
		}
		if abbr == "" {
			t.Errorf("区域 %q 的首字母为空", name)
		}
	}
}

// TestRegionSeedPinyinIsAccurate 锁定种子里的拼音质量。
//
// 内置拼音库对多音字取默认读音：厦门→shamen、朝阳→zhaoyang（应为 chaoyang）。
// 种子里的拼音是离线用多音字正确的字典生成的，随种子走 —— 这直接决定
// 分站子域名长什么样，必须保证准确。
func TestRegionSeedPinyinIsAccurate(t *testing.T) {
	seed, err := config.RegionSeeds()
	if err != nil {
		t.Fatalf("读取区域种子失败：%v", err)
	}
	byName := make(map[string]config.RegionSeedItem, len(seed.Regions))
	for _, r := range seed.Regions {
		byName[r.Name] = r
	}
	cases := map[string]string{
		"厦门市": "xiamen",
		"思明区": "siming",
		"北京市": "beijing",
		"重庆市": "chongqing",
		"海淀区": "haidian",
	}
	for name, want := range cases {
		r, ok := byName[name]
		if !ok {
			t.Errorf("种子里找不到 %s", name)
			continue
		}
		if r.Pinyin != want {
			t.Errorf("区域 %s 的种子拼音期望 %q，实际 %q", name, want, r.Pinyin)
		}
		if r.PinyinAbbr == "" {
			t.Errorf("区域 %s 的种子首字母为空", name)
		}
	}
}

// TestImportRegionSeedsIsIdempotent 锁定种子导入的幂等性。
//
// 导入必须只补缺失 id、绝不覆盖已有行 —— 用户在后台改过的区域名、
// 停用过的区域，升级后要原样还在。
func TestImportRegionSeedsIsIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)

	// 先确保表在
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}

	first, err := w.ImportRegionSeeds()
	if err != nil {
		t.Fatalf("首次导入失败：%v", err)
	}

	second, err := w.ImportRegionSeeds()
	if err != nil {
		t.Fatalf("二次导入失败：%v", err)
	}
	if second != 0 {
		t.Errorf("二次导入应新增 0 条，实际新增 %d 条：导入不幂等", second)
	}
	_ = first

	// 改一行名字，再导入，必须不被覆盖
	region := w.GetRegionById(350203) // 思明区
	if region == nil {
		t.Skip("区域库没有思明区（未导入），跳过")
	}
	oldName := region.Name
	const customName = "思明区-已改名"
	if err := w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", region.Id).
		Update("name", customName).Error; err != nil {
		t.Fatalf("改区域名失败：%v", err)
	}
	w.DeleteCacheRegions()
	defer func() {
		_ = w.DB.Model(&model.GeoRegion{}).Where("`id` = ?", region.Id).Update("name", oldName).Error
		w.DeleteCacheRegions()
	}()

	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("三次导入失败：%v", err)
	}
	got := w.GetRegionById(region.Id)
	if got == nil {
		t.Fatal("区域导入后消失")
	}
	if got.Name != customName {
		t.Errorf("导入覆盖了用户改名：期望 %q，实际 %q", customName, got.Name)
	}
}

// TestGetRegionPathResolvesParentChain 锁定父链解析。
//
// 直辖市（北京/上海/天津/重庆）没有「市」这一层，区县的父链是
// [市, 区县]；普通省份是 [省, 市, 区县]。两种形态都要能解析出来。
func TestGetRegionPathResolvesParentChain(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}

	// 普通省份：福建省 → 厦门市 → 思明区
	path := w.GetRegionPath(350203)
	if len(path) != 3 {
		t.Fatalf("思明区父链应有 3 级（省/市/区县），实际 %d 级：%v", len(path), names(path))
	}
	if path[0].Name != "福建省" || path[1].Name != "厦门市" || path[2].Name != "思明区" {
		t.Errorf("思明区父链不正确：%v", names(path))
	}

	// 直辖市：北京东城区 → [北京市, 东城区]
	path = w.GetRegionPath(110101)
	if len(path) != 2 {
		t.Fatalf("东城区父链应有 2 级（直辖市/区县），实际 %d 级：%v", len(path), names(path))
	}
	if path[0].Name != "北京市" || path[1].Name != "东城区" {
		t.Errorf("东城区父链不正确：%v", names(path))
	}
	if path[0].IsCity != 1 {
		t.Error("直辖市节点必须标记 is_city=1，否则「市」这一级取不到")
	}
}

// TestDisabledRegionHiddenFromChildren 锁定停用语义。
//
// 停用的区域不该再出现在下级列表里（新建分站选不到它），
// 但也不能从库里删掉（历史分站还引用着它）。
func TestDisabledRegionHiddenFromChildren(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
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

	for _, child := range w.GetRegionChildren(350200) {
		if child.Id == region.Id {
			t.Error("已停用的区域仍出现在下级列表里")
		}
	}
	// 行本身还在（历史分站还要引用它）
	if w.GetRegionById(region.Id) == nil {
		t.Error("停用不等于删除：区域行必须保留")
	}
}

// names 便于失败信息里打印父链。
func names(path []*model.GeoRegion) []string {
	out := make([]string, 0, len(path))
	for _, r := range path {
		out = append(out, r.Name)
	}
	return out
}

// TestRegionIndexNeverQueriesRecursively 锁定父链解析不走递归查库。
//
// GetRegionPath 在生成 TDK、拼 llms.txt 时会被高频调用，
// 每次递归查库会把分站页面渲染拖垮 —— 索引就是为了消掉这个查询。
func TestRegionIndexNeverQueriesRecursively(t *testing.T) {
	src := readFuncSourceByName(t, "geoRegion.go", "GetRegionPath")
	if !strings.Contains(src, "regionIndex()") {
		t.Error("GetRegionPath 必须走内存索引")
	}
	if strings.Contains(src, "w.DB.") {
		t.Error("GetRegionPath 里出现了数据库查询：父链解析必须只走内存索引")
	}
}
