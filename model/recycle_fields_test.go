package model

import (
	"reflect"
	"strings"
	"testing"
)

// 需求 #3/#15：orders、users 都要有软删除字段，列名必须是 deleted_at。
// 用反射而不是 grep，防止字段加了但 gorm tag 写错（列不存在 → 线上 SQL 报错）。
func TestRecycleSoftDeleteColumns(t *testing.T) {
	for _, tc := range []struct {
		name  string
		model interface{}
	}{
		{"orders", Order{}},
		{"users", User{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			typ := reflect.TypeOf(tc.model)
			field, ok := typ.FieldByName("DeletedAt")
			if !ok {
				t.Fatalf("%s 缺少 DeletedAt 字段", tc.name)
			}
			if field.Type.Kind() != reflect.Int64 {
				t.Fatalf("%s.DeletedAt 类型应为 int64，实际 %s", tc.name, field.Type)
			}
			if !strings.Contains(field.Tag.Get("gorm"), "column:deleted_at") {
				t.Fatalf("%s.DeletedAt 的 gorm tag 必须指定 column:deleted_at，实际 %q", tc.name, field.Tag.Get("gorm"))
			}
		})
	}
}
