package provider

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// TestSaveGeoBusinessFillsTemplatePresets 锁定新建业务线时自动填 TDK 预设。
//
// 业务线的 TDK 模板是站群的地基：每个区县分站都套它。
// 如果新建时留空，模板就永远是空的，批量建站产出的分站全是无标题的页面。
func TestSaveGeoBusinessFillsTemplatePresets(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}

	code := fmt.Sprintf("t%d", time.Now().UnixNano()%1000000)
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       library.Ptr("测试业务线"),
		PinyinCode: library.Ptr(code),
		Keyword:    library.Ptr("测试关键词"),
	})
	if err != nil {
		t.Fatalf("新建业务线失败：%v", err)
	}
	defer func() {
		_ = w.DB.Unscoped().Delete(&model.GeoBusiness{}, biz.Id).Error
	}()

	if biz.TitleTpl == "" || biz.KeywordsTpl == "" || biz.DescTpl == "" {
		t.Errorf("新建业务线没有自动填 TDK 预设：title=%q keywords=%q desc=%q",
			biz.TitleTpl, biz.KeywordsTpl, biz.DescTpl)
	}
	// 预设里必须带分站变量，否则 TDK 与地区无关
	if !strings.Contains(biz.TitleTpl, "{city}") && !strings.Contains(biz.TitleTpl, "{district}") {
		t.Errorf("标题预设缺少地区变量：%q", biz.TitleTpl)
	}
	if biz.Status != 1 {
		t.Errorf("新建业务线默认应启用，实际 status=%d", biz.Status)
	}
}

// TestSaveGeoBusinessRejectsInvalidPinyinCode 锁定业务码校验。
//
// 业务码会进子域名（{区域}-{业务码}.主域），必须是合法的小写短码，
// 否则子域名不可用或可被劫持。
func TestSaveGeoBusinessRejectsInvalidPinyinCode(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	for _, bad := range []string{"Bad_Code", "有中文", "a b", strings.Repeat("x", 40)} {
		_, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
			Name:       library.Ptr("非法业务码"),
			PinyinCode: library.Ptr(bad),
		})
		if err == nil {
			t.Errorf("非法业务码 %q 必须被拒绝", bad)
		}
	}
}

// TestSaveGeoBusinessKeepsUnpassedFields 锁定 PATCH 语义。
//
// 业务线改了名字，关键词与 TDK 模板不能被清空 —— 清空后批量建站会产出
// 一批没有关键词的分站。
func TestSaveGeoBusinessKeepsUnpassedFields(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	code := fmt.Sprintf("k%d", time.Now().UnixNano()%1000000)
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       library.Ptr("原业务线"),
		PinyinCode: library.Ptr(code),
		Keyword:    library.Ptr("原关键词"),
	})
	if err != nil {
		t.Fatalf("新建业务线失败：%v", err)
	}
	defer func() {
		_ = w.DB.Unscoped().Delete(&model.GeoBusiness{}, biz.Id).Error
	}()

	updated, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Id:   biz.Id,
		Name: library.Ptr("新名字"),
	})
	if err != nil {
		t.Fatalf("修改业务线失败：%v", err)
	}
	if updated.Name != "新名字" {
		t.Errorf("名字没改成功：%q", updated.Name)
	}
	if updated.Keyword != "原关键词" {
		t.Errorf("只改名字时关键词被清空了：%q", updated.Keyword)
	}
	if updated.TitleTpl != biz.TitleTpl {
		t.Errorf("只改名字时标题模板被改了：%q", updated.TitleTpl)
	}
}

// TestDeleteGeoBusinessRefusesWhenPlacesUseIt 锁定删除保护。
//
// 业务线下面还挂着分站时不能删，否则那批分站会变成没有业务线的孤儿，
// TDK 回落链会突然变空。
func TestDeleteGeoBusinessRefusesWhenPlacesUseIt(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	code := fmt.Sprintf("d%d", time.Now().UnixNano()%1000000)
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       library.Ptr("待删业务线"),
		PinyinCode: library.Ptr(code),
	})
	if err != nil {
		t.Fatalf("新建业务线失败：%v", err)
	}
	defer func() {
		_ = w.DB.Unscoped().Delete(&model.GeoBusiness{}, biz.Id).Error
	}()

	// 挂一个分站上去
	place := &model.Place{
		Title:    "占位分站",
		UrlToken: "tmpbiz" + code,
		BizId:    biz.Id,
		Status:   1,
	}
	if err := w.DB.Create(place).Error; err != nil {
		t.Skipf("写入占位分站失败，跳过：%v", err)
	}
	defer func() {
		_ = w.DB.Unscoped().Delete(&model.Place{}, place.Id).Error
	}()

	used, err := w.DeleteGeoBusiness(biz.Id)
	if err == nil {
		t.Error("业务线下面还有分站时必须拒绝删除")
	}
	if used != 1 {
		t.Errorf("删除时应返回引用分站数 1，实际 %d", used)
	}
}
