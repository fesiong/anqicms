package manageController

import (
	"testing"

	"kandaoni.com/anqicms/model"
)

func TestNavSortPlan(t *testing.T) {
	// 三条记录的 sort 全是默认值 99 的情形——这正是"交换 sort"失效的现场。
	existing := []*model.Nav{
		{Id: 1, Sort: 99},
		{Id: 2, Sort: 99},
		{Id: 3, Sort: 99},
	}

	plan, ok := navSortPlan(existing, []uint{3, 1, 2})
	if !ok {
		t.Fatal("合法顺序被拒绝")
	}
	// 新 sort 必须严格递增，且与提交顺序一致。
	for i, wantID := range []uint{3, 1, 2} {
		wantSort := uint((i + 1) * 10)
		if got := plan[wantID]; got != wantSort {
			t.Fatalf("id %d 的 sort 错误：got %d, want %d", wantID, got, wantSort)
		}
	}
	// 不能多算出不存在的记录。
	if len(plan) != len(existing) {
		t.Fatalf("plan 大小错误：got %d, want %d", len(plan), len(existing))
	}

	// 反向对照：这些请求必须被拒绝，否则重排会顺手删项/复制项/改到别的层级。
	invalid := []struct {
		name string
		ids  []uint
	}{
		{"缺少一项", []uint{1, 2}},
		{"多出一项", []uint{1, 2, 3, 4}},
		{"重复 id", []uint{1, 1, 3}},
		{"未知 id（可能是其它父级下的导航）", []uint{1, 2, 9}},
		{"空列表", []uint{}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := navSortPlan(existing, tc.ids); ok {
				t.Fatalf("非法 ids 被接受：%v", tc.ids)
			}
		})
	}

	// 空组不可排序：没有记录时任何 ids 都不该通过。
	if _, ok := navSortPlan(nil, []uint{}); ok {
		t.Fatal("空分组被当成合法排序")
	}
}
