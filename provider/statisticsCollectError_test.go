package provider

import (
	"bytes"
	"database/sql/driver"
	"errors"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/request"
)

// TestCollectStatEventsLogsNonDuplicateErrors 锁住「非重复键的入库错误必须可观测」：
// 只有重复键（客户端重试/并发重复）可以静默跳过，其余 DB 故障必须记日志并计入 failed。
// 反向对照：修复前 `continue` 无条件吞掉所有错误 —— 本用例的日志断言与 failed 断言都会失败。
func TestCollectStatEventsLogsNonDuplicateErrors(t *testing.T) {
	now := time.Now()
	ev := statTestEvent(now)
	ev.EventId = "stat-err-1"
	in := statTestInput(now)

	setup := func(createErr error) (*Website, *bytes.Buffer) {
		d := &reviewSQLDriver{}
		d.onQuery = func(query string, args []driver.NamedValue) (driver.Rows, error) {
			if strings.Contains(query, "information_schema.tables") {
				return reviewScalarRows(int64(1)), nil
			}
			if strings.Contains(query, "count(*)") {
				return reviewScalarRows(int64(0)), nil
			}
			return nil, fmt.Errorf("unexpected query: %s", query)
		}
		d.onExec = func(query string, args []driver.NamedValue) (driver.Result, error) {
			if strings.Contains(query, "INSERT INTO `stat_event`") {
				if createErr != nil {
					return nil, createErr
				}
				return driver.RowsAffected(1), nil
			}
			return nil, fmt.Errorf("unexpected exec: %s", query)
		}
		w := &Website{
			Id:     7001,
			DB:     newReviewSQLDB(t, d),
			System: &config.SystemConfig{Timezone: "UTC"},
			PluginStatistics: &config.PluginStatisticConfig{
				Open: true, IpMode: config.StatisticIpModeMask, RetentionDays: 90, SiteSecret: statTestSecret,
			},
		}
		var logBuf bytes.Buffer
		oldWriter := log.Writer()
		log.SetOutput(&logBuf)
		t.Cleanup(func() { log.SetOutput(oldWriter) })
		return w, &logBuf
	}

	t.Run("非重复键错误记日志并计入失败", func(t *testing.T) {
		w, logBuf := setup(errors.New("disk full"))
		inserted, failed := w.CollectStatEventsWithResult([]request.StatCollectEvent{*ev}, in)
		if inserted != 0 || failed != 1 {
			t.Fatalf("CollectStatEventsWithResult = (%d, %d), want (0, 1)", inserted, failed)
		}
		// 兼容旧入口：返回值仍只计成功入库条数。
		if got := w.CollectStatEvents([]request.StatCollectEvent{*ev}, in); got != 0 {
			t.Fatalf("CollectStatEvents 失败时应返回 0，实得 %d", got)
		}
		out := logBuf.String()
		if !strings.Contains(out, "写入统计事件") || !strings.Contains(out, "stat-err-1") {
			t.Fatalf("非重复键 DB 错误未产生可观测日志，实际日志：%q", out)
		}
	})

	t.Run("重复键仍静默跳过且不记错误日志", func(t *testing.T) {
		w, logBuf := setup(&mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'stat-err-1' for key 'uk_stat_event_event_id'"})
		ins, fail := w.CollectStatEventsWithResult([]request.StatCollectEvent{*ev}, in)
		if ins != 0 || fail != 0 {
			t.Fatalf("重复键应静默跳过：inserted=%d failed=%d, want 0,0（日志：%q）", ins, fail, logBuf.String())
		}
		if out := logBuf.String(); out != "" {
			t.Fatalf("重复键不应产生错误日志，实际：%q", out)
		}
	})
}
