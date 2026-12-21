package provider

import (
	"os"
	"testing"

	"kandaoni.com/anqicms/model"
)

// 收录量解析用例。样本来自各引擎真实返回片段（含反爬验证页），
// 任何一条解析正则改坏都会让对应断言变红。
func TestParseIncludeNumber(t *testing.T) {
	cases := []struct {
		raw   string
		want  int
		wantK bool
	}{
		{"1,290,000", 1290000, true},
		{"1 234", 1234, true},
		{"1\u00a0234\u00a0567", 1234567, true},
		{"28", 28, true},
		{"28 тыс.", 28000, true},
		{"1,5 млн", 1500000, true},
		{"123万", 1230000, true},
		{"2亿", 200000000, true},
		{"0", 0, true},
		{"", 0, false},
		{"abc", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseIncludeNumber(tc.raw)
		if ok != tc.wantK || got != tc.want {
			t.Errorf("parseIncludeNumber(%q) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.want, tc.wantK)
		}
	}
}

func TestSpiderIncludeParsers(t *testing.T) {
	tests := []struct {
		name     string
		engine   string
		body     string
		want     int
		wantOK   bool
		negative bool // 反爬/验证页必须判失败，不能写 0
	}{
		{
			name:   "百度 JSON 带逗号",
			engine: "baidu",
			body:   `{"data":{"all": 173525, "result":[]}}`,
			want:   173525, wantOK: true,
		},
		{
			name:   "百度 JSON 末尾无逗号",
			engine: "baidu",
			body:   `{"data":{"all":123}}`,
			want:   123, wantOK: true,
		},
		{
			name:   "百度 HTML 文案",
			engine: "baidu",
			body:   `<div>百度为您找到相关结果约1,234个</div>`,
			want:   1234, wantOK: true,
		},
		{
			name:     "百度验证码页判失败",
			engine:   "baidu",
			body:     `<title>安全验证码-独立验证</title>`,
			negative: true,
		},
		{
			name:   "百度无结果判 0 成功",
			engine: "baidu",
			body:   `<div>抱歉，没有找到与“site:example.com”相关的网页。</div>`,
			want:   0, wantOK: true,
		},
		{
			name:   "搜狗移动端条结果",
			engine: "sogou",
			body:   `<div>找到约6条结果</div>`,
			want:   6, wantOK: true,
		},
		{
			name:   "搜狗旧 JSON rn",
			engine: "sogou",
			body:   `var data = {'rn':'6051451', 'q':'x'};`,
			want:   6051451, wantOK: true,
		},
		{
			name:     "搜狗验证码页判失败",
			engine:   "sogou",
			body:     `SourceVerifyCode：abc 此验证码用于确认这些请求是您的正常行为`,
			negative: true,
		},
		{
			name:   "360 站点信息卡片",
			engine: "360",
			body:   `<div>该网站约10个网页被360搜索收录</div>`,
			want:   10, wantOK: true,
		},
		{
			name:   "360 相关结果文案",
			engine: "360",
			body:   `<div>找到相关结果约79,000,000个</div>`,
			want:   79000000, wantOK: true,
		},
		{
			name:   "360 无结果",
			engine: "360",
			body:   `<div>抱歉，没有找到与“x”相关的网页</div>`,
			want:   0, wantOK: true,
		},
		{
			name:   "必应中文条结果",
			engine: "bing",
			body:   `<div id="b_tween_searchResults"><span class="sb_count">1,290,000 条结果</span></div>`,
			want:   1290000, wantOK: true,
		},
		{
			name:   "必应英文 results",
			engine: "bing",
			body:   `<span class="sb_count">732 results</span>`,
			want:   732, wantOK: true,
		},
		{
			name:   "必应 About results",
			engine: "bing",
			body:   `<div>About 37,200 results</div>`,
			want:   37200, wantOK: true,
		},
		{
			name:   "必应无结果",
			engine: "bing",
			body:   `<div>没有与此相关的结果</div>`,
			want:   0, wantOK: true,
		},
		{
			name:   "谷歌英文 result-stats",
			engine: "google",
			body:   `<div id="result-stats">About 1,230 results</div>`,
			want:   1230, wantOK: true,
		},
		{
			name:   "谷歌中文 result-stats",
			engine: "google",
			body:   `<div id="result-stats">约 1,230 条结果</div>`,
			want:   1230, wantOK: true,
		},
		{
			name:     "谷歌 JS 挑战页判失败",
			engine:   "google",
			body:     `<a href="/httpservice/retry/enablejs?sei=abc">click here</a>`,
			negative: true,
		},
		{
			name:   "谷歌无结果",
			engine: "google",
			body:   `<div>Your search - site:x - did not match any documents.</div>`,
			want:   0, wantOK: true,
		},
		{
			name:   "Yandex 俄文 тыс",
			engine: "yandex",
			body:   `<title>site:x — Яндекс: нашлось 28 тыс. результатов</title>`,
			want:   28000, wantOK: true,
		},
		{
			name:   "Yandex 空格千分位",
			engine: "yandex",
			body:   `<div>Нашлось 1 234 результата</div>`,
			want:   1234, wantOK: true,
		},
		{
			name:     "Yandex 验证页判失败",
			engine:   "yandex",
			body:     `<title>Verification</title><div>Checking your browser before redirecting</div>`,
			negative: true,
		},
		{
			name:   "Yandex 无结果",
			engine: "yandex",
			body:   `<div class="EmptySearchResults">Ничего не найдено</div>`,
			want:   0, wantOK: true,
		},
		{
			name:   "Yahoo About results",
			engine: "yahoo",
			body:   `<div class="compPagination"><span>About 1,230 results</span></div>`,
			want:   1230, wantOK: true,
		},
		{
			name:   "Yahoo of N results",
			engine: "yahoo",
			body:   `<div>Results 1 - 10 of 4,560 results</div>`,
			want:   4560, wantOK: true,
		},
		{
			name:   "Yahoo 无结果",
			engine: "yahoo",
			body:   `<div>We did not find results for site:x.</div>`,
			want:   0, wantOK: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got int
			var ok bool
			switch tc.engine {
			case "baidu":
				got, ok = matchIncludeCount(tc.body, baiduIncludeBlocked, baiduIncludeEmpty, baiduIncludePatterns)
			case "sogou":
				got, ok = matchIncludeCount(tc.body, sogouIncludeBlocked, sogouIncludeEmpty, sogouIncludePatterns)
			case "360":
				got, ok = matchIncludeCount(tc.body, soIncludeBlocked, soIncludeEmpty, soIncludePatterns)
			case "bing":
				got, ok = matchIncludeCount(tc.body, bingIncludeBlocked, bingIncludeEmpty, bingIncludePatterns)
			case "google":
				got, ok = matchIncludeCount(tc.body, googleIncludeBlocked, googleIncludeEmpty, googleIncludePatterns)
			case "yandex":
				got, ok = matchIncludeCount(tc.body, yandexIncludeBlocked, yandexIncludeEmpty, yandexIncludePatterns)
			case "yahoo":
				got, ok = matchIncludeCount(tc.body, yahooIncludeBlocked, yahooIncludeEmpty, yahooIncludePatterns)
			default:
				t.Fatalf("未知引擎 %s", tc.engine)
			}
			if tc.negative {
				if ok {
					t.Fatalf("反爬/验证页必须判失败，实际返回 (%d, %v)", got, ok)
				}
				return
			}
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("解析结果 = (%d, %v), want (%d, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// 锁住 7 个引擎各自写到不同字段，防止复制粘贴漏改 field。
func TestSpiderIncludeEnginesMapToDistinctFields(t *testing.T) {
	if len(includeEngines) != 7 {
		t.Fatalf("引擎数量应为 7，实际 %d", len(includeEngines))
	}
	var row model.SpiderInclude
	seen := map[*int]string{}
	for i, engine := range includeEngines {
		ptr := engine.field(&row)
		if prev, exist := seen[ptr]; exist {
			t.Fatalf("引擎 %s 与 %s 写到同一个字段", engine.name, prev)
		}
		seen[ptr] = engine.name
		*ptr = i + 1
	}
	if row.BaiduCount == 0 || row.SogouCount == 0 || row.SoCount == 0 || row.BingCount == 0 ||
		row.GoogleCount == 0 || row.YandexCount == 0 || row.YahooCount == 0 {
		t.Fatalf("存在未映射的收录字段：%+v", row)
	}
}

// 联网冒烟用例，默认跳过；需要时显式设置 ANQICMS_SPIDER_INCLUDE_LIVE=1 运行。
func TestFetchSpiderIncludeLive(t *testing.T) {
	if os.Getenv("ANQICMS_SPIDER_INCLUDE_LIVE") != "1" {
		t.Skip("设置 ANQICMS_SPIDER_INCLUDE_LIVE=1 才运行联网冒烟")
	}
	host := os.Getenv("ANQICMS_SPIDER_INCLUDE_HOST")
	if host == "" {
		host = "www.anqicms.com"
	}
	for _, engine := range includeEngines {
		count, ok := engine.fetch(host)
		t.Logf("%s: count=%d ok=%v", engine.name, count, ok)
	}
}
