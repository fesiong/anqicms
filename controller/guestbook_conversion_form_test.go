package controller

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"testing"
)

// guestbookFormForwardsHiddenFields 用 AST 检查 GuestbookForm 内是否把
// tracker 写入 form.guestbook-form 的隐藏字段透传给 StatEventInput.Form。
//
// 背景（2026-12-27 P0-P2 验收）：自定义留言字段清单不含 _aq_* 隐藏字段，
// 若只把 req 传给 Form，模板留言表单（/guestbook.html）的 click ID/UTM 透传会静默失效，
// 而 API 留言路径与单测都仍然通过，只有真实端到端才能暴露。
func guestbookFormForwardsHiddenFields(filename string, src []byte) (bool, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filename, src, 0)
	if err != nil {
		return false, err
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "GuestbookForm" || fn.Body == nil {
			return true
		}
		hasHiddenKey := false
		hasFormField := false
		ast.Inspect(fn.Body, func(inner ast.Node) bool {
			lit, ok := inner.(*ast.BasicLit)
			if ok && lit.Kind == token.STRING && lit.Value == `"_aq_click_id"` {
				hasHiddenKey = true
			}
			kv, ok := inner.(*ast.KeyValueExpr)
			if ok {
				key, ok := kv.Key.(*ast.Ident)
				if ok && key.Name == "Form" {
					val, ok := kv.Value.(*ast.Ident)
					if ok && val.Name == "form" {
						hasFormField = true
					}
				}
			}
			return true
		})
		if hasHiddenKey && hasFormField {
			found = true
		}
		return false
	})
	return found, nil
}

func TestGuestbookFormForwardsConversionHiddenFields(t *testing.T) {
	src, err := os.ReadFile("guestbook.go")
	if err != nil {
		t.Fatalf("读取 guestbook.go 失败: %v", err)
	}
	ok, err := guestbookFormForwardsHiddenFields("guestbook.go", src)
	if err != nil {
		t.Fatalf("解析 guestbook.go 失败: %v", err)
	}
	if !ok {
		t.Fatal("GuestbookForm 未透传 _aq_click_id 隐藏字段到 StatEventInput.Form，模板留言归因会静默失效")
	}

	// 反向对照：去掉隐藏字段透传后检查器必须变红，避免断言空转。
	negative := []byte(`package controller
func GuestbookForm() {
	form := map[string]string{}
	_ = StatEventInput{Form: form}
}
`)
	got, err := guestbookFormForwardsHiddenFields("negative.go", negative)
	if err != nil || got {
		t.Fatalf("检查器抓不住隐藏字段透传缺失（got=%v err=%v），上面的断言等于空转", got, err)
	}
}
