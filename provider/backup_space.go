package provider

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/response"
)

const (
	backupSafetyMargin       int64 = 32 << 20 // 32MB 固定冗余
	backupSizeGrowthRatio          = 1.3      // 有历史基线时的增长系数
	backupFirstEstimateRatio       = 1.5      // 首次备份的数据库原始大小放大系数
)

// backupDiskFree 返回目录所在文件系统的可用字节；测试中可替换以注入空间场景。
var backupDiskFree = func(dir string) (int64, error) {
	return diskFreeBytes(dir)
}

func formatBackupBytes(v int64) string {
	if v < 0 {
		v = 0
	}
	const gb = 1 << 30
	const mb = 1 << 20
	if v >= gb {
		return fmt.Sprintf("%.2f GB", float64(v)/float64(gb))
	}
	if v >= mb {
		return fmt.Sprintf("%.1f MB", float64(v)/float64(mb))
	}
	return fmt.Sprintf("%d KB", v/1024)
}

func backupDirPath(w *Website) string {
	return filepath.Join(w.DataPath, "backup")
}

func ensureBackupDir(w *Website) (string, error) {
	dir := backupDirPath(w)
	if err := os.MkdirAll(dir, os.ModePerm); err != nil {
		return "", err
	}
	return dir, nil
}

// countedWriter 统计实际落盘到备份文件的字节数，用于写盘过程中的二次空间闸门。
type countedWriter struct {
	w       io.Writer
	written int64
}

func (c *countedWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.written += int64(n)
	return n, err
}

// backupScheduleMu 保护 Website.PluginBackupSchedule 指针及其字段的并发读写：
// 调度器（后台）与设置页（前台请求）会同时访问同一站点的定时备份配置。
var backupScheduleMu sync.RWMutex

func defaultBackupScheduleConfig() *config.PluginBackupScheduleConfig {
	return &config.PluginBackupScheduleConfig{
		Frequency: BackupFrequencyDaily,
		TimeOfDay: DefaultBackupTimeOfDay,
		Weekday:   1,
		MonthDay:  1,
	}
}

// GetBackupSchedule 从站点注册表读取最新定时备份配置副本（请求副本可能滞后）。
// 返回副本而非内部指针，避免调用方与调度器对同一结构体产生数据竞争。
func (w *Website) GetBackupSchedule() *config.PluginBackupScheduleConfig {
	if w == nil {
		return &config.PluginBackupScheduleConfig{}
	}
	backupScheduleMu.RLock()
	defer backupScheduleMu.RUnlock()
	if live := GetWebsite(w.Id); live != nil && live.PluginBackupSchedule != nil {
		clone := *live.PluginBackupSchedule
		return &clone
	}
	if w.PluginBackupSchedule != nil {
		clone := *w.PluginBackupSchedule
		return &clone
	}
	return defaultBackupScheduleConfig()
}

// UpdateBackupSchedule 在锁下对站点定时备份配置做原子读-改-写并持久化。
// mutate 返回 false 表示无需保存；保存失败时返回错误且不更新内存中的 live 配置。
func UpdateBackupSchedule(w *Website, mutate func(*config.PluginBackupScheduleConfig) (bool, error)) error {
	if w == nil || w.DB == nil {
		return fmt.Errorf("website is not ready")
	}
	backupScheduleMu.Lock()
	defer backupScheduleMu.Unlock()
	live := GetWebsite(w.Id)
	if live == nil {
		live = w
	}
	if live.DB == nil {
		return fmt.Errorf("website is not ready")
	}
	if live.PluginBackupSchedule == nil {
		live.PluginBackupSchedule = defaultBackupScheduleConfig()
	}
	next := *live.PluginBackupSchedule
	changed, err := mutate(&next)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	if err := live.SaveSettingValue(BackupScheduleSettingKey, &next); err != nil {
		return err
	}
	live.PluginBackupSchedule = &next
	return nil
}

// SaveBackupSchedule 校验并持久化定时备份规则，成功后才同步站点注册表对象。
func SaveBackupSchedule(w *Website, cfg *config.PluginBackupScheduleConfig) error {
	if err := ValidateBackupSchedule(cfg); err != nil {
		return err
	}
	if w == nil || w.DB == nil {
		return fmt.Errorf("website is not ready")
	}
	next := *cfg
	nextRun, err := NextBackupRun(&next, time.Now(), CurrentLocation())
	if err != nil {
		return err
	}

	backupScheduleMu.Lock()
	defer backupScheduleMu.Unlock()
	live := GetWebsite(w.Id)
	if live == nil {
		live = w
	}
	if live.DB == nil {
		return fmt.Errorf("website is not ready")
	}
	// 运行态字段以 live 当前值为准，避免管理员打开设置页期间后台状态更新被表单回退。
	if cur := live.PluginBackupSchedule; cur != nil {
		next.LastRunAt = cur.LastRunAt
		next.LastRunStatus = cur.LastRunStatus
		next.LastRunMessage = cur.LastRunMessage
		next.LastBackupSize = cur.LastBackupSize
	}
	next.NextRunAt = nextRun
	if err := live.SaveSettingValue(BackupScheduleSettingKey, &next); err != nil {
		return err
	}
	live.PluginBackupSchedule = &next
	return nil
}

func estimateDatabaseBytes(db *gorm.DB) (int64, error) {
	if db == nil {
		return 0, fmt.Errorf("database is not ready")
	}
	var total int64
	switch dialect.Of(db).Kind() {
	case dialect.Postgres:
		err := db.Raw(`SELECT COALESCE(SUM(pg_total_relation_size(c.oid)), 0) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema() AND c.relkind IN ('r','p','m')`).Scan(&total).Error
		return total, err
	default:
		err := db.Raw(`SELECT COALESCE(SUM(DATA_LENGTH + INDEX_LENGTH), 0) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE()`).Scan(&total).Error
		return total, err
	}
}

func dirTotalBytes(dir string) int64 {
	if dir == "" {
		return 0
	}
	stat, err := os.Stat(dir)
	if err != nil {
		return 0
	}
	if !stat.IsDir() {
		return stat.Size()
	}
	var total int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// estimateBackupBytes 预估下一次备份所需磁盘空间（fail closed：无法估算时返回错误）。
func estimateBackupBytes(w *Website) (int64, error) {
	if w == nil {
		return 0, fmt.Errorf("website is nil")
	}
	var baseline int64
	if cfg := w.GetBackupSchedule(); cfg != nil && cfg.LastBackupSize > 0 {
		baseline = cfg.LastBackupSize
	} else {
		// 兼容尚未记录基线的存量站点：取已有备份中最大的一份作为保守基线。
		files, _ := os.ReadDir(filepath.Join(w.DataPath, "backup"))
		for _, f := range files {
			if f.IsDir() || (!strings.HasSuffix(f.Name(), ".zip") && !strings.HasSuffix(f.Name(), ".sql")) {
				continue
			}
			if info, err := f.Info(); err == nil && info.Size() > baseline {
				baseline = info.Size()
			}
		}
	}
	if baseline > 0 {
		return int64(float64(baseline)*backupSizeGrowthRatio) + backupSafetyMargin, nil
	}

	// 首次备份：数据库原始大小 + 模板与静态资源实际大小，乘放大系数。
	dbBytes, err := estimateDatabaseBytes(w.DB)
	if err != nil {
		return 0, fmt.Errorf("estimate database size failed: %w", err)
	}
	tplDir := w.GetTemplateDir()
	fileBytes := dirTotalBytes(tplDir)
	if tplDir != "" {
		fileBytes += dirTotalBytes(filepath.Join(w.PublicPath, "static", filepath.Base(tplDir)))
	}
	return int64(float64(dbBytes+fileBytes)*backupFirstEstimateRatio) + backupSafetyMargin, nil
}

// CheckBackupSpace 在启动备份前预判磁盘空间。返回可用空间、预计占用、是否允许执行及说明。
func CheckBackupSpace(w *Website) (free int64, estimated int64, ok bool, message string) {
	dir, err := ensureBackupDir(w)
	if err != nil {
		return 0, 0, false, fmt.Sprintf("无法准备备份目录：%v", err)
	}
	free, err = backupDiskFree(dir)
	if err != nil {
		return 0, 0, false, fmt.Sprintf("无法获取磁盘剩余空间：%v", err)
	}
	estimated, err = estimateBackupBytes(w)
	if err != nil {
		return free, 0, false, err.Error()
	}
	required := estimated + BackupMinFreeBytes
	if free < required {
		return free, estimated, false, fmt.Sprintf("磁盘可用空间不足：当前可用 %s，预计本次备份需要 %s，且须至少保留 %s 空闲空间",
			formatBackupBytes(free), formatBackupBytes(estimated), formatBackupBytes(BackupMinFreeBytes))
	}
	return free, estimated, true, ""
}

func checkBackupSpaceDuringWrite(w *Website, written int64) error {
	dir, err := ensureBackupDir(w)
	if err != nil {
		return err
	}
	free, err := backupDiskFree(dir)
	if err != nil {
		return fmt.Errorf("无法检查磁盘剩余空间：%w", err)
	}
	// 写盘中须始终保留 1GB 余量，避免磁盘被写满影响数据库与系统运行。
	if free < written+BackupMinFreeBytes {
		return fmt.Errorf("备份过程中磁盘剩余空间不足，已中止：当前可用 %s，已写入 %s，须保留 %s 空闲空间",
			formatBackupBytes(free), formatBackupBytes(written), formatBackupBytes(BackupMinFreeBytes))
	}
	return nil
}

func (bs *BackupStatus) checkDiskSpace() error {
	if bs == nil || bs.spaceCounter == nil {
		return nil
	}
	return checkBackupSpaceDuringWrite(bs.w, bs.spaceCounter.written)
}

// BackupScheduleStatus 组装前端需要的配置、空间与下次执行信息。
func (w *Website) BackupScheduleStatus() response.BackupScheduleStatus {
	cfg := *w.GetBackupSchedule()
	next, err := NextBackupRun(&cfg, time.Now(), CurrentLocation())
	if err == nil {
		cfg.NextRunAt = next
	}
	free, estimated, ok, msg := CheckBackupSpace(w)
	loc := CurrentLocation()
	return response.BackupScheduleStatus{
		Config:        &cfg,
		FreeSpace:     free,
		EstimatedSize: estimated,
		MinFreeBytes:  BackupMinFreeBytes,
		CanBackup:     ok,
		SpaceMessage:  msg,
		Timezone:      loc.String(),
	}
}

// PruneAutoBackups 仅清理超出保留份数的自动备份，手动创建/导入的备份永不自动删。
func (w *Website) PruneAutoBackups(keep int) (int, error) {
	if keep <= 0 {
		return 0, nil
	}
	list := w.GetBackupList() // GetBackupList 已按 LastMod 降序排列
	removed := 0
	seen := 0
	for _, item := range list {
		if item.Trigger != BackupTriggerSchedule {
			continue
		}
		seen++
		if seen <= keep {
			continue
		}
		if err := w.DeleteBackupData(item.Name); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}
