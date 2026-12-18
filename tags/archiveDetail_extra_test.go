package tags

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// 护栏：archiveDetail 的自定义字段必须把 SchemaRole 透传给模板。
//
// 为什么需要这一条：模板要认出「哪个 texts 字段是常见问题」，唯一的依据就是
// 模型上声明的 schema_role=faq。SchemaRole 一旦在 tag 里被丢掉，模板就只能按
// 字段类型去猜 —— 猜错会把普通 texts 字段当 FAQ 输出（页面内容错乱），
// 猜不中则整块 FAQ 不显示。两种都是静默错误，所以在这里钉死。
//
// 透传点有两处，两处都要在：
//  1. sorted 分支（默认形态，模板拿到的切片）；
//  2. filterArchiveExtrasBySchemaRole（schemaRole 过滤形态）。
// 只保留一处，另一处就会静默丢掉 schema_role。
//
// 反向对照：校验器必须真的能抓住「漏传一处」「全漏」两种坏版本，
// 否则这个护栏就是空转（只证明代码里出现过一个字符串）。

// archiveDetailSchemaRoleForwardCount 统计源码里「把 SchemaRole 从源字段透传出来」
// 的复合字面量赋值次数（必须是 field.SchemaRole，不能是写死的值）。
func archiveDetailSchemaRoleForwardCount(src string) (int, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "archiveDetail.go", src, 0)
	if err != nil {
		return 0, err
	}
	count := 0
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "CustomField" {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok || key.Name != "SchemaRole" {
				continue
			}
			// 值必须是 field.SchemaRole：写死 "" 会让模板永远认不出 FAQ 字段。
			val, ok := kv.Value.(*ast.SelectorExpr)
			if !ok {
				continue
			}
			x, ok := val.X.(*ast.Ident)
			if ok && x.Name == "field" && val.Sel.Name == "SchemaRole" {
				count++
			}
		}
		return true
	})
	return count, nil
}

// archiveDetailExtrasForwardsSchemaRole 检查透传点是否齐全。
func archiveDetailExtrasForwardsSchemaRole(src string) error {
	count, err := archiveDetailSchemaRoleForwardCount(src)
	if err != nil {
		return err
	}
	if count < 2 {
		return errors.New("SchemaRole 透传点不足（sorted 分支 + schemaRole 过滤分支各一处）")
	}
	return nil
}

func TestArchiveDetailExtrasForwardsSchemaRole(t *testing.T) {
	src, err := os.ReadFile("archiveDetail.go")
	if err != nil {
		t.Fatalf("读取 archiveDetail.go 失败：%v", err)
	}
	if err := archiveDetailExtrasForwardsSchemaRole(string(src)); err != nil {
		t.Fatalf("archiveDetail 必须透传 SchemaRole：%v", err)
	}

	// 反向对照 1：只删掉一处透传，校验器必须报错。
	oneGone := strings.Replace(string(src), "SchemaRole: field.SchemaRole,", "", 1)
	if oneGone == string(src) {
		t.Fatal("没有找到待删的 SchemaRole 透传，反向对照 1 失效")
	}
	if err := archiveDetailExtrasForwardsSchemaRole(oneGone); err == nil {
		t.Fatal("删掉一处 SchemaRole 透传后校验器仍然通过，说明护栏空转")
	}

	// 反向对照 2：全部删掉，校验器必须报错。
	allGone := strings.ReplaceAll(string(src), "SchemaRole: field.SchemaRole,", "")
	if allGone == string(src) {
		t.Fatal("没有找到待删的 SchemaRole 透传，反向对照 2 失效")
	}
	if err := archiveDetailExtrasForwardsSchemaRole(allGone); err == nil {
		t.Fatal("删光 SchemaRole 透传后校验器仍然通过，说明护栏空转")
	}

	// 反向对照 3：把透传换成写死常量，校验器必须报错。
	hardcoded := strings.ReplaceAll(string(src), "SchemaRole: field.SchemaRole,", `SchemaRole: "",`)
	if hardcoded == string(src) {
		t.Fatal("没有找到待替换的 SchemaRole 透传，反向对照 3 失效")
	}
	if err := archiveDetailExtrasForwardsSchemaRole(hardcoded); err == nil {
		t.Fatal("SchemaRole 被写死成常量后校验器仍然通过，说明护栏空转")
	}
}

// detail 标签取「全部自定义字段」时必须让 ProcessExtra 不过滤。
//
// placeDetail/categoryDetail/tagDetail 三处结构相同：模板写 name="Extra" 时
// inputName 也是 "Extra"。若把它直接当字段过滤名传给 ProcessExtra，
// 所有真实 field_name 都不等于 "Extra"，值会全部变成 nil——页面不报错，
// 但字段一个都不显示。这是典型的「静默空转」，必须用 AST 钉死三处调用。
func extraFilterNameGuardViolations(src string) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "detail.go", src, 0)
	if err != nil {
		return nil, err
	}
	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "ProcessExtra" || len(call.Args) != 5 {
			return true
		}
		filter, ok := call.Args[4].(*ast.CallExpr)
		if !ok {
			violations = append(violations, "ProcessExtra 末参必须是 extraFieldFilterName(...)")
			return true
		}
		fn, ok := filter.Fun.(*ast.Ident)
		if !ok || fn.Name != "extraFieldFilterName" {
			violations = append(violations, "ProcessExtra 末参必须经 extraFieldFilterName 归一化")
		}
		return true
	})
	return violations, nil
}

func TestExtraFieldFilterNameGuard(t *testing.T) {
	if got := extraFieldFilterName("Extra", "Extra"); got != "" {
		t.Fatalf("取全部字段时过滤名必须为空串，实际 %q", got)
	}
	if got := extraFieldFilterName("Extra", "  extra  "); got != "" {
		t.Fatalf("大小写/空格归一化后也必须为空串，实际 %q", got)
	}
	if got := extraFieldFilterName("service_area", "service_area"); got != "service_area" {
		t.Fatalf("按字段名取值时必须保留原过滤名，实际 %q", got)
	}

	for _, file := range []string{"placeDetail.go", "categoryDetail.go", "tagDetail.go"} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读取 %s 失败：%v", file, err)
		}
		text := string(src)
		violations, err := extraFilterNameGuardViolations(text)
		if err != nil {
			t.Fatalf("%s 解析失败：%v", file, err)
		}
		if len(violations) != 0 {
			t.Errorf("%s 违反过滤名护栏：%s", file, strings.Join(violations, "；"))
		}

		// 反向对照：把归一化调用改回直接传 inputName，检查器必须报出来。
		broken := strings.Replace(text, "extraFieldFilterName(fieldName, inputName)", "inputName", 1)
		if broken == text {
			t.Fatalf("%s 反向对照构造失败：没找到待改写的调用", file)
		}
		violations, err = extraFilterNameGuardViolations(broken)
		if err != nil {
			t.Fatalf("%s 反向对照样本解析失败：%v", file, err)
		}
		if len(violations) == 0 {
			t.Fatalf("%s 反向对照失效：改回 inputName 后检查器仍然零违规", file)
		}
	}
}
