package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newRobotsTestSite(t *testing.T) *Website {
	t.Helper()
	dir := t.TempDir()
	return &Website{PublicPath: dir + string(os.PathSeparator)}
}

// 正常保存必须整体替换、权限可被 Web 服务器读取、且不留临时文件。
func TestSaveRobotsFileWritesAtomically(t *testing.T) {
	w := newRobotsTestSite(t)
	path := w.PublicPath + "robots.txt"
	if err := os.WriteFile(path, []byte("User-agent: *\nDisallow: /\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	content := "User-agent: *\nAllow: /\n\nSitemap: https://example.com/sitemap.xml\n"
	if err := w.saveRobotsFile(content, maxRobotsTxtBytes); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Fatalf("写入内容不符：%q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("权限为 %o，Web 服务器可能读不到", perm)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("残留临时文件 %s", e.Name())
		}
	}
}

// 超限必须拒绝且不动原文件。截断会让 Disallow 变成半句，等于偷偷改了抓取策略。
func TestSaveRobotsFileRejectsOversize(t *testing.T) {
	w := newRobotsTestSite(t)
	path := w.PublicPath + "robots.txt"
	old := "User-agent: *\nAllow: /\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}

	err := w.saveRobotsFile(strings.Repeat("A", maxRobotsTxtBytes+1), maxRobotsTxtBytes)
	if err == nil {
		t.Fatal("超限内容被接受了")
	}
	if !strings.Contains(err.Error(), "上限") {
		t.Fatalf("错误信息没说明是体积上限：%v", err)
	}

	got, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != old {
		t.Fatalf("拒绝保存后原文件被改动：%q", got)
	}
}

// 反向对照：预算必须真的被用作边界。给定小预算时，
// 恰好等于预算要通过、多 1 字节要拒绝 —— 证明校验不是恒真或恒假。
func TestSaveRobotsFileBudgetIsExclusive(t *testing.T) {
	w := newRobotsTestSite(t)
	const limit = 16

	if err := w.saveRobotsFile(strings.Repeat("A", limit), limit); err != nil {
		t.Fatalf("恰好等于预算被拒绝：%v", err)
	}
	if err := w.saveRobotsFile(strings.Repeat("A", limit+1), limit); err == nil {
		t.Fatal("超出预算 1 字节却通过了，边界没有生效")
	}

	// 真实上限同样要生效，避免常量被写成无限大。
	if err := w.saveRobotsFile(strings.Repeat("A", maxRobotsTxtBytes), maxRobotsTxtBytes); err != nil {
		t.Fatalf("恰好 500KB 被拒绝：%v", err)
	}
	if err := w.saveRobotsFile(strings.Repeat("A", maxRobotsTxtBytes+1), maxRobotsTxtBytes); err == nil {
		t.Fatal("超过 500KB 却通过了")
	}
}
