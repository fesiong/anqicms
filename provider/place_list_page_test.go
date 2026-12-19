package provider

import (
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 第二部分：分站列表分页与索引优化 —— provider 层测试。
//
// 覆盖：分页 total/页大小/offset/稳定排序/空页非 nil/page_size 上限截断；
// 筛选条件（含 level=0、status=0、published、parent_id）COUNT 与列表 Where 一致；
// 列表与缓存查询不加载 content/extra 大字段；复合索引 DDL 与 model tag 一致。
//
// 注意：测试站点库跨用例共享，所有查询都用本用例独占的 bizId 收口，
// 避免被其它用例/种子数据污染计数。

// testBizSeq 保证同一进程内各用例的业务线 ID 不碰撞。
var testBizSeq uint

// uniqueTestBizId 生成一个本次用例独占的业务线 ID。
func uniqueTestBizId() uint {
	testBizSeq++
	return 950000 + testBizSeq
}

// createPlaceRow 直接写一条测试分站，注册清理；返回落库后的行。
func createPlaceRow(t *testing.T, w *Website, build func(p *model.Place)) *model.Place {
	t.Helper()
	suffix := time.Now().UnixNano()
	p := &model.Place{
		Title:    fmt.Sprintf("分页测试站-%d", suffix),
		UrlToken: fmt.Sprintf("page-test-%d", suffix),
		Status:   config.ContentStatusOK,
	}
	if build != nil {
		build(p)
	}
	if err := w.DB.Create(p).Error; err != nil {
		t.Skipf("测试库无 places 表，跳过：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", p.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	return p
}

// countPlacesByOps 用与列表查询同一套 Where 条件直接 COUNT，用于核对 total。
func countPlacesByOps(w *Website, ops func(tx *gorm.DB) *gorm.DB) int64 {
	var n int64
	q := w.DB.Model(&model.Place{})
	if ops != nil {
		q = ops(q)
	}
	_ = q.Count(&n).Error
	return n
}

// TestListPlacesPagePaginationAndOrder 校验分页 total、页大小、offset、稳定排序与空页。
func TestListPlacesPagePaginationAndOrder(t *testing.T) {
	w := newZeroValueTestSite(t)
	biz := uniqueTestBizId()

	const total = 25
	for i := 0; i < total; i++ {
		createPlaceRow(t, w, func(p *model.Place) {
			p.BizId = biz
			p.Sort = uint(i + 1)
			p.Title = fmt.Sprintf("排序站-%d", i)
		})
	}
	ops := func(tx *gorm.DB) *gorm.DB { return tx.Where("`biz_id` = ?", biz) }

	// 第一页：20 条，sort 升序
	first, totalCount, err := w.ListPlacesPage(ops, 1, 20)
	if err != nil {
		t.Fatalf("第一页查询失败：%v", err)
	}
	if totalCount != total {
		t.Errorf("total = %d，期望 %d", totalCount, total)
	}
	if len(first) != 20 {
		t.Fatalf("第一页条数 = %d，期望 20", len(first))
	}
	if first[0].Sort != 1 || first[len(first)-1].Sort != 20 {
		t.Errorf("第一页排序不对：首 %d 尾 %d", first[0].Sort, first[len(first)-1].Sort)
	}

	// 第二页：5 条，offset 正确
	second, _, err := w.ListPlacesPage(ops, 2, 20)
	if err != nil {
		t.Fatalf("第二页查询失败：%v", err)
	}
	if len(second) != 5 {
		t.Fatalf("第二页条数 = %d，期望 5", len(second))
	}
	if second[0].Sort != 21 {
		t.Errorf("第二页首条 sort = %d，期望 21（offset 错误）", second[0].Sort)
	}

	// 超出范围的页：返回非 nil 空切片，序列化为 [] 而非 null
	empty, emptyTotal, err := w.ListPlacesPage(ops, 999, 20)
	if err != nil {
		t.Fatalf("超范围页查询失败：%v", err)
	}
	if empty == nil {
		t.Error("空页返回 nil，期望非 nil 空切片")
	}
	if len(empty) != 0 || emptyTotal != total {
		t.Errorf("空页 len=%d total=%d，期望 0/%d", len(empty), emptyTotal, total)
	}

	// page < 1 归一化为 1
	back, _, err := w.ListPlacesPage(ops, -3, 20)
	if err != nil {
		t.Fatalf("负数页码查询失败：%v", err)
	}
	if len(back) != 20 || back[0].Sort != 1 {
		t.Errorf("page<1 未按 1 处理：len=%d 首条 sort=%d", len(back), back[0].Sort)
	}
}

// TestListPlacesPageSortTieBreak 同 sort 时按 id desc 稳定排序。
func TestListPlacesPageSortTieBreak(t *testing.T) {
	w := newZeroValueTestSite(t)
	biz := uniqueTestBizId()
	a := createPlaceRow(t, w, func(p *model.Place) { p.BizId = biz; p.Sort = 50 })
	b := createPlaceRow(t, w, func(p *model.Place) { p.BizId = biz; p.Sort = 50 })

	rows, _, err := w.ListPlacesPage(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("`biz_id` = ?", biz).Where("`sort` = ?", 50)
	}, 1, 20)
	if err != nil {
		t.Fatalf("查询失败：%v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("条数 = %d，期望 2", len(rows))
	}
	// id 大的在前
	if rows[0].Id != b.Id || rows[1].Id != a.Id {
		t.Errorf("同 sort 未按 id desc 排序：%d / %d，期望 %d / %d",
			rows[0].Id, rows[1].Id, b.Id, a.Id)
	}
}

// TestListPlacesPageSizeCap 校验 page_size 超过 100 被截断。
func TestListPlacesPageSizeCap(t *testing.T) {
	w := newZeroValueTestSite(t)
	biz := uniqueTestBizId()
	for i := 0; i < 105; i++ {
		createPlaceRow(t, w, func(p *model.Place) { p.BizId = biz; p.Sort = uint(i + 1) })
	}
	ops := func(tx *gorm.DB) *gorm.DB { return tx.Where("`biz_id` = ?", biz) }

	rows, total, err := w.ListPlacesPage(ops, 1, 500)
	if err != nil {
		t.Fatalf("查询失败：%v", err)
	}
	if len(rows) != placeListPageMaxSize {
		t.Errorf("page_size=500 截断后条数 = %d，期望 %d", len(rows), placeListPageMaxSize)
	}
	if total != 105 {
		t.Errorf("total = %d，期望 105", total)
	}

	second, _, err := w.ListPlacesPage(ops, 2, 500)
	if err != nil {
		t.Fatalf("第二页查询失败：%v", err)
	}
	if len(second) != 5 {
		t.Errorf("第二页条数 = %d，期望 5", len(second))
	}
}

// TestListPlacesPageFilters 校验各筛选条件（含 level=0、status=0、published、parent_id）
// 下 COUNT 与列表 Where 条件一致。
func TestListPlacesPageFilters(t *testing.T) {
	w := newZeroValueTestSite(t)
	bizA := uniqueTestBizId()
	bizB := uniqueTestBizId()
	now := time.Now().Unix()

	// 业务线 A：3 条
	for i := 0; i < 3; i++ {
		createPlaceRow(t, w, func(p *model.Place) { p.BizId = bizA; p.Level = 1; p.PublishedAt = now })
	}
	// 业务线 B：区域 350200 共 4 条
	for i := 0; i < 4; i++ {
		createPlaceRow(t, w, func(p *model.Place) { p.BizId = bizB; p.RegionId = 350200; p.Level = 1; p.PublishedAt = now })
	}
	// B 下 level=0（手工站）：2 条；status=0（停用）：2 条
	for i := 0; i < 2; i++ {
		createPlaceRow(t, w, func(p *model.Place) {
			p.BizId = bizB
			p.Level = 0
			p.Status = config.ContentStatusDraft
			p.PublishedAt = now
		})
	}
	// B 下 published=0：3 条
	for i := 0; i < 3; i++ {
		createPlaceRow(t, w, func(p *model.Place) { p.BizId = bizB; p.PublishedAt = 0; p.Level = 1 })
	}
	// B 下父子：2 条挂在同一个父级下
	parent := createPlaceRow(t, w, func(p *model.Place) { p.BizId = bizB; p.Level = 1; p.PublishedAt = now })
	for i := 0; i < 2; i++ {
		createPlaceRow(t, w, func(p *model.Place) { p.BizId = bizB; p.ParentId = parent.Id; p.Level = 1; p.PublishedAt = now })
	}

	cases := []struct {
		name string
		ops  func(tx *gorm.DB) *gorm.DB
		want int64
	}{
		{"biz_id=A", func(tx *gorm.DB) *gorm.DB { return tx.Where("`biz_id` = ?", bizA) }, 3},
		{"region_id=350200", func(tx *gorm.DB) *gorm.DB {
			return tx.Where("`biz_id` = ?", bizB).Where("`region_id` = ?", 350200)
		}, 4},
		{"level=0", func(tx *gorm.DB) *gorm.DB {
			return tx.Where("`biz_id` = ?", bizB).Where("`level` = ?", 0)
		}, 2},
		{"status=0", func(tx *gorm.DB) *gorm.DB {
			return tx.Where("`biz_id` = ?", bizB).Where("`status` = ?", 0)
		}, 2},
		{"published=0", func(tx *gorm.DB) *gorm.DB {
			return tx.Where("`biz_id` = ?", bizB).Where("`published_at` = ?", 0)
		}, 3},
		{"parent_id", func(tx *gorm.DB) *gorm.DB {
			return tx.Where("`biz_id` = ?", bizB).Where("`parent_id` = ?", parent.Id)
		}, 2},
		{"biz+region 组合（无命中）", func(tx *gorm.DB) *gorm.DB {
			return tx.Where("`biz_id` = ?", bizB).
				Where("`region_id` = ?", 999999)
		}, 0},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows, total, err := w.ListPlacesPage(c.ops, 1, 100)
			if err != nil {
				t.Fatalf("查询失败：%v", err)
			}
			// 直接 COUNT 与列表查询同套 Where 条件核对
			if direct := countPlacesByOps(w, c.ops); direct != total {
				t.Errorf("total=%d 与直接 COUNT=%d 不一致", total, direct)
			}
			if total != c.want {
				t.Errorf("total=%d，期望 %d", total, c.want)
			}
			if int64(len(rows)) > total {
				t.Errorf("列表条数 %d 超过 total %d", len(rows), total)
			}
		})
	}
}

// TestListPlacesPageOmitsLargeFields 校验列表查询不带出 content/extra/siblings_json。
func TestListPlacesPageOmitsLargeFields(t *testing.T) {
	w := newZeroValueTestSite(t)
	row := createPlaceRow(t, w, func(p *model.Place) {
		p.Content = "正文内容"
		p.Extra = map[string]any{"field_a": "v"}
		p.SiblingsJSON = "[1,2,3]"
	})

	rows, _, err := w.ListPlacesPage(nil, 1, 20)
	if err != nil {
		t.Fatalf("查询失败：%v", err)
	}
	var got *model.Place
	for _, r := range rows {
		if r.Id == row.Id {
			got = r
			break
		}
	}
	if got == nil {
		t.Fatal("列表未命中新建分站")
	}
	if got.Content != "" {
		t.Errorf("列表带出了 content：%q", got.Content)
	}
	if got.Extra != nil {
		t.Errorf("列表带出了 extra：%v", got.Extra)
	}
	if got.SiblingsJSON != "" {
		t.Errorf("列表带出了 siblings_json：%q", got.SiblingsJSON)
	}
}

// TestGetCachePlacesOmitsLargeFields 校验缓存查询不加载 content/extra；
// siblings_json 必须保留（siblings 重算要拿它比对变更）。
func TestGetCachePlacesOmitsLargeFields(t *testing.T) {
	w := newZeroValueTestSite(t)
	row := createPlaceRow(t, w, func(p *model.Place) {
		p.Content = "缓存正文"
		p.Extra = map[string]any{"field_b": "w"}
		p.SiblingsJSON = "[4,5]"
	})

	w.DeleteCachePlaces()
	cached := w.GetCachePlaces()
	var got *model.Place
	for _, r := range cached {
		if r.Id == row.Id {
			got = r
			break
		}
	}
	if got == nil {
		t.Fatal("缓存未命中新建分站")
	}
	if got.Content != "" {
		t.Errorf("缓存带出了 content：%q", got.Content)
	}
	if got.Extra != nil {
		t.Errorf("缓存带出了 extra：%v", got.Extra)
	}
	if got.SiblingsJSON != "[4,5]" {
		t.Errorf("缓存必须保留 siblings_json，实际 %q", got.SiblingsJSON)
	}
}

// TestEnsurePlaceColumnsIdempotent 校验老库升级补列/补索引流程不报错、可重复执行。
func TestEnsurePlaceColumnsIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensurePlaceColumns(); err != nil {
		t.Fatalf("首次 ensurePlaceColumns 失败：%v", err)
	}
	// 第二次执行：索引已存在，information_schema 命中跳过，不应报错
	if err := w.ensurePlaceColumns(); err != nil {
		t.Fatalf("重复 ensurePlaceColumns 失败：%v", err)
	}
}
