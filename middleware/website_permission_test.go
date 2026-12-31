package middleware

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
)

// 本文件锁住多站点管理接口的权限边界（GHSA / CWE-862、CWE-269）：
//
//  1. /website party 必须挂 AdminSuperRequired。只挂 AdminPermission 不够：
//     /website/* 多数 URI 不在菜单清单里，AdminPermission 对未映射路径默认放行，
//     且 /website/login 会为目标站点第一个管理员（默认站点即超管）签发登录票据。
//  2. 反向对照：解析器必须真的从 route/manage.go 拿到中间件列表；把列表改空时断言会失败。
//  3. 行为级：非超管（adminId=2）请求全部 5 条 /website/* 路由都必须 403 且返回权限不足，
//     handler 不得执行；超管（adminId=1）请求可以通过。
func TestWebsiteRoutesRequireSuperAdmin(t *testing.T) {
	middlewares := websitePartyMiddlewares(t)
	if len(middlewares) == 0 {
		t.Fatal("route/manage.go 里没有 website party 的中间件列表，断言已空转")
	}
	hasSuper := false
	for _, mw := range middlewares {
		if mw == "middleware.AdminSuperRequired" {
			hasSuper = true
		}
	}
	if !hasSuper {
		t.Fatalf("/website party 未挂 middleware.AdminSuperRequired（实得 %v）", middlewares)
	}

	// 5 条路由必须全部注册在同一个受保护的 website party 下，
	// 防止新路由被挪到别的 party 或另起只挂 ParseAdminToken 的组。
	got := websitePartyRoutes(t)
	want := map[string]bool{
		"Get /list":    true,
		"Get /info":    true,
		"Post /save":   true,
		"Post /delete": true,
		"Post /login":  true,
	}
	for route := range want {
		if !got[route] {
			t.Errorf("website party 下缺少路由 %s（实得 %v）", route, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("website party 下路由集合变化：got=%v want=%v", got, want)
	}
}

func TestWebsiteRoutesRejectNonSuperAdmin(t *testing.T) {
	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/website/list"},
		{http.MethodGet, "/website/info"},
		{http.MethodPost, "/website/save"},
		{http.MethodPost, "/website/delete"},
		{http.MethodPost, "/website/login"},
	}
	for _, tt := range routes {
		for _, adminID := range []uint{0, 2} {
			t.Run(fmt.Sprintf("%s %s admin=%d", tt.method, tt.path, adminID), func(t *testing.T) {
				ran := false
				app := iris.New()
				app.Use(func(ctx iris.Context) {
					ctx.Values().Set("adminId", adminID)
					ctx.Next()
				})
				handler := func(ctx iris.Context) {
					ran = true
					_, _ = ctx.WriteString("ok")
				}
				if tt.method == http.MethodGet {
					app.Get(tt.path, AdminSuperRequired, handler)
				} else {
					app.Post(tt.path, AdminSuperRequired, handler)
				}
				if err := app.Build(); err != nil {
					t.Fatal(err)
				}
				rec := httptest.NewRecorder()
				app.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
				if rec.Code != http.StatusForbidden {
					t.Fatalf("status=%d, want 403 body=%q", rec.Code, rec.Body.String())
				}
				if ran {
					t.Fatal("非超管请求仍进入了 handler")
				}
				if !strings.Contains(rec.Body.String(), fmt.Sprintf(`"code":%d`, config.StatusNoAccess)) {
					t.Fatalf("响应未返回权限不足 code=%d：%q", config.StatusNoAccess, rec.Body.String())
				}
			})
		}
	}

	// 正对照：超管必须放行，证明上面的拒绝不是「中间件恒拒绝」。
	t.Run("super admin passes", func(t *testing.T) {
		ran := false
		app := iris.New()
		app.Use(func(ctx iris.Context) {
			ctx.Values().Set("adminId", uint(1))
			ctx.Next()
		})
		app.Post("/website/login", AdminSuperRequired, func(ctx iris.Context) {
			ran = true
			_, _ = ctx.WriteString("ok")
		})
		if err := app.Build(); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/website/login", nil))
		if rec.Code != http.StatusOK || !ran {
			t.Fatalf("超管被拦截：status=%d ran=%v body=%q", rec.Code, ran, rec.Body.String())
		}
	})
}

// websitePartyMiddlewares 取出 route/manage.go 里
// `website := ...Party("/website", ...)` 的中间件实参文本。
func websitePartyMiddlewares(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "../route/manage.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 ../route/manage.go 失败：%v", err)
	}
	var middlewares []string
	ast.Inspect(file, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		ident, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || ident.Name != "website" {
			return true
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "Party" || len(call.Args) < 2 {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Value != `"/website"` {
			return true
		}
		for _, arg := range call.Args[1:] {
			var sb strings.Builder
			if err := printer.Fprint(&sb, fset, arg); err == nil {
				middlewares = append(middlewares, sb.String())
			}
		}
		return true
	})
	return middlewares
}

// websitePartyRoutes 收集所有 `website.Get/Post(...)` 调用（方法 + 路径）。
func websitePartyRoutes(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "../route/manage.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 ../route/manage.go 失败：%v", err)
	}
	routes := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		receiver, ok := selector.X.(*ast.Ident)
		if !ok || receiver.Name != "website" {
			return true
		}
		if selector.Sel.Name != "Get" && selector.Sel.Name != "Post" {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok {
			return true
		}
		routes[selector.Sel.Name+" "+strings.Trim(lit.Value, `"`)] = true
		return true
	})
	return routes
}
