package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

// B14 护栏：AI 抓取观测按分站归因（R-1102 / R-1103 / R-1105 / R-1106）。
//
// 归因只读分站缓存；测试直接把分站塞进内存缓存，避免依赖/污染库里 places 表。
func newGeoCrawlPlaceTestSite(t *testing.T, urlType string) *Website {
	t.Helper()
	w := newZeroValueTestSite(t)

	oldPlace := w.PluginPlace
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: urlType}
	oldCache := w.Cache
	w.Cache = library.InitTransientCache()
	t.Cleanup(func() {
		w.PluginPlace = oldPlace
		w.Cache = oldCache
	})

	places := []*model.Place{
		{Id: 9001, Title: "厦门分站", UrlToken: "xiamen", Link: "https://www.example.com/xiamen/"},
		{Id: 9002, Title: "福州分站", UrlToken: "fuzhou", Link: "https://fuzhou.example.com/"},
	}
	if err := w.Cache.Set("places", places, 3600); err != nil {
		t.Fatalf("写入分站缓存失败：%v", err)
	}
	return w
}

// R-1106 ①：directory 模式按 Path 第一段归因。
// 旧日志缺少 host 时仍应按 Path 归因（R-1105）。
func TestResolvePlaceFromDirectoryPath(t *testing.T) {
	w := newGeoCrawlPlaceTestSite(t, config.PlaceUrlTypeDirectory)
	cases := []struct {
		name   string
		record Statistic
		want   uint
	}{
		{"普通分站路径", Statistic{Host: "www.example.com", Path: "/xiamen/news/1.html"}, 9001},
		{"旧日志缺 host", Statistic{Path: "/xiamen/"}, 9001},
		{"带查询串", Statistic{Path: "/fuzhou?page=2"}, 9002},
		{"多斜杠与查询串", Statistic{Path: "/fuzhou//a?x=1#top"}, 9002},
		{"主站首页", Statistic{Host: "www.example.com", Path: "/"}, 0},
		{"主站普通路径", Statistic{Host: "www.example.com", Path: "/news/1.html"}, 0},
		{"未知 token", Statistic{Path: "/unknown-city/1.html"}, 0},
		{"空路径", Statistic{Host: "www.example.com"}, 0},
	}
	for _, tc := range cases {
		if got := w.resolvePlaceFromRecord(&tc.record); got != tc.want {
			t.Errorf("%s: resolvePlaceFromRecord = %d，期望 %d", tc.name, got, tc.want)
		}
	}
}

// R-1106 ②：subdomain 模式按 Host 第一段归因。
// 旧日志缺 Host 时 subdomain 模式无法归因，归 place_id=0（R-1105）。
func TestResolvePlaceFromSubdomainHost(t *testing.T) {
	w := newGeoCrawlPlaceTestSite(t, config.PlaceUrlTypeSubdomain)
	cases := []struct {
		name   string
		record Statistic
		want   uint
	}{
		{"子域名命中", Statistic{Host: "xiamen.example.com", Path: "/news/1.html"}, 9001},
		{"Host 大小写", Statistic{Host: "Fuzhou.Example.com"}, 9002},
		{"Host 带端口", Statistic{Host: "xiamen.example.com:8080"}, 9001},
		{"旧日志缺 host", Statistic{Path: "/xiamen/news/1.html"}, 0},
		{"主域名", Statistic{Host: "www.example.com", Path: "/xiamen/1.html"}, 0},
		{"无点子域名 host", Statistic{Host: "localhost", Path: "/xiamen/1.html"}, 0},
		{"未知子域名", Statistic{Host: "unknown.example.com"}, 0},
	}
	for _, tc := range cases {
		if got := w.resolvePlaceFromRecord(&tc.record); got != tc.want {
			t.Errorf("%s: resolvePlaceFromRecord = %d，期望 %d", tc.name, got, tc.want)
		}
	}
}

// R-1106 ③：无迹象返回 0；分站功能未开启/配置为空也不归因。
func TestResolvePlaceReturnsZeroWithoutSignal(t *testing.T) {
	w := newGeoCrawlPlaceTestSite(t, "")
	rec := Statistic{Host: "xiamen.example.com", Path: "/xiamen/1.html"}
	if got := w.resolvePlaceFromRecord(&rec); got != 0 {
		t.Errorf("UrlType 为空应返回 0，实际 %d", got)
	}
	w.PluginPlace.Open = false
	w.PluginPlace.UrlType = config.PlaceUrlTypeDirectory
	if got := w.resolvePlaceFromRecord(&rec); got != 0 {
		t.Errorf("分站关闭应返回 0，实际 %d", got)
	}
	if got := w.resolvePlaceFromRecord(nil); got != 0 {
		t.Errorf("nil 记录应返回 0，实际 %d", got)
	}
	var nilSite *Website
	if got := nilSite.resolvePlaceFromRecord(&rec); got != 0 {
		t.Errorf("nil 站点应返回 0，实际 %d", got)
	}
}

// R-1106 反向对照：把归因函数写死为返回 0 时，上面对断言必须失败（变红）。
func TestResolvePlaceAttributionReverseControl(t *testing.T) {
	w := newGeoCrawlPlaceTestSite(t, config.PlaceUrlTypeDirectory)
	records := []struct {
		rec  Statistic
		want uint
	}{
		{Statistic{Path: "/xiamen/1.html"}, 9001},
		{Statistic{Path: "/fuzhou/2.html"}, 9002},
	}
	allZeroWhenBroken := func(resolve func(*Statistic) uint) bool {
		for _, item := range records {
			if resolve(&item.rec) != item.want {
				return false
			}
		}
		return true
	}
	if !allZeroWhenBroken(w.resolvePlaceFromRecord) {
		// 这里反过来断言"真实实现全部命中"：若实现恒 0，会走到下面的失败分支。
		t.Fatal("真实归因实现未命中预期分站")
	}
	fixedZero := func(*Statistic) uint { return 0 }
	if allZeroWhenBroken(fixedZero) {
		t.Fatal("反向对照失效：归因写死 0 仍被判定为通过")
	}
}

// R-1103：聚合 key 带 place_id，同一厂商同一类别按分站分行，主站行 place_id=0。
func TestAggregateAICrawlsSplitsByPlace(t *testing.T) {
	w := newGeoCrawlPlaceTestSite(t, config.PlaceUrlTypeDirectory)
	records := []Statistic{
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/xiamen/a.html", HttpCode: 200, Bytes: 100},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/xiamen/b.html", HttpCode: 200, Bytes: 200},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/fuzhou/a.html", HttpCode: 200, Bytes: 50},
		{Spider: "GPTBot", SpiderKind: library.SpiderKindTrain, Path: "/a.html", HttpCode: 200, Bytes: 10},
	}
	rows := aggregateAICrawls(records, "2026-12-14", w.resolvePlaceFromRecord)
	if len(rows) != 3 {
		t.Fatalf("应有 3 行（厦门/福州/主站），实际 %d: %+v", len(rows), rows)
	}
	got := map[uint]struct {
		requests int
		bytes    int64
	}{}
	for _, row := range rows {
		if row.Vendor != "GPTBot" || row.Kind != library.SpiderKindTrain {
			t.Errorf("维度错误: %+v", row)
		}
		got[row.PlaceId] = struct {
			requests int
			bytes    int64
		}{row.Requests, row.Bytes}
	}
	for placeId, want := range map[uint]struct {
		requests int
		bytes    int64
	}{
		9001: {2, 300},
		9002: {1, 50},
		0:    {1, 10},
	} {
		if got[placeId] != want {
			t.Errorf("place_id=%d = %+v，期望 %+v", placeId, got[placeId], want)
		}
	}
}

// R-1105：旧日志（无 host）在 directory 模式下仍能按 Path 归因落行。
func TestCalcGeoCrawlDailyLegacyLogStillAttributed(t *testing.T) {
	w := newGeoCrawlPlaceTestSite(t, config.PlaceUrlTypeDirectory)
	dir := t.TempDir() + string(filepath.Separator)
	date := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)
	lines := []string{
		`{"spider":"GPTBot","spider_kind":"train","path":"/xiamen/old.html","http_code":200,"bytes":120,"created_time":1765670400}`,
		`{"spider":"GPTBot","spider_kind":"train","path":"/fuzhou/old.html","http_code":200,"bytes":80,"created_time":1765670401}`,
	}
	logPath := filepath.Join(dir, date.Format("20060102")+".log")
	if err := os.WriteFile(logPath, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		t.Fatalf("写临时日志失败：%v", err)
	}
	s := &StatisticLog{initial: true, Path: dir, placeResolver: w.resolvePlaceFromRecord}
	rows, err := s.CalcGeoCrawlDaily(date)
	if err != nil {
		t.Fatalf("CalcGeoCrawlDaily 失败：%v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("旧日志应归成 2 个分站行，实际 %d: %+v", len(rows), rows)
	}
	byPlace := map[uint]int{}
	for _, row := range rows {
		byPlace[row.PlaceId] += row.Requests
	}
	if byPlace[9001] != 1 || byPlace[9002] != 1 {
		t.Errorf("旧日志 directory 归因错误: %+v", byPlace)
	}
}

// R-1105：旧日志（无 host）在 subdomain 模式下归 place_id=0，不补算。
func TestCalcGeoCrawlDailyLegacyLogSubdomainFallsBackToZero(t *testing.T) {
	w := newGeoCrawlPlaceTestSite(t, config.PlaceUrlTypeSubdomain)
	dir := t.TempDir() + string(filepath.Separator)
	date := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)
	line := `{"spider":"GPTBot","spider_kind":"train","path":"/xiamen/old.html","http_code":200,"bytes":120}`
	logPath := filepath.Join(dir, date.Format("20060102")+".log")
	if err := os.WriteFile(logPath, []byte(line+"\n"), 0644); err != nil {
		t.Fatalf("写临时日志失败：%v", err)
	}
	s := &StatisticLog{initial: true, Path: dir, placeResolver: w.resolvePlaceFromRecord}
	rows, err := s.CalcGeoCrawlDaily(date)
	if err != nil {
		t.Fatalf("CalcGeoCrawlDaily 失败：%v", err)
	}
	if len(rows) != 1 || rows[0].PlaceId != 0 {
		t.Fatalf("subdomain 旧日志应归 place_id=0，实际 %+v", rows)
	}
}

// R-329 / R-1103 / R-1104：列表与详情按 place_id 过滤，并补分站标题/链接。
func TestGeoCrawlDailyRowsFilterByPlace(t *testing.T) {
	w := newGeoCrawlPlaceTestSite(t, config.PlaceUrlTypeDirectory)
	if err := w.ensureGeoCrawlDailyTable(); err != nil {
		t.Fatalf("ensureGeoCrawlDailyTable 失败：%v", err)
	}
	if err := w.ensureGeoCrawlDailyTable(); err != nil {
		t.Fatalf("二次 ensureGeoCrawlDailyTable 失败：%v", err)
	}
	date := time.Now().Format("2006-01-02")
	vendor := fmt.Sprintf("GeoTest-%d", time.Now().UnixNano())
	rows := []*model.GeoCrawlDaily{
		{StatisticDate: date, Vendor: vendor, Kind: library.SpiderKindSearch, PlaceId: 0, Requests: 1, Bytes: 10, Codes: `{"200":1}`, Paths: `[]`},
		{StatisticDate: date, Vendor: vendor, Kind: library.SpiderKindSearch, PlaceId: 9001, Requests: 2, Bytes: 20, Codes: `{"200":2}`, Paths: `[]`},
		{StatisticDate: date, Vendor: vendor, Kind: library.SpiderKindSearch, PlaceId: 9002, Requests: 3, Bytes: 30, Codes: `{"200":3}`, Paths: `[]`},
	}
	if err := w.DB.Create(&rows).Error; err != nil {
		t.Fatalf("写入日聚合失败（请确认 place_id 列与四列唯一索引已补齐）：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`vendor` = ?", vendor).Delete(&model.GeoCrawlDaily{}).Error
	})

	if all := w.GeoCrawlDailyRows(1, vendor, library.SpiderKindSearch, nil); len(all) != 3 {
		t.Fatalf("不过滤应返回 3 行，实际 %d", len(all))
	}
	zero := uint(0)
	mainRows := w.GeoCrawlDailyRows(1, vendor, "", &zero)
	if len(mainRows) != 1 || mainRows[0].PlaceId != 0 || mainRows[0].PlaceTitle != "" {
		t.Fatalf("place_id=0 应只返回主站行，实际 %+v", mainRows)
	}
	xiamen := uint(9001)
	placeRows := w.GeoCrawlDailyRows(1, vendor, "", &xiamen)
	if len(placeRows) != 1 || placeRows[0].Requests != 2 ||
		placeRows[0].PlaceTitle != "厦门分站" || placeRows[0].PlaceLink == "" {
		t.Fatalf("按分站过滤结果错误: %+v", placeRows)
	}
	detail := w.GeoCrawlDetail(date, vendor, library.SpiderKindSearch, 9001)
	if detail == nil || detail.PlaceId != 9001 || detail.Requests != 2 || detail.PlaceTitle != "厦门分站" {
		t.Fatalf("分站明细错误: %+v", detail)
	}
	mainDetail := w.GeoCrawlDetail(date, vendor, library.SpiderKindSearch, 0)
	if mainDetail == nil || mainDetail.PlaceId != 0 || mainDetail.Requests != 1 {
		t.Fatalf("主站明细错误: %+v", mainDetail)
	}
}
