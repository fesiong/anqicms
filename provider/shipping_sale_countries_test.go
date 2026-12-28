package provider

import (
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

func TestCountryAllowedForSale(t *testing.T) {
	w := &Website{Shipping: &config.ShippingConfig{}}
	cases := []struct {
		name     string
		allowed  []config.PlaceItem
		code     string
		country  string
		expected bool
	}{
		{"empty whitelist allows all", nil, "CN", "China", true},
		{"empty whitelist allows empty", []config.PlaceItem{}, "", "", true},
		{"code match", []config.PlaceItem{{CountryCode: "US"}}, "US", "", true},
		{"code match ignores case and spaces", []config.PlaceItem{{CountryCode: "US"}}, " us ", "", true},
		{"name match when code empty", []config.PlaceItem{{CountryCode: "US", Country: "United States"}}, "", "United States", true},
		{"name match ignores case and spaces", []config.PlaceItem{{CountryCode: "US", Country: "United States"}}, "XX", "  united states ", true},
		{"both empty rejected", []config.PlaceItem{{CountryCode: "US", Country: "United States"}}, "", "  ", false},
		{"not in whitelist rejected", []config.PlaceItem{{CountryCode: "US"}, {CountryCode: "CA"}}, "CN", "China", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w.Shipping.SaleCountries = tc.allowed
			if got := w.countryAllowedForSale(tc.code, tc.country); got != tc.expected {
				t.Fatalf("countryAllowedForSale(%q,%q)=%v want %v", tc.code, tc.country, got, tc.expected)
			}
		})
	}
}

func TestNormalizeSaleCountries(t *testing.T) {
	got := NormalizeSaleCountries([]config.PlaceItem{
		{CountryCode: " us ", Country: " United States "},
		{CountryCode: "", Country: "Nowhere"},
		{CountryCode: "US", Country: "Duplicate"},
		{CountryCode: "ca", Country: "Canada"},
	})
	if len(got) != 2 || got[0].CountryCode != "US" || got[0].Country != "United States" || got[1].CountryCode != "CA" || got[1].Country != "Canada" {
		t.Fatalf("unexpected normalized sale countries: %+v", got)
	}
	if len(NormalizeSaleCountries(nil)) != 0 {
		t.Fatalf("nil should normalize to empty slice")
	}
}

func TestSaveOrderAddressUsesSaleWhitelist(t *testing.T) {
	e := newRefundTestEnv(t)
	e.w.Shipping = &config.ShippingConfig{SaleCountries: []config.PlaceItem{{CountryCode: "US", Country: "United States"}, {CountryCode: "CA", Country: "Canada"}}}
	base := func(code, country string) *request.OrderAddressRequest {
		return &request.OrderAddressRequest{
			Name: "Buyer", Phone: "13800000000", AddressInfo: "1 Main St",
			CountryCode: code, Country: country,
		}
	}
	if _, err := e.w.SaveOrderAddress(e.w.DB, e.buyer.Id, base("CN", "China")); err == nil {
		t.Fatalf("CN address should be rejected when whitelist is US/CA")
	}
	if _, err := e.w.SaveOrderAddress(e.w.DB, e.buyer.Id, base("", "")); err == nil {
		t.Fatalf("empty country should be rejected when whitelist is non-empty")
	}
	if _, err := e.w.SaveOrderAddress(e.w.DB, e.buyer.Id, base("us", "anything")); err != nil {
		t.Fatalf("US address should be accepted: %v", err)
	}
	if _, err := e.w.SaveOrderAddress(e.w.DB, e.buyer.Id, base("", "Canada")); err != nil {
		t.Fatalf("name-only CA address should be accepted: %v", err)
	}
	// 白名单为空：不限制
	e.w.Shipping.SaleCountries = nil
	if _, err := e.w.SaveOrderAddress(e.w.DB, e.buyer.Id, base("CN", "China")); err != nil {
		t.Fatalf("empty whitelist should allow any country: %v", err)
	}
}

func TestCheckCreateOrderAddressUsesSaleWhitelist(t *testing.T) {
	e := newRefundTestEnv(t)
	e.w.Shipping = &config.ShippingConfig{SaleCountries: []config.PlaceItem{{CountryCode: "US", Country: "United States"}}}

	inline := func(code, country string) *request.OrderRequest {
		return &request.OrderRequest{
			Type:    config.OrderTypeGoods,
			Details: []request.OrderDetail{{GoodsId: 1, Quantity: 1}},
			Address: &request.OrderAddressRequest{
				Name: "Buyer", Phone: "13800000000", AddressInfo: "1 Main St",
				CountryCode: code, Country: country,
			},
		}
	}
	if err := e.w.checkCreateOrderAddress(e.buyer.Id, inline("CN", "China")); err == nil {
		t.Fatalf("inline CN address should be rejected")
	}
	if err := e.w.checkCreateOrderAddress(e.buyer.Id, inline("US", "United States")); err != nil {
		t.Fatalf("inline US address should pass: %v", err)
	}

	// 历史已保存的 CN 地址通过 address_id 下单也要被拒（直接落库模拟历史数据）
	legacy := &model.OrderAddress{
		UserId: e.buyer.Id, Name: "Buyer", Phone: "13800000000", AddressInfo: "1 Main St",
		CountryCode: "CN", Country: "China", Status: 1,
	}
	if err := e.w.DB.Create(legacy).Error; err != nil {
		t.Fatalf("seed legacy address: %v", err)
	}
	req := &request.OrderRequest{Type: config.OrderTypeGoods, Details: []request.OrderDetail{{GoodsId: 1, Quantity: 1}}, AddressId: legacy.Id}
	if err := e.w.checkCreateOrderAddress(e.buyer.Id, req); err == nil {
		t.Fatalf("legacy CN address via address_id should be rejected")
	}

	// 虚拟商品订单不受白名单限制
	vip := &request.OrderRequest{Type: config.OrderTypeVip, Address: &request.OrderAddressRequest{CountryCode: "CN", Country: "China"}}
	if err := e.w.checkCreateOrderAddress(e.buyer.Id, vip); err != nil {
		t.Fatalf("virtual order should not be blocked: %v", err)
	}
}
