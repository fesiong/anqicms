package config

type ServerConfig struct {
	Env      string `json:"env"`
	Port     int    `json:"port"`
	LogLevel string `json:"log_level"`
	// PGMaxOpenConns 是每站点 PostgreSQL 连接数上限；缺省(0)时走实例预算
	// floor((max_connections - superuser_reserved_connections) * 0.8 / 站点数)，
	// 单站点夹在 [4, 50]。MySQL 不使用该字段（仍按 max_connections*0.8 探池）。
	PGMaxOpenConns int `json:"pg_max_open_conns,omitempty"`
}
