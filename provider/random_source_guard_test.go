package provider

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// 随机源护栏：全仓禁止「每次调用新建/重设随机源」。
//
// 背景：20 处 `rand.New(rand.NewSource(time.Now().UnixNano()))`。本机实测
// time.Now().UnixNano() 分辨率只有 1µs，紧循环 2,000,000 次只有 217,923 个
// 不同种子；每调用新建 RNG 取 Int63n(1e6) 撞值率 4.6%。而包级 rand.Intn 在
// Go 1.24+ 默认走 runtime fastrand，无锁无分配（实测 1.85ns vs 2445ns/5376B）。
//
// 所以统一用包级函数，而不是自建单例 + Mutex（实测 70ns，慢 38 倍）。
var randomSourceBannedFuncs = map[string]bool{
	"New":       true, // rand.New(rand.NewSource(...))
	"NewSource": true, // 间接构造
	"Seed":      true, // Go 1.24+ 是 no-op，且会牵动全局源
}

// math/rand 与 math/rand/v2 的默认包名都是 rand。
var randomSourcePkgNames = map[string]string{
	"math/rand":    "rand",
	"math/rand/v2": "rand",
}

// randomSourceViolations 返回源码里所有「新建/重设随机源」的调用点。
// 用 AST 而不是字符串匹配：注释里写「不用 math/rand」不能被误判。
func randomSourceViolations(fileName string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, fileName, src, 0)
	if err != nil {
		return nil, err
	}

	imports := make(map[string]string, len(f.Imports))
	for _, spec := range f.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := randomSourcePkgNames[path]
		if name == "" {
			name = filepath.Base(path)
		}
		if spec.Name != nil {
			name = spec.Name.Name
		}
		imports[name] = path
	}

	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		path := imports[id.Name]
		if path != "math/rand" && path != "math/rand/v2" {
			return true
		}
		if !randomSourceBannedFuncs[sel.Sel.Name] {
			return true
		}
		out = append(out, fmt.Sprintf("%s:%d %s.%s", fileName, fset.Position(call.Pos()).Line, id.Name, sel.Sel.Name))
		return true
	})

	return out, nil
}

var randomSourceSkipDirs = map[string]bool{
	".git":          true,
	"vendor":        true,
	"node_modules":  true,
	"anqicms-admin": true, // 前端语料，不含 Go
	"graphify-out":  true,
	"release":       true,
	"dist":          true,
}

func scanRepoRandomSources(t *testing.T, root string) (violations, files []string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if randomSourceSkipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		vs, err := randomSourceViolations(rel, src)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		files = append(files, rel)
		violations = append(violations, vs...)
		return nil
	})
	if err != nil {
		t.Fatalf("扫描随机源失败：%v", err)
	}
	return violations, files
}

func TestNoPerCallRandomSourceInRepo(t *testing.T) {
	violations, files := scanRepoRandomSources(t, "..")
	if len(files) < 100 {
		t.Fatalf("只扫描到 %d 个 Go 文件，范围可疑（护栏可能空转）", len(files))
	}
	if len(violations) > 0 {
		t.Fatalf("禁止每次调用新建/重设随机源，改用包级 rand.Intn/Int63n：\n%s", strings.Join(violations, "\n"))
	}
}

// 反向对照：扫描器必须抓得住坏样本，否则上面那条「全绿」毫无意义。
func TestRandomSourceScannerCatchesBadSources(t *testing.T) {
	bad := []struct {
		name string
		src  string
	}{
		{"v1 每次新建", "package x\nimport \"math/rand\"\nfunc f() { _ = rand.New(rand.NewSource(1)) }"},
		{"v1 Seed", "package x\nimport \"math/rand\"\nfunc f() { rand.Seed(1) }"},
		{"别名导入", "package x\nimport mrand \"math/rand\"\nfunc f() { _ = mrand.New(mrand.NewSource(1)) }"},
		{"v2 新建", "package x\nimport \"math/rand/v2\"\nfunc f() { _ = rand.New(nil) }"},
	}
	for _, c := range bad {
		vs, err := randomSourceViolations("snippet.go", []byte(c.src))
		if err != nil {
			t.Fatalf("%s: 解析失败：%v", c.name, err)
		}
		if len(vs) == 0 {
			t.Fatalf("反向对照失败：漏报 %s", c.name)
		}
	}

	good := []struct {
		name string
		src  string
	}{
		{"v1 包级函数", "package x\nimport \"math/rand\"\nfunc f() { _ = rand.Intn(3) }"},
		{"v2 包级函数", "package x\nimport \"math/rand/v2\"\nfunc f() { _ = rand.IntN(3) }"},
		{"注释提到 New", "package x\nimport \"math/rand\"\n// 不要写 rand.New(rand.NewSource(1))\nfunc f() { _ = rand.Intn(3) }"},
	}
	for _, c := range good {
		vs, err := randomSourceViolations("snippet.go", []byte(c.src))
		if err != nil {
			t.Fatalf("%s: 解析失败：%v", c.name, err)
		}
		if len(vs) != 0 {
			t.Fatalf("反向对照失败：误报 %s → %v", c.name, vs)
		}
	}
}

// 防止 WalkDir 因跳过目录写错而根本没扫到关键文件。
func TestRandomSourceScanCoversKnownFiles(t *testing.T) {
	_, files := scanRepoRandomSources(t, "..")
	want := map[string]bool{
		"provider/archive.go":   false,
		"provider/collector.go": false,
		"library/verifyCode.go": false,
		"config/config.go":      false,
	}
	for _, f := range files {
		if _, ok := want[f]; ok {
			want[f] = true
		}
	}
	for f, found := range want {
		if !found {
			t.Errorf("扫描范围里缺少 %s（跳过规则可能误伤）", f)
		}
	}
}
