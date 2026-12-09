package controller

import (
	"os"
	"strings"
	"testing"
)

// 需求 #3/#15：两套回收站各要有「列表 / 软删 / 恢复 / 彻底删除」四个端点。
// 少一个，前端按钮就会打到 404；彻底删除端点尤其不能漏，否则回收站只进不出。
func TestRecycleEndpointsAreRegistered(t *testing.T) {
	src, err := os.ReadFile("../route/manage.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)

	for _, want := range []string{
		`order.Get("/recycle"`,
		`order.Post("/delete"`,
		`order.Post("/restore"`,
		`order.Post("/purge"`,
		`user.Get("/recycle"`,
		`user.Post("/delete"`,
		`user.Post("/restore"`,
		`user.Post("/purge"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("route/manage.go 缺少回收站端点 %s", want)
		}
	}

	if !strings.Contains(text, `order := plugin.Party("/order")`) {
		t.Fatal("断言空转：找不到订单路由分组")
	}
}
