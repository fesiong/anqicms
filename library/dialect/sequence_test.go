package dialect

import (
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestSyncSerialSequencesMySQLIsNoop 确保 MySQL 分支不会额外发 SQL：
// MySQL 在显式 ID INSERT 时会自动推进 AUTO_INCREMENT，无需也不应手动 setval。
func TestSyncSerialSequencesMySQLIsNoop(t *testing.T) {
	if err := SyncSerialSequences(nil); err != nil {
		t.Fatalf("SyncSerialSequences(nil) = %v, want nil", err)
	}
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "u:p@tcp(127.0.0.1:3306)/testdb?charset=utf8mb4&parseTime=True",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open dry-run mysql: %v", err)
	}
	if err := SyncSerialSequences(db); err != nil {
		t.Fatalf("SyncSerialSequences(mysql) = %v, want nil", err)
	}
	if err := SyncSerialSequencesForTables(db, "websites", "modules"); err != nil {
		t.Fatalf("SyncSerialSequencesForTables(mysql) = %v, want nil", err)
	}
	if err := SyncSerialSequencesForTables(nil, "websites"); err != nil {
		t.Fatalf("SyncSerialSequencesForTables(nil) = %v, want nil", err)
	}
}
