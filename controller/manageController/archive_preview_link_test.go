package manageController

import (
	"os"
	"strings"
	"testing"
)

// TestDraftPreviewLinksCarrySignedToken 护栏：后台列表/详情返回的草稿链接
// 必须带签名预览令牌（BuildArchivePreviewLink），否则管理员点开的预览链接
// 会被前台预览页按不存在拒绝。
func TestDraftPreviewLinksCarrySignedToken(t *testing.T) {
	src, err := os.ReadFile("archive.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "BuildArchivePreviewLink(") {
		t.Fatal("后台 archive.go 未调用 BuildArchivePreviewLink，草稿预览链接会缺少签名令牌")
	}
	// 反向对照：该调用必须位于列表与详情两个返回入口附近，而不是只改了一处。
	for _, fn := range []string{"func ArchiveList(", "func ArchiveDetail("} {
		idx := strings.Index(text, fn)
		if idx < 0 {
			t.Fatalf("找不到 %s", fn)
		}
		// 取到下一个顶层函数声明为止
		rest := text[idx:]
		next := strings.Index(rest[len(fn):], "\nfunc ")
		if next >= 0 {
			rest = rest[:len(fn)+next]
		}
		if !strings.Contains(rest, "BuildArchivePreviewLink(") {
			t.Errorf("%s 返回草稿时未附加签名预览令牌", fn)
		}
	}
}
