package provider

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"io"
	"sync"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// reviewSQLDriver 是 provider 级护栏测试用的可编程 database/sql 驱动：
// 只替换数据库连接，保留真实 GORM + MySQL dialector 生成的 SQL，不依赖本机 MySQL。
type reviewSQLDriver struct {
	mu      sync.Mutex
	queries []string
	execs   []string
	onQuery func(query string, args []driver.NamedValue) (driver.Rows, error)
	onExec  func(query string, args []driver.NamedValue) (driver.Result, error)
}

func (d *reviewSQLDriver) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *reviewSQLDriver) Driver() driver.Driver                        { return d }
func (d *reviewSQLDriver) Open(string) (driver.Conn, error)             { return d, nil }
func (d *reviewSQLDriver) Close() error                                 { return nil }
func (d *reviewSQLDriver) Prepare(string) (driver.Stmt, error) {
	return nil, fmt.Errorf("unexpected prepare")
}
func (d *reviewSQLDriver) Begin() (driver.Tx, error) {
	return nil, fmt.Errorf("unexpected transaction")
}
func (d *reviewSQLDriver) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	d.mu.Lock()
	d.queries = append(d.queries, query)
	h := d.onQuery
	d.mu.Unlock()
	if h == nil {
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
	return h(query, args)
}
func (d *reviewSQLDriver) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	d.mu.Lock()
	d.execs = append(d.execs, query)
	h := d.onExec
	d.mu.Unlock()
	if h == nil {
		return nil, fmt.Errorf("unexpected exec: %s", query)
	}
	return h(query, args)
}

func (d *reviewSQLDriver) snapshotQueries() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.queries...)
}

func (d *reviewSQLDriver) snapshotExecs() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.execs...)
}

type reviewSQLRows struct {
	cols []string
	rows [][]driver.Value
	i    int
}

func (r *reviewSQLRows) Columns() []string { return r.cols }
func (r *reviewSQLRows) Close() error      { return nil }
func (r *reviewSQLRows) Next(dest []driver.Value) error {
	if r.i >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.i])
	r.i++
	return nil
}

func reviewScalarRows(v driver.Value) driver.Rows {
	return &reviewSQLRows{cols: []string{"v"}, rows: [][]driver.Value{{v}}}
}

func reviewEmptyRows(cols ...string) driver.Rows {
	if len(cols) == 0 {
		cols = []string{"id"}
	}
	return &reviewSQLRows{cols: cols}
}

func newReviewSQLDB(t *testing.T, d *reviewSQLDriver) *gorm.DB {
	t.Helper()
	conn := sql.OpenDB(d)
	t.Cleanup(func() { _ = conn.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: conn, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing:   true,
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开 review gorm 连接失败：%v", err)
	}
	return db
}
