package controller

import (
	"os"
	"strings"
	"testing"
)

// 需求 #30：买家端与后台端的售后端点都要登记，缺一个整条流程就走不通。
func TestAftersalesEndpointsRegistered(t *testing.T) {
	base, err := os.ReadFile("../route/base.go")
	if err != nil {
		t.Fatal(err)
	}
	manage, err := os.ReadFile("../route/manage.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`api.Post("/order/aftersales/apply"`,
		`api.Get("/order/aftersales/detail"`,
		`api.Post("/order/aftersales/ship"`,
		`api.Post("/order/aftersales/cancel"`,
	} {
		if !strings.Contains(string(base), want) {
			t.Errorf("route/base.go 缺少 %s", want)
		}
	}
	for _, want := range []string{
		`"/aftersales/list"`,
		`"/aftersales/audit"`,
		`"/aftersales/receive"`,
	} {
		if !strings.Contains(string(manage), want) {
			t.Errorf("route/manage.go 缺少 %s", want)
		}
	}
	if !strings.Contains(string(base), `middleware.UserAuth`) {
		t.Fatal("断言空转：找不到登录中间件")
	}
}
