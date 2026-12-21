package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestJSONScannerAcceptsBothDriverShapes 验证 JSON 文本列的 Scanner 同时兼容
// MySQL（[]byte）与 PostgreSQL（pgx 返回 string）以及 SQL NULL（nil）。
// 旧实现 `data.([]byte)` 在 PG 上会 panic。
func TestJSONScannerAcceptsBothDriverShapes(t *testing.T) {
	shapes := []struct {
		name string
		in   interface{}
	}{
		{"mysql bytes", []byte(`{"a":1}`)},
		{"postgres string", `{"a":1}`},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			var extra ExtraData
			if err := extra.Scan(shape.in); err != nil {
				t.Fatalf("ExtraData.Scan: %v", err)
			}
			if extra["a"] == nil {
				t.Fatalf("ExtraData not decoded: %#v", extra)
			}
		})
	}

	// 其余 Scanner 同走 scanJSON，验证 string 形态不再 panic 且能解码。
	statShapes := []struct {
		name string
		in   interface{}
	}{
		{"mysql bytes", []byte(`{"ip_count":3,"pv_count":5}`)},
		{"postgres string", `{"ip_count":3,"pv_count":5}`},
	}
	for _, shape := range statShapes {
		t.Run("stat "+shape.name, func(t *testing.T) {
			var vc VisitCount
			if err := vc.Scan(shape.in); err != nil || vc.IPCount != 3 || vc.PVCount != 5 {
				t.Fatalf("VisitCount.Scan: err=%v value=%+v", err, vc)
			}
			var sc ShopCount
			if err := sc.Scan(shape.in); err != nil || sc.UserCreate != 0 {
				// 字段不匹配时 json 忽略未知字段，仅验证不 panic、不报错。
				t.Fatalf("ShopCount.Scan: err=%v value=%+v", err, sc)
			}
			var sp SpiderCount
			if err := sp.Scan(shape.in); err != nil {
				t.Fatalf("SpiderCount.Scan: %v", err)
			}
		})
	}

	var pc PayConfig
	if err := pc.Scan(`{"webhook_id":"w1"}`); err != nil || pc.WebhookId != "w1" {
		t.Fatalf("PayConfig.Scan(string): err=%v value=%+v", err, pc)
	}
	var opts ArchiveOptionValues
	if err := opts.Scan(`[{"title":"t1"}]`); err != nil || len(opts) != 1 || opts[0].Title != "t1" {
		t.Fatalf("ArchiveOptionValues.Scan(string): err=%v value=%+v", err, opts)
	}

	// NULL 必须安全：不 panic，保持零值。
	var extra ExtraData
	if err := extra.Scan(nil); err != nil || extra != nil {
		t.Fatalf("ExtraData.Scan(nil): err=%v value=%#v", err, extra)
	}
	var vc VisitCount
	if err := vc.Scan(nil); err != nil || vc.IPCount != 0 {
		t.Fatalf("VisitCount.Scan(nil): err=%v value=%+v", err, vc)
	}
}

// TestNoRawByteTypeAssertionInModelScanners 护栏：model 非测试代码里不得再出现
// `x.([]byte)` 形态的类型断言（pgx 返回 string 会 panic）。反向对照保证扫描器有效。
func TestNoRawByteTypeAssertionInModelScanners(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read model dir: %v", err)
	}
	parsed := 0
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		parsed++
		ast.Inspect(f, func(n ast.Node) bool {
			ta, ok := n.(*ast.TypeAssertExpr)
			if !ok {
				return true
			}
			arr, ok := ta.Type.(*ast.ArrayType)
			if !ok || arr.Len != nil {
				return true
			}
			if ident, ok := arr.Elt.(*ast.Ident); ok && ident.Name == "byte" {
				t.Errorf("%s: 禁止裸 .([]byte) 类型断言（PG text 列返回 string，会 panic），请用 scanJSON", fset.Position(ta.Pos()))
			}
			return true
		})
	}
	if parsed < 30 {
		t.Fatalf("only parsed %d model files; path walk broken?", parsed)
	}

	// 反向对照：坏样本必须被抓出，好样本必须放行。
	badSrc := "package model\nfunc f(data interface{}) { _ = data.([]byte) }\n"
	goodSrc := "package model\nfunc f(data interface{}) { switch v := data.(type) { case []byte: _ = v; case string: _ = v } }\n"
	countAssertions := func(src string) int {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
		if err != nil {
			t.Fatalf("parse sample: %v", err)
		}
		n := 0
		ast.Inspect(f, func(node ast.Node) bool {
			ta, ok := node.(*ast.TypeAssertExpr)
			if !ok {
				return true
			}
			if arr, ok := ta.Type.(*ast.ArrayType); ok && arr.Len == nil {
				if ident, ok := arr.Elt.(*ast.Ident); ok && ident.Name == "byte" {
					n++
				}
			}
			return true
		})
		return n
	}
	if got := countAssertions(badSrc); got != 1 {
		t.Fatalf("reverse control failed: bad sample detected %d times, want 1", got)
	}
	if got := countAssertions(goodSrc); got != 0 {
		t.Fatalf("positive control failed: good sample detected %d times, want 0", got)
	}
}
