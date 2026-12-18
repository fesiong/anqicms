package provider

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"testing"
)

// tinyWebp 是一个合法的 1x1 WebP 文件，用来模拟已经压缩过的图片。
var tinyWebp = []byte("RIFF\x22\x00\x00\x00WEBPVP8 \x16\x00\x00\x00\x30\x01\x00\x9d\x01\x2a\x01\x00\x01\x00\x0e\xc0\xfe\x25\xa4\x00\x03\x00\x00\x00")

func newTestUploadImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 200, G: 100, B: 50, A: 255})
		}
	}
	return img
}

func TestEncodeUploadImageKeepsAlreadyCompressedWebp(t *testing.T) {
	got, gotType, err := encodeUploadImage(
		bytes.NewReader(tinyWebp),
		newTestUploadImage(),
		"webp", "webp",
		false, false,
		90,
	)
	if err != nil {
		t.Fatal(err)
	}
	if gotType != "webp" {
		t.Fatalf("imgType = %q, want webp", gotType)
	}
	if !bytes.Equal(got, tinyWebp) {
		t.Fatalf("已压缩 WebP 被重新编码，输出 %d 字节，原图 %d 字节", len(got), len(tinyWebp))
	}
}

// 反向对照：只要发生缩放、水印或格式变化，就必须重编码，不能走原样保留分支。
func TestEncodeUploadImageReencodesWhenProcessingNeeded(t *testing.T) {
	cases := []struct {
		name        string
		oriImgType  string
		imgType     string
		resized     bool
		watermarked bool
	}{
		{"resize", "webp", "webp", true, false},
		{"watermark", "webp", "webp", false, true},
		{"convert-to-webp", "jpg", "webp", false, false},
		{"change-from-webp", "webp", "jpg", false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := encodeUploadImage(
				bytes.NewReader(tinyWebp),
				newTestUploadImage(),
				tc.oriImgType, tc.imgType,
				tc.resized, tc.watermarked,
				90,
			)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(got, tinyWebp) {
				t.Fatal("需要缩放/水印/格式转换时仍然原样返回了旧字节")
			}
		})
	}
}

// TestAttachmentUploadUsesEncodeUploadImage 保证修复真的接在 AttachmentUpload 上：
// 原图编码必须经过 encodeUploadImage，否则守卫函数存在也不会生效。
func TestAttachmentUploadUsesEncodeUploadImage(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "attachment.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 attachment.go 失败: %v", err)
	}

	var uploadFn, encodeFn *ast.FuncDecl
	for _, decl := range file.Decls {
		d, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		switch d.Name.Name {
		case "AttachmentUpload":
			uploadFn = d
		case "encodeUploadImage":
			encodeFn = d
		}
	}
	if uploadFn == nil || encodeFn == nil {
		t.Fatal("未找到 AttachmentUpload 或 encodeUploadImage，测试锚点失效")
	}

	usesHelper := false
	helperPos := token.NoPos
	directPositions := make([]token.Pos, 0)
	ast.Inspect(uploadFn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok {
			switch id.Name {
			case "encodeUploadImage":
				usesHelper = true
				helperPos = call.Pos()
			case "encodeImage":
				directPositions = append(directPositions, call.Pos())
			}
		}
		return true
	})
	if !usesHelper {
		t.Fatal("AttachmentUpload 没有调用 encodeUploadImage，已压缩 WebP 仍会被重复压缩")
	}
	for _, pos := range directPositions {
		if pos < helperPos {
			t.Fatal("AttachmentUpload 在原图编码前直接调用了 encodeImage，已压缩 WebP 仍会被重复压缩")
		}
	}

	inheritsEncode := false
	ast.Inspect(encodeFn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "encodeImage" {
			inheritsEncode = true
		}
		return true
	})
	if !inheritsEncode {
		t.Fatal("encodeUploadImage 缺失 encodeImage 调用，重编码分支不可用")
	}
}
