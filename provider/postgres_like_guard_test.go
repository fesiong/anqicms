package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// likeSQLPredicate 匹配带占位符的 LIKE 谓词（like ? / LIKE ? / not like ?）。
// 大小写不敏感：MySQL 下大小写不改变语义，但 PostgreSQL 必须统一改写成 ILIKE。
var likeSQLPredicate = regexp.MustCompile(`(?i)(^|[^a-z0-9_])(not\s+)?like\s+\?`)

// TestNoUnwrappedLikeSQL 是 P3/S5 的静态护栏：provider / controller / tags / model
// 的非测试代码中，含 "like ?" 的 SQL 字符串字面量必须作为 dialect.Like(...) 的
// 输入（或由 dialect.Like 处理后的变量拼接），否则 PostgreSQL 会退化成区分大小写。
func TestNoUnwrappedLikeSQL(t *testing.T) {
	roots := []string{".", filepath.Join("..", "controller"), filepath.Join("..", "tags"), filepath.Join("..", "model")}
	violations, parsed, wraps := scanLikeViolations(t, roots)
	for _, v := range violations {
		t.Errorf("SQL 含 LIKE 谓词但未经 dialect.Like 包裹（PostgreSQL 会区分大小写）：%s", v)
	}
	if parsed < 50 {
		t.Fatalf("扫描器只解析了 %d 个文件，疑似路径失效", parsed)
	}
	if wraps == 0 {
		t.Fatal("未发现任何 dialect.Like 调用，疑似旧写法已被恢复或扫描逻辑失效")
	}
}

// TestLikeGuardIsNotVacuous 反向对照：未包裹的 LIKE 必须被扫出，dialect.Like 包裹的放行。
func TestLikeGuardIsNotVacuous(t *testing.T) {
	badSrc := `package badlike

import "gorm.io/gorm"

func bad(db *gorm.DB) {
	_ = db.Where("` + "`title`" + ` like ?", "%x%").Find(nil)
	_ = db.Where("content LIKE ? OR note like ?", "%x%", "%x%").Find(nil)
}
`
	goodSrc := `package badlike

import (
	"gorm.io/gorm"
	"kandaoni.com/anqicms/library/dialect"
)

func good(db *gorm.DB) {
	_ = db.Where(dialect.Like(db, "` + "`title`" + ` like ?"), "%x%").Find(nil)
	_ = db.Where(dialect.Q(db, "` + "`id`" + ` = ?"), 1).Find(nil)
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

	badViolations, _, _ := scanLikeViolationsFile(t, badPath)
	if len(badViolations) != 2 {
		t.Fatalf("反向对照不成立：坏写法应报 2 条，实际 %d 条：%v", len(badViolations), badViolations)
	}
	goodViolations, _, _ := scanLikeViolationsFile(t, filepath.Join(dir, "good.go"))
	if len(goodViolations) != 0 {
		t.Fatalf("正向对照失败：dialect.Like 包裹的写法被误报：%v", goodViolations)
	}
}

func scanLikeViolations(t *testing.T, roots []string) ([]string, int, int) {
	t.Helper()
	var all []string
	parsed, wraps := 0, 0
	fset := token.NewFileSet()
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if path != root && (name == "testdata" || name == "node_modules" || name == "vendor" || strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			parsed++
			v, w := scanLikeFile(t, fset, path)
			all = append(all, v...)
			wraps += w
			return nil
		})
		if err != nil {
			t.Errorf("扫描 %s 失败：%v", root, err)
		}
	}
	return all, parsed, wraps
}

func scanLikeViolationsFile(t *testing.T, path string) ([]string, int, int) {
	t.Helper()
	v, w := scanLikeFile(t, token.NewFileSet(), path)
	return v, 1, w
}

func scanLikeFile(t *testing.T, fset *token.FileSet, path string) ([]string, int) {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("读取 %s 失败：%v", path, err)
		return nil, 0
	}
	file, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Errorf("解析 %s 失败：%v", path, err)
		return nil, 0
	}
	wrapped := map[*ast.BasicLit]bool{}
	wraps := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != "dialect" || (sel.Sel.Name != "Like" && sel.Sel.Name != "RewriteLikeKeyword") {
			return true
		}
		wraps++
		ast.Inspect(call, func(c ast.Node) bool {
			if lit, ok := c.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				wrapped[lit] = true
			}
			return true
		})
		return true
	})
	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING || wrapped[lit] {
			return true
		}
		val, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		if likeSQLPredicate.MatchString(val) {
			pos := fset.Position(lit.Pos())
			violations = append(violations, pos.String()+" "+val)
		}
		return true
	})
	return violations, wraps
}
