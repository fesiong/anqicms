package provider

import (
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/request"
)

func TestNormalizeStatURLGroupsByPathAndDropsFragment(t *testing.T) {
	full, path, key := NormalizeStatURL("https://example.com/news//1.html?utm_source=a#section")
	if strings.Contains(full, "#") {
		t.Fatalf("fragment 未去掉: %q", full)
	}
	if path != "/news/1.html" {
		t.Fatalf("path 归一化错误: %q", path)
	}
	if key == "" {
		t.Fatal("url_key 为空")
	}
	// 反向对照：不同 query 的同路径必须落到同一个分组键。
	_, path2, key2 := NormalizeStatURL("https://example.com/news/1.html?utm_source=b")
	if path2 != path || key2 != key {
		t.Fatalf("同路径不同 query 应同组: %q/%q vs %q/%q", path, key, path2, key2)
	}
}

func TestResolveStatAttributionClickIdPriorityAndChannels(t *testing.T) {
	// click ID > UTM > Referer；平台从白名单参数识别。
	attr := ResolveStatAttribution(
		"https://example.com/landing?utm_source=newsletter&utm_medium=email&gclid=G123",
		"https://www.google.com/search?q=cms",
		request.StatCollectEvent{},
		"example.com",
	)
	if attr.Platform != "google" || attr.ClickId != "G123" {
		t.Fatalf("click ID 归因错误: %+v", attr)
	}
	if attr.UtmSource != "newsletter" || attr.UtmMedium != "email" {
		t.Fatalf("UTM 解析错误: %+v", attr)
	}
	if attr.Channel != "campaign" {
		t.Fatalf("带 click ID 应归为 campaign，实得 %q", attr.Channel)
	}
	if attr.ReferrerHost != "google.com" {
		t.Fatalf("来源域名应为 google.com，实得 %q", attr.ReferrerHost)
	}

	cases := []struct {
		name       string
		referrer   string
		wantHost   string
		wantChan   string
		wantSource string
	}{
		{"直接访问", "", "", "direct", ""},
		{"搜索引擎", "https://www.baidu.com/s?wd=x", "baidu.com", "search", ""},
		{"社交", "https://weibo.com/u/1", "weibo.com", "social", ""},
		{"外链", "https://partner.example.org/a", "partner.example.org", "referral", ""},
		{"AI 引荐", "https://chatgpt.com/c/1", "chatgpt.com", "ai", ""},
		{"同站跳转按直接访问", "https://example.com/post/1", "", "direct", ""},
		{"UTM medium social", "", "", "social", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawURL := "https://example.com/a"
			if tc.name == "UTM medium social" {
				rawURL = "https://example.com/a?utm_source=weixin&utm_medium=social"
			}
			got := ResolveStatAttribution(rawURL, tc.referrer, request.StatCollectEvent{}, "example.com")
			if got.ReferrerHost != tc.wantHost {
				t.Errorf("referrer host = %q, want %q", got.ReferrerHost, tc.wantHost)
			}
			if got.Channel != tc.wantChan {
				t.Errorf("channel = %q, want %q", got.Channel, tc.wantChan)
			}
			if tc.wantSource != "" && got.UtmSource != tc.wantSource {
				t.Errorf("utm_source = %q, want %q", got.UtmSource, tc.wantSource)
			}
		})
	}
}

func TestMaskStatIPModes(t *testing.T) {
	if got := MaskStatIP("203.0.113.45", "full"); got != "203.0.113.45" {
		t.Fatalf("full 模式不应改 IP: %q", got)
	}
	if got := MaskStatIP("203.0.113.45", "mask"); got != "203.0.113.0" {
		t.Fatalf("mask 模式 IPv4 末段应为 0: %q", got)
	}
	if got := MaskStatIP("203.0.113.45", "hash_only"); got != "" {
		t.Fatalf("hash_only 不应保留明文 IP: %q", got)
	}
	if got := MaskStatIP("2001:db8:1:2:3:4:5:6", "mask"); !strings.HasSuffix(got, "::") {
		t.Fatalf("mask 模式 IPv6 应按 /64 掩码: %q", got)
	}
}

func TestStatReportRangeDefaultsAndSwaps(t *testing.T) {
	w := &Website{}
	start, end, _, _ := w.StatReportRange("", "", 7)
	if start == 0 || end == 0 || start > end {
		t.Fatalf("默认范围非法: %d-%d", start, end)
	}
	start2, end2, _, _ := w.StatReportRange("2026-01-10", "2026-01-01", 7)
	if start2 != 20260101 || end2 != 20260110 {
		t.Fatalf("范围反序应自动交换，实得 %d-%d", start2, end2)
	}
	if _, ok := ParseStatDayKey("2026-02-30", time.Local); ok {
		t.Fatal("非法日期不应解析成功")
	}
}
