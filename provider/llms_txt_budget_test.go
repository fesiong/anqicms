package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// llmsTxtFixture 造一份典型超限索引：标题 + 页面组 + 多个分类，每类若干条中文条目。
func llmsTxtFixture(categories, perCategory int) string {
	var b strings.Builder
	b.WriteString("# 某某机械制造有限公司\n\n")
	b.WriteString("> 工业机器人本体与自动化产线集成，服务长三角。\n\n")
	b.WriteString("## Full Content Export\n\n")
	b.WriteString("- **URL**: https://example.com/llms-full.txt\n\n")
	b.WriteString("## Page\n\n")
	for i := 0; i < categories; i++ {
		b.WriteString("- [关于我们](https://example.com/about.html): 成立于 2003 年，专注六轴机器人本体。\n")
	}
	b.WriteString("\n")
	for c := 0; c < categories; c++ {
		b.WriteString("## 产品分类 " + strings.Repeat("产", 4) + "\n\n")
		b.WriteString("[产品分类](https://example.com/category.html) 该分类的简介文字，用于测试裁剪是否落在整行边界。\n\n")
		for i := 0; i < perCategory; i++ {
			b.WriteString("- [六轴工业机器人 J" + strings.Repeat("0", 3) + " 型号说明](https://example.com/a.html): 负载 20kg，重复定位精度 ±0.02mm。\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// 超限时必须裁到 10KB 内、只按整行切、并留下指向 llms-full.txt 的收尾提示。
func TestLlmsTrimToBudgetKeepsWholeLines(t *testing.T) {
	content := llmsTxtFixture(20, 40)
	if len(content) <= llmsTxtBudgetBytes {
		t.Fatalf("夹具只有 %d 字节，没有触发裁剪，测试失去意义", len(content))
	}

	out, dropped := llmsTrimToBudget(content, llmsTxtBudgetBytes)
	if len(out) > llmsTxtBudgetBytes {
		t.Fatalf("裁剪后 %d 字节，仍超过上限 %d", len(out), llmsTxtBudgetBytes)
	}
	if dropped <= 0 {
		t.Fatalf("应报告被省略的字节数，实际 %d", dropped)
	}
	if !utf8.ValidString(out) {
		t.Fatal("裁剪结果不是合法 UTF-8：切点落在了多字节字符中间")
	}
	if !strings.HasSuffix(out, llmsTxtTruncatedMarker) {
		t.Fatalf("缺少收尾提示，尾部是 %q", out[max(0, len(out)-80):])
	}

	body := strings.TrimSuffix(out, llmsTxtTruncatedMarker)
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if last := lines[len(lines)-1]; strings.HasPrefix(last, "## ") {
		t.Fatalf("裁剪后留下悬空分组标题 %q", last)
	}
}

// 未超限时必须逐字节原样返回，不能因为"过一遍裁剪"就改动内容。
func TestLlmsTrimToBudgetNoOpWhenFits(t *testing.T) {
	content := llmsTxtFixture(1, 2)
	out, dropped := llmsTrimToBudget(content, llmsTxtBudgetBytes)
	if out != content {
		t.Fatal("未超限的内容被改动了")
	}
	if dropped != 0 {
		t.Fatalf("未超限却报告省略了 %d 字节", dropped)
	}
}

// 反向对照：同一个裁剪器给小预算必须真的变小，且提示完整保留。
// 没有这条，上面"≤10KB"的断言可能因为裁剪根本没生效而空转。
func TestLlmsTrimToBudgetReverseControl(t *testing.T) {
	content := llmsTxtFixture(5, 5)
	tight := len(llmsTxtTruncatedMarker) + 120
	if len(content) <= tight {
		t.Fatalf("夹具 %d 字节未超过小预算 %d，反向对照失效", len(content), tight)
	}

	out, dropped := llmsTrimToBudget(content, tight)
	if len(out) > tight {
		t.Fatalf("裁剪后 %d 字节，超过给定预算 %d", len(out), tight)
	}
	if dropped < len(content)-tight {
		t.Fatalf("省略字节数 %d 偏小，说明没有真正裁掉内容", dropped)
	}
	if !strings.HasSuffix(out, llmsTxtTruncatedMarker) {
		t.Fatal("收尾提示被裁掉了")
	}
}

// writeFileAtomic 必须整体替换目标文件，并清掉临时文件、给出可对外读取的权限。
func TestWriteFileAtomicReplacesTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "llms.txt")
	if err := os.WriteFile(target, []byte("旧版本内容"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := writeFileAtomic(target, []byte("新版本内容\n")); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "新版本内容\n" {
		t.Fatalf("目标文件内容为 %q", got)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o644 {
		t.Fatalf("目标文件权限为 %o，Web 服务器可能读不到", perm)
	}
	assertNoTempLeft(t, dir)
}

// 反向对照：写到一半放弃（模拟崩溃/中途 return）时，目标文件必须保持旧内容不变。
// 原实现 os.Create 会先把目标截空，这条会直接失败。
func TestAtomicFileDiscardKeepsTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "llms.txt")
	old := "# 完整旧版本\n\n- [旧链接](https://example.com/old.html)\n"
	if err := os.WriteFile(target, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}

	f, err := createAtomicFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("# 只写了一半"); err != nil {
		t.Fatal(err)
	}
	f.Discard()

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != old {
		t.Fatalf("中途放弃后目标文件被破坏：%q", got)
	}
	assertNoTempLeft(t, dir)
}

func assertNoTempLeft(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".tmp-") {
			t.Fatalf("残留临时文件 %s", e.Name())
		}
	}
}
