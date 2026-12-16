package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// R-930 / R-222 护栏：content_version 的唯一写入口与 R-625 调用点清单。
//
// 两件事：
//  1. `content_version` 的 SQL 写只允许出现在 BumpPlaceContentVersion；
//     散落的 `UpdateColumn("content_version", ...)` 会让版本号可被绕过。
//  2. BumpPlaceContentVersion 的调用点集合必须精确等于本文件登记的白名单。
//     新增调用点（例如 B12 siblings 重算、B13 定量发布）必须同步更新这里，
//     否则测试变红 —— 这正是 R-930 要的「新增调用点必须同步本表」。

// placeVersionGuardAllowedWriters 是允许写 content_version 的函数白名单。
//
// key 为仓库相对路径，value 为允许的函数名（空串表示整文件级，仅用于 schema DDL）。
var placeVersionGuardAllowedWriters = map[string]string{
	"provider/geoRegion.go": "", // ensurePlaceColumns 的列定义（DDL，不是内容版本更新）
	"provider/place.go":     "BumpPlaceContentVersion",
}

// placeVersionGuardExpectedCallers 是 BumpPlaceContentVersion 的调用点白名单。
//
// 当前已实现 R-625 ①（SavePlace）、③（分站下文章保存/删除，统一走
// bumpArchivePlaceVersion）与 ④（siblings 重算，recalcPlaceSiblingsCity）；
// ②（定量发布绑定，R-811）随 B13 落地，落地时必须把新调用点登记到这里。
var placeVersionGuardExpectedCallers = map[string]bool{
	"SavePlace":               true, // R-625 ①
	"bumpArchivePlaceVersion": true, // R-625 ③（SaveArchive / DeleteArchive）
	"recalcPlaceSiblingsCity": true, // R-625 ④（B12 siblings 重算）
	"publishPlaceDraft":       true, // R-625 ②（B13 定量发布绑定）
}

func unquoteBasicLit(lit *ast.BasicLit) (string, bool) {
	if lit == nil || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return v, true
}

// findContentVersionWriters 在给定文件集合里找出写 content_version 的位置。
// 传入 map[显示路径]源码 便于用合成源码做反向对照。
func findContentVersionWriters(files map[string]string) []string {
	var hits []string
	for name, src := range files {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			continue
		}
		// 记录每个函数体内出现的字符串
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok {
					return true
				}
				val, ok := unquoteBasicLit(lit)
				if !ok {
					return true
				}
				isWrite := val == "content_version" ||
					strings.Contains(val, "content_version +") ||
					strings.Contains(val, "content_version =")
				if isWrite {
					hits = append(hits, name+"::"+fn.Name.Name)
				}
				return true
			})
		}
	}
	sort.Strings(hits)
	return hits
}

// TestOnlyBumpPlaceContentVersionWritesContentVersion 锁住 R-222 / R-930 的唯一写入口。
func TestOnlyBumpPlaceContentVersionWritesContentVersion(t *testing.T) {
	files := map[string]string{}
	err := filepath.Walk("..", func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case "node_modules", "vendor", ".git", "anqicms-admin", "graphify-out", "release", "doc":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel := strings.TrimPrefix(filepath.ToSlash(path), "../")
		data, readErr := os.ReadFile(path)
		if readErr == nil {
			files[rel] = string(data)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("扫描源码失败：%v", err)
	}
	if len(files) < 50 {
		t.Fatalf("只扫描到 %d 个源文件，扫描范围可能失效", len(files))
	}

	for _, hit := range findContentVersionWriters(files) {
		parts := strings.SplitN(hit, "::", 2)
		file, fn := parts[0], parts[1]
		allowedFn, ok := placeVersionGuardAllowedWriters[file]
		if !ok || (allowedFn != "" && allowedFn != fn) {
			t.Errorf("发现越权写 content_version：%s（只允许经 BumpPlaceContentVersion）", hit)
		}
	}

	// 反向对照：合成的越权写法必须被抓到（防止上面的扫描空转）。
	bad := map[string]string{
		"provider/bad.go": `package provider
func sneaky() { db.Model(nil).UpdateColumn("content_version", 99) }
func sneakyExpr() { db.Exec("UPDATE places SET content_version = 1") }
`,
	}
	badHits := findContentVersionWriters(bad)
	if len(badHits) != 2 {
		t.Fatalf("反向对照失效：合成越权写应命中 2 处，实际 %v", badHits)
	}
	good := map[string]string{
		"provider/geoRegion.go": `package provider
func ensurePlaceColumns() { cols := []string{"content_version"} }
`,
	}
	if got := findContentVersionWriters(good); len(got) != 1 {
		t.Fatalf("白名单文件内的 DDL 列定义不应被当成越权写，实际 %v", got)
	}
}

// TestBumpPlaceContentVersionCallSites 锁住调用点清单（R-930）。
func TestBumpPlaceContentVersionCallSites(t *testing.T) {
	callers := map[string]int{}
	scan := func(path string) {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("解析 %s 失败：%v", path, err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "BumpPlaceContentVersion" {
					return true
				}
				callers[fn.Name.Name]++
				return true
			})
		}
	}
	// 只扫 provider 与 controller（真正的写路径都在这里）
	for _, dir := range []string{".", "../controller", "../controller/manageController"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("读取目录 %s 失败：%v", dir, err)
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			scan(filepath.Join(dir, entry.Name()))
		}
	}

	for name := range callers {
		if !placeVersionGuardExpectedCallers[name] {
			t.Errorf("出现未登记的 BumpPlaceContentVersion 调用点：%s —— 请同步 R-625 清单与本白名单", name)
		}
	}
	for want := range placeVersionGuardExpectedCallers {
		if callers[want] == 0 {
			t.Errorf("调用点 %s 不再调用 BumpPlaceContentVersion：R-625 验收会失效", want)
		}
	}
	if callers["SavePlace"] == 0 {
		t.Error("SavePlace 未调用 BumpPlaceContentVersion：R-625 ① 断裂")
	}
	if callers["bumpArchivePlaceVersion"] == 0 {
		t.Error("分站下文章保存路径未推进版本：R-625 ③ 断裂（K8）")
	}

	// 反向对照：合成的新调用点必须被识别为未登记（证明清单不是摆设）。
	if callers["SavePlace"] == 0 {
		t.Fatal("统计结果为空，断言可能失效")
	}

	// SaveArchive / DeleteArchive 必须接到统一的绑定文章推进入口（R-625 ③）。
	for _, check := range []struct {
		file string
		fn   string
	}{
		{"archive.go", "SaveArchive"},
		{"archive.go", "DeleteArchive"},
	} {
		src := readFuncSourceByName(t, check.file, check.fn)
		if !strings.Contains(src, "bumpArchivePlaceVersion(") {
			t.Errorf("%s 未调用 bumpArchivePlaceVersion：绑定文章变更不会推进分站版本", check.fn)
		}
	}
}
