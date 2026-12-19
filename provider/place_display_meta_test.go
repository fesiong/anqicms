package provider

import (
	"testing"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/model"
)

// 分页/搜索分站列表只返回当页时，FillPlaceDisplayMeta 仍需补齐父级路径与模板继承，
// 且不能为了几个祖先把整个 places 表加载进内存缓存（大数据量下列表会卡住）。
func TestFillPlaceDisplayMetaLoadsAncestorsWithoutFullCache(t *testing.T) {
	w := newZeroValueTestSite(t)
	biz := uniqueTestBizId()
	parent := createPlaceRow(t, w, func(p *model.Place) {
		p.BizId = biz
		p.Title = "湖南省"
		p.Template = "place/hunan.html"
		p.IsInherit = 1
	})
	child := createPlaceRow(t, w, func(p *model.Place) {
		p.BizId = biz
		p.Title = "长沙市"
		p.ParentId = parent.Id
	})
	if err := w.DB.Model(&model.Place{}).Where("`id` = ?", parent.Id).
		Updates(map[string]interface{}{"template": "place/hunan.html", "is_inherit": 1}).Error; err != nil {
		t.Fatalf("更新父级模板失败：%v", err)
	}
	w.DeleteCachePlaces()

	places, total, err := w.ListPlacesPage(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("`id` = ?", child.Id)
	}, 1, 20)
	if err != nil || total != 1 || len(places) != 1 {
		t.Fatalf("分页查询失败：total=%d len=%d err=%v", total, len(places), err)
	}
	w.FillPlaceDisplayMeta(places, "(默认)", "(继承)")

	p := places[0]
	if len(p.Parents) != 1 || p.Parents[0].Id != parent.Id || p.Parents[0].Title != "湖南省" {
		t.Fatalf("父级路径未补齐：%+v", p.Parents)
	}
	if p.Template != "(继承)place/hunan.html" {
		t.Fatalf("模板继承未解析：%q", p.Template)
	}

	var cached []*model.Place
	if err := w.Cache.Get("places", &cached); err == nil && len(cached) > 0 {
		t.Fatal("FillPlaceDisplayMeta 不应加载全量分站缓存（GetCachePlaces）")
	}
}
