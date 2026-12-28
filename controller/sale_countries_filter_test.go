package controller

import (
	"encoding/json"
	"testing"

	"kandaoni.com/anqicms/config"
)

func TestFilterCountriesBySaleWhitelist(t *testing.T) {
	raw := []byte(`[{"id":1,"name":"Canada","iso2":"CA"},{"id":2,"name":"China","iso2":"CN"},{"id":3,"name":"United States","iso2":"US"}]`)
	allowed := []config.PlaceItem{{CountryCode: "US", Country: "United States"}, {CountryCode: "CA", Country: "Canada"}}

	filtered, err := filterCountriesBySaleWhitelist(raw, allowed)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var got []struct {
		Iso2 string `json:"iso2"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(filtered, &got); err != nil {
		t.Fatalf("decode filtered: %v", err)
	}
	if len(got) != 2 || got[0].Iso2 != "CA" || got[1].Iso2 != "US" {
		t.Fatalf("unexpected filtered list: %+v", got)
	}

	// 名称匹配（白名单项 code 与响应 code 不一致时仍按名称命中）
	byName, err := filterCountriesBySaleWhitelist(raw, []config.PlaceItem{{CountryCode: "XX", Country: "china"}})
	if err != nil {
		t.Fatalf("name match error: %v", err)
	}
	if err := json.Unmarshal(byName, &got); err != nil {
		t.Fatalf("decode name filtered: %v", err)
	}
	if len(got) != 1 || got[0].Iso2 != "CN" {
		t.Fatalf("name match expected CN only, got %+v", got)
	}

	// 白名单为空返回原样
	same, err := filterCountriesBySaleWhitelist(raw, nil)
	if err != nil || string(same) != string(raw) {
		t.Fatalf("empty whitelist should return raw, err=%v same=%s", err, string(same))
	}

	// 解析失败 fail closed（返回错误）
	if _, err := filterCountriesBySaleWhitelist([]byte(`not-json`), allowed); err == nil {
		t.Fatalf("invalid raw payload must return error")
	}
	// 元素结构异常同样 fail closed
	if _, err := filterCountriesBySaleWhitelist([]byte(`[1,2]`), allowed); err == nil {
		t.Fatalf("invalid item payload must return error")
	}
}
