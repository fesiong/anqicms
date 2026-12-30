package controller

import (
	"strings"
	"testing"
)

// TestIsPreviewBlockedUserAgent 锁住预览页 UA 闸门的方向：
//   - 普通浏览器必须放行（旧实现把它们 403 了）；
//   - 爬虫/蜘蛛与空 UA 必须拒绝（旧实现反而放行 Googlebot/bingbot）。
//
// 这张表就是反向对照：把 isPreviewBlockedUserAgent 改回旧表达式
// `!strings.Contains(ua, "spider") && !strings.Contains(ua, "bot")` 后，
// Chrome 与 Googlebot 两条会立即变红。
func TestIsPreviewBlockedUserAgent(t *testing.T) {
	cases := []struct {
		name    string
		ua      string
		blocked bool
	}{
		{"Chrome 桌面浏览器", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36", false},
		{"Firefox", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:133.0) Gecko/20100101 Firefox/133.0", false},
		{"Safari iPhone", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", false},
		{"Googlebot", "Googlebot", true},
		{"Googlebot 完整 UA", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", true},
		{"bingbot", "Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)", true},
		{"通用 Spider", "Mozilla/5.0 (compatible; Spider/1.0)", true},
		{"GPTBot", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; GPTBot/1.2; +https://openai.com/gptbot", true},
		{"Claude-User（无 bot/spider 子串）", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; Claude-User/1.0; +Claude-User@anthropic.com", true},
		{"空 UA", "", true},
		{"纯空白 UA", "   ", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := isPreviewBlockedUserAgent(c.ua); got != c.blocked {
				t.Fatalf("isPreviewBlockedUserAgent(%q) = %v, want %v", c.ua, got, c.blocked)
			}
		})
	}
}

// TestLegacyInvertedPreviewGateIsGone 行为级反向对照：
// 旧表达式对普通浏览器返回 true（拒绝），对 Googlebot 返回 false（放行），
// 与正确结果完全相反 —— 证明上面的表能抓住原来的 bug。
func TestLegacyInvertedPreviewGateIsGone(t *testing.T) {
	legacy := func(ua string) bool {
		ua = strings.ToLower(ua)
		return !strings.Contains(ua, "spider") && !strings.Contains(ua, "bot")
	}
	chrome := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36"
	if !legacy(chrome) {
		t.Fatal("旧表达式本应拒绝 Chrome，反向对照失效")
	}
	if legacy("Googlebot") {
		t.Fatal("旧表达式本应放行 Googlebot，反向对照失效")
	}
	if isPreviewBlockedUserAgent(chrome) {
		t.Fatal("新实现仍拒绝普通浏览器（与旧实现相同）")
	}
	if !isPreviewBlockedUserAgent("Googlebot") {
		t.Fatal("新实现仍放行 Googlebot（与旧实现相同）")
	}
}

// TestArchiveDetailPreviewRequiresSignedToken 护栏：
//  1. 预览页 UA 闸门必须调用 isPreviewBlockedUserAgent（方向正确），不能残留旧条件；
//  2. 草稿回退读取必须校验服务端签发的预览令牌，且校验发生在赋值 archive 之前。
func TestArchiveDetailPreviewRequiresSignedToken(t *testing.T) {
	src := readFuncSource(t, "archive.go", "ArchiveDetail")

	if strings.Contains(src, `!strings.Contains(ua, "spider")`) {
		t.Error("ArchiveDetail 仍残留写反的 UA 判断：普通浏览器会被 403、爬虫被放行")
	}
	if !strings.Contains(src, "isPreviewBlockedUserAgent(") {
		t.Error("ArchiveDetail 预览分支必须调用 isPreviewBlockedUserAgent")
	}
	if !strings.Contains(src, "VerifyArchivePreviewToken(") {
		t.Error("ArchiveDetail 草稿回退分支必须校验签名预览令牌")
	}

	verifyIdx := strings.Index(src, "VerifyArchivePreviewToken(")
	assignIdx := strings.Index(src, "archive = &archiveDraft.Archive")
	if verifyIdx < 0 || assignIdx < 0 || verifyIdx > assignIdx {
		t.Errorf("令牌校验必须发生在草稿赋值之前（verify=%d, assign=%d）", verifyIdx, assignIdx)
	}
}

// TestArchiveDetailNoLongerTrustsPlainPreviewParam 护栏：草稿分支里不能出现
// 「只要 preview 非空就直接取草稿」的旧写法（去掉 token 校验即视为回归）。
func TestArchiveDetailNoLongerTrustsPlainPreviewParam(t *testing.T) {
	src := readFuncSource(t, "archive.go", "ArchiveDetail")
	// 定位草稿查询块
	start := strings.Index(src, "GetArchiveDraftByUrlToken")
	if start < 0 {
		t.Fatal("找不到草稿查询，断言将空转")
	}
	end := strings.Index(src[start:], "if err != nil {")
	if end < 0 {
		t.Fatal("找不到草稿查询后的错误分支，断言将空转")
	}
	block := src[start : start+end]
	if !strings.Contains(block, "VerifyArchivePreviewToken(") {
		t.Error("草稿查询块内缺少预览令牌校验")
	}
}
