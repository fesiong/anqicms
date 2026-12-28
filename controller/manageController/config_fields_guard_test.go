package manageController

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"
)

// checkConfigWhitelist 校验某个配置结构体的每个 json 字段都在指定 handler 里被手写赋值到 currentSite.<section>.<Field>。
// 防的是「给配置结构体加字段，schema 有、保存时被手工白名单吞掉」这类静默丢字段。
func checkConfigWhitelist(t *testing.T, configStruct, handlerFile, handlerName, section string) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "../../config/"+configStructFile(configStruct), nil, 0)
	if err != nil {
		t.Fatalf("解析 config 源码失败: %v", err)
	}
	var fields []string
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != configStruct {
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
			fields = append(fields, f.Names[0].Name)
		}
		return false
	})
	if len(fields) == 0 {
		t.Fatalf("未解析到 %s 的字段，结构体解析失效", configStruct)
	}
	fnFile, err := parser.ParseFile(token.NewFileSet(), handlerFile, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", handlerFile, err)
	}
	assigned := make(map[string]bool)
	foundHandler := false
	ast.Inspect(fnFile, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != handlerName || fn.Body == nil {
			return true
		}
		foundHandler = true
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
				if ok && root.Name == "currentSite" && inner.Sel.Name == section {
					assigned[sel.Sel.Name] = true
				}
			}
			return true
		})
		return false
	})
	if !foundHandler {
		t.Fatalf("未找到 handler %s", handlerName)
	}
	if len(assigned) == 0 {
		t.Fatalf("%s 内没有解析到 currentSite.%s.X 赋值，本用例会空转", handlerName, section)
	}
	for _, f := range fields {
		if !assigned[f] {
			t.Errorf("%s.%s 未在 %s 中赋值 —— 后台保存会被静默丢弃", configStruct, f, handlerName)
		}
	}
}

func configStructFile(configStruct string) string {
	switch configStruct {
	case "ShippingConfig", "SafeConfig", "SystemConfig", "ContactConfig":
		return "setting.go"
	case "PluginUserConfig":
		return "user.go"
	}
	return "setting.go"
}

func TestShippingConfigFieldsWhitelist(t *testing.T) {
	checkConfigWhitelist(t, "ShippingConfig", "pluginShipping.go", "PluginSaveShippingSetting", "Shipping")
}

func TestPluginUserConfigFieldsWhitelist(t *testing.T) {
	checkConfigWhitelist(t, "PluginUserConfig", "pluginUser.go", "PluginUserFieldsSettingForm", "PluginUser")
}
