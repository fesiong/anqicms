package route

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

// retailerRoutesMissingUserAuth 解析 route/base.go，收集所有 /retailer/* 前台路由，
// 并返回其中没挂 middleware.UserAuth 的路由。
//
// 背景：/api/retailer/info 曾未挂 UserAuth 且直接返回完整 model.User，
// 未登录即可按 retailer_id 顺序遍历读出所有会员的邮箱、手机号、余额、邀请码。
// /retailer/* 其余端点本来就要求登录，本护栏把所有同前缀路由一起锁住，
// 以后新增分销端点漏挂中间件会直接变红。
func retailerRoutesMissingUserAuth(src []byte) (routes []string, withoutAuth []string, err error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "base.go", src, 0)
	if err != nil {
		return nil, nil, err
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		method := ""
		switch sel.Sel.Name {
		case "Get":
			method = "GET"
		case "Post":
			method = "POST"
		default:
			return true
		}
		if len(call.Args) < 2 {
			return true
		}
		pathLit, ok := call.Args[0].(*ast.BasicLit)
		if !ok {
			return true
		}
		path := strings.Trim(pathLit.Value, "`\"")
		if !strings.HasPrefix(path, "/retailer/") {
			return true
		}
		key := method + " " + path
		routes = append(routes, key)
		hasAuth := false
		for _, arg := range call.Args[1:] {
			if id, ok := arg.(*ast.SelectorExpr); ok && id.Sel != nil && id.Sel.Name == "UserAuth" {
				hasAuth = true
				break
			}
		}
		if !hasAuth {
			withoutAuth = append(withoutAuth, key)
		}
		return true
	})
	return routes, withoutAuth, nil
}

func TestAllRetailerRoutesRequireLogin(t *testing.T) {
	src, err := os.ReadFile("base.go")
	if err != nil {
		t.Fatalf("读取 base.go 失败: %v", err)
	}
	routes, withoutAuth, err := retailerRoutesMissingUserAuth(src)
	if err != nil {
		t.Fatalf("解析 base.go 失败: %v", err)
	}
	if len(routes) == 0 {
		t.Fatal("断言空转：未解析到任何 /retailer/ 路由")
	}
	foundInfo := false
	for _, r := range routes {
		if r == "GET /retailer/info" {
			foundInfo = true
		}
	}
	if !foundInfo {
		t.Fatal("断言空转：未解析到 GET /retailer/info")
	}
	if len(withoutAuth) > 0 {
		t.Errorf("以下分销路由缺少 middleware.UserAuth：%s", strings.Join(withoutAuth, ", "))
	}

	// 反向对照：把 info 路由上的 UserAuth 摘掉，必须被识别出来（证明护栏不是空转）。
	mutated := strings.Replace(string(src), `api.Get("/retailer/info", middleware.UserAuth,`, `api.Get("/retailer/info",`, 1)
	if mutated == string(src) {
		t.Fatal("反向对照未生效：base.go 中找不到目标路由写法")
	}
	_, bad, err := retailerRoutesMissingUserAuth([]byte(mutated))
	if err != nil {
		t.Fatalf("解析反向对照源码失败: %v", err)
	}
	if len(bad) != 1 || bad[0] != "GET /retailer/info" {
		t.Fatalf("反向对照未生效：期望只报 GET /retailer/info，实际 %v", bad)
	}
}
