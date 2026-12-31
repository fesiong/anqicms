package middleware

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// 本文件守护 /design 后台 party 的权限契约：
//  1. 必须挂 AdminPermissionRequired（宽松版对未映射 URI 放行）；
//  2. route/manage.go 里 /design 下的每条路由都必须能映射到 design 菜单权限，
//     否则零权限管理员仍可上传模板、改配置、删模板。
func TestDesignPartyRequiresMappedDesignPermission(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "../route/manage.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 ../route/manage.go 失败：%v", err)
	}

	var middlewares []string
	var uris []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.AssignStmt:
			if len(node.Lhs) != 1 || len(node.Rhs) != 1 {
				return true
			}
			ident, ok := node.Lhs[0].(*ast.Ident)
			if !ok || ident.Name != "design" {
				return true
			}
			call, ok := node.Rhs[0].(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel == nil || sel.Sel.Name != "Party" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Value != `"/design"` {
				return true
			}
			for _, arg := range call.Args[1:] {
				var sb strings.Builder
				if err := printer.Fprint(&sb, fset, arg); err == nil {
					middlewares = append(middlewares, sb.String())
				}
			}
		case *ast.CallExpr:
			sel, ok := node.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel == nil {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Name != "design" {
				return true
			}
			switch sel.Sel.Name {
			case "Get", "Post", "Put", "Delete", "Patch":
			default:
				return true
			}
			if len(node.Args) == 0 {
				return true
			}
			lit, ok := node.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			uris = append(uris, "/design"+strings.Trim(lit.Value, `"`))
		}
		return true
	})

	if len(uris) < 20 {
		t.Fatalf("只从 route/manage.go 提取到 %d 条 /design 路由，解析很可能失配", len(uris))
	}
	hasStrict := false
	for _, mw := range middlewares {
		if mw == "middleware.AdminPermissionRequired" {
			hasStrict = true
		}
		if mw == "middleware.AdminPermission" {
			t.Fatalf("/design party 仍挂着宽松版 middleware.AdminPermission（实得 %v）", middlewares)
		}
	}
	if !hasStrict {
		t.Fatalf("/design party 未挂 middleware.AdminPermissionRequired（实得 %v）", middlewares)
	}

	for _, uri := range uris {
		front, mapped := AdminMenuPathForURI(uri, config.MenuGroups())
		if !mapped {
			t.Errorf("%s 未映射到菜单权限：严格版权限检查会拒绝，或宽松版会默认放行", uri)
			continue
		}
		if !strings.HasPrefix(front, "/design/") {
			t.Errorf("%s 映射到 %q，期望 design 组菜单权限", uri, front)
		}
	}
	// 反向对照：未登记的设计接口仍必须 mapped=false，证明不是恒真映射。
	if front, mapped := AdminMenuPathForURI("/design/not-a-real-endpoint", config.MenuGroups()); mapped || front != "" {
		t.Errorf("未登记 URI 不应映射，实际 %q(%v)", front, mapped)
	}
	// 报告点名的上传接口必须落到「我的模板」权限。
	if front, mapped := AdminMenuPathForURI("/design/upload", config.MenuGroups()); !mapped || front != "/design/index" {
		t.Errorf("/design/upload 映射=%q(%v)，期望 /design/index", front, mapped)
	}
}
