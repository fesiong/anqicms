package provider

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/response"
)

// 本文件守护模板包上传的包名校验与目录包含性检查。
//
// UploadDesignZip 的 packageName 同时来自 multipart 文件名和包内 config.json，
// 之前未校验，配合 joinArchivePath 的相对根目录会让 ../ 直接写到 template/ 外，
// 甚至覆盖应用自己的 config.json。writeDesignInfo 也按包名拼路径写 config.json。

func newDesignTestSite(t *testing.T) (*Website, string, string) {
	t.Helper()
	base := t.TempDir()
	siteRoot := filepath.Join(base, "site")
	templateDir := filepath.Join(siteRoot, "template")
	publicDir := filepath.Join(siteRoot, "public")
	if err := os.MkdirAll(templateDir, 0o755); err != nil {
		t.Fatalf("创建 template 目录失败：%v", err)
	}
	if err := os.MkdirAll(filepath.Join(publicDir, "static"), 0o755); err != nil {
		t.Fatalf("创建 public/static 目录失败：%v", err)
	}
	// 应用根目录的 config.json 是攻击目标之一，放一个哨兵内容。
	if err := os.WriteFile(filepath.Join(siteRoot, "config.json"), []byte(`{"sentinel":"keep"}`), 0o644); err != nil {
		t.Fatalf("写哨兵 config.json 失败：%v", err)
	}
	w := &Website{
		RootPath:   siteRoot + string(filepath.Separator),
		PublicPath: publicDir + string(filepath.Separator),
	}
	return w, siteRoot, publicDir
}

func multipartFileHeader(name string, size int) *multipart.FileHeader {
	return &multipart.FileHeader{Filename: name, Size: int64(size)}
}

type designZipEntry struct {
	name    string
	content string
}

func buildDesignZip(t *testing.T, entries []designZipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("写 zip 条目 %q 失败：%v", e.name, err)
		}
		if _, err := w.Write([]byte(e.content)); err != nil {
			t.Fatalf("写 zip 条目 %q 内容失败：%v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭 zip 失败：%v", err)
	}
	return buf.Bytes()
}

func assertSentinelConfigUnchanged(t *testing.T, siteRoot string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(siteRoot, "config.json"))
	if err != nil {
		t.Fatalf("读取哨兵 config.json 失败：%v", err)
	}
	if string(body) != `{"sentinel":"keep"}` {
		t.Fatalf("应用根目录 config.json 被覆盖：%q", string(body))
	}
}

func TestIsValidDesignPackageName(t *testing.T) {
	for _, name := range []string{"default", "my-template_1", "A1"} {
		if !IsValidDesignPackageName(name) {
			t.Errorf("合法包名 %q 被拒绝", name)
		}
	}
	for _, name := range []string{"", ".", "..", "../evil", "../../tmp/x", "a/b", `a\b`, "pkg.name", "包"} {
		if IsValidDesignPackageName(name) {
			t.Errorf("非法包名 %q 被放行", name)
		}
	}
	// 反向对照：函数恒 false 时上面的合法用例会失败，恒 true 时非法用例会失败。
}

func TestResolveDesignPackageDirRequiresDirectChild(t *testing.T) {
	base := filepath.Join(t.TempDir(), "template")
	for _, name := range []string{"", ".", "..", "../x", "../../tmp/x", "a/b", `a\b`, "/tmp/x"} {
		if got, ok := resolveDesignPackageDir(base, name); ok {
			t.Errorf("resolveDesignPackageDir(%q) = %q，期望拒绝", name, got)
		}
	}
	got, ok := resolveDesignPackageDir(base, "default")
	if !ok {
		t.Fatal("反向对照失败：正常包名 default 被拒绝")
	}
	if want := filepath.Join(base, "default"); got != want {
		t.Errorf("resolveDesignPackageDir(default) = %q，期望 %q", got, want)
	}
}

func TestUploadDesignZipRejectsTraversalPackage(t *testing.T) {
	cases := []struct {
		name        string
		fileName    string
		packageName string
		entries     []designZipEntry
		forbidden   []string // 相对 siteRoot 或 base 的路径
	}{
		{
			name:        "config.json package 为 ..",
			fileName:    "pkg.zip",
			packageName: "..",
			entries: []designZipEntry{
				{"template/config.json", `{"package":"..","name":"evil"}`},
				{"template/x.html", "evil"},
			},
			forbidden: []string{"x.html"},
		},
		{
			name:        "config.json package 为 ../../evil",
			fileName:    "pkg.zip",
			packageName: "../../evil",
			entries: []designZipEntry{
				{"template/config.json", `{"package":"../../evil"}`},
				{"template/x.html", "evil"},
			},
			forbidden: []string{"../evil/x.html", "../../evil/x.html"},
		},
		{
			name:        "static 写到 public/static 之外",
			fileName:    "pkg.zip",
			packageName: "..",
			entries: []designZipEntry{
				{"template/config.json", `{"package":".."}`},
				{"template/x.html", "evil"},
				{"static/marker.js", "evil"},
			},
			forbidden: []string{"../public/marker.js"},
		},
		{
			name:        "multipart 文件名带路径",
			fileName:    "../evil.zip",
			packageName: "safe",
			entries: []designZipEntry{
				{"template/config.json", `{"package":"safe"}`},
				{"template/x.html", "evil"},
			},
			forbidden: []string{"../template/safe/x.html"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, siteRoot, publicDir := newDesignTestSite(t)
			data := buildDesignZip(t, tc.entries)
			err := w.UploadDesignZip(bytes.NewReader(data), multipartFileHeader(tc.fileName, len(data)), "cover")
			if err == nil {
				t.Fatal("恶意包名上传未被拒绝")
			}
			assertSentinelConfigUnchanged(t, siteRoot)
			for _, rel := range tc.forbidden {
				target := filepath.Join(siteRoot, filepath.FromSlash(rel))
				if strings.HasPrefix(rel, "../public/") {
					target = filepath.Join(filepath.Dir(publicDir), filepath.FromSlash(strings.TrimPrefix(rel, "../")))
				}
				if _, statErr := os.Stat(target); statErr == nil {
					t.Errorf("越界文件已写出：%s", target)
				}
			}
		})
	}
}

func TestUploadDesignZipWritesValidPackageAndTerminatesOnCollision(t *testing.T) {
	w, siteRoot, publicDir := newDesignTestSite(t)
	// 先造一个已存在的 default 模板，触发自动改名分支。
	if err := os.MkdirAll(filepath.Join(siteRoot, "template", "default"), 0o755); err != nil {
		t.Fatalf("创建 default 模板目录失败：%v", err)
	}
	data := buildDesignZip(t, []designZipEntry{
		{"template/config.json", `{"package":"default","name":"demo"}`},
		{"template/x.html", "<h1>ok</h1>"},
		{"template/../../../ctl/x.html", "should be skipped"},
		{"static/app.css", "body{}"},
	})

	done := make(chan error, 1)
	go func() {
		done <- w.UploadDesignZip(bytes.NewReader(data), multipartFileHeader("default.zip", len(data)), "")
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("正常模板包上传失败：%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("包名冲突时上传循环没有退出")
	}

	body, err := os.ReadFile(filepath.Join(siteRoot, "template", "default1", "x.html"))
	if err != nil {
		t.Fatalf("未写入改名后的模板文件：%v", err)
	}
	if string(body) != "<h1>ok</h1>" {
		t.Errorf("模板文件内容错误：%q", string(body))
	}
	if _, err := os.Stat(filepath.Join(publicDir, "static", "default1", "app.css")); err != nil {
		t.Errorf("未写入改名后的静态文件：%v", err)
	}
	infoBody, err := os.ReadFile(filepath.Join(siteRoot, "template", "default1", "config.json"))
	if err != nil {
		t.Fatalf("未写入 config.json：%v", err)
	}
	var info response.DesignPackage
	if err := json.Unmarshal(infoBody, &info); err != nil {
		t.Fatalf("解析写入的 config.json 失败：%v", err)
	}
	if info.Package != "default1" {
		t.Errorf("config.json 中的 package=%q，期望 default1", info.Package)
	}
	// 包内 Zip Slip 条目仍必须被跳过。
	if _, err := os.Stat(filepath.Join(siteRoot, "ctl", "x.html")); err == nil {
		t.Error("Zip Slip 条目写到了模板目录之外")
	}
	assertSentinelConfigUnchanged(t, siteRoot)
}

func TestWriteDesignInfoRejectsEscapingPackage(t *testing.T) {
	w, siteRoot, _ := newDesignTestSite(t)
	for _, name := range []string{"", ".", "..", "../evil", "../../tmp/x", "a/b", `a\b`} {
		if err := w.writeDesignInfo(&response.DesignPackage{Package: name, Name: "evil"}); err == nil {
			t.Errorf("writeDesignInfo 接受了非法包名 %q", name)
		}
	}
	assertSentinelConfigUnchanged(t, siteRoot)
	if _, err := os.Stat(filepath.Join(siteRoot, "evil", "config.json")); err == nil {
		t.Error("writeDesignInfo 在非法包名下写出了 config.json")
	}

	// 反向对照：合法包名必须照常写入自己的 config.json。
	if err := os.MkdirAll(filepath.Join(siteRoot, "template", "pkg"), 0o755); err != nil {
		t.Fatalf("创建 pkg 目录失败：%v", err)
	}
	if err := w.writeDesignInfo(&response.DesignPackage{Package: "pkg", Name: "ok"}); err != nil {
		t.Fatalf("合法包名写入失败：%v", err)
	}
	if _, err := os.Stat(filepath.Join(siteRoot, "template", "pkg", "config.json")); err != nil {
		t.Errorf("合法包名的 config.json 未写入：%v", err)
	}
}
