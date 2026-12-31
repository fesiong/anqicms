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
	"kandaoni.com/anqicms/provider"
)

// 后台权限覆盖契约（步骤 1/2）：
//
//  1. route/manage.go 里挂了 AdminPermission / AdminPermissionRequired 的每条路由，
//     要么能映射到 config/menu.go 的某个菜单权限项（Backend/SubBackends），
//     要么必须落在「登录即可」白名单里。不允许再有「未映射且不在白名单」的接口——
//     它们在宽松版下默认放行、严格版下直接 500 拒绝，权限边界完全取决于是否碰巧
//     注册了菜单。
//  2. 白名单只允许收后台外壳/首页必需的接口，且每条都必须是真实存在的路由。
//  3. 行为级：严格版对白名单放行、对同前缀兄弟路径拒绝（证明按路径段边界匹配）。

type parsedAdminRoute struct {
	method     string
	uri        string
	strict     bool
	guarded    bool // 挂了 AdminPermission 或 AdminPermissionRequired
	hasTokenMW bool
}

// parsePermissionGuardedRoutes 解析 route/manage.go，按 party 链累加前缀与中间件。
// 逻辑与运行时路由注册保持一致：内层 party 继承外层 party 的前缀和中间件。
func parsePermissionGuardedRoutes(t *testing.T) []parsedAdminRoute {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "../route/manage.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 ../route/manage.go 失败：%v", err)
	}
	type partyInfo struct {
		prefix string
		mws    []string
	}
	parties := map[string]partyInfo{
		// manage 挂在 /system/api 下；AdminMenuPathForURI 的入参已去掉 /system/api 前缀。
		"manage": {prefix: "", mws: nil},
	}
	var routes []parsedAdminRoute
	exprText := func(e ast.Expr) string {
		var sb strings.Builder
		_ = printer.Fprint(&sb, fset, e)
		return sb.String()
	}
	var walk func(stmts []ast.Stmt)
	walk = func(stmts []ast.Stmt) {
		for _, st := range stmts {
			switch s := st.(type) {
			case *ast.BlockStmt:
				walk(s.List)
			case *ast.AssignStmt:
				if len(s.Lhs) != 1 || len(s.Rhs) != 1 {
					continue
				}
				id, ok := s.Lhs[0].(*ast.Ident)
				if !ok {
					continue
				}
				call, ok := s.Rhs[0].(*ast.CallExpr)
				if !ok {
					continue
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel == nil || sel.Sel.Name != "Party" {
					continue
				}
				pid, ok := sel.X.(*ast.Ident)
				if !ok {
					continue
				}
				parent, ok := parties[pid.Name]
				if !ok {
					continue
				}
				path := ""
				if len(call.Args) > 0 {
					if lit, ok := call.Args[0].(*ast.BasicLit); ok {
						path = strings.Trim(lit.Value, `"`)
					}
				}
				mws := append([]string{}, parent.mws...)
				for _, arg := range call.Args[1:] {
					mws = append(mws, exprText(arg))
				}
				full := parent.prefix + path
				if full == "/api" {
					full = ""
				}
				parties[id.Name] = partyInfo{prefix: full, mws: mws}
			case *ast.ExprStmt:
				call, ok := s.X.(*ast.CallExpr)
				if !ok {
					continue
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel == nil {
					continue
				}
				id, ok := sel.X.(*ast.Ident)
				if !ok {
					continue
				}
				party, ok := parties[id.Name]
				if !ok {
					continue
				}
				switch sel.Sel.Name {
				case "Get", "Post", "Put", "Delete", "Patch", "Head", "Options":
				default:
					continue
				}
				if len(call.Args) == 0 {
					continue
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					continue
				}
				mws := append([]string{}, party.mws...)
				for _, arg := range call.Args[2:] {
					mws = append(mws, exprText(arg))
				}
				mwText := strings.Join(mws, ",")
				r := parsedAdminRoute{
					method:     sel.Sel.Name,
					uri:        party.prefix + strings.Trim(lit.Value, `"`),
					hasTokenMW: strings.Contains(mwText, "middleware.ParseAdminToken"),
				}
				for _, mw := range mws {
					switch mw {
					case "middleware.AdminPermissionRequired":
						r.strict = true
						r.guarded = true
					case "middleware.AdminPermission":
						r.guarded = true
					}
				}
				routes = append(routes, r)
			}
		}
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "manageRoute" && fn.Body != nil {
			walk(fn.Body.List)
		}
	}
	if len(routes) < 500 {
		t.Fatalf("只从 route/manage.go 提取到 %d 条路由，解析器很可能失配", len(routes))
	}
	return routes
}

func TestAllPermissionGuardedRoutesAreMappedOrLoginOnly(t *testing.T) {
	routes := parsePermissionGuardedRoutes(t)

	guarded := 0
	mappedCount := 0
	loginOnly := 0
	for _, r := range routes {
		if !r.guarded {
			continue
		}
		guarded++
		if _, mapped := AdminMenuPathForURI(r.uri, config.MenuGroups()); mapped {
			mappedCount++
			continue
		}
		if IsAdminLoginOnlyURI(r.uri) {
			loginOnly++
			continue
		}
		t.Errorf("%s %s 既未映射到菜单权限，也不在登录即可白名单：宽松版默认放行、严格版直接拒绝", r.method, r.uri)
	}
	if guarded < 500 || mappedCount == 0 || loginOnly == 0 {
		t.Fatalf("覆盖率统计异常：guarded=%d mapped=%d loginOnly=%d", guarded, mappedCount, loginOnly)
	}

	// 反向对照：随便编一个既不在菜单也不在白名单的 URI 必须被判定为未覆盖，
	// 证明上面的循环不是恒通过（解析器/映射器失配会在这里先暴露）。
	fake := "/__not_a_real_admin_endpoint__/probe"
	if _, mapped := AdminMenuPathForURI(fake, config.MenuGroups()); mapped {
		t.Fatalf("反向对照失败：虚构 URI %s 竟映射到菜单", fake)
	}
	if IsAdminLoginOnlyURI(fake) {
		t.Fatalf("反向对照失败：虚构 URI %s 竟命中登录即可白名单", fake)
	}
}

func TestLoginOnlyWhitelistMatchesRealRoutesAndStaysMinimal(t *testing.T) {
	if len(adminLoginOnlyBackends) == 0 {
		t.Fatal("登录即可白名单为空，断言已空转")
	}
	routes := parsePermissionGuardedRoutes(t)
	uris := make([]string, 0, len(routes))
	for _, r := range routes {
		uris = append(uris, r.uri)
	}
	// 白名单每条前缀都必须至少命中真实路由，避免删除端点后残留死条目。
	for _, prefix := range adminLoginOnlyBackends {
		found := false
		for _, uri := range uris {
			if uri == prefix || strings.HasPrefix(uri, prefix+"/") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("登录即可白名单条目 %q 在 route/manage.go 里没有任何对应路由", prefix)
		}
	}
	// 能归口菜单权限的接口不得塞进白名单：这些必须仍能映射到菜单。
	for _, uri := range []string{"/admin/list", "/setting/system", "/statistic/overview", "/design/upload"} {
		if IsAdminLoginOnlyURI(uri) {
			t.Errorf("%s 不应出现在登录即可白名单（它有对应菜单权限）", uri)
		}
		if _, mapped := AdminMenuPathForURI(uri, config.MenuGroups()); !mapped {
			t.Errorf("反向对照失败：%s 应映射到菜单权限", uri)
		}
	}
}

func TestAdminPermissionRequiredAllowsLoginOnlyAndRejectsSiblings(t *testing.T) {
	cases := []struct {
		path     string
		wantOK   bool
		wantCode int
	}{
		{"/admin/menus", true, 0},
		{"/admin/logout", true, 0},
		{"/admin/detail", true, 0},
		{"/statistic/onboarding", true, 0},
		{"/statistic/onboarding/dismiss", true, 0},
		{"/statistic/dashboard", true, 0},
		{"/statistic/summary", true, 0},
		// 同前缀兄弟路径必须被拒：白名单按路径段边界匹配，不是裸 HasPrefix。
		{"/admin/detailed", false, config.StatusNoAccess},
		{"/statistic/dashboardx", false, config.StatusNoAccess},
		// 完全未知的路径同样拒绝。
		{"/__unknown__/probe", false, config.StatusNoAccess},
	}
	app := iris.New()
	// 与 bootstrap.go 一致：CurrentSite(ctx) 依赖 i18n 已注入，否则会空指针 panic。
	if err := app.I18n.Load("../locales/*/*.yml", config.LoadLocales()...); err != nil {
		t.Fatalf("加载 locales 失败：%v", err)
	}
	app.I18n.SetDefault("zh-CN")
	provider.SetI18n(app.I18n)
	t.Cleanup(func() { provider.SetI18n(nil) })
	app.Use(func(ctx iris.Context) {
		ctx.Values().Set("adminId", uint(2))
		ctx.Next()
	})
	ranByPath := map[string]*bool{}
	for _, tc := range cases {
		ran := false
		ranByPath[tc.path] = &ran
		app.Post(tc.path, AdminPermissionRequired, func(ctx iris.Context) {
			ran = true
			_, _ = ctx.WriteString("ok")
		})
	}
	if err := app.Build(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			ran := ranByPath[tc.path]
			*ran = false
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tc.path, nil))
			if tc.wantOK {
				if rec.Code != http.StatusOK || !*ran {
					t.Fatalf("白名单路径被拦截：status=%d ran=%v body=%q", rec.Code, *ran, rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusOK || *ran {
				// 拒绝回执走 JSON code，HTTP 状态码仍是 200。
				t.Fatalf("非白名单路径必须被拒：status=%d ran=%v body=%q", rec.Code, *ran, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), fmt.Sprintf(`"code":%d`, tc.wantCode)) {
				t.Fatalf("响应未返回权限不足 code=%d：%q", tc.wantCode, rec.Body.String())
			}
		})
	}
}
