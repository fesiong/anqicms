package config

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// DriverKind 表示数据库连接的驱动类型。
type DriverKind string

const (
	DriverMySQL    DriverKind = "mysql"
	DriverPostgres DriverKind = "postgres"
)

type MysqlConfig struct {
	Database   string `json:"database"`    // 数据库名称
	User       string `json:"user"`        // 数据库用户名
	Password   string `json:"password"`    // 数据库密码
	Host       string `json:"host"`        // 数据库地址， 如：127.0.0.1
	Port       int    `json:"port"`        // 数据库端口，默认：3306
	UseDefault bool   `json:"use_default"` // 复用 默认站点(ID：1) 的数据库账号密码
	// Driver 为空或 "mysql" 表示 MySQL，"postgres" 表示 PostgreSQL；其余值启动即报错。
	// 旧 JSON 没有 driver 字段，反序列化后为空即 MySQL（零迁移）。
	Driver string `json:"driver,omitempty"`
	// SSLMode 仅 PostgreSQL 使用，默认 prefer（本机/内网可用 disable）。
	SSLMode string `json:"sslmode,omitempty"`
}

// Kind 返回归一化的驱动类型。未知 driver 原样返回，由调用方通过 Validate 拒绝。
func (m MysqlConfig) Kind() DriverKind {
	switch m.Driver {
	case "", "mysql":
		return DriverMySQL
	case "postgres":
		return DriverPostgres
	default:
		return DriverKind(m.Driver)
	}
}

// DefaultPort 返回该驱动的默认端口；未知驱动返回 0。
func (m MysqlConfig) DefaultPort() int {
	switch m.Kind() {
	case DriverMySQL:
		return 3306
	case DriverPostgres:
		return 5432
	default:
		return 0
	}
}

// Validate 拒绝非法 driver；空 driver（旧配置）视为 MySQL，合法。
func (m MysqlConfig) Validate() error {
	if kind := m.Kind(); kind != DriverMySQL && kind != DriverPostgres {
		return fmt.Errorf("unsupported database driver %q (want %q or %q)", m.Driver, DriverMySQL, DriverPostgres)
	}
	return nil
}

// Value implements the driver.Valuer interface.
func (m MysqlConfig) Value() (driver.Value, error) {
	return json.Marshal(m)
}

// Scan implements the sql.Scanner interface.
func (m *MysqlConfig) Scan(src interface{}) error {
	switch src := src.(type) {
	case []byte:
		return json.Unmarshal(src, &m)
	case string:
		return json.Unmarshal([]byte(src), &m)
	case nil:
		*m = MysqlConfig{}
		return nil
	}

	return fmt.Errorf("pq: cannot convert %T", src)
}
