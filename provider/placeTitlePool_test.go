package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// B13 标题池护栏（R-802）：业务线 Keyword + 关键词库生成，全站唯一分配。
func TestPlaceTitlePoolGenerateAndAllocateUnique(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建区域库表失败：%v", err)
	}
	if err := w.ensurePlaceColumns(); err != nil {
		t.Fatalf("补 places 列失败：%v", err)
	}
	if err := w.ensureAiArticlePlanPlaceColumn(); err != nil {
		t.Fatalf("补写作计划 place 维度失败：%v", err)
	}
	if !w.DB.Migrator().HasTable(&model.AiArticlePlan{}) {
		t.Skip("测试库无 ai_article_plans 表，跳过")
	}

	suffix := time.Now().UnixNano() % 1000000
	titleA := fmt.Sprintf("合成分站标题A-%d", suffix)
	titleB := fmt.Sprintf("合成分站标题B-%d", suffix)
	titleC := fmt.Sprintf("关键词库标题C-%d", suffix)
	code := fmt.Sprintf("tl%d", suffix)
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       library.Ptr("标题池测试业务线"),
		PinyinCode: library.Ptr(code),
		Keyword:    library.Ptr(titleA + "," + titleB + "，" + titleA), // 重复项应去重
	})
	if err != nil {
		t.Fatalf("新建业务线失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`keyword` in ?", []string{titleA, titleB, titleC}).Delete(&model.AiArticlePlan{}).Error
		_ = w.DB.Model(&model.Keyword{}).Where("`title` in ?", []string{titleA, titleB, titleC}).
			UpdateColumn("last_time", 0).Error
		_ = w.DB.Unscoped().Where("`title` in ?", []string{titleA, titleB, titleC}).Delete(&model.Keyword{}).Error
		_ = w.DB.Unscoped().Where("`id` = ?", biz.Id).Delete(&model.GeoBusiness{}).Error
	})

	kw := &model.Keyword{Title: titleC, Status: 1}
	if err := w.SaveKeyword(kw); err != nil {
		t.Fatalf("创建关键词库行失败：%v", err)
	}
	// 关键词库里重复放一个业务线词，验证标题池去重。
	dupKw := &model.Keyword{Title: titleA, Status: 1}
	if err := w.SaveKeyword(dupKw); err != nil {
		t.Fatalf("创建重复关键词行失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` in ?", []uint{kw.Id, dupKw.Id}).Delete(&model.Keyword{}).Error
	})

	pool := w.GetPlaceTitlePool(biz.Id)
	wantPrefix := []string{titleA, titleB}
	if len(pool) < 3 {
		t.Fatalf("标题池候选过少：%#v", pool)
	}
	if pool[0] != wantPrefix[0] || pool[1] != wantPrefix[1] {
		t.Fatalf("标题池顺序应稳定为业务线词在前：%#v", pool)
	}
	countA := 0
	hasC := false
	for _, title := range pool {
		if title == titleA {
			countA++
		}
		if title == titleC {
			hasC = true
		}
	}
	if countA != 1 {
		t.Fatalf("标题池应去重，%s 出现 %d 次", titleA, countA)
	}
	if !hasC {
		t.Fatalf("标题池缺少站点关键词库标题 %s：%#v", titleC, pool)
	}

	now := time.Now().Unix()
	place1 := &model.Place{Title: fmt.Sprintf("标题池分站1-%d", suffix), UrlToken: fmt.Sprintf("tp1-%d", suffix),
		BizId: biz.Id, Status: config.ContentStatusOK, PublishedAt: now}
	place2 := &model.Place{Title: fmt.Sprintf("标题池分站2-%d", suffix), UrlToken: fmt.Sprintf("tp2-%d", suffix),
		BizId: biz.Id, Status: config.ContentStatusOK, PublishedAt: now}
	for _, p := range []*model.Place{place1, place2} {
		if err := w.DB.Create(p).Error; err != nil {
			t.Fatalf("创建测试分站失败：%v", err)
		}
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` in ?", []uint{place1.Id, place2.Id}).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})

	plan1, err := w.AllocatePlaceTitle(&request.PlaceTitleAllocateRequest{PlaceId: place1.Id, Title: titleA})
	if err != nil {
		t.Fatalf("首次分配应成功：%v", err)
	}
	if plan1.PlaceId != place1.Id || plan1.Keyword != titleA || plan1.Type != config.AiArticleTypeGenerate {
		t.Fatalf("写作计划 place 维度不正确：%#v", plan1)
	}
	if kwRow, err := w.GetKeywordByTitle(titleA); err != nil || kwRow.LastTime == 0 {
		t.Fatalf("分配后关键词库应记录占用时间，实际 err=%v row=%#v", err, kwRow)
	}

	// 同标题重复分配（同分站 / 跨分站）都必须拒绝。
	if _, err := w.AllocatePlaceTitle(&request.PlaceTitleAllocateRequest{PlaceId: place1.Id, Title: titleA}); err == nil {
		t.Fatal("同一分站重复分配同一标题必须拒绝")
	}
	if _, err := w.AllocatePlaceTitle(&request.PlaceTitleAllocateRequest{PlaceId: place2.Id, Title: titleA}); err == nil {
		t.Fatal("跨分站重复分配同一标题必须拒绝（全站唯一，一词一页）")
	}
	// 不在标题池里的标题拒绝。
	if _, err := w.AllocatePlaceTitle(&request.PlaceTitleAllocateRequest{PlaceId: place1.Id, Title: "不在标题池的词"}); err == nil {
		t.Fatal("不在标题池中的标题必须拒绝")
	}
	available := w.GetAvailablePlaceTitles(biz.Id)
	for _, title := range available {
		if title == titleA {
			t.Fatalf("已分配标题 %s 不应再出现在可分配列表：%#v", titleA, available)
		}
	}

	// 第二个标题可分配给另一个分站。
	plan2, err := w.AllocatePlaceTitle(&request.PlaceTitleAllocateRequest{PlaceId: place2.Id, Title: titleB})
	if err != nil {
		t.Fatalf("分配第二个标题失败：%v", err)
	}
	if plan2.PlaceId != place2.Id || plan2.Keyword != titleB {
		t.Fatalf("第二个写作计划不正确：%#v", plan2)
	}

	// 反向对照：清掉分配记录与占用时间后，同一标题应可重新分配（证明上面的失败确实由分配记录导致）。
	if err := w.DB.Unscoped().Where("`id` = ?", plan1.Id).Delete(&model.AiArticlePlan{}).Error; err != nil {
		t.Fatalf("清理分配记录失败：%v", err)
	}
	if err := w.DB.Model(&model.Keyword{}).Where("`title` = ?", titleA).UpdateColumn("last_time", 0).Error; err != nil {
		t.Fatalf("清理关键词占用时间失败：%v", err)
	}
	if _, err := w.AllocatePlaceTitle(&request.PlaceTitleAllocateRequest{PlaceId: place2.Id, Title: titleA}); err != nil {
		t.Fatalf("清理分配记录后重新分配应成功（反向对照）：%v", err)
	}
}
