package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// TestIntegralColumnsProtectedFromStaleStructSave 锁定积分资产列不能被改密、
// 第三方登录资料更新等旧的整行 Save(user) 用请求开始时的快照覆盖。
//
// 交错顺序：
//  1. 普通业务请求先读出 integral=100/frozen=0 的用户对象；
//  2. 管理员并发加分 50 并冻结 20，条件更新与流水均已提交；
//  3. 旧请求随后保存用户资料，只允许更新非资产字段。
func TestIntegralColumnsProtectedFromStaleStructSave(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)

	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
		t.Fatalf("准备初始积分失败：%v", err)
	}

	stale, err := w.GetUserInfoById(user.Id)
	if err != nil {
		t.Fatalf("读取待保存用户快照失败：%v", err)
	}

	if _, err := w.ChangeUserIntegral(user.Id, 50, config.IntegralLogTypeAdminAdjust, "", "并发加分"); err != nil {
		t.Fatalf("并发加分失败：%v", err)
	}
	if _, err := w.FreezeUserIntegral(user.Id, 20, "并发冻结"); err != nil {
		t.Fatalf("并发冻结失败：%v", err)
	}

	// 与改密/资料更新等路径相同：持有旧 user 指针保存非资产字段。
	if err := SaveUserWithoutIntegral(w.DB, stale).Error; err != nil {
		t.Fatalf("保存旧用户快照失败：%v", err)
	}

	var integral, frozenIntegral int64
	if err := w.DB.Model(&user).
		Select("integral", "frozen_integral").
		Where("`id` = ?", user.Id).
		Row().Scan(&integral, &frozenIntegral); err != nil {
		t.Fatalf("重读积分资产失败：%v", err)
	}
	if integral != 150 {
		t.Fatalf("旧快照 Save 覆盖了并发加分：期望 integral=150，实际 %d", integral)
	}
	if frozenIntegral != 20 {
		t.Fatalf("旧快照 Save 覆盖了并发冻结：期望 frozen_integral=20，实际 %d", frozenIntegral)
	}
}

// TestAllUserSavesExplicitlySkipIntegralAssets 是源码级穷举护栏：
// 任何生产代码里的 Save(user)/Save(&user) 都必须在同一调用链上 Omit 积分资产列，
// 或收敛到 SaveUserWithoutIntegral（其内部同样满足该条件）。
//
// 只靠上面的行为测试无法覆盖改密、OAuth、订单完成等每一个保存入口；本测试防止
// 新增入口重新引入整行覆盖。
func TestAllUserSavesExplicitlySkipIntegralAssets(t *testing.T) {
	root := ".."
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules", "tmp", "release":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败：%v", path, err)
		}
		for _, pos := range unprotectedUserSavePositions(file) {
			t.Errorf("%s:%d 直接 Save(user) 未 Omit integral/frozen_integral；请改用 SaveUserWithoutIntegral",
				path, fset.Position(pos).Line)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描 Go 源码失败：%v", err)
	}
}

func TestUserSaveIntegralGuardDetectsUnsafeSave(t *testing.T) {
	bad, err := parser.ParseFile(token.NewFileSet(), "bad.go", `
package x
func f() { db.Save(user) }
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := unprotectedUserSavePositions(bad); len(got) != 1 {
		t.Fatalf("反向对照失败：未保护的 Save(user) 应被检出，实际 %d 处", len(got))
	}

	good, err := parser.ParseFile(token.NewFileSet(), "good.go", `
package x
func f() { db.Omit("integral", "frozen_integral").Save(user) }
`, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := unprotectedUserSavePositions(good); len(got) != 0 {
		t.Fatalf("正向对照失败：Omit 后的 Save(user) 不应报警，实际 %v", got)
	}
}

func unprotectedUserSavePositions(file *ast.File) []token.Pos {
	var positions []token.Pos
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Save" || len(call.Args) != 1 || !isUserIdent(call.Args[0]) {
			return true
		}
		if !selectorChainCalls(sel.X, "Omit") {
			positions = append(positions, call.Pos())
		}
		return true
	})
	return positions
}

func isUserIdent(expr ast.Expr) bool {
	switch v := expr.(type) {
	case *ast.Ident:
		return v.Name == "user"
	case *ast.UnaryExpr:
		ident, ok := v.X.(*ast.Ident)
		return ok && ident.Name == "user"
	default:
		return false
	}
}

func selectorChainCalls(expr ast.Expr, method string) bool {
	found := false
	ast.Inspect(expr, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && sel.Sel.Name == method {
			found = true
		}
		return true
	})
	return found
}
