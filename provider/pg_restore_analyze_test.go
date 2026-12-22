package provider

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

var (
	errNoRestoreSQLFunc     = errors.New("RestoreSQL function not found")
	errNoRestoreStream      = errors.New("restoreSQLStream call not found")
	errNoAnalyzeAfterStream = errors.New("ANALYZE must be executed after restoreSQLStream succeeds")
)

// pgRestoreAnalyzesAfterStream asserts that postgresBackupDumper.RestoreSQL
// refreshes planner statistics *after* the SQL stream has fully succeeded.
// The P5 perf baseline showed a freshly restored PG site otherwise estimates
// 148 rows for a 5000-row table and picks a Sort instead of an index scan.
func pgRestoreAnalyzesAfterStream(src string) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "backup_postgres.go", src, 0)
	if err != nil {
		return err
	}
	var fn *ast.FuncDecl
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.FuncDecl); ok && d.Name.Name == "RestoreSQL" && d.Recv != nil {
			fn = d
			break
		}
	}
	if fn == nil || fn.Body == nil {
		return errNoRestoreSQLFunc
	}
	var streamPos, analyzePos token.Pos
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if sel.Sel.Name == "restoreSQLStream" && streamPos == 0 {
			streamPos = call.Pos()
		}
		if sel.Sel.Name == "Exec" && len(call.Args) > 0 {
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if strings.Contains(strings.ToUpper(lit.Value), "ANALYZE") {
					analyzePos = call.Pos()
				}
			}
		}
		return true
	})
	if streamPos == 0 {
		return errNoRestoreStream
	}
	if analyzePos == 0 || analyzePos < streamPos {
		return errNoAnalyzeAfterStream
	}
	return nil
}

func TestPGRestoreRefreshesStatistics(t *testing.T) {
	raw, err := os.ReadFile("backup_postgres.go")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	if err := pgRestoreAnalyzesAfterStream(src); err != nil {
		t.Fatal(err)
	}
	// Reverse control 1: removing the statistics refresh must turn the guard red.
	noAnalyze := strings.Replace(src, `bs.w.DB.Exec("ANALYZE")`, `bs.w.DB.Exec("SELECT 1")`, 1)
	if noAnalyze == src || pgRestoreAnalyzesAfterStream(noAnalyze) == nil {
		t.Fatal("reverse control failed: removing ANALYZE must be detected")
	}
	// Reverse control 2: ANALYZE before the stream (i.e. on a half-restored
	// database) is not a fix and must also be rejected.
	before := strings.Replace(src,
		"err := bs.restoreSQLStream(",
		"if err := bs.w.DB.Exec(\"ANALYZE\").Error; err != nil { return err }\n\terr := bs.restoreSQLStream(", 1)
	before = strings.Replace(before,
		`if err := bs.w.DB.Exec("ANALYZE").Error; err != nil {
		return fmt.Errorf("refresh PostgreSQL statistics after restore failed: %w", err)
	}`, "", 1)
	if before == src || pgRestoreAnalyzesAfterStream(before) == nil {
		t.Fatal("reverse control failed: ANALYZE before restoreSQLStream must be rejected")
	}
}
