package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// 需求 #15：软删用户禁止用同邮箱/同用户名重新注册。
// RegisterUser 的撞名分支会给未验证用户补发验证邮件，如果不先挡住软删记录，
// 别人拿同一邮箱注册就会把验证信发到已删除账号里。
func TestRegisterUserRejectsSoftDeletedAccount(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "user.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	fn := findMethodDecl(parsed, "RegisterUser")
	if fn == nil {
		t.Fatal("断言空转：找不到 RegisterUser")
	}

	deletedChecks := 0
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		bin, ok := n.(*ast.BinaryExpr)
		if !ok {
			return true
		}
		if sel, ok := bin.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "RecycledAt" {
			deletedChecks++
		}
		return true
	})
	if deletedChecks < 2 {
		t.Fatalf("用户名与邮箱两处查重都要拦截软删记录，实际只找到 %d 处", deletedChecks)
	}
}
