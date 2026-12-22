package provider

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// mysqlOnlySQLTokens 是规格 §4.10 的静态禁用清单（规则 ②）：
// 非测试代码里不得再直接出现这些 MySQL 专用 SQL 片段，必须走 library/dialect。
//
// 例外（规格允许）：library/dialect/ 内部实现，以及 provider/backup_mysql.go
// （MySQL 逻辑备份的 SHOW CREATE TABLE 等本身就只在 MySQL 分支执行）。
var mysqlOnlySQLTokens = []string{
	"information_schema.",
	"SHOW VARIABLES",
	"GROUP_CONCAT(",
	"IFNULL(",
	"DATE_FORMAT(",
	"FROM_UNIXTIME(",
}

// isDialectScanExcluded 判断相对仓库根的路径是否属于禁用清单的白名单。
//
// library/dialect/ 是方言实现本身；provider/backup_mysql.go 是规格明确的例外；
// cmd/schemadump/ 是 R1 零漂移校验工具（只导出 information_schema 做前后对比，
// 不参与运行时业务 SQL）。
func isDialectScanExcluded(rel string) bool {
	rel = filepath.ToSlash(rel)
	return strings.HasPrefix(rel, "library/dialect/") ||
		rel == "provider/backup_mysql.go" ||
		strings.HasPrefix(rel, "cmd/schemadump/")
}

// maySkipDir 跳过与 Go 源码无关或体量过大的目录。
func maySkipDir(name string) bool {
	switch name {
	case "vendor", "node_modules", ".git", "anqicms-admin", "docs", "data", "cache",
		"release", "tmp", "graphify-out", "system", ".workbuddy", "public", "template", "locales":
		return true
	}
	return false
}

// checkMySQLOnlyLiteralsInFile 解析一个 Go 源文件，检查所有字符串字面量
// （注释不是 BasicLit，因此注释里提到这些词不会误报）是否含禁用片段。
func checkMySQLOnlyLiteralsInFile(path string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		return nil, err
	}
	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			// 原始字符串等异常形态：直接查原文，宁可误报也不漏报。
			value = lit.Value
		}
		lower := strings.ToLower(value)
		for _, tok := range mysqlOnlySQLTokens {
			if strings.Contains(lower, strings.ToLower(tok)) {
				pos := fset.Position(lit.Pos())
				violations = append(violations, fmt.Sprintf("%s:%d: 字符串字面量包含 MySQL 专用 SQL %q（请改用 library/dialect）", path, pos.Line, tok))
			}
		}
		return true
	})
	return violations, nil
}

// TestNoMySQLOnlySQLOutsideDialect 是规则 ② 的主护栏。
func TestNoMySQLOnlySQLOutsideDialect(t *testing.T) {
	repoRoot := ".."
	var violations []string
	parsed := 0
	skipped := 0
	fset := token.NewFileSet()
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != repoRoot && maySkipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		rel, relErr := filepath.Rel(repoRoot, path)
		if relErr != nil {
			return relErr
		}
		if isDialectScanExcluded(rel) {
			skipped++
			return nil
		}
		src, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		file, parseErr := parser.ParseFile(fset, path, src, 0)
		if parseErr != nil {
			return parseErr
		}
		parsed++
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, unqErr := strconv.Unquote(lit.Value)
			if unqErr != nil {
				value = lit.Value
			}
			lower := strings.ToLower(value)
			for _, tok := range mysqlOnlySQLTokens {
				if strings.Contains(lower, strings.ToLower(tok)) {
					pos := fset.Position(lit.Pos())
					violations = append(violations, fmt.Sprintf("%s:%d: 字符串字面量包含 MySQL 专用 SQL %q（请改用 library/dialect）", rel, pos.Line, tok))
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("扫描源码失败：%v", err)
	}
	for _, v := range violations {
		t.Error(v)
	}
	// 防空转：必须真的扫到了足够多的生产文件，且白名单确实排除了 dialect 与 backup_mysql。
	if parsed < 100 {
		t.Fatalf("扫描器只解析了 %d 个非测试文件，疑似目录/跳过规则失效", parsed)
	}
	if skipped < 10 {
		t.Fatalf("白名单只跳过了 %d 个文件，疑似 library/dialect 未被正确排除", skipped)
	}
}

// TestMySQLOnlySQLGuardIsNotVacuous 反向对照：6 个禁用片段都必须被抓到；
// 注释里的同名词不误报；白名单路径判定正确。
func TestMySQLOnlySQLGuardIsNotVacuous(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("package badsql\n\nfunc bad() string {\n")
	for i, tok := range mysqlOnlySQLTokens {
		// 用 Go 字符串字面量拼接，确保测试源码自身不会触发别的静态检查。
		fmt.Fprintf(&b, "\t_ = \"q%d: SELECT %s x\"\n", i, tok)
	}
	b.WriteString("\treturn \"\"\n}\n")
	badPath := filepath.Join(dir, "bad.go")
	if err := os.WriteFile(badPath, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("写反向对照文件失败：%v", err)
	}
	got, err := checkMySQLOnlyLiteralsInFile(badPath, []byte(b.String()))
	if err != nil {
		t.Fatalf("解析反向对照文件失败：%v", err)
	}
	if len(got) != len(mysqlOnlySQLTokens) {
		t.Fatalf("反向对照不成立：期望抓到 %d 条，实际 %d 条：%v", len(mysqlOnlySQLTokens), len(got), got)
	}

	goodSrc := `package goodsql

// 注释里写 information_schema.STATISTICS / GROUP_CONCAT( / DATE_FORMAT( 不算违规。
func good() string {
	return "SELECT COALESCE(a, 0) FROM t WHERE name ILIKE ?"
}
`
	goodPath := filepath.Join(dir, "good.go")
	if err := os.WriteFile(goodPath, []byte(goodSrc), 0o644); err != nil {
		t.Fatalf("写正向对照文件失败：%v", err)
	}
	if got, err := checkMySQLOnlyLiteralsInFile(goodPath, []byte(goodSrc)); err != nil || len(got) != 0 {
		t.Fatalf("正向对照失败：注释/合规写法被误报（err=%v, got=%v）", err, got)
	}

	if !isDialectScanExcluded("library/dialect/mysql.go") || !isDialectScanExcluded("provider/backup_mysql.go") {
		t.Fatal("白名单路径判定失效")
	}
	if isDialectScanExcluded("provider/dao.go") || isDialectScanExcluded("model/module.go") {
		t.Fatal("白名单范围过宽：普通业务文件不应被排除")
	}
}

// checkInitDBBranchesInSource 校验 InitDB 函数体内同时存在 initMySQLDB 与
// initPostgresDB 两个分支调用（规则 ③：双引擎分流不得被误删）。
func checkInitDBBranchesInSource(src string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "dao.go", src, 0)
	if err != nil {
		return fmt.Errorf("解析源码失败：%w", err)
	}
	var fn *ast.FuncDecl
	for _, decl := range file.Decls {
		if f, ok := decl.(*ast.FuncDecl); ok && f.Name.Name == "InitDB" {
			fn = f
			break
		}
	}
	if fn == nil || fn.Body == nil {
		return errors.New("未找到 InitDB 函数")
	}
	var hasMySQL, hasPostgres bool
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := call.Fun.(*ast.Ident)
		if !ok {
			return true
		}
		switch ident.Name {
		case "initMySQLDB":
			hasMySQL = true
		case "initPostgresDB":
			hasPostgres = true
		}
		return true
	})
	if !hasMySQL || !hasPostgres {
		return fmt.Errorf("InitDB 缺少分支：mysql=%v postgres=%v（必须同时保留两个引擎的初始化入口）", hasMySQL, hasPostgres)
	}
	return nil
}

// TestInitDBHasBothEngineBranches 是规则 ③ 的主护栏。
func TestInitDBHasBothEngineBranches(t *testing.T) {
	src, err := os.ReadFile("dao.go")
	if err != nil {
		t.Fatalf("读取 provider/dao.go 失败：%v", err)
	}
	if err := checkInitDBBranchesInSource(string(src)); err != nil {
		t.Fatal(err)
	}
}

// TestInitDBBranchGuardIsNotVacuous 反向对照：删掉任一分支必须报错。
func TestInitDBBranchGuardIsNotVacuous(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			name: "只留 MySQL 分支",
			src:  "package p\nfunc InitDB() { return initMySQLDB() }\n",
			want: "postgres=false",
		},
		{
			name: "只留 PostgreSQL 分支",
			src:  "package p\nfunc InitDB() { return initPostgresDB() }\n",
			want: "mysql=false",
		},
		{
			name: "函数被改名",
			src:  "package p\nfunc initDB() { _ = initMySQLDB; _ = initPostgresDB }\n",
			want: "未找到 InitDB",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkInitDBBranchesInSource(tc.src)
			if err == nil {
				t.Fatal("反向对照不成立：坏源码通过了校验")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("报错信息未指出缺失项：%v（期望包含 %q）", err, tc.want)
			}
		})
	}
}
