package provider

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
)

func TestParseBackupTimeOfDay(t *testing.T) {
	valid := []struct {
		in string
		h  int
		m  int
	}{
		{"02:00", 2, 0},
		{"23:59", 23, 59},
		{"0:05", 0, 5},
	}
	for _, tc := range valid {
		h, m, err := ParseBackupTimeOfDay(tc.in)
		if err != nil || h != tc.h || m != tc.m {
			t.Fatalf("ParseBackupTimeOfDay(%q) = %d:%d, %v; want %d:%d", tc.in, h, m, err, tc.h, tc.m)
		}
	}
	for _, in := range []string{"", "24:00", "02:60", "2", "02:00:00", "ab:cd"} {
		if _, _, err := ParseBackupTimeOfDay(in); err == nil {
			t.Fatalf("ParseBackupTimeOfDay(%q) should fail", in)
		}
	}
}

func TestValidateBackupSchedule(t *testing.T) {
	good := []config.PluginBackupScheduleConfig{
		{Frequency: BackupFrequencyDaily, TimeOfDay: "02:00", RetentionCount: 7},
		{Frequency: BackupFrequencyWeekly, TimeOfDay: "03:15", Weekday: 1},
		{Frequency: BackupFrequencyMonthly, TimeOfDay: "04:30", MonthDay: 28},
		{Frequency: BackupFrequencyCron, CronExpr: "0 2 * * *", RetentionCount: 0},
	}
	for i := range good {
		if err := ValidateBackupSchedule(&good[i]); err != nil {
			t.Fatalf("valid schedule %+v rejected: %v", good[i], err)
		}
	}
	bad := []config.PluginBackupScheduleConfig{
		{Frequency: BackupFrequencyDaily, TimeOfDay: "25:00"},
		{Frequency: BackupFrequencyWeekly, TimeOfDay: "02:00", Weekday: 8},
		{Frequency: BackupFrequencyMonthly, TimeOfDay: "02:00", MonthDay: 32},
		{Frequency: BackupFrequencyCron, CronExpr: "not-a-cron"},
		{Frequency: BackupFrequencyCron, CronExpr: ""},
		{Frequency: "unknown", TimeOfDay: "02:00"},
		{Frequency: BackupFrequencyDaily, TimeOfDay: "02:00", RetentionCount: -1},
		{Frequency: BackupFrequencyDaily, TimeOfDay: "02:00", RetentionCount: 366},
	}
	for i := range bad {
		if err := ValidateBackupSchedule(&bad[i]); err == nil {
			t.Fatalf("invalid schedule %+v accepted", bad[i])
		}
	}
}

func TestNextBackupRunAndScheduleMatches(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	daily := &config.PluginBackupScheduleConfig{Frequency: BackupFrequencyDaily, TimeOfDay: "02:00"}
	from := time.Date(2026, 12, 25, 1, 30, 0, 0, loc)
	want := time.Date(2026, 12, 25, 2, 0, 0, 0, loc).Unix()
	next, err := NextBackupRun(daily, from, loc)
	if err != nil || next != want {
		t.Fatalf("daily next = %d, %v; want %d", next, err, want)
	}
	// 跨日滚动
	fromAfter := time.Date(2026, 12, 25, 2, 0, 1, 0, loc)
	next, err = NextBackupRun(daily, fromAfter, loc)
	if err != nil || next != time.Date(2026, 12, 26, 2, 0, 0, 0, loc).Unix() {
		t.Fatalf("daily rollover = %d, %v", next, err)
	}
	// 分钟窗口命中与不命中
	if ok, err := BackupScheduleMatches(daily, time.Date(2026, 12, 25, 2, 0, 5, 0, loc), loc); err != nil || !ok {
		t.Fatalf("02:00:05 should match, got %v, %v", ok, err)
	}
	if ok, err := BackupScheduleMatches(daily, time.Date(2026, 12, 25, 2, 1, 5, 0, loc), loc); err != nil || ok {
		t.Fatalf("02:01:05 should not match, got %v, %v", ok, err)
	}
	// 反向对照：把时刻改成 03:00 后，02:00 窗口必须不再命中
	changed := *daily
	changed.TimeOfDay = "03:00"
	if ok, _ := BackupScheduleMatches(&changed, time.Date(2026, 12, 25, 2, 0, 5, 0, loc), loc); ok {
		t.Fatal("反向对照失效：时刻改为 03:00 后 02:00 仍命中")
	}

	// weekly：weekday=1 表示周一；2026-12-27 是周日
	weekly := &config.PluginBackupScheduleConfig{Frequency: BackupFrequencyWeekly, TimeOfDay: "02:00", Weekday: 1}
	next, err = NextBackupRun(weekly, time.Date(2026, 12, 27, 3, 0, 0, 0, loc), loc)
	if err != nil || next != time.Date(2026, 12, 28, 2, 0, 0, 0, loc).Unix() {
		t.Fatalf("weekly next = %d, %v; want 2026-12-28 02:00", next, err)
	}

	// monthly：2 月无 31 日，按标准 cron 语义跳到 3 月 31 日
	monthly := &config.PluginBackupScheduleConfig{Frequency: BackupFrequencyMonthly, TimeOfDay: "02:00", MonthDay: 31}
	next, err = NextBackupRun(monthly, time.Date(2026, 2, 1, 0, 0, 0, 0, loc), loc)
	if err != nil || next != time.Date(2026, 3, 31, 2, 0, 0, 0, loc).Unix() {
		t.Fatalf("monthly next = %d, %v; want 2026-03-31 02:00", next, err)
	}

	// cron 表达式
	cronCfg := &config.PluginBackupScheduleConfig{Frequency: BackupFrequencyCron, CronExpr: "30 2 * * *"}
	next, err = NextBackupRun(cronCfg, from, loc)
	if err != nil || next != time.Date(2026, 12, 25, 2, 30, 0, 0, loc).Unix() {
		t.Fatalf("cron next = %d, %v; want 02:30", next, err)
	}

	// 预览三次
	runs, err := PreviewBackupRuns(daily, from, loc, 3)
	if err != nil || len(runs) != 3 {
		t.Fatalf("preview runs = %v, %v", runs, err)
	}
	for i, ts := range runs {
		wantDay := time.Date(2026, 12, 25+i, 2, 0, 0, 0, loc).Unix()
		if ts != wantDay {
			t.Fatalf("preview[%d] = %d, want %d", i, ts, wantDay)
		}
	}
}

func TestBackupSpaceGate(t *testing.T) {
	old := backupDiskFree
	defer func() { backupDiskFree = old }()

	dir := t.TempDir()
	w := &Website{Id: 999991, DataPath: dir + string(filepath.Separator)}
	w.LoadBackupScheduleSetting("")
	w.PluginBackupSchedule.LastBackupSize = 100 << 20 // 100MB 基线
	estimated, err := estimateBackupBytes(w)
	if err != nil {
		t.Fatalf("estimateBackupBytes: %v", err)
	}
	if estimated <= w.PluginBackupSchedule.LastBackupSize {
		t.Fatalf("estimate should include growth + margin, got %d", estimated)
	}

	// 刚好比「预计 + 1GB 最低保留」少 1 字节：必须拒绝
	boundary := estimated + BackupMinFreeBytes
	backupDiskFree = func(string) (int64, error) { return boundary - 1, nil }
	_, _, ok, msg := CheckBackupSpace(w)
	if ok || msg == "" {
		t.Fatalf("space gate should reject at boundary-1, ok=%v msg=%q", ok, msg)
	}
	backupDiskFree = func(string) (int64, error) { return boundary, nil }
	_, _, ok, msg = CheckBackupSpace(w)
	if !ok || msg != "" {
		t.Fatalf("space gate should allow at boundary, ok=%v msg=%q", ok, msg)
	}

	// 反向对照：边界降 1 字节后必须重新变红
	backupDiskFree = func(string) (int64, error) { return boundary - 1, nil }
	if _, _, ok, _ := CheckBackupSpace(w); ok {
		t.Fatal("反向对照失效：少 1 字节仍通过")
	}

	// 运行时写盘闸门：可用空间仅剩 1GB 时，再写 1 字节就越过最低保留线，必须中止
	backupDiskFree = func(string) (int64, error) { return BackupMinFreeBytes, nil }
	if err := checkBackupSpaceDuringWrite(w, 1); err == nil {
		t.Fatal("运行时空间闸门未拦住不足场景")
	}
	// 反向对照：剩余 1GB+1024 且已写 1024 字节时恰好在边界上，应放行
	backupDiskFree = func(string) (int64, error) { return BackupMinFreeBytes + 1024, nil }
	if err := checkBackupSpaceDuringWrite(w, 1024); err != nil {
		t.Fatalf("运行时空间闸门误拦：%v", err)
	}
}

func TestPruneAutoBackupsOnlyScheduled(t *testing.T) {
	dir := t.TempDir()
	w := &Website{Id: 999992, DataPath: dir + string(filepath.Separator)}
	backupDir := filepath.Join(dir, "backup")
	if err := os.MkdirAll(backupDir, os.ModePerm); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	files := []struct {
		name    string
		trigger string
		age     time.Duration
	}{
		{"20260101000001.zip", BackupTriggerSchedule, 5 * time.Hour},
		{"20260101000002.zip", BackupTriggerSchedule, 4 * time.Hour},
		{"20260101000003.zip", "", 3 * time.Hour}, // 手动备份
		{"20260101000004.zip", BackupTriggerSchedule, 2 * time.Hour},
	}
	for _, f := range files {
		path := filepath.Join(backupDir, f.name)
		if err := os.WriteFile(path, []byte("zip"), 0644); err != nil {
			t.Fatal(err)
		}
		if f.trigger != "" {
			meta := fmt.Sprintf(`{"trigger":%q,"remark":"auto"}`, f.trigger)
			if err := os.WriteFile(path+".remark.json", []byte(meta), 0644); err != nil {
				t.Fatal(err)
			}
		}
		mod := now.Add(-f.age)
		_ = os.Chtimes(path, mod, mod)
	}

	removed, err := w.PruneAutoBackups(1)
	if err != nil || removed != 2 {
		t.Fatalf("removed = %d, %v; want 2", removed, err)
	}
	for _, f := range files {
		_, err := os.Stat(filepath.Join(backupDir, f.name))
		exists := err == nil
		// 按 LastMod 降序保留最近 1 份自动备份（0004），手动备份（0003）永不自动删
		wantExist := f.name == "20260101000003.zip" || f.name == "20260101000004.zip"
		if exists != wantExist {
			t.Fatalf("%s exists=%v, want %v", f.name, exists, wantExist)
		}
	}
	// sidecar 必须同步删除
	if _, err := os.Stat(filepath.Join(backupDir, "20260101000001.zip.remark.json")); !os.IsNotExist(err) {
		t.Fatalf("sidecar not removed: %v", err)
	}
	// 反向对照：keep=0 表示不自动清理，任何文件都不应被删
	removed, err = w.PruneAutoBackups(0)
	if err != nil || removed != 0 {
		t.Fatalf("keep=0 removed = %d, %v; want 0", removed, err)
	}
}

func TestBackupStatusIsolatedPerSite(t *testing.T) {
	w1 := &Website{Id: 999993}
	w2 := &Website{Id: 999994}
	s1, err := w1.NewBackup()
	if err != nil {
		t.Fatalf("site1 NewBackup: %v", err)
	}
	s2, err := w2.NewBackup()
	if err != nil {
		t.Fatalf("site2 NewBackup should succeed independently: %v", err)
	}
	defer func() {
		s1.finish()
		s2.finish()
	}()
	if _, err := w1.NewBackup(); err == nil {
		t.Fatal("同站点并发备份未被拒绝")
	}
	got := w1.GetBackupStatus()
	if got == nil || got.Trigger != BackupTriggerManual {
		t.Fatalf("site1 status = %+v", got)
	}
}

func TestValidateBackupScheduleRejectsEveryDescriptor(t *testing.T) {
	// @every 的 Next(t)=t+Delay 与 BackupScheduleMatches 的 now-1min 推导不兼容，
	// 除 @every 1m 外永不命中，必须在校验和下一次执行计算两处都拒绝。
	for _, expr := range []string{"@every 30m", "@every 1h", "  @every 10s  "} {
		cfg := &config.PluginBackupScheduleConfig{Frequency: BackupFrequencyCron, CronExpr: expr}
		if err := ValidateBackupSchedule(cfg); err == nil {
			t.Fatalf("@every expression %q should be rejected", expr)
		}
		if _, err := NextBackupRun(cfg, time.Now(), time.UTC); err == nil {
			t.Fatalf("NextBackupRun should also reject %q", expr)
		}
	}
	// 对照：固定描述符与 5 字段 cron 仍可用，防止护栏把描述符一刀切。
	for _, expr := range []string{"@daily", "@hourly", "0 2 * * *"} {
		cfg := &config.PluginBackupScheduleConfig{Frequency: BackupFrequencyCron, CronExpr: expr}
		if err := ValidateBackupSchedule(cfg); err != nil {
			t.Fatalf("expression %q should be accepted: %v", expr, err)
		}
	}
}

func TestGetBackupScheduleReturnsCopy(t *testing.T) {
	orig := &config.PluginBackupScheduleConfig{
		Enabled:       true,
		Frequency:     BackupFrequencyDaily,
		TimeOfDay:     "02:00",
		LastRunStatus: "success",
	}
	w := &Website{Id: 999995, PluginBackupSchedule: orig}
	got := w.GetBackupSchedule()
	if got == orig {
		t.Fatal("GetBackupSchedule 返回了内部指针，并发读写会产生 data race")
	}
	got.LastRunStatus = "tampered"
	if w.PluginBackupSchedule.LastRunStatus != "success" {
		t.Fatal("修改副本污染了站点内部配置")
	}
	empty := &Website{Id: 999997}
	fallback := empty.GetBackupSchedule()
	if fallback.Frequency != BackupFrequencyDaily || fallback.TimeOfDay != DefaultBackupTimeOfDay {
		t.Fatalf("兜底配置 = %+v，缺少默认值", fallback)
	}
}

func TestBackupStatusConcurrentProgress(t *testing.T) {
	w := &Website{Id: 999996}
	bs, err := w.NewBackup()
	if err != nil {
		t.Fatal(err)
	}
	defer bs.finish()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			bs.setMessage(fmt.Sprintf("step-%d", i))
			bs.setPercent(i % 101)
			bs.advancePercent()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			_ = w.GetBackupStatus()
		}
	}()
	wg.Wait()
}

func parseFuncDecl(t *testing.T, fileName string, src any, funcName string) *ast.FuncDecl {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, fileName, src, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", fileName, err)
	}
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.FuncDecl); ok && d.Name.Name == funcName {
			return d
		}
	}
	t.Fatalf("func %s not found in %s", funcName, fileName)
	return nil
}

func checkBackupDataLastBackupSize(fn *ast.FuncDecl) error {
	hasClosedStat := false
	hasUpdateSchedule := false
	hasLastBackupSize := false
	ast.Inspect(fn, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if ident, ok := x.Fun.(*ast.Ident); ok && ident.Name == "UpdateBackupSchedule" {
				hasUpdateSchedule = true
			}
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Stat" {
				if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == "outFile" {
					hasClosedStat = true
				}
			}
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "LastBackupSize" {
					hasLastBackupSize = true
				}
			}
		}
		return true
	})
	if hasClosedStat {
		return errors.New("BackupData calls outFile.Stat() after close")
	}
	if !hasUpdateSchedule || !hasLastBackupSize {
		return errors.New("BackupData must persist LastBackupSize via UpdateBackupSchedule")
	}
	return nil
}

func TestBackupDataLastBackupSizeGuard(t *testing.T) {
	fn := parseFuncDecl(t, "backup.go", nil, "BackupData")
	if err := checkBackupDataLastBackupSize(fn); err != nil {
		t.Fatal(err)
	}
	// 反向对照：恢复成旧的「Close 后 Stat」实现必须让护栏变红。
	badSrc := `package provider
func (bs *BackupStatus) BackupData() error {
	if stat, statErr := outFile.Stat(); statErr == nil {
		cfg.LastBackupSize = stat.Size()
	}
	return nil
}`
	badFn := parseFuncDecl(t, "bad.go", badSrc, "BackupData")
	if err := checkBackupDataLastBackupSize(badFn); err == nil || !strings.Contains(err.Error(), "outFile.Stat()") {
		t.Fatalf("反向对照失效：旧实现未被护栏拦住，err=%v", err)
	}
}

func checkScheduledBackupPruneOrder(fn *ast.FuncDecl) error {
	backupDataPos := token.NoPos
	var prunePositions []token.Pos
	ast.Inspect(fn, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
			switch sel.Sel.Name {
			case "BackupData":
				backupDataPos = call.Pos()
			case "PruneAutoBackups":
				prunePositions = append(prunePositions, call.Pos())
			}
		}
		return true
	})
	if backupDataPos == token.NoPos || len(prunePositions) < 2 {
		return errors.New("RunScheduledBackup must prune only when space is insufficient, then prune again after backup succeeds")
	}
	if prunePositions[len(prunePositions)-1] < backupDataPos {
		return errors.New("RunScheduledBackup must not prune the last recovery point before backup")
	}
	return nil
}

func TestRunScheduledBackupPruneAfterBackupGuard(t *testing.T) {
	fn := parseFuncDecl(t, "backup_schedule.go", nil, "RunScheduledBackup")
	if err := checkScheduledBackupPruneOrder(fn); err != nil {
		t.Fatal(err)
	}
	// 反向对照：旧实现（备份前清理、无成功后清理）必须让护栏变红。
	badSrc := `package provider
func (w *Website) RunScheduledBackup(now time.Time) error {
	live.PruneAutoBackups(cfg.RetentionCount)
	status.BackupData()
	return nil
}`
	badFn := parseFuncDecl(t, "bad.go", badSrc, "RunScheduledBackup")
	if err := checkScheduledBackupPruneOrder(badFn); err == nil {
		t.Fatal("反向对照失效：先清理后备份的旧实现未被拦住")
	}
}
