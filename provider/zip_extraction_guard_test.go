package provider

// Zip Slip 仓库级护栏。
//
// 规则：凡是「遍历 zip 条目、把条目名拼进磁盘路径并落盘」的代码，
// 都必须先做越界校验 —— library.SafeArchivePath、joinArchivePath、
// 或 strings.HasPrefix(filepath.Clean(...), root+分隔符) 三者之一。
// 否则条目名里的 "../" 会把文件写到目标目录之外，即任意文件写。
//
// 这条护栏防的是「以后有人在别处解压 zip 时又漏掉校验」，
// 不重复 provider/transfer_zipslip_test.go 的行为级用例（那条走真实链路）。
//
// 2026-12-27 起因：站点迁移静态导入的 Zip Slip 报告
// （provider/transfer.go transferStatics）——同一个仓库里当时还有两处
// 同样没校验的解压点：版本升级（controller/manageController/common.go
// VersionUpgrade）和设计包上传（provider/design.go UploadDesignFile）。

import (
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

// archiveGuardAllowlist 是「算作越界校验」的调用名。
//
//	SafeArchivePath —— library.SafeArchivePath：统一的、拒绝越界条目的判定。
//	joinArchivePath —— provider 内部的设计包导入判定（语义不同：把 ../ 收敛到包内）。
var archiveGuardAllowlist = map[string]bool{
	"SafeArchivePath": true,
	"joinArchivePath": true,
}

// archiveDiskWriteCalls 是「往磁盘上写」的 os 包函数。
var archiveDiskWriteCalls = map[string]bool{
	"Create":      true,
	"OpenFile":    true,
	"WriteFile":   true,
	"Mkdir":       true,
	"MkdirAll":    true,
	"Rename":      true,
	"Remove":      true,
	"RemoveAll":   true,
	"Chmod":       true,
	"Symlink":     true,
	"Link":        true,
	"Truncate":    true,
	"WriteString": true,
}

// archiveCalleeName 取调用名：a.b.C(...) 与 C(...) 都能取到。
func archiveCalleeName(call *ast.CallExpr) string {
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		return fn.Name
	case *ast.SelectorExpr:
		if fn.Sel != nil {
			return fn.Sel.Name
		}
	}
	return ""
}

// archiveHasCleanCall 判断表达式里有没有 filepath.Clean(...)。
func archiveHasCleanCall(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil {
		return false
	}
	if sel.Sel.Name != "Clean" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "filepath"
}

// archiveIsEntrySelector 判断表达式是不是「range 变量.条目名」。
func archiveIsEntrySelector(e ast.Expr, varNames map[string]bool) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil || sel.Sel.Name != "Name" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && varNames[id.Name]
}

// archiveJoinUsesEntry 判断一个调用是不是「把条目名拼进磁盘路径」。
func archiveJoinUsesEntry(call *ast.CallExpr, varNames map[string]bool) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel == nil || sel.Sel.Name != "Join" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok || id.Name != "filepath" {
		return false
	}
	for _, arg := range call.Args {
		if archiveIsEntrySelector(arg, varNames) {
			return true
		}
	}
	return false
}

// archiveConcatUsesEntry 判断一个字符串拼接是不是把条目名拼进了路径。
// 只有拼接里出现含路径分隔符的字符串字面量（"/" 或 "\"）才算 ——
// 否则日志文案里的 "Collecting: " + f.Name 会被误判成路径拼接。
func archiveConcatUsesEntry(e ast.Expr, varNames map[string]bool) bool {
	bin, ok := e.(*ast.BinaryExpr)
	if !ok || bin.Op != token.ADD {
		return false
	}
	if !archiveIsEntrySelector(bin.X, varNames) && !archiveIsEntrySelector(bin.Y, varNames) {
		return false
	}
	return archiveConcatHasPathLiteral(bin)
}

// archiveConcatHasPathLiteral 判断拼接表达式里有没有含路径分隔符的字面量。
func archiveConcatHasPathLiteral(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			value = lit.Value
		}
		if strings.ContainsAny(value, "/\\") {
			found = true
		}
		return true
	})
	return found
}

// archiveHasContainmentGuard 判断一段代码里有没有越界校验。
func archiveHasContainmentGuard(body *ast.BlockStmt) bool {
	guarded := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if archiveGuardAllowlist[archiveCalleeName(call)] {
			guarded = true
			return true
		}
		// strings.HasPrefix(filepath.Clean(x), root+sep) 才是包含性校验。
		// 光有 strings.HasPrefix(f.Name, "template/") 这种「过滤」不算数。
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel == nil || sel.Sel.Name != "HasPrefix" {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); !ok || id.Name != "strings" {
			return true
		}
		for _, arg := range call.Args {
			if archiveHasCleanCall(arg) {
				guarded = true
			}
		}
		return true
	})
	return guarded
}

// archiveWritesToDisk 判断一段代码里有没有往磁盘写。
func archiveWritesToDisk(body *ast.BlockStmt) bool {
	writes := false
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel == nil {
			return true
		}
		if !archiveDiskWriteCalls[sel.Sel.Name] {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "os" {
			writes = true
		}
		return true
	})
	return writes
}

// archiveExtractionViolations 返回一个文件里所有
// 「未做越界校验就把 zip 条目名落盘」的违例，
// 以及该文件里 zip 条目遍历循环的位置（用于防空转）。
func archiveExtractionViolations(path string, src []byte) (violations []string, zipRanges []string, err error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		return nil, nil, err
	}
	for _, decl := range file.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		// 函数级兜底：校验写在循环外也算数（校验可能在循环前算好）。
		funcGuarded := archiveHasContainmentGuard(fd.Body)
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			rs, ok := n.(*ast.RangeStmt)
			if !ok {
				return true
			}
			// 只看遍历 zip 条目的 range：x.File
			sel, ok := rs.X.(*ast.SelectorExpr)
			if !ok || sel.Sel == nil || sel.Sel.Name != "File" {
				return true
			}
			varNames := map[string]bool{}
			if rs.Value != nil {
				if id, ok := rs.Value.(*ast.Ident); ok {
					varNames[id.Name] = true
				}
			}
			if len(varNames) == 0 {
				return true
			}
			zipRanges = append(zipRanges, fmt.Sprintf("%s:%d", path, fset.Position(rs.Pos()).Line))
			if archiveHasContainmentGuard(rs.Body) || funcGuarded {
				return true
			}
			// 违例条件：条目名被拼进路径（规则 A），或者循环里直接落盘（规则 B）。
			buildsPath := false
			detail := ""
			ast.Inspect(rs.Body, func(m ast.Node) bool {
				switch c := m.(type) {
				case *ast.CallExpr:
					if archiveJoinUsesEntry(c, varNames) {
						buildsPath = true
						detail = "filepath.Join 拼入了 zip 条目名"
					}
				case *ast.BinaryExpr:
					if archiveConcatUsesEntry(c, varNames) {
						buildsPath = true
						detail = "字符串拼接把 zip 条目名拼进了路径"
					}
				}
				return true
			})
			if !buildsPath && !archiveWritesToDisk(rs.Body) {
				return true
			}
			if !buildsPath {
				detail = "循环里直接把 zip 条目落盘"
			}
			pos := fset.Position(rs.Pos())
			violations = append(violations, fmt.Sprintf(
				"%s:%d: zip 条目名落盘且没有越界校验（%s）——请改用 library.SafeArchivePath",
				path, pos.Line, detail))
			return true
		})
	}
	return violations, zipRanges, nil
}

// TestArchiveExtractionGuarded 主护栏：全仓库扫描，解压循环不得漏掉越界校验。
func TestArchiveExtractionGuarded(t *testing.T) {
	repoRoot := ".."
	var violations []string
	var zipRanges []string
	parsed := 0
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
		// 统一成 "/" 分隔：Windows 上 filepath.Rel 返回 "provider\xxx.go"，
		// 下面 known 清单里的路径是用 "/" 写的，不归一会全部匹配不上。
		rel = filepath.ToSlash(rel)
		src, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		v, ranges, parseErr := archiveExtractionViolations(rel, src)
		if parseErr != nil {
			return parseErr
		}
		parsed++
		violations = append(violations, v...)
		zipRanges = append(zipRanges, ranges...)
		return nil
	})
	if err != nil {
		t.Fatalf("扫描源码失败：%v", err)
	}
	for _, v := range violations {
		t.Error(v)
	}
	// 防空转一：必须真的扫到了足够多的生产文件。
	if parsed < 100 {
		t.Fatalf("扫描器只解析了 %d 个非测试文件，疑似目录/跳过规则失效", parsed)
	}
	// 防空转二：已知的解压点必须都在扫描范围内 —— 规则本身是活的，
	// 而不是「因为一个都没扫到所以没有违例」。
	known := []string{
		"provider/transfer.go",
		"provider/design.go",
		"provider/backup.go",
		"provider/aiSkillHub.go",
		"controller/manageController/common.go",
	}
	for _, k := range known {
		found := false
		for _, r := range zipRanges {
			if strings.HasPrefix(r, k+":") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("扫描器没有扫到已知解压点 %s —— 规则形同虚设（扫到的：%v）", k, zipRanges)
		}
	}
}

// TestArchiveExtractionGuardIsNotVacuous 反向对照：
// 没校验的解压循环必须被抓到；有校验的必须放行；
// 「过滤式」的 HasPrefix（前缀过滤，不是包含性校验）不能被当成护栏；
// 日志文案里的 f.Name 拼接不是路径拼接，不该误报。
func TestArchiveExtractionGuardIsNotVacuous(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantHit bool
	}{
		{
			name: "没有校验的 filepath.Join",
			src: `package p
func bad(zr *zip.Reader) {
	for _, f := range zr.File {
		p := filepath.Join("/app/public", f.Name)
		_ = os.Create(p)
	}
}
`,
			wantHit: true,
		},
		{
			name: "没有校验的字符串拼接",
			src: `package p
func bad(zr *zip.Reader) {
	for _, f := range zr.File {
		p := "/app/public/" + f.Name
		_ = os.Create(p)
	}
}
`,
			wantHit: true,
		},
		{
			name: "没有校验但循环里落盘",
			src: `package p
func bad(zr *zip.Reader) {
	for _, f := range zr.File {
		_ = os.MkdirAll("/app/public/"+f.Name, 0755)
	}
}
`,
			wantHit: true,
		},
		{
			name: "有 SafeArchivePath 校验",
			src: `package p
func good(zr *zip.Reader) {
	for _, f := range zr.File {
		p, ok := library.SafeArchivePath("/app/public", f.Name)
		if !ok {
			continue
		}
		_ = os.Create(p)
	}
}
`,
			wantHit: false,
		},
		{
			name: "有 joinArchivePath 校验",
			src: `package p
func good(zr *zip.Reader) {
	for _, f := range zr.File {
		p, ok := joinArchivePath("/app/public", f.Name)
		if !ok {
			continue
		}
		_ = os.Create(p)
	}
}
`,
			wantHit: false,
		},
		{
			name: "有包含性校验 HasPrefix(filepath.Clean(...))",
			src: `package p
func good(zr *zip.Reader) {
	for _, f := range zr.File {
		p := filepath.Join("/app/public", f.Name)
		if !strings.HasPrefix(filepath.Clean(p), "/app/public"+string(os.PathSeparator)) {
			continue
		}
		_ = os.Create(p)
	}
}
`,
			wantHit: false,
		},
		{
			name: "只有前缀过滤（不是包含性校验）仍然算违例",
			src: `package p
func bad(zr *zip.Reader) {
	for _, f := range zr.File {
		if !strings.HasPrefix(f.Name, "static/") {
			continue
		}
		p := filepath.Join("/app/public", f.Name)
		_ = os.Create(p)
	}
}
`,
			wantHit: true,
		},
		{
			name: "日志文案里的 f.Name 拼接不是路径拼接，不该误报",
			src: `package p
func fine(zr *zip.Reader) {
	for _, f := range zr.File {
		slog.Info("Collecting: " + f.Name)
		qia.Message = f.Name + " -> error:" + err.Error()
	}
}
`,
			wantHit: false,
		},
		{
			name: "不落盘的 range 不算违例",
			src: `package p
func fine(zr *zip.Reader) {
	for _, f := range zr.File {
		_ = f.Name
	}
}
`,
			wantHit: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := archiveExtractionViolations("case.go", []byte(tc.src))
			if err != nil {
				t.Fatalf("解析反向对照源码失败：%v", err)
			}
			hit := len(got) > 0
			if hit != tc.wantHit {
				t.Fatalf("反向对照不成立：期望命中=%v，实际=%v（%v）", tc.wantHit, hit, got)
			}
		})
	}
}
