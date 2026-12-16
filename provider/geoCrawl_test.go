package provider

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

// 日聚合只收 AI 抓取器；同一厂商按 token 类别分成多行；
// 老日志缺 spider_kind 时按 UA 补算，缺 Path 时不能拿 referrer 顶替。
func TestAggregateAICrawls(t *testing.T) {
	records := []Statistic{
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/a.html", HttpCode: 200, Bytes: 100},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/a.html", HttpCode: 200, Bytes: 200},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/b.html", HttpCode: 404, Bytes: 0},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindSearch, Path: "/c.html", HttpCode: 200, Bytes: 300},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindUser, Path: "/d.html", HttpCode: 200, Bytes: 50},
		// 老日志：没有 spider_kind，按 UA 归到 user；也没有 Path。
		{Spider: "DoubaoBot", Path: "", HttpCode: 200, Bytes: 80, UserAgent: "Doubao-User/1.0"},
		// 传统搜索引擎不进 AI 聚合。
		{Spider: "baidu", SpiderKind: library.SpiderKindSearch, Path: "/e.html", HttpCode: 200, Bytes: 999},
		// 旧字段 Url 里是 referrer，不能被当成抓取路径。
		{Spider: "ClaudeBot", SpiderKind: library.SpiderKindTrain, Url: "https://chatgpt.com/", HttpCode: 200, Bytes: 60},
	}
	rows := aggregateAICrawls(records, "2026-12-14", nil)
	if len(rows) != 5 {
		t.Fatalf("应有 5 行（GPTBot 三类 + DoubaoBot/ClaudeBot 各一类），实际 %d: %+v", len(rows), rows)
	}
	byKey := map[string]struct {
		requests int
		bytes    int64
	}{}
	for _, row := range rows {
		if row.StatisticDate != "2026-12-14" {
			t.Errorf("日期写错: %q", row.StatisticDate)
		}
		byKey[row.Vendor+"/"+row.Kind] = struct {
			requests int
			bytes    int64
		}{row.Requests, row.Bytes}
	}
	for key, want := range map[string]struct {
		requests int
		bytes    int64
	}{
		"GPTBot/train":    {3, 300},
		"GPTBot/search":   {1, 300},
		"GPTBot/user":     {1, 50},
		"DoubaoBot/user":  {1, 80},
		"ClaudeBot/train": {1, 60},
	} {
		got, ok := byKey[key]
		if !ok || got != want {
			t.Errorf("%s = %+v（存在=%v），期望 %+v", key, got, ok, want)
		}
	}
	for _, row := range rows {
		var paths []struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal([]byte(row.Paths), &paths); err != nil {
			t.Fatalf("路径 JSON 解析失败: %v", err)
		}
		for _, p := range paths {
			if strings.HasPrefix(p.Path, "http") {
				t.Errorf("referrer 被当成抓取路径: %q", p.Path)
			}
		}
	}
}

// 路径明细按请求数降序，且返回码分路径统计。
func TestAggregateAICrawlPathsRanked(t *testing.T) {
	records := []Statistic{
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/few", HttpCode: 200, Bytes: 10},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/many", HttpCode: 200, Bytes: 10},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/many", HttpCode: 500, Bytes: 20},
	}
	rows := aggregateAICrawls(records, "2026-12-14", nil)
	if len(rows) != 1 {
		t.Fatalf("应有 1 行，实际 %d", len(rows))
	}
	var paths []struct {
		Path     string         `json:"path"`
		Requests int            `json:"requests"`
		Codes    map[string]int `json:"codes"`
	}
	if err := json.Unmarshal([]byte(rows[0].Paths), &paths); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || paths[0].Path != "/many" || paths[0].Requests != 2 {
		t.Fatalf("路径排序错误: %+v", paths)
	}
	if paths[0].Codes["200"] != 1 || paths[0].Codes["500"] != 1 {
		t.Errorf("分路径返回码统计错误: %+v", paths[0].Codes)
	}
}

// 反向对照：把 AI 厂商过滤去掉后，搜索引擎会混进聚合，上一条测试必须变红。
func TestAggregateAICrawlsReverseControl(t *testing.T) {
	records := []Statistic{
		{Spider: "baidu", SpiderKind: library.SpiderKindSearch, Path: "/e.html", HttpCode: 200},
	}
	if got := aggregateAICrawls(records, "2026-12-14", nil); len(got) != 0 {
		t.Fatalf("搜索引擎不该进 AI 聚合，实际 %+v", got)
	}
}

func TestReferrerHost(t *testing.T) {
	cases := map[string]string{
		"https://www.ChatGPT.com/c/1?x=1": "chatgpt.com",
		"perplexity.ai:8443/search":       "perplexity.ai",
		"":                                "",
	}
	for raw, want := range cases {
		if got := referrerHost(raw, ""); got != want {
			t.Errorf("referrerHost(%q) = %q，期望 %q", raw, got, want)
		}
	}
	if got := referrerHost("", "https://www.doubao.com/chat"); got != "doubao.com" {
		t.Errorf("旧字段 Url 回退失败: %q", got)
	}
}

// 老站启动会跳过 InitModelData，只在那里建表的话 geo_crawl_daily 永远不存在，
// 端点报 1146 而日志里没有任何「观测表缺失」的提示。
func TestGeoCrawlTableCreatedOnEverySiteInit(t *testing.T) {
	src, err := os.ReadFile("statisticLog.go")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(src), "func (w *Website) InitStatistic()")
	if start < 0 {
		t.Fatal("找不到 InitStatistic")
	}
	body := string(src)[start:]
	end := strings.Index(body, "\n}")
	if end > 0 {
		body = body[:end]
	}
	if !strings.Contains(body, "ensureGeoCrawlDailyTable()") {
		t.Fatal("InitStatistic 必须幂等补建 geo_crawl_daily 表")
	}
}

// GORM 默认复数化会把它变成 geo_crawl_dailies，表名漂移后建表和查询各指一张表。
func TestGeoCrawlDailyTableName(t *testing.T) {
	if got := (&model.GeoCrawlDaily{}).TableName(); got != "geo_crawl_daily" {
		t.Fatalf("表名必须是 geo_crawl_daily，实际 %q", got)
	}
}
