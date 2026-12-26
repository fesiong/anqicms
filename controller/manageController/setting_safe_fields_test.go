package manageController

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"
)

// 与 setting_system_fields_test.go 同源的坑：SettingSafeForm 末尾是手写字段白名单，
// 给 config.SafeConfig 加字段若漏写赋值，前端保存会回「成功」但静默丢弃。
// 穷举 SafeConfig 的 json 字段，要求每个都在 SettingSafeForm 里赋值（无运行时例外）。
func TestSettingSafeFormCoversAllConfigFields(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "../../config/setting.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 config/setting.go 失败: %v", err)
	}
	var fields []configField
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != "SafeConfig" {
			return true
		}
		st, ok := spec.Type.(*ast.StructType)
		if !ok {
			return true
		}
		for _, f := range st.Fields.List {
			if f.Tag == nil || len(f.Names) == 0 {
				continue
			}
			name := reflect.StructTag(unquoteTag(f.Tag.Value)).Get("json")
			for i := 0; i < len(name); i++ {
				if name[i] == ',' {
					name = name[:i]
					break
				}
			}
			if name == "" || name == "-" {
				continue
			}
			fields = append(fields, configField{goName: f.Names[0].Name, jsonName: name})
		}
		return false
	})
	if len(fields) < 10 {
		t.Fatalf("只解析到 %d 个 SafeConfig 字段，结构体解析显然失效，本用例会空转", len(fields))
	}

	assigned := make(map[string]bool)
	fnFile, err := parser.ParseFile(token.NewFileSet(), "setting.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 setting.go 失败: %v", err)
	}
	ast.Inspect(fnFile, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "SettingSafeForm" || fn.Body == nil {
			return true
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, lhs := range assign.Lhs {
				sel, ok := lhs.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				inner, ok := sel.X.(*ast.SelectorExpr)
				if !ok {
					continue
				}
				root, ok := inner.X.(*ast.Ident)
				if ok && root.Name == "currentSite" && inner.Sel.Name == "Safe" {
					assigned[sel.Sel.Name] = true
				}
			}
			return true
		})
		return false
	})
	if len(assigned) == 0 {
		t.Fatal("SettingSafeForm 内没有解析到任何 currentSite.Safe.X = 赋值，本用例会空转")
	}
	for _, f := range fields {
		if !assigned[f.goName] {
			t.Errorf("SafeConfig.%s（json 字段 %s）没有在 SettingSafeForm 里赋值 —— 后台提交后会被静默丢弃", f.goName, f.jsonName)
		}
	}
}
