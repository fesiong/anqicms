package provider

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"testing"
)

// checkInitDBDualBranch asserts that the InitDB function body contains both
// branches required by docs/postgresql-dual-engine-plan.md §3.2.
func checkInitDBDualBranch(src []byte) error {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "dao.go", src, 0)
	if err != nil {
		return err
	}
	var initDB *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Recv == nil && fn.Name.Name == "InitDB" {
			initDB = fn
			break
		}
	}
	if initDB == nil || initDB.Body == nil {
		return fmt.Errorf("InitDB function with a body not found")
	}

	hasPostgres, hasMySQL := false, false
	ast.Inspect(initDB.Body, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.SelectorExpr:
			pkg, ok := v.X.(*ast.Ident)
			if ok && pkg.Name == "config" && v.Sel.Name == "DriverPostgres" {
				hasPostgres = true
			}
		case *ast.CallExpr:
			fn, ok := v.Fun.(*ast.Ident)
			if ok && fn.Name == "initMySQLDB" {
				hasMySQL = true
			}
		}
		return true
	})
	if !hasPostgres || !hasMySQL {
		return fmt.Errorf("InitDB must dispatch on config.DriverPostgres and call initMySQLDB (postgres=%v, mysql=%v)", hasPostgres, hasMySQL)
	}
	return nil
}

func TestInitDBDualBranchGuard(t *testing.T) {
	src, err := os.ReadFile("dao.go")
	if err != nil {
		src, err = os.ReadFile("../provider/dao.go")
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := checkInitDBDualBranch(src); err != nil {
		t.Fatalf("provider/dao.go lost a dual-engine branch: %v", err)
	}
}

func TestInitDBDualBranchGuardNegative(t *testing.T) {
	// In-memory source only: dao.go itself is never modified by this test.
	singleBranch := []byte(`package provider

import "kandaoni.com/anqicms/config"

func InitDB(cfg *config.MysqlConfig) (*gorm.DB, error) {
	return initMySQLDB(cfg)
}
`)
	if err := checkInitDBDualBranch(singleBranch); err == nil {
		t.Fatal("checker accepted a single-branch InitDB; the guard cannot go red")
	}
}
