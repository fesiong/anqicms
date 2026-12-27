package provider

// Zip Slip 护栏：站点迁移的静态文件导入。
//
// transferStatics() 会把「来源站点」返回的 zip 条目写到 PublicPath 下。
// 条目名完全由来源站点控制（老站点被入侵，或来源地址是 http 被中间人篡改），
// 含 "../" 时直接拼到 PublicPath 上就会写到 public 之外 —— 任意文件写，
// 可以覆盖 config.json、模板、甚至主程序。
//
// 本用例走的是真实链路：起一个假的迁移来源站点（dedecms2anqicms.php 协议），
// 真的把包下载下来、真的解压，然后断言：
//   1. 正常条目照常导入（护栏不能把正常迁移一起拒了）；
//   2. 越界条目一个都没落到 public 之外。
//
// 反向对照：把 provider/transfer.go 里 library.SafeArchivePath 的越界校验去掉后，
// 本用例必须变红（真的写出了 public 之外的文件），否则护栏就是空转的。

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// transferZipEntries 是迁移静态包里的条目：前两条是正常条目，后面全是越界条目。
var transferZipEntries = []struct {
	name    string
	content string
}{
	// 正常条目：必须照常导入
	{"uploads/MARKER-anqt.txt", "benign-marker"},
	{"./uploads/OK-anqt.txt", "benign-with-dot"},
	// 越界条目：一个都不许写到 public 之外
	{"../ESCAPE-anqt.txt", "escape"},             // 写到 site 根目录
	{"../../ESCAPE2-anqt.txt", "escape"},         // 写到 site 的上级
	{"uploads/../../ESCAPE3-anqt.txt", "escape"}, // 中途折返
	{"../public-evil/ESCAPE4-anqt.txt", "escape"},
	{"..\\..\\ESCAPE5-anqt.txt", "escape"}, // 反斜杠写法（Windows 打包的包）
}

// buildTransferZip 造一个「正常条目 + 越界条目」混在一起的迁移静态包。
func buildTransferZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range transferZipEntries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatalf("写 zip 条目 %q 失败：%v", e.name, err)
		}
		if _, err := w.Write([]byte(e.content)); err != nil {
			t.Fatalf("写 zip 条目 %q 的内容失败：%v", e.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("关闭 zip 失败：%v", err)
	}
	return buf.Bytes()
}

// TestTransferStaticsRejectsZipSlipEntries 护栏：迁移静态导入不得写到 public 之外。
func TestTransferStaticsRejectsZipSlipEntries(t *testing.T) {
	tmpDir := t.TempDir()
	// site 目录再往里嵌一层：越界条目要落在 t.TempDir() 之内，
	// 这样反向对照（去掉校验）时也不会往系统临时目录里乱写文件。
	siteDir := filepath.Join(tmpDir, "site")
	publicDir := filepath.Join(siteDir, "public")
	cacheDir := filepath.Join(siteDir, "cache")
	for _, d := range []string{publicDir, cacheDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("准备目录 %s 失败：%v", d, err)
		}
	}

	zipBytes := buildTransferZip(t)

	// 假的迁移来源站点：第一次返回包内容，之后返回 @end 表示传完了。
	var served atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dedecms2anqicms.php" {
			http.NotFound(w, r)
			return
		}
		if served.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(zipBytes)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("@end"))
	}))
	defer srv.Close()

	site := &Website{
		PublicPath: publicDir + string(filepath.Separator),
		CachePath:  cacheDir + string(filepath.Separator),
	}
	tw := &TransferWebsite{
		w:        site,
		BaseUrl:  srv.URL,
		Provider: "dedecms",
		Token:    "anqicms",
	}
	if err := tw.transferStatics(); err != nil {
		t.Fatalf("迁移静态文件失败：%v", err)
	}

	// 正常条目必须照常导入：护栏不能把正常迁移一起拒了。
	for _, rel := range []string{"uploads/MARKER-anqt.txt", "uploads/OK-anqt.txt"} {
		body, err := os.ReadFile(filepath.Join(publicDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("正常条目 %s 没有被导入：%v", rel, err)
		}
		if !strings.HasPrefix(string(body), "benign") {
			t.Fatalf("正常条目 %s 的内容不对：%q", rel, string(body))
		}
	}

	// 越界条目：一个都不许落在 public 之外。
	// 这里的期望路径用与 vulnerable 代码完全相同的拼法算出来
	// （filepath.Join(PublicPath, 条目名)），即「如果没拦，它会落在哪」。
	for _, e := range transferZipEntries[2:] {
		escapePath := filepath.Join(publicDir, filepath.FromSlash(e.name))
		if _, err := os.Stat(escapePath); err == nil {
			t.Fatalf("越界条目 %q 被写到了 public 之外：%s", e.name, escapePath)
		} else if !os.IsNotExist(err) {
			t.Fatalf("检查越界条目 %q 时 stat 报错：%v", e.name, err)
		}
	}

	// 全局扫一遍：public 之外不能有任何一个 ESCAPE 文件（防止写到别处去了）。
	for _, root := range []string{siteDir, tmpDir} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			if strings.Contains(d.Name(), "ESCAPE") {
				t.Errorf("越界条目落到了 public 之外：%s", path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("扫描目录 %s 失败：%v", root, err)
		}
	}
}
