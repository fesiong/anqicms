package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// autoMigrateModels 解析 dao.go 中 AutoMigrateDB 的 models 清单，
// 返回其中注册的 model.X 类型名集合。只取 `var models = []interface{}{...}`
// 这个字面量本身，不把函数体里其它 &model.X{} 引用算进来。
func autoMigrateModels(t *testing.T) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "dao.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 dao.go 失败：%v", err)
	}
	var fn *ast.FuncDecl
	for _, decl := range f.Decls {
		if fd, ok := decl.(*ast.FuncDecl); ok && fd.Name.Name == "AutoMigrateDB" {
			fn = fd
			break
		}
	}
	if fn == nil || fn.Body == nil {
		t.Fatal("dao.go 中找不到 AutoMigrateDB 函数体")
	}

	var list *ast.CompositeLit
	usesHelper := false
	inspectValue := func(v ast.Expr) {
		if cl, ok := v.(*ast.CompositeLit); ok {
			list = cl
		}
		if call, ok := v.(*ast.CallExpr); ok {
			if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "migrationModels" {
				usesHelper = true
			}
		}
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ValueSpec:
			for i, name := range node.Names {
				if name.Name == "models" && i < len(node.Values) {
					inspectValue(node.Values[i])
				}
			}
		case *ast.AssignStmt:
			for i, lhs := range node.Lhs {
				if ident, ok := lhs.(*ast.Ident); ok && ident.Name == "models" && i < len(node.Rhs) {
					inspectValue(node.Rhs[i])
				}
			}
		}
		return true
	})
	if list == nil && usesHelper {
		// 清单统一收在 migrationModels() 里，AutoMigrateDB 通过它取模型列表。
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Name.Name != "migrationModels" || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if cl, ok := n.(*ast.CompositeLit); ok && list == nil {
					list = cl
				}
				return list == nil
			})
		}
	}
	if list == nil {
		t.Fatal("找不到 AutoMigrateDB / migrationModels 的 models 清单字面量（提取逻辑失效，护栏会空转）")
	}

	models := map[string]bool{}
	for _, elt := range list.Elts {
		unary, ok := elt.(*ast.UnaryExpr)
		if !ok || unary.Op != token.AND {
			continue
		}
		lit, ok := unary.X.(*ast.CompositeLit)
		if !ok {
			continue
		}
		sel, ok := lit.Type.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok || pkg.Name != "model" {
			continue
		}
		models[sel.Sel.Name] = true
	}
	if len(models) == 0 {
		t.Fatal("models 清单里没解析出任何 model.X{}（提取逻辑失效，护栏会空转）")
	}
	return models
}

// TestSubscribedUserRegisteredForMigration 锁住 SubscribedUser 进入自动迁移清单。
//
// 订阅消息事件（controller/apiNotify.go 的 SubscribeMsgPopup / SubscribeMsgChange）
// 真实对 subscribed_users 表做 FirstOrCreate / Delete，且不检查 .Error。
// 漏注册会让老站库缺表，订阅写入静默失败。把这一行从清单删掉，本测试必须变红。
func TestSubscribedUserRegisteredForMigration(t *testing.T) {
	models := autoMigrateModels(t)
	// 反向对照：连一直都在的 Admin 都解析不到，说明是提取逻辑坏了，而不是清单真缺项。
	if !models["Admin"] {
		t.Fatal("反向对照失败：Admin 未在解析结果中，清单提取逻辑失效")
	}
	if !models["SubscribedUser"] {
		t.Error("SubscribedUser 未加入 AutoMigrateDB 的 models 清单 —— subscribed_users 表不会被自动创建")
	}
}

// TestEnsureModelsRegisteredForMigration 锁住原 InitModelData 里 ensure* 补表/补列
// 覆盖到的模型都进入了 AutoMigrateDB 的 models 清单。
//
// 新的契约：InitModelData 不再做任何 schema 补齐，表结构完全由 AutoMigrateDB
// （gorm AutoMigrate）负责；漏注册一个模型，新装/升级就会缺表或缺列。
func TestEnsureModelsRegisteredForMigration(t *testing.T) {
	models := autoMigrateModels(t)
	if !models["Admin"] {
		t.Fatal("反向对照失败：Admin 未在解析结果中，清单提取逻辑失效")
	}
	required := []string{
		"ArchiveProduct", "GeoAudit", "GeoCrawlDaily",
		"GeoRegion", "GeoBusiness", "Place",
		"PlaceGenTask", "PlacePublishTask",
		"IntegralLog", "UserGroupCategory",
		"SmsCode", "SmsLog", "TranslateTextLog",
		"Comment", "User", "Order", "Payment", "OrderRefund",
		"Archive", "ArchiveDraft", "Category", "Module",
		"StatisticLog",
	}
	for _, name := range required {
		if !models[name] {
			t.Errorf("%s 未注册到 AutoMigrateDB 的 models 清单", name)
		}
	}
	if models["DefinitelyMissingModel"] {
		t.Fatal("反向对照失效：不存在的模型名被判定为已注册")
	}
}

// TestInitModelDataHasNoEnsureSchemaCalls 锁住 InitModelData 不再调用任何 ensure*：
// 版本升级/后台“更新数据库表结构”走 AutoMigrateDB，这里只做数据初始化。
func TestInitModelDataHasNoEnsureSchemaCalls(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "dao.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 dao.go 失败：%v", err)
	}
	var body *ast.BlockStmt
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if ok && fd.Name.Name == "InitModelData" {
			body = fd.Body
			break
		}
	}
	if body == nil {
		t.Fatal("dao.go 中找不到 InitModelData 函数体")
	}
	var ensureCalls []string
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "ensure") {
			ensureCalls = append(ensureCalls, sel.Sel.Name)
		}
		return true
	})
	if len(ensureCalls) > 0 {
		t.Fatalf("InitModelData 仍在调用 ensure* 补表/补列：%v（表结构应交给 AutoMigrateDB）", ensureCalls)
	}

	// 反向对照：同一个扫描逻辑对含 ensure* 调用的源码必须能抓出来。
	const brokenSrc = `package provider
func (w *Website) InitModelData() { _ = w.ensureSomething() }
`
	bf, err := parser.ParseFile(token.NewFileSet(), "broken.go", brokenSrc, 0)
	if err != nil {
		t.Fatalf("解析反向对照源码失败：%v", err)
	}
	caught := false
	ast.Inspect(bf, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && strings.HasPrefix(sel.Sel.Name, "ensure") {
				caught = true
			}
		}
		return true
	})
	if !caught {
		t.Fatal("反向对照失败：含 ensureSomething 调用的源码未被识别")
	}
}
