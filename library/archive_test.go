package library

// SafeArchivePath 的语义护栏。
//
// 这条判定决定「压缩包条目名能不能落到目标目录内」——
// 判错一次就是任意文件写（Zip Slip）。所以语义必须写死：
// 越界条目一律拒绝（ok=false），不越界的原样返回。

import (
	"path/filepath"
	"testing"
)

func TestSafeArchivePath(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "app", "public")
	cases := []struct {
		name    string
		root    string
		rel     string
		wantOk  bool
		wantRel string // ok=true 时期望的落盘路径（相对 root）
	}{
		{name: "正常条目", root: root, rel: "uploads/MARKER-anqt.txt", wantOk: true, wantRel: "uploads/MARKER-anqt.txt"},
		{name: "带 ./ 前缀的正常条目", root: root, rel: "./uploads/OK.txt", wantOk: true, wantRel: "uploads/OK.txt"},
		{name: "中间带 . 的正常条目", root: root, rel: "uploads/./sub/OK2.txt", wantOk: true, wantRel: "uploads/sub/OK2.txt"},
		{name: "带 ./ 前缀的目录", root: root, rel: "./", wantOk: false},
		{name: "上跳一级", root: root, rel: "../ESCAPE-anqt.txt", wantOk: false},
		{name: "上跳两级", root: root, rel: "../../tmp/ESCAPE.txt", wantOk: false},
		{name: "中途折返", root: root, rel: "uploads/../../ESCAPE.txt", wantOk: false},
		{name: "同前缀的兄弟目录", root: root, rel: "../public-evil/ESCAPE.txt", wantOk: false},
		{name: "反斜杠上跳", root: root, rel: "..\\..\\ESCAPE.txt", wantOk: false},
		{name: "反斜杠普通路径", root: root, rel: `uploads\a.txt`, wantOk: true, wantRel: "uploads/a.txt"},
		{name: "空条目名", root: root, rel: "", wantOk: false},
		{name: "当前目录条目名", root: root, rel: ".", wantOk: false},
		{name: "根目录本身为空", root: "", rel: "a.txt", wantOk: false},
		{name: "根目录是 .", root: ".", rel: "a.txt", wantOk: false},
		{name: "绝对路径条目名被收敛回根内", root: root, rel: "/etc/passwd", wantOk: true, wantRel: "etc/passwd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := SafeArchivePath(tc.root, tc.rel)
			if ok != tc.wantOk {
				t.Fatalf("判定不对：条目 %q 期望 ok=%v，实际 ok=%v（%q）", tc.rel, tc.wantOk, ok, got)
			}
			if !ok {
				if got != "" {
					t.Fatalf("被拒绝的条目不应返回路径：%q", got)
				}
				return
			}
			want := filepath.Join(tc.root, filepath.FromSlash(tc.wantRel))
			if got != want {
				t.Fatalf("落盘路径不对：期望 %q，实际 %q", want, got)
			}
		})
	}
}

// TestSafeArchivePathRejectsSiblingWithSamePrefix 反向对照：
// 同前缀的兄弟目录（../public-evil/）必须被拒 ——
// 只比前缀而不加分隔符的实现会把它放行。
func TestSafeArchivePathRejectsSiblingWithSamePrefix(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "app", "public")
	if _, ok := SafeArchivePath(root, "../public-evil/ESCAPE.txt"); ok {
		t.Fatal("同前缀的兄弟目录必须被拒绝")
	}
	// 同理，被拒绝的条目不能返回任何路径。
	if got, ok := SafeArchivePath(root, "../public-evil/ESCAPE.txt"); ok || got != "" {
		t.Fatalf("被拒绝的条目不应返回路径：ok=%v path=%q", ok, got)
	}
}
