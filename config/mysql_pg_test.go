package config

import (
	"encoding/json"
	"reflect"
	"testing"
)

// 旧 JSON（无 driver 字段）必须反序列化为 MySQL，保证零迁移。
func TestMysqlConfigJSONDriverCompat(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantDriver string
		wantKind   DriverKind
		wantSSL    string
	}{
		{
			name:       "legacy JSON without driver",
			raw:        `{"database":"anqicms","host":"127.0.0.1","port":3306}`,
			wantDriver: "",
			wantKind:   DriverMySQL,
			wantSSL:    "",
		},
		{
			name:       "explicit mysql",
			raw:        `{"database":"anqicms","driver":"mysql"}`,
			wantDriver: "mysql",
			wantKind:   DriverMySQL,
			wantSSL:    "",
		},
		{
			name:       "postgres with sslmode",
			raw:        `{"database":"anqicms","driver":"postgres","sslmode":"disable"}`,
			wantDriver: "postgres",
			wantKind:   DriverPostgres,
			wantSSL:    "disable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var m MysqlConfig
			if err := json.Unmarshal([]byte(tt.raw), &m); err != nil {
				t.Fatalf("unmarshal failed: %v", err)
			}
			if m.Driver != tt.wantDriver {
				t.Fatalf("Driver = %q, want %q", m.Driver, tt.wantDriver)
			}
			if m.Kind() != tt.wantKind {
				t.Fatalf("Kind() = %q, want %q", m.Kind(), tt.wantKind)
			}
			if m.SSLMode != tt.wantSSL {
				t.Fatalf("SSLMode = %q, want %q", m.SSLMode, tt.wantSSL)
			}
			if err := m.Validate(); err != nil {
				t.Fatalf("Validate() on valid config failed: %v", err)
			}
		})
	}
}

// 反向对照：旧 JSON 绝不能被识别成 PostgreSQL。
func TestMysqlConfigLegacyJSONReverseControl(t *testing.T) {
	var m MysqlConfig
	if err := json.Unmarshal([]byte(`{"database":"anqicms","port":3306}`), &m); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if m.Kind() == DriverPostgres || m.Driver == "postgres" {
		t.Fatal("反向对照失败：旧 JSON 被误判为 PostgreSQL")
	}
}

// 非法 driver 必须原样暴露给调用方，并由 Validate 拒绝。
func TestMysqlConfigValidate(t *testing.T) {
	tests := []struct {
		name      string
		driver    string
		wantValid bool
	}{
		{name: "empty means mysql", driver: "", wantValid: true},
		{name: "mysql", driver: "mysql", wantValid: true},
		{name: "postgres", driver: "postgres", wantValid: true},
		{name: "mariadb", driver: "mariadb", wantValid: false},
		{name: "uppercase postgres", driver: "POSTGRES", wantValid: false},
		{name: "pg alias", driver: "pg", wantValid: false},
		{name: "whitespace", driver: " postgres", wantValid: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := MysqlConfig{Driver: tt.driver}
			err := m.Validate()
			if tt.wantValid {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
			} else {
				if err == nil {
					t.Fatalf("Validate() = nil for driver %q, want error", tt.driver)
				}
				if m.Kind() != DriverKind(tt.driver) {
					t.Fatalf("Kind() = %q, want raw invalid kind %q", m.Kind(), tt.driver)
				}
				// 反向对照：非法 kind 既不是 mysql 也不是 postgres。
				if m.Kind() == DriverMySQL || m.Kind() == DriverPostgres {
					t.Fatal("反向对照失败：非法 driver 被归一化成了合法 kind")
				}
				if m.DefaultPort() != 0 {
					t.Fatalf("DefaultPort() = %d for invalid driver, want 0", m.DefaultPort())
				}
			}
		})
	}
}

func TestMysqlConfigDefaultPort(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		want   int
	}{
		{name: "legacy", driver: "", want: 3306},
		{name: "mysql", driver: "mysql", want: 3306},
		{name: "postgres", driver: "postgres", want: 5432},
		{name: "invalid", driver: "oracle", want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := (MysqlConfig{Driver: tt.driver}).DefaultPort()
			if got != tt.want {
				t.Fatalf("DefaultPort() = %d, want %d", got, tt.want)
			}
		})
	}
}

// Value/Scan round-trip 必须保留新增的 Driver/SSLMode，且 []byte 与 string 两个分支一致。
func TestMysqlConfigValueScanRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		cfg  MysqlConfig
	}{
		{
			name: "legacy config without new fields",
			cfg: MysqlConfig{
				Database: "anqicms", User: "root", Password: "pwd",
				Host: "127.0.0.1", Port: 3306, UseDefault: true,
			},
		},
		{
			name: "postgres config with new fields",
			cfg: MysqlConfig{
				Database: "anqicms", User: "pguser", Password: "pgpwd",
				Host: "10.0.0.1", Port: 5432,
				Driver: "postgres", SSLMode: "disable",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, err := tt.cfg.Value()
			if err != nil {
				t.Fatalf("Value() failed: %v", err)
			}
			raw, ok := v.([]byte)
			if !ok {
				t.Fatalf("Value() returned %T, want []byte", v)
			}
			var fromBytes MysqlConfig
			if err := fromBytes.Scan(raw); err != nil {
				t.Fatalf("Scan([]byte) failed: %v", err)
			}
			if !reflect.DeepEqual(fromBytes, tt.cfg) {
				t.Fatalf("Scan([]byte) = %+v, want %+v", fromBytes, tt.cfg)
			}
			var fromString MysqlConfig
			if err := fromString.Scan(string(raw)); err != nil {
				t.Fatalf("Scan(string) failed: %v", err)
			}
			if !reflect.DeepEqual(fromString, tt.cfg) {
				t.Fatalf("Scan(string) = %+v, want %+v", fromString, tt.cfg)
			}
		})
	}
}

// 反向对照：把 round-trip 结果的 Driver 故意改错，比对必须失败。
func TestMysqlConfigValueScanRoundTripReverseControl(t *testing.T) {
	cfg := MysqlConfig{
		Database: "anqicms", Host: "localhost", Port: 5432,
		Driver: "postgres", SSLMode: "require",
	}
	v, err := cfg.Value()
	if err != nil {
		t.Fatalf("Value() failed: %v", err)
	}
	var got MysqlConfig
	if err := got.Scan(v); err != nil {
		t.Fatalf("Scan() failed: %v", err)
	}
	wrong := cfg
	wrong.Driver = "mysql"
	if reflect.DeepEqual(got, wrong) {
		t.Fatal("反向对照失败：错误 driver 竟然与 round-trip 结果相等")
	}
}
