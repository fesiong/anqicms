package model

import "encoding/json"

// scanJSON decodes a JSON text column from the driver value shapes returned by
// both engines. MySQL returns []byte for text columns; PostgreSQL (pgx) returns
// string, and SQL NULL arrives as untyped nil. The legacy `data.([]byte)`
// assertion panicked on PostgreSQL. Unmarshal errors stay ignored to preserve
// the existing "这里不报错" semantics of the callers.
func scanJSON(data interface{}, dst interface{}) error {
	switch v := data.(type) {
	case []byte:
		_ = json.Unmarshal(v, dst)
	case string:
		_ = json.Unmarshal([]byte(v), dst)
	}
	return nil
}
