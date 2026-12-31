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

// 本文件锁住多站点管理接口的权限边界（CWE-862、CWE-269）：
//
//  1. 会改变站点配置/删除站点/签发登录票据的写操作（save/delete/login）必须挂
//     AdminSuperRequired：/website/login 会为目标站点第一个管理员（默认站点即超管）
//     签发票据，任何非超管拿到它都能提权为超管。
//  2. list/info 是页面公共读取接口（多站点页等会调用），普通管理员登录后必须仍可访问——
//     整组挂 AdminSuperRequired 会导致 anqicms-admin 普通管理员拿不到站点信息。
//  3. 行为级：非超管（adminId=0/2）请求 save/delete/login 必须 403 且返回权限不足，
//     handler 不得执行；超管（adminId=1）请求可以通过。
func TestWebsiteRoutePermissions(t *testing.T) {
	party := websitePartyMiddlewares(t)
	if len(party) == 0 {
		t.Fatal("route/manage.go 里没有 website party 的中间件列表，断言已空转")
	}
	hasToken := false
	for _, mw := range party {
		if mw == "middleware.ParseAdminToken" {
			hasToken = true
		}
		if mw == "middleware.AdminSuperRequired" {
			t.Fatalf("/website party 不能整组挂 AdminSuperRequired：list/info 需要普通管理员也能访问（实得 %v）", party)
		}
	}
	if !hasToken {
		t.Fatalf("/website party 缺少 ParseAdminToken（实得 %v）", party)
	}

	got := websitePartyRoutes(t)
	want := map[string][]string{
		"Get /list":    {},
		"Get /info":    {},
		"Post /save":   {"middleware.AdminSuperRequired"},
		"Post /delete": {"middleware.AdminSuperRequired"},
		"Post /login":  {"middleware.AdminSuperRequired"},
	}
	for route, wantMW := range want {
		gotMW, ok := got[route]
		if !ok {
			t.Errorf("website party 下缺少路由 %s（实得 %v）", route, got)
			continue
		}
		if len(gotMW) != len(wantMW) {
			t.Errorf("%s 的路由中间件=%v，期望 %v", route, gotMW, wantMW)
			continue
		}
		for i := range wantMW {
			if gotMW[i] != wantMW[i] {
				t.Errorf("%s 的路由中间件=%v，期望 %v", route, gotMW, wantMW)
			}
		}
	}
	if len(got) != len(want) {
		t.Errorf("website party 下路由集合变化：got=%v want=%v", got, want)
	}
}

func TestWebsiteWriteRoutesRejectNonSuperAdmin(t *testing.T) {
	routes := []struct {
		method string
		path   string
	}{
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
				app.Post(tt.path, AdminSuperRequired, func(ctx iris.Context) {
					ran = true
					_, _ = ctx.WriteString("ok")
				})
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

// websitePartyRoutes 收集 `website.Get/Post(...)` 调用及其路由级中间件（handler 之前的所有实参）。
func websitePartyRoutes(t *testing.T) map[string][]string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "../route/manage.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 ../route/manage.go 失败：%v", err)
	}
	routes := map[string][]string{}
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
		key := selector.Sel.Name + " " + strings.Trim(lit.Value, `"`)
		var mw []string
		for _, arg := range call.Args[1 : len(call.Args)-1] {
			var sb strings.Builder
			if err := printer.Fprint(&sb, fset, arg); err == nil {
				mw = append(mw, sb.String())
			}
		}
		routes[key] = mw
		return true
	})
	return routes
}
