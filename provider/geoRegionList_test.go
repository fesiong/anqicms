package provider

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 区域库列表要能把停用行也列出来（管理端「树 + 停用开关」需要），
// 但 status=1 仍只返回启用项，status=0 表示不限。
func TestListRegionChildrenRespectsStatus(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	region := w.GetRegionById(350203) // 思明区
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

	contains := func(list []*model.GeoRegion, id uint) bool {
		for _, r := range list {
			if r.Id == id {
				return true
			}
		}
		return false
	}

	enabled := w.ListRegionChildren(350200, 1)
	if contains(enabled, region.Id) {
		t.Error("status=1 不应返回已停用区域")
	}
	all := w.ListRegionChildren(350200, 0)
	if !contains(all, region.Id) {
		t.Error("status=0 应返回全部区域（含停用）")
	}
	disabled := w.ListRegionChildren(350200, 2)
	if !contains(disabled, region.Id) {
		t.Error("status=2 应返回停用区域")
	}
	// 前台取数口径不变：GetRegionChildren 仍只认启用项
	if contains(w.GetRegionChildren(350200), region.Id) {
		t.Error("GetRegionChildren 仍必须只返回启用项")
	}
}

// 区域列表默认参数按规格只列启用项（status 缺省 = 1）；
// 显式 status=0 才不限。这里锁住 handler 里的默认值来源，避免被顺手改回 0。
func TestRegionListDefaultsToEnabled(t *testing.T) {
	src := readFuncSourceByName(t, "../controller/manageController/pluginPlaceGeo.go", "PluginPlaceRegionList")
	if !strings.Contains(src, "status := uint(1)") {
		t.Error("PluginPlaceRegionList 的 status 缺省值应为 1（只列启用）")
	}
	if !strings.Contains(src, "ListRegionChildren(parentId, status)") {
		t.Error("PluginPlaceRegionList 应按 status 调用 ListRegionChildren")
	}
}

// 自定义区域的 id 必须从 1000000 起递增分配：写死 1000000 会让第二个
// 自定义区域直接撞主键，后台区域库管理页连续新增就会失败。
func TestSaveGeoRegionAllocatesDistinctCustomIds(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	suffix := time.Now().UnixNano()
	name1 := fmt.Sprintf("自定义测试区%d", suffix%10000000)
	name2 := fmt.Sprintf("自定义测试区%d", (suffix+1)%10000000)
	created := make([]uint, 0, 2)
	defer func() {
		for _, id := range created {
			_ = w.DB.Where("`id` = ?", id).Delete(&model.GeoRegion{}).Error
		}
		w.DeleteCacheRegions()
	}()

	r1, err := w.SaveGeoRegion(&request.GeoRegionRequest{Name: &name1})
	if err != nil {
		t.Fatalf("创建第一个自定义区域失败：%v", err)
	}
	created = append(created, r1.Id)
	if r1.Id < 1000000 {
		t.Errorf("自定义区域 id 应从 1000000 起，实际 %d", r1.Id)
	}
	r2, err := w.SaveGeoRegion(&request.GeoRegionRequest{Name: &name2})
	if err != nil {
		t.Fatalf("创建第二个自定义区域失败：%v", err)
	}
	created = append(created, r2.Id)
	if r2.Id < 1000000 {
		t.Errorf("自定义区域 id 应从 1000000 起，实际 %d", r2.Id)
	}
	if r2.Id == r1.Id {
		t.Errorf("连续新建的自定义区域 id 重复：%d", r1.Id)
	}
}

// 区域列表接口必须支持 all=1 全量扁平查询：
// 批量建站区域选择器要靠它一次拿全部启用区域，才能做父子级联与全选/反选。
func TestRegionListSupportsAllParam(t *testing.T) {
	src := readFuncSourceByName(t, "../controller/manageController/pluginPlaceGeo.go", "PluginPlaceRegionList")
	if !strings.Contains(src, "URLParamIntDefault(\"all\", 0)") {
		t.Error("PluginPlaceRegionList 必须读取 all 查询参数")
	}
	if !strings.Contains(src, "SearchRegions(keyword, level, status)") {
		t.Error("all=1 时应走 SearchRegions 返回全部启用区域")
	}
}
