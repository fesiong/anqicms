package manageController

import (
	"testing"

	"kandaoni.com/anqicms/config"
)

func TestReorderBannerItems(t *testing.T) {
	list := []config.BannerItem{
		{Id: 1, Link: "first"},
		{Id: 2, Link: "second"},
		{Id: 3, Link: "third"},
	}

	got, ok := reorderBannerItems(list, []int{3, 1, 2})
	if !ok {
		t.Fatal("合法顺序被拒绝")
	}
	for i, wantID := range []int{3, 1, 2} {
		if got[i].Id != wantID {
			t.Fatalf("第 %d 项顺序错误：got %d, want %d", i, got[i].Id, wantID)
		}
	}
	// 重排必须带着原条目的内容，不能只带回 id。
	if got[0].Link != "third" {
		t.Fatalf("重排后条目内容丢失：%q", got[0].Link)
	}
	// 不能就地改动传入的列表。
	if list[0].Id != 1 {
		t.Fatal("重排就地改动了原列表")
	}

	// 反向对照：这些请求必须被拒绝，否则重排会顺手删项/复制项/写入不存在的 id。
	invalid := []struct {
		name string
		ids  []int
	}{
		{"缺少一项", []int{1, 2}},
		{"多出一项", []int{1, 2, 3, 4}},
		{"重复 id", []int{1, 1, 3}},
		{"未知 id", []int{1, 2, 9}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := reorderBannerItems(list, tc.ids); ok {
				t.Fatalf("非法 ids 被接受：%v", tc.ids)
			}
		})
	}
}
