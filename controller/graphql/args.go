package graphql

import (
	"encoding/json"
	"fmt"

	"github.com/graphql-go/graphql"
)

// graphql-go v0.8.1 把列表实参一律物化成 []interface{}（字面量与变量两条路径都是），
// 元素类型是 graphql.Int 时为 int。直接断言 []int 恒假，筛选会被静默丢掉。
// 详见 vendor/github.com/graphql-go/graphql/values.go 的 getArgumentValues /
// valueFromAST（*ast.List 分支）/ coerceValue（*List 分支）。
//
// 实参没传或传了 null 时，getArgumentValues 根本不会把它写进 p.Args
// （`if !isNullish(tmp)`），所以「键不存在」和「键存在但值为 nil」都要当成没传。

// toInt 把 graphql 实参里可能出现的各种数字类型收敛成 int。
// 变量路径经过 coerceInt 已经是 int；字面量路径的 IntValue 也是 int；
// 这里额外兜住 int32/int64/float64/json.Number（客户端直接塞进 variables 的原始 JSON）。
func toInt(v interface{}) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case float64:
		return int(n), true
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return 0, false
		}
		return int(i), true
	}
	return 0, false
}

// argIntSlice 解析列表型整型实参。
//
// 返回 nil 而不是空切片：调用方用 len() 判断有没有传，nil 与空切片在这里等价，
// 但 nil 不会在 append 时产生非 nil 的空切片，省掉一处「空切片 vs 未传」的差异。
func argIntSlice(p graphql.ResolveParams, name string) []int {
	raw, ok := p.Args[name]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []interface{}:
		out := make([]int, 0, len(v))
		for _, item := range v {
			if n, ok := toInt(item); ok {
				out = append(out, n)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []int:
		if len(v) == 0 {
			return nil
		}
		return v
	case []int64:
		if len(v) == 0 {
			return nil
		}
		out := make([]int, 0, len(v))
		for _, item := range v {
			out = append(out, int(item))
		}
		return out
	default:
		// 防御：客户端只传了一个标量（category_ids: 7）。GraphQL 校验本该拦下，
		// 但这里多接一手总比静默丢掉筛选好。
		if n, ok := toInt(raw); ok {
			return []int{n}
		}
	}
	return nil
}

// argInt64Slice 解析列表型整型实参（request 里是 []int64 的场景，比如 tag_ids）。
func argInt64Slice(p graphql.ResolveParams, name string) []int64 {
	ints := argIntSlice(p, name)
	if len(ints) == 0 {
		return nil
	}
	out := make([]int64, 0, len(ints))
	for _, v := range ints {
		out = append(out, int64(v))
	}
	return out
}

// argStringSlice 解析列表型字符串实参。
func argStringSlice(p graphql.ResolveParams, name string) []string {
	raw, ok := p.Args[name]
	if !ok || raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if item == nil {
				continue
			}
			if s, ok := item.(string); ok {
				out = append(out, s)
				continue
			}
			out = append(out, fmt.Sprint(item))
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []string:
		if len(v) == 0 {
			return nil
		}
		return v
	case string:
		return []string{v}
	}
	return nil
}

// argInt 解析单个整型实参，缺失或类型不对时返回 0。
func argInt(p graphql.ResolveParams, name string) int {
	raw, ok := p.Args[name]
	if !ok || raw == nil {
		return 0
	}
	n, _ := toInt(raw)
	return n
}

// argString 解析单个字符串实参，缺失或类型不对时返回 ""。
func argString(p graphql.ResolveParams, name string) string {
	raw, ok := p.Args[name]
	if !ok || raw == nil {
		return ""
	}
	if s, ok := raw.(string); ok {
		return s
	}
	return fmt.Sprint(raw)
}

// normalizeFilterValue 把 filter 实参里的值规整成 provider 能消费的字符串。
//
// provider 侧（provider/apiService.go）用 `fmt.Sprint(param)` 再按 "," 拆多值，
// 所以这里必须把数字、布尔、数组统一成「逗号分隔的字符串」，
// 否则 `filter:{price:10}` 这种写法会被当成 "[10]" 去做等值匹配。
//
// 返回 false 表示这个值应当被跳过（nil / 空数组）：写进 ExtraFields 后
// provider 的 `param != ""` 判断会有歧义（空串意味着「不筛」）。
func normalizeFilterValue(v interface{}) (string, bool) {
	switch val := v.(type) {
	case nil:
		return "", false
	case string:
		if val == "" {
			return "", false
		}
		return val, true
	case bool:
		return fmt.Sprint(val), true
	case int, int32, int64, float64, json.Number:
		return fmt.Sprint(val), true
	case []interface{}:
		parts := make([]string, 0, len(val))
		for _, item := range val {
			if item == nil {
				continue
			}
			if s, ok := item.(string); ok {
				if s == "" {
					continue
				}
				parts = append(parts, s)
				continue
			}
			parts = append(parts, fmt.Sprint(item))
		}
		if len(parts) == 0 {
			return "", false
		}
		return joinComma(parts), true
	case []string:
		parts := make([]string, 0, len(val))
		for _, s := range val {
			if s == "" {
				continue
			}
			parts = append(parts, s)
		}
		if len(parts) == 0 {
			return "", false
		}
		return joinComma(parts), true
	default:
		return fmt.Sprint(val), true
	}
}

// joinComma 用逗号连接多值。
func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}
