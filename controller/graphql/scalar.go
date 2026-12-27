package graphql

import (
	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/language/ast"
)

// JSONScalar 自定义 JSON 标量类型
var JSONScalar = graphql.NewScalar(graphql.ScalarConfig{
	Name:        "JSON",
	Description: "The JSON scalar type represents JSON values",
	Serialize: func(value interface{}) interface{} {
		return value
	},
	ParseValue: func(value interface{}) interface{} {
		return value
	},
	ParseLiteral: func(valueAST ast.Value) interface{} {
		return parseLiteral(valueAST)
	},
})

// 辅助函数用于解析字面量
//
// 深度闸门是**纵深防御**：正常路径已经被 query_guard.go 的 maxLiteralDepth
// 挡住（守卫在 graphql.Do 之前跑），这里防的是绕过守卫直接调 graphql.Do 的路径。
// 每一层递归占一个 Go 栈帧，不该依赖「Go 的栈能扛一万多层」这件事。
func parseLiteral(valueAST ast.Value) interface{} {
	return parseLiteralDepth(valueAST, 0)
}

// parseLiteralDepth 按层解析字面量。
//
// depth 是该值节点所处的「容器层数」（顶层为 0），与 query_guard.go 里
// countValue 的口径一致：对象 / 列表本身算一层，标量不构成嵌套。
// 超过 maxLiteralDepth 就停止递归并返回 nil —— 宁可丢一个字段，
// 也不能让不受控的输入把栈撑爆。
func parseLiteralDepth(valueAST ast.Value, depth int) interface{} {
	switch valueAST := valueAST.(type) {
	case *ast.StringValue:
		return valueAST.Value
	case *ast.BooleanValue:
		return valueAST.Value
	case *ast.IntValue:
		return valueAST.Value
	case *ast.FloatValue:
		return valueAST.Value
	case *ast.ObjectValue:
		if depth >= maxLiteralDepth {
			return nil
		}
		obj := make(map[string]interface{})
		for _, field := range valueAST.Fields {
			key := field.Name.Value
			val := parseLiteralDepth(field.Value, depth+1)
			obj[key] = val
		}
		return obj
	case *ast.ListValue:
		if depth >= maxLiteralDepth {
			return nil
		}
		list := make([]interface{}, len(valueAST.Values))
		for i, val := range valueAST.Values {
			list[i] = parseLiteralDepth(val, depth+1)
		}
		return list
	case *ast.EnumValue:
		return valueAST.Value
	default:
		return nil
	}
}
