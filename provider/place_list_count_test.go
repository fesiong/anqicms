package provider

import (
	"strings"
	"testing"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/model"
)

// 分站列表 total 预估/精确计数（口径同 archive 列表）测试。
// 通过注入 estimateFn 验证大表分支，避免测试依赖超大表。

func TestDecidePlaceListCount(t *testing.T) {
	cases := []struct {
		name          string
		estimated     int64
		requestExact  bool
		wantTotal     int64
		wantNeedExact bool
		wantExactOut  bool
	}{
		{"请求精确计数-估算值无关", 5000000, true, 0, true, true},
		{"请求精确计数-估算值很小", 1, true, 0, true, true},
		{"估算为0自动精确", 0, false, 0, true, true},
		{"估算低于阈值自动精确", placeListExactCountThreshold - 1, false, 0, true, true},
		{"估算正好等于阈值不回退", placeListExactCountThreshold, false, placeListExactCountThreshold, false, false},
		{"估算超过阈值采用估算", 5000000, false, 5000000, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			total, needExact, exactOut := decidePlaceListCount(c.estimated, c.requestExact)
			if total != c.wantTotal || needExact != c.wantNeedExact || exactOut != c.wantExactOut {
				t.Errorf("decidePlaceListCount(%d, %v) = (%d, %v, %v)，期望 (%d, %v, %v)",
					c.estimated, c.requestExact, total, needExact, exactOut,
					c.wantTotal, c.wantNeedExact, c.wantExactOut)
			}
		})
	}
}

func TestListPlacesPageWithCountExactBypassesEstimate(t *testing.T) {
	w := newZeroValueTestSite(t)
	biz := uniqueTestBizId()
	for i := 0; i < 3; i++ {
		createPlaceRow(t, w, func(p *model.Place) {
			p.BizId = biz
			p.Sort = uint(i + 1)
		})
	}
	ops := func(tx *gorm.DB) *gorm.DB { return tx.Where("`biz_id` = ?", biz) }

	called := false
	places, total, exactOut, err := w.listPlacesPageWithCount(ops, 1, 20, true, nil,
		func(string, ...interface{}) int64 {
			called = true
			return 500000
		})
	if err != nil {
		t.Fatalf("精确分页查询失败：%v", err)
	}
	if called {
		t.Error("exact=true 时不应调用估算函数")
	}
	if total != 3 || !exactOut {
		t.Errorf("精确计数 total=%d exact=%v，期望 3/true", total, exactOut)
	}
	if len(places) != 3 {
		t.Errorf("返回条数 = %d，期望 3", len(places))
	}
}

func TestListPlacesPageWithCountFilteredEstimate(t *testing.T) {
	w := newZeroValueTestSite(t)
	biz := uniqueTestBizId()
	for i := 0; i < 2; i++ {
		createPlaceRow(t, w, func(p *model.Place) {
			p.BizId = biz
			p.Title = "预估测试站"
		})
	}
	ops := func(tx *gorm.DB) *gorm.DB {
		return tx.Where("`biz_id` = ?", biz).Where("`title` like ?", "%预估%")
	}

	// 带筛选条件：必须走参数化估算（SQL 保留 ? 占位符 + vars），估算值 < 10 万自动回退精确 COUNT。
	var gotSQL string
	var gotVars []interface{}
	places, total, exactOut, err := w.listPlacesPageWithCount(ops, 1, 20, false, nil,
		func(sql string, vars ...interface{}) int64 {
			gotSQL = sql
			gotVars = vars
			return 10
		})
	if err != nil {
		t.Fatalf("估算回退查询失败：%v", err)
	}
	if !strings.Contains(gotSQL, "WHERE") || !strings.Contains(gotSQL, "?") {
		t.Errorf("估算 SQL 应带筛选条件与 ? 占位符，实际：%s", gotSQL)
	}
	if strings.Contains(gotSQL, "%预估%") {
		t.Errorf("用户输入被内联进估算 SQL（应参数化）：%s", gotSQL)
	}
	if len(gotVars) < 2 {
		t.Errorf("估算参数数量 = %d，期望 >= 2", len(gotVars))
	}
	if total != 2 || !exactOut || len(places) != 2 {
		t.Errorf("估算 < 10 万应回退精确计数：total=%d exact=%v len=%d，期望 2/true/2", total, exactOut, len(places))
	}

	// 大表估算 >= 10 万：采用估算值，不再执行 Count，exact=false。
	places, total, exactOut, err = w.listPlacesPageWithCount(ops, 1, 20, false, nil,
		func(sql string, vars ...interface{}) int64 {
			if !strings.Contains(sql, "?") || !strings.Contains(sql, "WHERE") {
				t.Errorf("大表分支估算 SQL 不合预期：%s", sql)
			}
			return placeListExactCountThreshold + 1
		})
	if err != nil {
		t.Fatalf("大表估算查询失败：%v", err)
	}
	if total != placeListExactCountThreshold+1 || exactOut {
		t.Errorf("大表分支 total=%d exact=%v，期望 %d/false", total, exactOut, placeListExactCountThreshold+1)
	}
	if len(places) != 2 {
		t.Errorf("大表分支返回条数 = %d，期望当前页仍有 2 条", len(places))
	}
}

func TestListPlacesPageWithCountNoFilterReusesTableEstimate(t *testing.T) {
	w := newZeroValueTestSite(t)

	tableCalls := 0
	places, total, exactOut, err := w.listPlacesPageWithCount(nil, 1, 20, false,
		func() int64 {
			tableCalls++
			return 500000
		},
		func(string, ...interface{}) int64 {
			t.Error("无筛选条件时不应调用带筛选条件的估算函数")
			return 0
		})
	if err != nil {
		t.Fatalf("无筛选估算查询失败：%v", err)
	}
	if tableCalls != 1 {
		t.Errorf("tableRowsEstimate 调用次数 = %d，期望 1（请求内复用）", tableCalls)
	}
	if total != 500000 || exactOut {
		t.Errorf("无筛选大表 total=%d exact=%v，期望 500000/false", total, exactOut)
	}
	if places == nil {
		t.Error("places 不应为 nil")
	}
}
