package provider

import (
	"os"
	"strings"
	"testing"
)

func TestArchivePreviewTokenRoundTrip(t *testing.T) {
	w := &Website{TokenSecret: "site-secret"}
	const id int64 = 42
	const urlToken = "wei-fa-bu-gao-jian"

	token := w.SignArchivePreviewToken(id, urlToken)
	if token == "" {
		t.Fatal("应能签发非空预览令牌")
	}
	if token != w.SignArchivePreviewToken(id, urlToken) {
		t.Error("同一草稿重复签发的令牌应稳定一致")
	}
	if !w.VerifyArchivePreviewToken(id, urlToken, token) {
		t.Error("合法令牌应通过校验")
	}
}

func TestArchivePreviewTokenRejectsInvalid(t *testing.T) {
	w := &Website{TokenSecret: "site-secret"}
	const id int64 = 42
	const urlToken = "wei-fa-bu-gao-jian"
	token := w.SignArchivePreviewToken(id, urlToken)

	cases := []struct {
		name      string
		site      *Website
		id        int64
		urlToken  string
		token     string
		wantValid bool
	}{
		{"其它草稿 id", w, id + 1, urlToken, token, false},
		{"其它草稿 urlToken", w, id, urlToken + "-2", token, false},
		{"其它站点密钥", &Website{TokenSecret: "other-secret"}, id, urlToken, token, false},
		{"篡改令牌", w, id, urlToken, token[:len(token)-1] + "0", false},
		{"空令牌（旧 ?preview=true 行为）", w, id, urlToken, "", false},
		{"空密钥", &Website{}, id, urlToken, token, false},
		{"nil 站点", nil, id, urlToken, token, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.site.VerifyArchivePreviewToken(c.id, c.urlToken, c.token); got != c.wantValid {
				t.Fatalf("VerifyArchivePreviewToken = %v, want %v", got, c.wantValid)
			}
		})
	}

	// 反向对照：签名被接受后，只要换一个绑定维度就必须拒绝，
	// 防止有人把校验退化成「令牌非空即放行」。
	if !w.VerifyArchivePreviewToken(id, urlToken, token) {
		t.Fatal("基准令牌应有效，反向对照失效")
	}
}

func TestBuildArchivePreviewLink(t *testing.T) {
	w := &Website{TokenSecret: "site-secret"}
	const id int64 = 7
	const urlToken = "cao-gao"
	token := w.SignArchivePreviewToken(id, urlToken)

	cases := []struct {
		name string
		site *Website
		link string
		want string
	}{
		{"无 query", w, "http://example.com/zixun/7.html", "http://example.com/zixun/7.html?preview=true&" + ArchivePreviewTokenParam + "=" + token},
		{"已有 query", w, "http://example.com/zixun/7.html?utm=1", "http://example.com/zixun/7.html?utm=1&preview=true&" + ArchivePreviewTokenParam + "=" + token},
		{"已带 preview 但无令牌补令牌", w, "http://example.com/zixun/7.html?preview=true", "http://example.com/zixun/7.html?preview=true&" + ArchivePreviewTokenParam + "=" + token},
		{"已带令牌不重复拼", w, "http://example.com/zixun/7.html?preview_token=" + token, "http://example.com/zixun/7.html?preview_token=" + token},
		{"空链接不动", w, "", ""},
		{"空密钥不签名", &Website{}, "http://example.com/zixun/7.html", "http://example.com/zixun/7.html"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.site.BuildArchivePreviewLink(c.link, id, urlToken); got != c.want {
				t.Fatalf("BuildArchivePreviewLink = %q, want %q", got, c.want)
			}
		})
	}
}

// TestArchiveSaveUsesSignedPreviewLink 护栏：SaveArchive 不能再裸拼 ?preview=true，
// 否则后台/MCP 返回的草稿链接没有签名，会被前台预览页按 404 拒绝。
func TestArchiveSaveUsesSignedPreviewLink(t *testing.T) {
	src, err := os.ReadFile("archive.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if strings.Contains(text, `draft.Link += "?preview=true"`) {
		t.Error("SaveArchive 仍在裸拼 ?preview=true，草稿链接缺少签名令牌")
	}
	if !strings.Contains(text, "BuildArchivePreviewLink(") {
		t.Error("SaveArchive 应通过 BuildArchivePreviewLink 生成草稿预览链接")
	}
}
