package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 模板 archiveList / API 列表的 placeId 默认按 child=true 聚合当前分站及全部
// 启用下级分站，统一排序、分页和计数；child=false 时仍只取当前分站内容。
func TestApiGetArchivesPlaceChildAggregation(t *testing.T) {
	w := newZeroValueTestSite(t)
	biz := uniqueTestBizId()
	suffix := time.Now().UnixNano()

	makePlace := func(title string, parentId uint, status uint) *model.Place {
		p := &model.Place{
			Title:    fmt.Sprintf("%s-%d", title, suffix),
			UrlToken: fmt.Sprintf("agg-%s-%d", title, suffix),
			BizId:    biz,
			ParentId: parentId,
			Status:   status,
		}
		if err := w.DB.Create(p).Error; err != nil {
			t.Skipf("测试库无 places 表，跳过：%v", err)
		}
		return p
	}

	province := makePlace("province", 0, config.ContentStatusOK)
	childA := makePlace("city-a", province.Id, config.ContentStatusOK)
	childB := makePlace("city-b", province.Id, config.ContentStatusOK)
	grandchild := makePlace("district", childA.Id, config.ContentStatusOK)
	disabledChild := makePlace("disabled", province.Id, 0)
	unrelated := makePlace("unrelated", 0, config.ContentStatusOK)
	placeIds := []uint{province.Id, childA.Id, childB.Id, grandchild.Id, disabledChild.Id, unrelated.Id}

	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`place_id` IN (?)", placeIds).Delete(&model.Archive{}).Error
		_ = w.DB.Unscoped().Where("`id` IN (?)", placeIds).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	makeArchive := func(title string, placeId uint) {
		a := &model.Archive{
			Title:    fmt.Sprintf("%s-%d", title, suffix),
			UrlToken: fmt.Sprintf("agg-%s-%d", title, suffix),
			PlaceId:  placeId,
		}
		if err := w.DB.Create(a).Error; err != nil {
			t.Fatalf("创建测试文章失败：%v", err)
		}
	}
	makeArchive("province", province.Id)
	makeArchive("city-a", childA.Id)
	makeArchive("city-b", childB.Id)
	makeArchive("district", grandchild.Id)
	makeArchive("disabled", disabledChild.Id)
	makeArchive("unrelated", unrelated.Id)

	// 仅验证聚合链路：先确认 GetSubPlaceIds 的遍历结果。
	subIds := w.GetSubPlaceIds(province.Id, nil)
	wantSub := map[uint]bool{childA.Id: true, childB.Id: true, grandchild.Id: true}
	if len(subIds) != len(wantSub) {
		t.Fatalf("子分站 = %v，期望 %v（不含禁用/无关分站）", subIds, wantSub)
	}
	for _, id := range subIds {
		if !wantSub[id] {
			t.Errorf("子分站包含意外 ID %d", id)
		}
	}

	// child=true：父站 + 子站 + 孙站统一分页，禁用子站与无关分站不进入列表。
	first, total := w.ApiGetArchives(&request.ApiArchiveListRequest{
		Type:    "page",
		PlaceId: int64(province.Id),
		Child:   true,
		Order:   "archives.id asc",
		Page:    1,
		Limit:   2,
	})
	if total != 4 {
		t.Fatalf("聚合 total = %d，期望 4", total)
	}
	if len(first) != 2 {
		t.Fatalf("第 1 页条数 = %d，期望 2", len(first))
	}
	if first[0].PlaceId != province.Id || first[1].PlaceId != childA.Id {
		t.Errorf("第 1 页分站顺序 = %d,%d，期望 %d,%d", first[0].PlaceId, first[1].PlaceId, province.Id, childA.Id)
	}
	second, total2 := w.ApiGetArchives(&request.ApiArchiveListRequest{
		Type:    "page",
		PlaceId: int64(province.Id),
		Child:   true,
		Order:   "archives.id asc",
		Page:    2,
		Limit:   2,
	})
	if total2 != 4 || len(second) != 2 {
		t.Fatalf("第 2 页 total=%d len=%d，期望 4/2", total2, len(second))
	}
	if second[0].PlaceId != childB.Id || second[1].PlaceId != grandchild.Id {
		t.Errorf("第 2 页分站 = %d,%d，期望 %d,%d", second[0].PlaceId, second[1].PlaceId, childB.Id, grandchild.Id)
	}

	// child=false：只返回当前分站内容（反向对照）。
	exact, exactTotal := w.ApiGetArchives(&request.ApiArchiveListRequest{
		Type:    "page",
		PlaceId: int64(province.Id),
		Child:   false,
		Order:   "archives.id asc",
		Page:    1,
		Limit:   10,
	})
	if exactTotal != 1 || len(exact) != 1 || exact[0].PlaceId != province.Id {
		t.Fatalf("child=false 返回 total=%d len=%d，期望仅父站 1 条", exactTotal, len(exact))
	}
}

func TestGetSubPlaceIdsCycleSafe(t *testing.T) {
	w := &Website{}
	places := []*model.Place{
		{Id: 1, ParentId: 2, Status: config.ContentStatusOK},
		{Id: 2, ParentId: 1, Status: config.ContentStatusOK},
		{Id: 3, ParentId: 2, Status: config.ContentStatusOK},
	}
	got := w.GetSubPlaceIds(1, places)
	if len(got) != 2 {
		t.Fatalf("环形父子关系遍历 = %v，期望 2 个后代且不死循环", got)
	}
}
