package provider

import (
	"bytes"
	"database/sql/driver"
	"errors"
	"fmt"
	"log"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// TestProcessConversionPostbacksLogsDBErrors 锁住队列恢复/超时路径上的 DB 错误可观测性：
//   - sending 超时复位失败记日志；
//   - hold 超时查询失败记日志并提前返回（不带着空列表继续）；
//   - hold 超时取消更新失败记日志，且不再刷新归因。
//
// 反向对照：修复前三处都是 `_ = ...Error`，日志断言为空会失败。
func TestProcessConversionPostbacksLogsDBErrors(t *testing.T) {
	newSite := func(t *testing.T, d *reviewSQLDriver) (*Website, *bytes.Buffer) {
		w := &Website{
			Id: 7201,
			DB: newReviewSQLDB(t, d),
			PluginConversion: &config.PluginConversionConfig{
				Open: true, PostbackEnabled: true, PostbackBatchSize: 20,
			},
		}
		var logBuf bytes.Buffer
		oldWriter := log.Writer()
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(oldWriter) })
		return w, &logBuf
	}

	t.Run("复位 sending 与查询 hold 的 DB 错误均记日志", func(t *testing.T) {
		d := &reviewSQLDriver{}
		d.onQuery = func(query string, args []driver.NamedValue) (driver.Rows, error) {
			if strings.Contains(query, "information_schema.tables") {
				return reviewScalarRows(int64(1)), nil
			}
			if strings.Contains(query, "conversion_postback") && strings.Contains(query, "DISTINCT") {
				return nil, errors.New("hold select failed")
			}
			return nil, fmt.Errorf("unexpected query: %s", query)
		}
		d.onExec = func(query string, args []driver.NamedValue) (driver.Result, error) {
			if strings.Contains(query, "conversion_postback") {
				return nil, errors.New("sending reset failed")
			}
			return nil, fmt.Errorf("unexpected exec: %s", query)
		}
		w, logBuf := newSite(t, d)
		w.processConversionPostbacks()
		out := logBuf.String()
		if !strings.Contains(out, "复位超时 sending 转化回传失败") || !strings.Contains(out, "sending reset failed") {
			t.Fatalf("sending 复位失败未记日志：%q", out)
		}
		if !strings.Contains(out, "查询超时 hold 转化回传失败") || !strings.Contains(out, "hold select failed") {
			t.Fatalf("hold 查询失败未记日志：%q", out)
		}
		if strings.Contains(out, "取消超时 hold") {
			t.Fatalf("hold 查询失败后不应继续执行取消更新：%q", out)
		}
	})

	t.Run("取消 hold 失败记日志且不刷新归因", func(t *testing.T) {
		d := &reviewSQLDriver{}
		d.onQuery = func(query string, args []driver.NamedValue) (driver.Rows, error) {
			switch {
			case strings.Contains(query, "information_schema.tables"):
				return reviewScalarRows(int64(1)), nil
			case strings.Contains(query, "conversion_postback") && strings.Contains(query, "DISTINCT"):
				return &reviewSQLRows{cols: []string{"event_id"}, rows: [][]driver.Value{{"evt-timeout-1"}}}, nil
			case strings.Contains(query, "conversion_attribution"):
				return nil, errors.New("refresh should not run")
			default:
				return nil, errors.New("find pending failed")
			}
		}
		d.onExec = func(query string, args []driver.NamedValue) (driver.Result, error) {
			if strings.Contains(query, "conversion_postback") {
				return nil, errors.New("cancel hold failed")
			}
			return nil, fmt.Errorf("unexpected exec: %s", query)
		}
		w, logBuf := newSite(t, d)
		w.processConversionPostbacks()
		out := logBuf.String()
		if !strings.Contains(out, "取消超时 hold 转化回传失败") || !strings.Contains(out, "cancel hold failed") {
			t.Fatalf("取消 hold 失败未记日志：%q", out)
		}
		for _, q := range d.snapshotQueries() {
			if strings.Contains(q, "conversion_attribution") {
				t.Fatalf("取消更新失败后不应刷新归因：%s", q)
			}
		}
	})
}
