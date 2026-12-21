package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestOnConflictHasExplicitTarget 是 P3/S2 的静态护栏：
// provider / controller / tags / model 的非测试代码里，每一个 clause.OnConflict
// 字面量必须是以下两种之一：
//   - DoNothing: true（PG 生成 ON CONFLICT DO NOTHING，不需要冲突目标）；
//   - 显式给出非空 Columns（PG 的 ON CONFLICT DO UPDATE 必须有冲突目标，
//     否则 42P10/42P16；MySQL 方言忽略 Columns，R1 不受影响）。
//
// 另外 dialect.UpsertAll(db, value, conflictColumns...) 必须至少传一个冲突列。
func TestOnConflictHasExplicitTarget(t *testing.T) {
	roots := []string{".", filepath.Join("..", "controller"), filepath.Join("..", "tags"), filepath.Join("..", "model")}
	violations, parsed, onConflicts, upserts := scanOnConflictViolations(t, roots)
	for _, v := range violations {
		t.Errorf("OnConflict / UpsertAll 缺少显式冲突目标：%s", v)
	}
	// 防空转：确实扫描了文件，且仓库里存在被检查的写法。
	if parsed < 50 {
		t.Fatalf("扫描器只解析了 %d 个文件，疑似路径失效", parsed)
	}
	if onConflicts == 0 {
		t.Fatalf("未发现任何 clause.OnConflict 字面量，疑似扫描逻辑失效")
	}
	if upserts == 0 {
		t.Fatalf("未发现任何 dialect.UpsertAll 调用，疑似扫描逻辑失效")
	}
}

// TestOnConflictGuardIsNotVacuous 反向对照：坏写法必须被扫出，好写法必须放行。
func TestOnConflictGuardIsNotVacuous(t *testing.T) {
	badSrc := `package badconflict

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/library/dialect"
)

func bad(db *gorm.DB, v interface{}) {
	_ = db.Clauses(clause.OnConflict{UpdateAll: true}).Create(v)
	_ = db.Clauses(clause.OnConflict{
		DoUpdates: clause.Assignments(map[string]interface{}{"x": 1}),
	}).Create(v)
	dialect.UpsertAll(db, v)
}
`
	goodSrc := `package badconflict

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/library/dialect"
)

func good(db *gorm.DB, v interface{}) {
	_ = db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "id"}},
		UpdateAll: true,
	}).Create(v)
	_ = db.Clauses(clause.OnConflict{DoNothing: true}).Create(v)
	dialect.UpsertAll(db, v, "id")
	dialect.UpsertAll(db, v, "site_id", "key")
}
`
	dir := t.TempDir()
	write := func(name, src string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatalf("写入反向对照文件失败：%v", err)
		}
		return p
	}
	badPath := write("bad.go", badSrc)
	write("good.go", goodSrc)

	badViolations, _, _, _ := scanOnConflictViolationsFile(t, badPath)
	if len(badViolations) != 3 {
		t.Fatalf("反向对照不成立：坏写法应报 3 条，实际 %d 条：%v", len(badViolations), badViolations)
	}
	goodViolations, _, _, _ := scanOnConflictViolationsFile(t, filepath.Join(dir, "good.go"))
	if len(goodViolations) != 0 {
		t.Fatalf("正向对照失败：合规写法被误报：%v", goodViolations)
	}
}

func scanOnConflictViolations(t *testing.T, roots []string) ([]string, int, int, int) {
	t.Helper()
	var all []string
	parsed, onConflicts, upserts := 0, 0, 0
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == "node_modules" || name == "vendor" || strings.HasPrefix(name, ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			v, p, oc, up := scanOnConflictViolationsFile(t, path)
			all = append(all, v...)
			if p {
				parsed++
			}
			onConflicts += oc
			upserts += up
			return nil
		})
		if err != nil {
			t.Fatalf("遍历 %s 失败：%v", root, err)
		}
	}
	return all, parsed, onConflicts, upserts
}

func scanOnConflictViolationsFile(t *testing.T, path string) ([]string, bool, int, int) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return []string{path + ": " + err.Error()}, false, 0, 0
	}
	var violations []string
	onConflicts, upserts := 0, 0
	report := func(pos token.Pos, msg string) {
		p := fset.Position(pos)
		violations = append(violations, p.String()+": "+msg)
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CompositeLit:
			sel, ok := node.Type.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "clause" || sel.Sel.Name != "OnConflict" {
				return true
			}
			onConflicts++
			doNothing := false
			hasColumns := false
			for _, elt := range node.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					continue
				}
				key, ok := kv.Key.(*ast.Ident)
				if !ok {
					continue
				}
				switch key.Name {
				case "DoNothing":
					if ident, ok := kv.Value.(*ast.Ident); ok && ident.Name == "true" {
						doNothing = true
					}
				case "Columns":
					if lit, ok := kv.Value.(*ast.CompositeLit); ok && len(lit.Elts) > 0 {
						hasColumns = true
					}
				}
			}
			if !doNothing && !hasColumns {
				report(node.Pos(), "clause.OnConflict 必须设置 Columns 或 DoNothing: true")
			}
		case *ast.CallExpr:
			sel, ok := node.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "dialect" || sel.Sel.Name != "UpsertAll" {
				return true
			}
			upserts++
			// 参数：db、value、至少一个冲突列。
			if len(node.Args) < 3 {
				report(node.Pos(), "dialect.UpsertAll 必须显式传入冲突列")
			}
		}
		return true
	})
	return violations, true, onConflicts, upserts
}
