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

// backtickSQLIdent 匹配 MySQL 风格的反引号标识符（`id`、`status` ...）。
var backtickSQLIdent = regexp.MustCompile("`[A-Za-z_][A-Za-z0-9_]*`")

// backtickSQLArg0 是「第一个参数是 SQL 条件/表达式」的 GORM 方法。
var backtickSQLArg0 = map[string]bool{
	"Where": true, "Or": true, "Not": true, "Table": true,
	"Having": true, "Raw": true, "Exec": true, "Pluck": true,
	"UpdateColumn": true, "Distinct": true, "Locking": true, "Expr": true,
}

// backtickSQLAllArgs 是「每一个参数都是 SQL 片段」的 GORM 方法。
var backtickSQLAllArgs = map[string]bool{
	"Select": true, "Group": true, "Order": true, "Joins": true,
	"InnerJoins": true, "LeftJoins": true, "RightJoins": true,
}

// backtickSQLCondLater 是「条件通常从第 2 个参数开始」的 GORM 方法。
var backtickSQLCondLater = map[string]bool{
	"Find": true, "First": true, "Last": true, "Take": true,
	"Count": true, "Scan": true, "Delete": true,
}

// TestNoUnwrappedBacktickSQL 是 P3 反引号清理的静态护栏（规格 S1）。
//
// 规则：provider / controller / tags / model 的非测试代码里，GORM 调用参数中的
// 字符串字面量如果含 MySQL 反引号标识符（`xxx`），必须包在 dialect.Q /
// dialect.RewriteBackticks 里（或已经改用结构化 API / QuoteIdent）。否则该 SQL
// 在 PostgreSQL 上会直接报语法错误（42601）。dialect.Q 在 MySQL 下原样返回，
// 因此既消除 PG 语法错误，又保持 MySQL SQL 逐字不变（R1）。
func TestNoUnwrappedBacktickSQL(t *testing.T) {
	roots := []string{".", filepath.Join("..", "controller"), filepath.Join("..", "tags"), filepath.Join("..", "model")}
	violations, parsed, wrapped := scanBacktickViolations(t, roots)
	for _, v := range violations {
		t.Errorf("GORM SQL 参数含未包裹的反引号标识符（请用 dialect.Q / QuoteIdent）：%s", v)
	}
	// 防空转：扫描器必须真的解析了文件，且仓库里确实存在 dialect.Q 包裹。
	if parsed < 50 {
		t.Fatalf("扫描器只解析了 %d 个文件，疑似路径失效", parsed)
	}
	if wrapped == 0 {
		t.Fatalf("未发现任何 dialect.Q/RewriteBackticks 调用，疑似旧写法已被恢复或扫描逻辑失效")
	}
}

// TestBacktickGuardIsNotVacuous 反向对照：坏写法必须被扫出，好写法必须放行。
func TestBacktickGuardIsNotVacuous(t *testing.T) {
	badSrc := `package badchart

import "gorm.io/gorm"

func bad(db *gorm.DB) {
	_ = db.Where("` + "`id`" + ` = ?", 1).Find(nil)
	_ = db.Select("id", "GROUP_CONCAT(` + "`flag`" + `) as flags").Find(nil)
	_ = gorm.Expr("` + "`views`" + ` + 1")
}
`
	goodSrc := `package badchart

import (
	"gorm.io/gorm"
	"kandaoni.com/anqicms/library/dialect"
)

func good(db *gorm.DB) {
	_ = db.Where(dialect.Q(db, "` + "`id`" + ` = ?"), 1).Find(nil)
	d := dialect.Of(db)
	_ = db.Select("id", d.GroupConcat(d.QuoteIdent("flag"), ",")+" as flags").Find(nil)
	_ = gorm.Expr("views + 1")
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

	// 逐文件检查，避免两个文件结果相加掩盖问题。
	badViolations, _, _ := scanBacktickViolationsFile(t, badPath)
	if len(badViolations) != 3 {
		t.Fatalf("反向对照不成立：坏写法应报 3 条，实际 %d 条：%v", len(badViolations), badViolations)
	}
	goodViolations, _, _ := scanBacktickViolationsFile(t, filepath.Join(dir, "good.go"))
	if len(goodViolations) != 0 {
		t.Fatalf("正向对照失败：dialect.Q 包裹的写法被误报：%v", goodViolations)
	}
}

func scanBacktickViolations(t *testing.T, roots []string) ([]string, int, int) {
	t.Helper()
	var all []string
	parsed := 0
	wrapped := 0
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
			v, w := scanBacktickFile(t, fset, path)
			all = append(all, v...)
			wrapped += w
			return nil
		})
		if err != nil {
			t.Errorf("扫描 %s 失败：%v", root, err)
		}
	}
	return all, parsed, wrapped
}

func scanBacktickViolationsFile(t *testing.T, path string) ([]string, int, int) {
	t.Helper()
	parsed := 1
	v, w := scanBacktickFile(t, token.NewFileSet(), path)
	return v, parsed, w
}

// scanBacktickFile 解析单个文件并返回违规位置与 dialect.Q 调用次数。
func scanBacktickFile(t *testing.T, fset *token.FileSet, path string) ([]string, int) {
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
	// 标记被 dialect.Q / dialect.RewriteBackticks 包裹的字符串字面量。
	wrapped := map[*ast.BasicLit]bool{}
	wrappedCalls := 0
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
		if !ok || id.Name != "dialect" || (sel.Sel.Name != "Q" && sel.Sel.Name != "RewriteBackticks" && sel.Sel.Name != "Like") {
			return true
		}
		wrappedCalls++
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
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		method := sel.Sel.Name
		isGormExpr := false
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "gorm" && method == "Expr" {
			isGormExpr = true
		} else if !backtickSQLArg0[method] && !backtickSQLAllArgs[method] && !backtickSQLCondLater[method] {
			return true
		}
		checkArg := func(arg ast.Expr) {
			if arg == nil {
				return
			}
			ast.Inspect(arg, func(c ast.Node) bool {
				lit, ok := c.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING || wrapped[lit] {
					return true
				}
				value, uerr := strconv.Unquote(lit.Value)
				if uerr != nil {
					return true
				}
				if backtickSQLIdent.MatchString(value) {
					violations = append(violations, path+":"+strconv.Itoa(fset.Position(lit.Pos()).Line))
				}
				return true
			})
		}
		switch {
		case isGormExpr:
			// gorm.Expr 的参数全部是 SQL 表达式。
			for _, a := range call.Args {
				checkArg(a)
			}
		case backtickSQLAllArgs[method]:
			for _, a := range call.Args {
				checkArg(a)
			}
		case backtickSQLCondLater[method]:
			// Find/First/... 的条件通常在 dest 之后；若首参就是字符串则检查首参。
			if len(call.Args) > 0 {
				if v, ok := rawStringValue(call.Args[0]); ok && strings.Contains(v, "`") {
					checkArg(call.Args[0])
				} else if len(call.Args) > 1 {
					checkArg(call.Args[1])
				}
			}
		default:
			if len(call.Args) > 0 {
				checkArg(call.Args[0])
			}
		}
		return true
	})
	return violations, wrappedCalls
}

func rawStringValue(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	if err != nil {
		return lit.Value, true
	}
	return v, true
}
