package provider

import (
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"kandaoni.com/anqicms/config"
)

const (
	BackupFrequencyDaily   = "daily"
	BackupFrequencyWeekly  = "weekly"
	BackupFrequencyMonthly = "monthly"
	BackupFrequencyCron    = "cron"
	DefaultBackupTimeOfDay = "02:00"

	// BackupMinFreeBytes 是备份前/备份中必须保留的最小磁盘空闲空间（1GB）。
	// 低于该值即拒绝或中止备份，避免磁盘写满引发数据库等未知故障。
	BackupMinFreeBytes int64 = 1 << 30
)

// backupCronParser 支持标准 5 字段 cron 与 @daily/@hourly 等描述符。
var backupCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// parseBackupCronExpr 解析定时备份 cron 表达式。
// @every 的 Next(t) 依赖传入的基准时刻（t+Delay），而 BackupScheduleMatches 用 now-1min
// 推导并在当前分钟窗口比较，除 @every 1m 外永不命中；因此直接拒绝，避免「配置成功却永不执行」。
func parseBackupCronExpr(expr string) (cron.Schedule, error) {
	trimmed := strings.TrimSpace(expr)
	if strings.HasPrefix(trimmed, "@every") {
		return nil, fmt.Errorf("@every expressions are not supported for scheduled backups; use a fixed cron expression")
	}
	return backupCronParser.Parse(trimmed)
}

// ParseBackupTimeOfDay 校验并解析 "HH:MM"（24 小时制，允许 "2:00" 这种单数字小时）。
func ParseBackupTimeOfDay(value string) (int, int, error) {
	parts := strings.Split(strings.TrimSpace(value), ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid backup time %q: expected HH:MM", value)
	}
	hour, err := strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, 0, fmt.Errorf("invalid backup hour %q: expected 0-23", parts[0])
	}
	minute, err := strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("invalid backup minute %q: expected 0-59", parts[1])
	}
	return hour, minute, nil
}

// ValidateBackupSchedule 校验定时备份规则的合法性；非法规则不得落库。
func ValidateBackupSchedule(cfg *config.PluginBackupScheduleConfig) error {
	if cfg == nil {
		return fmt.Errorf("backup schedule is nil")
	}
	if cfg.RetentionCount < 0 || cfg.RetentionCount > 365 {
		return fmt.Errorf("retention_count must be between 0 and 365")
	}
	if len([]rune(cfg.RemarkPrefix)) > 100 {
		return fmt.Errorf("remark_prefix is too long (max 100 characters)")
	}
	switch cfg.Frequency {
	case "", BackupFrequencyDaily, BackupFrequencyWeekly, BackupFrequencyMonthly:
		if _, _, err := ParseBackupTimeOfDay(cfg.TimeOfDay); err != nil {
			return err
		}
		if cfg.Frequency == BackupFrequencyWeekly && (cfg.Weekday < 1 || cfg.Weekday > 7) {
			return fmt.Errorf("weekday must be between 1 and 7")
		}
		if cfg.Frequency == BackupFrequencyMonthly && (cfg.MonthDay < 1 || cfg.MonthDay > 31) {
			return fmt.Errorf("month_day must be between 1 and 31")
		}
	case BackupFrequencyCron:
		expr := strings.TrimSpace(cfg.CronExpr)
		if expr == "" {
			return fmt.Errorf("cron_expr is required when frequency is cron")
		}
		if _, err := parseBackupCronExpr(expr); err != nil {
			return fmt.Errorf("invalid cron_expr %q: %w", expr, err)
		}
	default:
		return fmt.Errorf("unknown backup frequency %q", cfg.Frequency)
	}
	return nil
}

// NextBackupRun 返回严格晚于 from 的下一次执行时间（Unix 秒），按 loc 时区计算。
func NextBackupRun(cfg *config.PluginBackupScheduleConfig, from time.Time, loc *time.Location) (int64, error) {
	if cfg == nil {
		return 0, fmt.Errorf("backup schedule is nil")
	}
	if loc == nil {
		loc = time.Local
	}
	base := from.In(loc)
	freq := cfg.Frequency
	if freq == "" {
		freq = BackupFrequencyDaily
	}

	switch freq {
	case BackupFrequencyCron:
		expr := strings.TrimSpace(cfg.CronExpr)
		if expr == "" {
			return 0, fmt.Errorf("cron_expr is required")
		}
		sched, err := parseBackupCronExpr(expr)
		if err != nil {
			return 0, err
		}
		return sched.Next(base).Unix(), nil

	case BackupFrequencyDaily, BackupFrequencyWeekly, BackupFrequencyMonthly:
		hour, minute, err := ParseBackupTimeOfDay(cfg.TimeOfDay)
		if err != nil {
			return 0, err
		}
		if freq == BackupFrequencyDaily {
			candidate := time.Date(base.Year(), base.Month(), base.Day(), hour, minute, 0, 0, loc)
			if candidate.After(base) {
				return candidate.Unix(), nil
			}
			return candidate.AddDate(0, 0, 1).Unix(), nil
		}
		if freq == BackupFrequencyWeekly {
			target := time.Weekday(cfg.Weekday % 7)
			if cfg.Weekday == 7 {
				target = time.Sunday
			}
			days := (int(target) - int(base.Weekday()) + 7) % 7
			candidate := time.Date(base.Year(), base.Month(), base.Day(), hour, minute, 0, 0, loc).AddDate(0, 0, days)
			if days == 0 && !candidate.After(base) {
				candidate = candidate.AddDate(0, 0, 7)
			}
			return candidate.Unix(), nil
		}
		// monthly：当月不存在 month_day（如 2 月 31 日）则按标准 cron 语义跳过该月。
		monthDay := cfg.MonthDay
		if monthDay < 1 || monthDay > 31 {
			return 0, fmt.Errorf("month_day must be between 1 and 31")
		}
		for offset := 0; offset < 24; offset++ {
			year := base.Year()
			month := base.Month() + time.Month(offset)
			normalized := time.Date(year, month, 1, 0, 0, 0, 0, loc)
			candidate := time.Date(normalized.Year(), normalized.Month(), monthDay, hour, minute, 0, 0, loc)
			if candidate.Day() != monthDay || candidate.Month() != normalized.Month() {
				continue
			}
			if candidate.After(base) {
				return candidate.Unix(), nil
			}
		}
		return 0, fmt.Errorf("cannot find next monthly backup run")

	default:
		return 0, fmt.Errorf("unknown backup frequency %q", freq)
	}
}

// PreviewBackupRuns 返回从 from 起的接下来 count 次执行时间（Unix 秒）。
func PreviewBackupRuns(cfg *config.PluginBackupScheduleConfig, from time.Time, loc *time.Location, count int) ([]int64, error) {
	if count <= 0 || count > 20 {
		count = 5
	}
	runs := make([]int64, 0, count)
	cursor := from
	for i := 0; i < count; i++ {
		next, err := NextBackupRun(cfg, cursor, loc)
		if err != nil {
			return nil, err
		}
		runs = append(runs, next)
		cursor = time.Unix(next, 0)
	}
	return runs, nil
}

// BackupScheduleMatches 判断 now 是否落在计划执行的分钟窗口内。
func BackupScheduleMatches(cfg *config.PluginBackupScheduleConfig, now time.Time, loc *time.Location) (bool, error) {
	if loc == nil {
		loc = time.Local
	}
	localNow := now.In(loc)
	next, err := NextBackupRun(cfg, localNow.Add(-time.Minute), loc)
	if err != nil {
		return false, err
	}
	return time.Unix(next, 0).In(loc).Format("2006-01-02 15:04") == localNow.Format("2006-01-02 15:04"), nil
}

var scheduledBackupLocks sync.Map // siteId -> *sync.Mutex

func scheduledBackupLock(siteId uint) *sync.Mutex {
	lock, _ := scheduledBackupLocks.LoadOrStore(siteId, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// RunScheduledBackup 按站点规则执行一次定时备份：
// 到期判断与同分钟去重 → 空间预判（必要时腾挪） → 执行备份 → 成功后清理旧自动备份 → 回写运行状态。
func (w *Website) RunScheduledBackup(now time.Time) error {
	if w == nil || !w.Initialed || w.DB == nil {
		return nil
	}
	cfg := w.GetBackupSchedule()
	if cfg == nil || !cfg.Enabled {
		return nil
	}
	loc := CurrentLocation()
	matched, err := BackupScheduleMatches(cfg, now, loc)
	if err != nil || !matched {
		return err
	}
	window := now.In(loc).Format("2006-01-02 15:04")
	if cfg.LastRunAt > 0 && time.Unix(cfg.LastRunAt, 0).In(loc).Format("2006-01-02 15:04") == window {
		return nil
	}
	lock := scheduledBackupLock(w.Id)
	if !lock.TryLock() {
		return nil
	}
	defer lock.Unlock()

	live := GetWebsite(w.Id)
	if live == nil {
		live = w
	}
	// 拿锁后重新读取并判重，消除锁外检查与并发调度之间的 TOCTOU 窗口。
	cfg = live.GetBackupSchedule()
	if cfg == nil || !cfg.Enabled {
		return nil
	}
	matched, err = BackupScheduleMatches(cfg, now, loc)
	if err != nil || !matched {
		return err
	}
	if cfg.LastRunAt > 0 && time.Unix(cfg.LastRunAt, 0).In(loc).Format("2006-01-02 15:04") == window {
		return nil
	}

	// 先记录本次触发，避免同一分钟窗口重复执行。
	if err := UpdateBackupSchedule(live, func(c *config.PluginBackupScheduleConfig) (bool, error) {
		c.LastRunAt = now.Unix()
		c.LastRunStatus = "running"
		c.LastRunMessage = ""
		return true, nil
	}); err != nil {
		log.Printf("站点 %d 定时备份状态写入失败：%v", live.Id, err)
	}

	runErr := func() error {
		// 正常顺序是先完成备份再清理，避免本次失败白白丢失恢复点；
		// 仅当空间预判不足时先按保留份数清理旧自动备份腾挪空间（仍保留 RetentionCount 份）。
		if _, _, ok, _ := CheckBackupSpace(live); !ok && cfg.RetentionCount > 0 {
			if _, pruneErr := live.PruneAutoBackups(cfg.RetentionCount); pruneErr != nil {
				log.Printf("站点 %d 定时备份清理旧备份出错：%v", live.Id, pruneErr)
			}
		}
		if _, _, ok, msg := CheckBackupSpace(live); !ok {
			return errors.New(msg)
		}
		status, backupErr := live.newBackupWithTrigger(BackupTriggerSchedule)
		if backupErr != nil {
			return backupErr
		}
		if err := status.BackupData(); err != nil {
			return err
		}
		if cfg.RetentionCount > 0 {
			if _, pruneErr := live.PruneAutoBackups(cfg.RetentionCount); pruneErr != nil {
				log.Printf("站点 %d 定时备份清理旧备份出错：%v", live.Id, pruneErr)
			}
		}
		return nil
	}()

	if err := UpdateBackupSchedule(live, func(final *config.PluginBackupScheduleConfig) (bool, error) {
		final.LastRunAt = now.Unix()
		if runErr != nil {
			final.LastRunStatus = "failed"
			final.LastRunMessage = runErr.Error()
		} else {
			final.LastRunStatus = "success"
			final.LastRunMessage = ""
		}
		if next, nextErr := NextBackupRun(final, time.Now(), loc); nextErr == nil {
			final.NextRunAt = next
		}
		return true, nil
	}); err != nil {
		log.Printf("站点 %d 定时备份结果写入失败：%v", live.Id, err)
	}
	if runErr != nil {
		log.Printf("站点 %d 定时备份失败：%v", live.Id, runErr)
	}
	return runErr
}
