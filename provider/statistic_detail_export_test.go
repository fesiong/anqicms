package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func newStatisticLogForExportTest(t *testing.T) *StatisticLog {
	t.Helper()
	dir := t.TempDir()
	return &StatisticLog{
		initial: true,
		rwMu:    &sync.RWMutex{},
		Path:    dir + string(os.PathSeparator),
		totals:  map[string]int{},
	}
}

func writeStatisticLogForExportTest(t *testing.T, sl *StatisticLog, date string, records []*Statistic) {
	t.Helper()
	var b strings.Builder
	for _, rec := range records {
		buf, err := json.Marshal(rec)
		if err != nil {
			t.Fatalf("序列化访问记录失败：%v", err)
		}
		b.Write(buf)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(sl.Path, date+".log"), []byte(b.String()), 0644); err != nil {
		t.Fatalf("写入访问日志失败：%v", err)
	}
}

// TestExportStatisticDetailFiltersAndOrder 覆盖按日期/类型筛选、新的在前排序、
// 各导出列映射，以及非法日期（路径穿越形态）返回空数据。
func TestExportStatisticDetailFiltersAndOrder(t *testing.T) {
	sl := newStatisticLogForExportTest(t)
	date := "20261220"
	records := []*Statistic{
		{
			CreatedTime:   1700000000,
			Host:          "a.example.com",
			Url:           "https://ref.example.com/a",
			Path:          "/a",
			RefererSource: "chatgpt",
			Bytes:         100,
			Ip:            "1.1.1.1",
			Device:        "PC",
			HttpCode:      200,
			UserAgent:     "UA-A",
		},
		{
			CreatedTime: 1700000100,
			Host:        "b.example.com",
			Url:         "https://ref.example.com/b",
			Path:        "/b",
			Spider:      "Googlebot",
			Bytes:       200,
			Ip:          "2.2.2.2",
			Device:      "PC",
			HttpCode:    200,
			UserAgent:   "UA-B",
		},
		{
			CreatedTime:   1700000200,
			Host:          "c.example.com",
			Url:           "https://ref.example.com/c",
			Path:          "/c",
			RefererSource: "deepseek",
			Bytes:         300,
			Ip:            "3.3.3.3",
			Device:        "Mobile",
			Spider:        "Baiduspider",
			HttpCode:      404,
			UserAgent:     "UA-C",
		},
	}
	writeStatisticLogForExportTest(t, sl, date, records)

	w := &Website{StatisticLog: sl}
	header, content := w.ExportStatisticDetail(date, "traffic")
	expectedHeader := []string{
		w.Tr("Time"),
		w.Tr("StatisticHost"),
		w.Tr("StatisticUrl"),
		w.Tr("StatisticPath"),
		w.Tr("StatisticRefererSource"),
		w.Tr("StatisticBytes"),
		w.Tr("StatisticIp"),
		w.Tr("StatisticDevice"),
		w.Tr("StatisticSpider"),
		w.Tr("StatisticHttpCode"),
		w.Tr("StatisticUserAgent"),
	}
	if len(header) != len(expectedHeader) {
		t.Fatalf("表头列数应为 %d，实际 %d", len(expectedHeader), len(header))
	}
	for i := range expectedHeader {
		if header[i] != expectedHeader[i] {
			t.Errorf("表头第 %d 列应为 %q，实际 %q", i, expectedHeader[i], header[i])
		}
	}
	if len(content) != 3 {
		t.Fatalf("应导出全部 3 条访问记录，实际 %d", len(content))
	}
	// 与列表页同序：新的在前。
	if content[0][1] != "c.example.com" || content[1][1] != "b.example.com" || content[2][1] != "a.example.com" {
		t.Fatalf("导出顺序应为新的在前，实际：%v / %v / %v", content[0][1], content[1][1], content[2][1])
	}
	row := content[0]
	want := []interface{}{
		time.Unix(1700000200, 0).Format("2006-01-02 15:04:05"),
		"c.example.com",
		"https://ref.example.com/c",
		"/c",
		"deepseek",
		300,
		"3.3.3.3",
		"Mobile",
		"Baiduspider",
		404,
		"UA-C",
	}
	for i := range want {
		if row[i] != want[i] {
			t.Errorf("第 %d 列应为 %v，实际 %v", i, want[i], row[i])
		}
	}

	// spider 类型只导出 spiders；这里两条蜘蛛记录都要保留。
	_, spiderRows := w.ExportStatisticDetail(date, "spider")
	if len(spiderRows) != 2 {
		t.Fatalf("spider 类型应导出 2 条蜘蛛记录，实际 %d", len(spiderRows))
	}
	if spiderRows[0][8] != "Baiduspider" || spiderRows[1][8] != "Googlebot" {
		t.Errorf("spider 导出应仅含蜘蛛记录且新的在前，实际：%v / %v", spiderRows[0][8], spiderRows[1][8])
	}

	// 非法日期不能拼进文件路径，也不应返回数据。
	for _, badDate := range []string{"../../etc/passwd", "2026-12-20", "20261301", "../20261220"} {
		_, badRows := w.ExportStatisticDetail(badDate, "traffic")
		if len(badRows) != 0 {
			t.Errorf("非法日期 %q 应导出空数据，实际 %d 条", badDate, len(badRows))
		}
	}
}

// TestExportStatisticDetailDefaultDateAndCap 覆盖 date 为空默认当天，以及超上限时
// 通过环形缓冲保留最新的若干条。
func TestExportStatisticDetailDefaultDateAndCap(t *testing.T) {
	sl := newStatisticLogForExportTest(t)
	today := time.Now().Format("20060102")
	writeStatisticLogForExportTest(t, sl, today, []*Statistic{
		{CreatedTime: 1700000001, Host: "t1.example.com"},
		{CreatedTime: 1700000002, Host: "t2.example.com"},
		{CreatedTime: 1700000003, Host: "t3.example.com"},
	})

	origMax := statisticDetailExportMaxRows
	t.Cleanup(func() { statisticDetailExportMaxRows = origMax })

	w := &Website{StatisticLog: sl}
	_, rows := w.ExportStatisticDetail("", "traffic")
	if len(rows) != 3 || rows[0][1] != "t3.example.com" || rows[2][1] != "t1.example.com" {
		t.Fatalf("空日期应导出当天全部记录且新的在前，实际 %d 条", len(rows))
	}

	statisticDetailExportMaxRows = 2
	_, rows = w.ExportStatisticDetail(today, "traffic")
	if len(rows) != 2 {
		t.Fatalf("上限为 2 时应只导出 2 条，实际 %d", len(rows))
	}
	if rows[0][1] != "t3.example.com" || rows[1][1] != "t2.example.com" {
		t.Errorf("截断后应保留最新 2 条且新的在前，实际：%v / %v", rows[0][1], rows[1][1])
	}

	statisticDetailExportMaxRows = 1
	_, rows = w.ExportStatisticDetail(today, "traffic")
	if len(rows) != 1 || rows[0][1] != "t3.example.com" {
		t.Fatalf("上限为 1 时应只保留最新 1 条，实际 %v", rows)
	}
}

// TestStatisticLogReadRejectsInvalidDate 验证列表读取同样拒绝非法日期。
func TestStatisticLogReadRejectsInvalidDate(t *testing.T) {
	sl := newStatisticLogForExportTest(t)
	if list, total := sl.Read("../20261220", "traffic", 0, 20); len(list) != 0 || total != 0 {
		t.Fatalf("Read 应拒绝非法日期，实际 %d 条 / total=%d", len(list), total)
	}
}
