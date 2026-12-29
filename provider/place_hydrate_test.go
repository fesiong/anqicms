package provider

import (
	"testing"

	"kandaoni.com/anqicms/model"
)

// TestHydratePlaceDetailLoadsContentAndExtra 护栏：分站详情渲染前必须能拿到
// 被 GetCachePlaces 省略的 content / extra。
//
// 背景：GetCachePlaces 为了内存占用 Omit("content", "extra")，而分站详情页模板
// （上一行的 placeDetail 标签、{{ place.Content }}）仍依赖这两个字段。
// 如果某次改动把 HydratePlaceDetail 去掉（或缓存瘦身扩大到别的调用方），
// 自定义字段会静默变成空块，这个测试会变红。
func TestHydratePlaceDetailLoadsContentAndExtra(t *testing.T) {
	w := newZeroValueTestSite(t)
	row := createPlaceRow(t, w, func(p *model.Place) {
		p.Content = "分站正文内容"
		p.Extra = model.ExtraData{"service_hotline": "400-000-0000"}
	})

	w.DeleteCachePlaces()
	cached := w.GetPlaceFromCache(row.Id)
	if cached == nil {
		t.Fatal("缓存未命中新建分站")
	}
	// 前置条件：缓存确实省略了大字段，否则本用例测不到补水逻辑。
	if cached.Content != "" || cached.Extra != nil {
		t.Fatalf("前置条件失败：缓存不应带出 content/extra，实际 content=%q extra=%v", cached.Content, cached.Extra)
	}

	full := w.HydratePlaceDetail(cached)
	if full == nil {
		t.Fatal("HydratePlaceDetail 返回 nil")
	}
	if full.Content != "分站正文内容" {
		t.Errorf("Content 未补齐，实际 %q", full.Content)
	}
	if got, _ := full.Extra["service_hotline"].(string); got != "400-000-0000" {
		t.Errorf("Extra 未补齐，实际 %v", full.Extra)
	}

	// 不得污染跨请求共享的缓存对象。
	if cached.Content != "" || cached.Extra != nil {
		t.Errorf("补水写回了缓存对象：content=%q extra=%v", cached.Content, cached.Extra)
	}

	// 幂等：已经带全量数据时原样返回，不再查库。
	if again := w.HydratePlaceDetail(full); again != full {
		t.Error("已补齐的分站不应再被拷贝/查库")
	}

	// 虚拟分站（Id=0）与 nil 不得触发查询或 panic。
	if got := w.HydratePlaceDetail(nil); got != nil {
		t.Error("nil 应原样返回")
	}
	virtual := &model.Place{IsVirtual: true, Title: "虚拟分站"}
	if got := w.HydratePlaceDetail(virtual); got != virtual {
		t.Error("虚拟分站应原样返回")
	}
}
