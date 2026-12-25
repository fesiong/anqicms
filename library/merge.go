package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// maxMergeDepth 限制递归展开的嵌套层数，防止异常结构导致无限递归。
const maxMergeDepth = 8

// MergeJSONPayload 把请求体中「实际出现的字段」合并进 dst 指向的结构体副本，
// 实现「部分更新」语义：
//   - payload 里显式传入的字段会覆盖 dst 对应字段（包括空字符串、0、false、null，
//     用于主动清空）；
//   - payload 里未出现的字段保持 dst 原值，不会被零值覆盖。
//
// 字段按结构体 json tag 匹配；无 tag、tag 为 "-" 或非导出字段不会被更新。
// 匿名嵌入的结构体（无 json tag）按 encoding/json 的字段提升语义一并参与合并：
// 其子字段的 json 名与父级同级，父级同名字段优先（encoding/json 中浅层优先）。
// 这一条很关键——嵌入配置却不参与合并会让「保存没报错但值没进去」静默发生。
// 典型用途：设置类保存端点既接收管理后台的整包提交，也接收 MCP 意图层的
// 部分字段提交，未传字段不能被误清。
func MergeJSONPayload(payload map[string]json.RawMessage, dst any) error {
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return errors.New("MergeJSONPayload: dst 必须是非空结构体指针")
	}
	return mergeStructFields(payload, rv.Elem(), map[string]bool{}, 0)
}

// mergeStructFields 合并一层结构体的字段：
//   - claimed 记录已被占用的 json 名。外层（浅层）先占用，嵌入层遇到同名即跳过，
//     保证父级字段优先于嵌入字段，与 encoding/json 的浅层优先规则一致；
//   - 同层出现重复 json 名时以先声明者为准（encoding/json 会直接丢弃冲突字段，
//     这里取其一，仓库内不存在同层同名的情况）；
//   - claimed 在递归中被就地累加，因此同层的多个嵌入结构体之间也是先声明者优先。
func mergeStructFields(payload map[string]json.RawMessage, elem reflect.Value, claimed map[string]bool, depth int) error {
	if depth > maxMergeDepth {
		return fmt.Errorf("MergeJSONPayload: 嵌套层级超过 %d", maxMergeDepth)
	}
	t := elem.Type()
	// 第一轮：本层带 json tag 的具名字段。
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}
		name := jsonTagName(field)
		if name == "" {
			continue
		}
		if claimed[name] {
			continue
		}
		claimed[name] = true
		raw, ok := payload[name]
		if !ok {
			continue
		}
		if err := json.Unmarshal(raw, elem.Field(i).Addr().Interface()); err != nil {
			return fmt.Errorf("MergeJSONPayload: 字段 %s 类型不匹配: %w", name, err)
		}
	}
	// 第二轮：匿名嵌入结构体，递归展开其字段。
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() {
			// 未导出的嵌入字段：reflect 取到的值带只读位，无法就地写入，
			// 只能跳过（encoding/json 序列化时仍会带上它的导出字段，
			// 因此这类结构体不应出现在需要部分更新的配置里）。
			continue
		}
		if !field.Anonymous {
			continue
		}
		if jsonTagName(field) != "" {
			// 带 json tag 的嵌入字段是一个整体具名字段，第一轮已处理。
			continue
		}
		child, ok := embeddedStructValue(elem.Field(i))
		if !ok {
			continue
		}
		if err := mergeStructFields(payload, child, claimed, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// jsonTagName 返回字段的 json 名；无 tag、tag 为 "-" 或非导出字段返回空串。
func jsonTagName(field reflect.StructField) string {
	if !field.IsExported() {
		return ""
	}
	name := strings.Split(field.Tag.Get("json"), ",")[0]
	if name == "-" {
		return ""
	}
	return name
}

// embeddedStructValue 取出匿名嵌入字段的结构体值。
// 指针嵌入为 nil 时无法就地写入，跳过（与 encoding/json 的处理一致）。
func embeddedStructValue(v reflect.Value) (reflect.Value, bool) {
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return reflect.Value{}, false
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	return v, true
}
