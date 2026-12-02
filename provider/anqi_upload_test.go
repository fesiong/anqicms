package provider

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"testing"
)

func TestReplaceFileExt(t *testing.T) {
	cases := []struct {
		name, realType, want string
	}{
		{"photo.png", "webp", "photo.webp"},
		{"photo.jpg", "webp", "photo.webp"},
		{"photo.JPEG", "webp", "photo.webp"},
		{"photo.bar.png", "webp", "photo.bar.webp"},
		{"photo", "webp", "photo.webp"},
		{"photo.png", "png", "photo.png"},
		{"photo.jpg", "png", "photo.png"},
		{"photo.png", "", "photo.png"},
	}
	for _, tc := range cases {
		if got := replaceFileExt(tc.name, tc.realType); got != tc.want {
			t.Errorf("replaceFileExt(%q, %q) = %q, want %q", tc.name, tc.realType, got, tc.want)
		}
	}
}

func TestAnqiUploadNameMatchesEncodedContent(t *testing.T) {
	// 复现场景：白底 PNG 经 AnqiUploadAttachment 的转码流程后，文件名后缀必须跟着实际编码走。
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var src bytes.Buffer
	if err := png.Encode(&src, img); err != nil {
		t.Fatal(err)
	}
	decoded, _, err := image.Decode(&src)
	if err != nil {
		t.Fatal(err)
	}
	buf, realType, err := encodeImage(decoded, "webp", 85)
	if err != nil {
		t.Fatal(err)
	}
	name := replaceFileExt("white-bg.png", realType)
	if got := filepath.Ext(name); got != "."+realType {
		t.Fatalf("multipart filename suffix %q does not match encoded type %q", got, realType)
	}
	// cwebp 可用时载荷必须是 RIFF/WEBP；不可用时 encodeImage 会退化成 png，后缀同样跟着变。
	if realType == "webp" && !bytes.HasPrefix(buf, []byte("RIFF")) {
		t.Fatalf("realType=webp but payload head is % x", buf[:min(16, len(buf))])
	}
}

func TestAnqiUploadNameNegativeControl(t *testing.T) {
	// 反向对照：旧行为直接沿用原始文件名，webp 数据上后缀必然不符。
	// 若修复被回退（replaceFileExt 退化成原样返回），上面两个用例都会变红。
	const original, encodedType = "white-bg.png", "webp"
	if filepath.Ext(original) == "."+encodedType {
		t.Fatal("negative control setup invalid: original name already matches encoded type")
	}
	if got := replaceFileExt(original, encodedType); filepath.Ext(got) != "."+encodedType {
		t.Fatalf("fix regressed: replaceFileExt returned %q", got)
	}
}

// TestAnqiUploadCallsReplaceFileExt 锁住「转码成功后同步改写 filename 后缀」这个调用点。
// 反向对照：删掉 anqi.go 里的 name = replaceFileExt(...) 一行，本测试立刻红。
func TestAnqiUploadCallsReplaceFileExt(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "anqi.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 anqi.go 失败: %v", err)
	}
	var fn *ast.FuncDecl
	for _, d := range file.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && f.Name.Name == "AnqiUploadAttachment" {
			fn = f
			break
		}
	}
	if fn == nil {
		t.Fatal("护栏空转：anqi.go 里没找到 AnqiUploadAttachment")
	}

	found := false
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		lhs, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || lhs.Name != "name" {
			return true
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok {
			return true
		}
		if fun, ok := call.Fun.(*ast.Ident); ok && fun.Name == "replaceFileExt" {
			found = true
		}
		return true
	})
	if !found {
		t.Fatal("AnqiUploadAttachment 转码后必须调用 replaceFileExt 改写 filename 后缀")
	}
}
