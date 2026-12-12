package provider

import (
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 评分只能在存在真实评价分数时输出。没有真实评分就返回 nil，
// 断言"不输出"这条分支本身就是防止编造评分的护栏。
func TestBuildAggregateRatingRequiresRealRatings(t *testing.T) {
	cases := []struct {
		name string
		in   *ArchiveRating
		want bool
	}{
		{"nil", nil, false},
		{"no-ratings", &ArchiveRating{ArchiveId: 1, Count: 0, Average: 0}, false},
		{"count-without-average", &ArchiveRating{ArchiveId: 1, Count: 3, Average: 0}, false},
		{"real", &ArchiveRating{ArchiveId: 1, Count: 3, Average: 4.3333}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildAggregateRating(tc.in)
			if (got != nil) != tc.want {
				t.Fatalf("buildAggregateRating(%+v) = %v, want non-nil=%v", tc.in, got, tc.want)
			}
			if !tc.want {
				return
			}
			if got["reviewCount"] != int64(3) {
				t.Fatalf("reviewCount = %v, want 3（必须是真实评价数）", got["reviewCount"])
			}
			if got["ratingValue"] != 4.3 {
				t.Fatalf("ratingValue = %v, want 4.3（真实均值保留一位小数）", got["ratingValue"])
			}
		})
	}
}

// 币种优先取站点配置，未配置时用 USD 兜底；不能反过来硬编码 USD。
func TestJsonLdCurrency(t *testing.T) {
	cases := []struct {
		name     string
		currency *config.CurrencyConfig
		want     string
	}{
		{"nil-config", nil, "USD"},
		{"empty-code", &config.CurrencyConfig{}, "USD"},
		{"blank-code", &config.CurrencyConfig{Currency: "  "}, "USD"},
		{"configured", &config.CurrencyConfig{Currency: "CNY"}, "CNY"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := &Website{Currency: tc.currency}
			if got := w.jsonLdCurrency(); got != tc.want {
				t.Fatalf("jsonLdCurrency() = %q, want %q", got, tc.want)
			}
		})
	}
}

// 结构化数据里不得再出现编造字段：priceValidUntil 是凭当前时间推的一年，
// 评分曾用 comment_count/id%10 拼出来。源码级护栏防止回潮。
func TestJsonLdHasNoFabricatedFields(t *testing.T) {
	src, err := os.ReadFile("jsonLd.go")
	if err != nil {
		t.Fatalf("读取 jsonLd.go 失败: %v", err)
	}
	text := string(src)

	// 反向对照：这些指纹在修复前的版本里确实存在，删掉后必须为 0。
	for _, bad := range []string{
		`"priceValidUntil"]`,
		`archive.Id%10`,
		`*0.1 + 4.1`,
		`VoteCount*2/10`,
	} {
		if strings.Contains(text, bad) {
			t.Fatalf("jsonLd.go 仍包含编造字段指纹 %q，结构化数据会输出假数据", bad)
		}
	}

	// 正向断言：真实评分入口必须存在，否则上面三条断言可能同时空转。
	if !strings.Contains(text, "buildAggregateRating(") {
		t.Fatal("jsonLd.go 未调用 buildAggregateRating，评分逻辑可能已绕过真实评价")
	}
	if strings.Count(text, `"priceCurrency": w.jsonLdCurrency()`) < 2 {
		t.Fatalf("priceCurrency 未全部改为站点配置，找到 %d 处", strings.Count(text, `"priceCurrency": w.jsonLdCurrency()`))
	}
}

// author 节点：有真实作者（users 表能查到）就用作者本人，查不到才回落全站
// setting.Author —— 后者是全站单值，所有文章共用同一个作者，不能反过来。
func TestBuildJsonLdAuthorNode(t *testing.T) {
	setting := &config.PluginJsonLdConfig{Author: "站点小编", AuthorUrl: "https://example.com/author"}
	cases := []struct {
		name     string
		setting  *config.PluginJsonLdConfig
		user     *model.User
		wantName string // 空串表示不输出 author 节点
		wantURL  string
		wantPic  string
	}{
		{"真实用户实名优先", setting, &model.User{RealName: "张三", UserName: "zhangsan", AvatarURL: "/uploads/a.png"}, "张三", "", "/uploads/a.png"},
		{"无实名用用户名", setting, &model.User{UserName: "zhangsan"}, "zhangsan", "", ""},
		{"实名全是空格仍用用户名", setting, &model.User{RealName: "   ", UserName: "zhangsan"}, "zhangsan", "", ""},
		{"用户没有可用名字回落全站作者", setting, &model.User{Id: 7}, "站点小编", "https://example.com/author", ""},
		{"查不到用户回落全站作者", setting, nil, "站点小编", "https://example.com/author", ""},
		{"全站作者也为空则不输出", &config.PluginJsonLdConfig{}, nil, "", "", ""},
		{"配置为 nil 且无用户不输出", nil, nil, "", "", ""},
		{"配置为 nil 但用户有名字仍用用户", nil, &model.User{RealName: "李四"}, "李四", "", ""},
		{"未配作者网址时不出空 url", &config.PluginJsonLdConfig{Author: "站点小编"}, nil, "站点小编", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := buildJsonLdAuthorNode(tc.setting, tc.user)
			if tc.wantName == "" {
				if got != nil {
					t.Fatalf("应不输出 author 节点，实际 %v", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("应输出 author 节点（name=%q）", tc.wantName)
			}
			if got["@type"] != "Person" {
				t.Fatalf("@type = %v, want Person", got["@type"])
			}
			if got["name"] != tc.wantName {
				t.Fatalf("name = %v, want %q", got["name"], tc.wantName)
			}
			if urlWant := tc.wantURL; urlWant == "" {
				if _, ok := got["url"]; ok {
					t.Fatalf("不该输出 url，实际 %v", got["url"])
				}
			} else if got["url"] != urlWant {
				t.Fatalf("url = %v, want %q", got["url"], urlWant)
			}
			if picWant := tc.wantPic; picWant == "" {
				if _, ok := got["image"]; ok {
					t.Fatalf("不该输出 image，实际 %v", got["image"])
				}
			} else if got["image"] != picWant {
				t.Fatalf("image = %v, want %q", got["image"], picWant)
			}
		})
	}
}

// 详情页必须把文章的真实作者接进来：只断言"函数存在"没意义，
// 这里钉住调用点本身，否则有人把调用改回 setting.Author 也不会变红。
func TestJsonLdAuthorUsesArchiveUserId(t *testing.T) {
	src, err := os.ReadFile("jsonLd.go")
	if err != nil {
		t.Fatalf("读取 jsonLd.go 失败: %v", err)
	}
	text := string(src)

	if !strings.Contains(text, "buildJsonLdAuthorNode(setting, w.getJsonLdAuthorUser(archive.UserId))") {
		t.Fatal("buildDetailJsonLd 未按 archives.user_id 取作者，author 会退回全站单值")
	}
	// 旧写法整段长得像 `jsonLd["author"] = author` 且 name 直接取 setting.Author；
	// 现在 name 只在 buildJsonLdAuthorNode 内部出现，出现两次说明又写回两份规则。
	if n := strings.Count(text, `"name":  setting.Author`); n > 0 {
		t.Fatalf("仍有 %d 处直接把 setting.Author 当作者名，作者回落规则未收敛到一处", n)
	}
}
