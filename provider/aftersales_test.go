package provider

import (
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/request"
)

// 需求 #30：申请必须同时有文字说明和至少一个图/视频，且订单状态只能是已发货/已完成。
func TestAftersalesApplyValidation(t *testing.T) {
	cases := []struct {
		name   string
		status int
		reason string
		media  []string
		want   bool
	}{
		{"delivery with reason and media", config.OrderStatusDelivering, "broken", []string{"https://cdn.example.com/a.jpg"}, true},
		{"finished with reason and video", config.OrderStatusCompleted, "wrong size", []string{"/uploads/2026/a.mp4"}, true},
		{"waiting order rejected", config.OrderStatusWaiting, "broken", []string{"a.jpg"}, false},
		{"paid order rejected", config.OrderStatusPaid, "broken", []string{"a.jpg"}, false},
		{"missing reason", config.OrderStatusDelivering, "", []string{"https://cdn.example.com/a.jpg"}, false},
		{"missing media", config.OrderStatusDelivering, "broken", nil, false},
		{"empty media", config.OrderStatusDelivering, "broken", []string{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := aftersalesApplyAllowed(tc.status, &request.AftersalesApplyRequest{Reason: tc.reason, Media: tc.media})
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// 状态机：同意后才有退货地址、买家才能填寄回单号、后台才能确认收货。
func TestAftersalesTransitions(t *testing.T) {
	if !aftersalesCanShip(config.OrderAftersalesStatusApproved) {
		t.Fatal("审核同意后应允许填寄回单号")
	}
	for _, s := range []int{config.OrderAftersalesStatusWaiting, config.OrderAftersalesStatusShipped, config.OrderAftersalesStatusDone, config.OrderAftersalesStatusRejected} {
		if aftersalesCanShip(s) {
			t.Fatalf("状态 %d 不应允许填寄回单号", s)
		}
	}
	if !aftersalesCanReceive(config.OrderAftersalesStatusShipped) {
		t.Fatal("买家已寄回后应允许确认收货")
	}
	if aftersalesCanReceive(config.OrderAftersalesStatusWaiting) {
		t.Fatal("待审核状态不能确认收货")
	}
}
