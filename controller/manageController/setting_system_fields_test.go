package manageController

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"
)

// 2026-12-14 实测的缺陷：给 config.SystemConfig 加 spider_ban_kinds 后，
// 前端表单、GET 回填、MergeJSONPayload 全部正常，唯独保存函数末尾那份
// 手写的 `currentSite.System.X = req.X` 清单没有补上新字段。结果是后台
// 勾选照常提交、接口回「保存成功」、库里还是旧值，没有任何报错。
//
// 这是同一类坑的第二次（AGENTS.md 第 5 节记的是 ContentConfig 版本），所以
// 这里不写「某个字段必须存在」的单点断言，而是穷举：SystemConfig 的每个
// json 字段要么出现在保存清单里，要么落在下面这份带理由的例外表中。
//
// 反过来，例外表也要被校验：某个字段一旦真被赋值，例外表就是过期豁免，
// 必须移出，否则两条断言会同时空转（例外表说不用管、赋值清单也确实有它，
// 谁都不报错）。

// systemConfigRuntimeFields 记录「由别的路径维护、不属于系统设置表单」的字段。
// 值必须写明来源，方便判断它到底是不是漏写。
var systemConfigRuntimeFields = map[string]string{
	"Favicon":      "SettingSystem 每次按 public/favicon.ico 是否存在现场计算返回，表单提交值无意义",
	"TemplateName": "由模板切换端点写入（controller/manageController/design.go、website.go）",
	"TemplateType": "同上，与 TemplateName 成对维护",
	"TemplateUrl":  "由设计信息写入，系统设置表单没有这个输入项",
	"DefaultSite":  "由 provider/setting.go 初始化站点时写入",
}

// TestSettingSystemFormCoversAllConfigFields 穷举 SystemConfig 的 json 字段，
// 断言 SettingSystemForm 要么赋值、要么有理由充分的例外。
func TestSettingSystemFormCoversAllConfigFields(t *testing.T) {
	fields := systemConfigJSONFields(t)
	if len(fields) < 10 {
		t.Fatalf("只解析到 %d 个 SystemConfig 字段，结构体解析显然失效，本用例会空转", len(fields))
	}

	assigned := assignedSystemFields(t, "setting.go", "SettingSystemForm")
	if len(assigned) == 0 {
		t.Fatalf("SettingSystemForm 内没有解析到任何 currentSite.System.X = 赋值，本用例会空转")
	}

	for _, f := range fields {
		if assigned[f.goName] {
			continue
		}
		if reason, ok := systemConfigRuntimeFields[f.goName]; ok {
			if reason == "" {
				t.Errorf("字段 %s 列为例外但没有写明理由", f.goName)
			}
			continue
		}
		t.Errorf("SystemConfig.%s（json 字段 %s）既没有在 SettingSystemForm 里赋值，"+
			"也没有登记为例外字段 —— 后台提交后会被静默丢弃", f.goName, f.jsonName)
	}

	// 反向校验例外表：已赋值的字段不能再挂「不用管」的豁免。
	for name, reason := range systemConfigRuntimeFields {
		if assigned[name] {
			t.Errorf("字段 %s 已在 SettingSystemForm 中赋值，例外表条目（%s）已过期，必须删除", name, reason)
		}
		if reason == "" {
			t.Errorf("例外字段 %s 缺少理由说明", name)
		}
	}
}

// configField 是 SystemConfig 的一个字段：保存清单按 Go 字段名比对，
// 报错信息里用 json 字段名，方便直接对上前端表单。
type configField struct {
	goName   string
	jsonName string
}

// systemConfigJSONFields 取 config/setting.go 中 SystemConfig 的字段清单。
func systemConfigJSONFields(t *testing.T) []configField {
	t.Helper()

	file, err := parser.ParseFile(token.NewFileSet(), "../../config/setting.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 config/setting.go 失败: %v", err)
	}

	var fields []configField
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != "SystemConfig" {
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
			tag := reflect.StructTag(unquoteTag(f.Tag.Value))
			name := tag.Get("json")
			if name == "" || name == "-" {
				continue
			}
			for i := 0; i < len(name); i++ {
				if name[i] == ',' {
					name = name[:i]
					break
				}
			}
			fields = append(fields, configField{goName: f.Names[0].Name, jsonName: name})
		}
		return false
	})

	return fields
}

// assignedSystemFields 收集指定函数体内所有 `currentSite.System.X = ` 的 X。
func assignedSystemFields(t *testing.T, path, funcName string) map[string]bool {
	t.Helper()

	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", path, err)
	}

	assigned := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName || fn.Body == nil {
			return true
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			assign, ok := n.(*ast.AssignStmt)
			if !ok {
				return true
			}
			for _, lhs := range assign.Lhs {
				if name, ok := systemFieldOf(lhs); ok {
					assigned[name] = true
				}
			}
			return true
		})
		return false
	})

	return assigned
}

// systemFieldOf 判断表达式是否为 currentSite.System.<Field>，返回 Field。
func systemFieldOf(expr ast.Expr) (string, bool) {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	inner, ok := sel.X.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	root, ok := inner.X.(*ast.Ident)
	if !ok || root.Name != "currentSite" || inner.Sel.Name != "System" {
		return "", false
	}

	return sel.Sel.Name, true
}

// unquoteTag 去掉结构体 tag 的反引号（解析出的 Tag.Value 带引号）。
func unquoteTag(raw string) string {
	if len(raw) >= 2 && raw[0] == '`' && raw[len(raw)-1] == '`' {
		return raw[1 : len(raw)-1]
	}

	return raw
}
