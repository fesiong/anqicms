package manageController

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"
)

// 与 setting_system_fields_test.go 同一类坑（R-431）：IndexConfig 加字段后，
// SettingIndexForm 末尾那份手写赋值清单必须同步，否则接口回「保存成功」、
// 库里还是旧值。这里穷举 IndexConfig 的全部 json 字段。
func TestSettingIndexFormCoversAllConfigFields(t *testing.T) {
	fields := configJSONFields(t, "../../config/setting.go", "IndexConfig")
	if len(fields) == 0 {
		t.Fatal("未解析到 IndexConfig 字段，用例会空转")
	}

	assigned := assignedFields(t, "setting.go", "SettingIndexForm", "Index")
	if len(assigned) == 0 {
		t.Fatal("未在 SettingIndexForm 中解析到 currentSite.Index.X = 赋值，用例会空转")
	}
	for _, f := range fields {
		if !assigned[f.goName] {
			t.Errorf("IndexConfig.%s（json 字段 %s）未在 SettingIndexForm 里赋值，后台提交后会被静默丢弃", f.goName, f.jsonName)
		}
	}
	// 反向校验：赋值集合里的字段必须真的存在于 IndexConfig，防解析/比较失效。
	known := map[string]bool{}
	for _, f := range fields {
		known[f.goName] = true
	}
	for name := range assigned {
		if !known[name] {
			t.Errorf("SettingIndexForm 赋值的 Index.%s 不在 IndexConfig 中，断言可能已失效", name)
		}
	}
}

// 关闭/开启 SubsiteJsonLd 必须清理已缓存的分站页面（R-432）。
func TestPluginSavePlaceSettingClearsCacheOnSubsiteJsonLdChange(t *testing.T) {
	src, err := os.ReadFile("pluginPlace.go")
	if err != nil {
		t.Fatalf("读取 pluginPlace.go 失败：%v", err)
	}
	text := string(src)
	if !strings.Contains(text, "oldSubsiteJsonLd != req.SubsiteJsonLd") || !strings.Contains(text, "currentSite.RemoveHtmlCache()") {
		t.Fatal("PluginSavePlaceSetting 在 SubsiteJsonLd 变化时未清理已缓存的页面（R-432）")
	}
	if !strings.Contains(text, "req.SubsiteJsonLd = true") {
		t.Fatal("PluginSavePlaceSetting 的默认值未与 LoadPlaceSetting 对齐（存量配置默认开启）")
	}
}

// 切换 /cities 枢纽页互链开关（AreaSitesPage）同样要清理已缓存页面（R-432/R-703）。
func TestPluginSavePlaceSettingClearsCacheOnAreaSitesPageChange(t *testing.T) {
	src, err := os.ReadFile("pluginPlace.go")
	if err != nil {
		t.Fatalf("读取 pluginPlace.go 失败：%v", err)
	}
	text := string(src)
	snapshotAt := strings.Index(text, "oldAreaSitesPage = currentSite.PluginPlace.AreaSitesPage")
	mergeAt := strings.Index(text, "library.MergeJSONPayload(payload, &req)")
	changeAt := strings.Index(text, "if oldAreaSitesPage != req.AreaSitesPage {")
	if snapshotAt < 0 {
		t.Fatal("PluginSavePlaceSetting 未记录切换前的 AreaSitesPage 值（无法判断是否变化）")
	}
	if mergeAt < 0 || changeAt < 0 {
		t.Fatal("PluginSavePlaceSetting 缺少 AreaSitesPage 变化判定或 MergeJSONPayload 锚点")
	}
	if snapshotAt > mergeAt {
		t.Fatal("oldAreaSitesPage 必须在 MergeJSONPayload 之前快照，否则会拿合并后的新值比较")
	}
	if changeAt < mergeAt {
		t.Fatal("AreaSitesPage 变化判定必须在合并请求体之后")
	}
	tail := text[changeAt:]
	closeAt := strings.Index(tail, "}")
	if closeAt < 0 || !strings.Contains(tail[:closeAt], "currentSite.RemoveHtmlCache()") {
		t.Fatal("PluginSavePlaceSetting 在 AreaSitesPage 变化时未清理已缓存页面（R-432/R-703）")
	}
}

func configJSONFields(t *testing.T, path, structName string) []configField {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败：%v", path, err)
	}
	var fields []configField
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != structName {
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
			if i := strings.IndexByte(name, ','); i >= 0 {
				name = name[:i]
			}
			fields = append(fields, configField{goName: f.Names[0].Name, jsonName: name})
		}
		return false
	})
	return fields
}

// assignedFields 收集 funcName 内形如 currentSite.<container>.<Field> = 的字段名。
func assignedFields(t *testing.T, path, funcName, container string) map[string]bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败：%v", path, err)
	}
	assigned := map[string]bool{}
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
				sel, ok := lhs.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				inner, ok := sel.X.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				root, ok := inner.X.(*ast.Ident)
				if ok && root.Name == "currentSite" && inner.Sel.Name == container {
					assigned[sel.Sel.Name] = true
				}
			}
			return true
		})
		return false
	})
	return assigned
}
