package provider

import (
	"strings"
	"testing"
)

// TestCheckPlaceUrlTokenRejectsReservedWords 锁定分站地址的保留字口径。
//
// 分站 URL 形如 /{url_token}，若 url_token 取了 "cities"（城市站列表页）、
// "tags"（标签列表页）等固定路由的名字，路由会先命中固定规则，
// 那个分站永远打不开 —— 建了站、进了后台、访客 404。
func TestCheckPlaceUrlTokenRejectsReservedWords(t *testing.T) {
	reserved := []string{
		"cities", "tags", "tag", "api", "install", "logout", "user",
		"admin", "system", "static", "uploads",
		"robots.txt", "sitemap.xml", "llms.txt", "llms-full.txt",
	}
	for _, word := range reserved {
		if err := CheckPlaceUrlToken(word); err == nil {
			t.Errorf("保留字 %q 必须被拒绝：它会被固定路由抢先命中", word)
		}
	}

	// 大小写不敏感：URL 路径大小写敏感与否取决于容器，
	// 但保留字判断按小写归一，避免大小写变体绕过。
	if err := CheckPlaceUrlToken("CITIES"); err == nil {
		t.Error("保留字校验必须大小写不敏感")
	}

	// 正常分站地址必须放行 —— 这一条同时是反向对照：
	// 若校验函数对任何输入都返回错误，上面几条断言会"假绿"。
	for _, ok := range []string{"siming", "xiamen-jdxjd", "hangzhou_2", "abc123"} {
		if err := CheckPlaceUrlToken(ok); err != nil {
			t.Errorf("正常分站地址 %q 不该被拒：%v", ok, err)
		}
	}

	// 空地址与非法字符必须被拒
	if err := CheckPlaceUrlToken(""); err == nil {
		t.Error("空地址必须被拒绝")
	}
	for _, bad := range []string{"siming/x", "siming x", "中文", "siming.html"} {
		if err := CheckPlaceUrlToken(bad); err == nil {
			t.Errorf("非法地址 %q 必须被拒绝", bad)
		}
	}
}

// TestSavePlaceChecksReservedToken 锁定「保留字校验真的接进了保存路径」。
//
// 光有 CheckPlaceUrlToken 这个函数不够：没有接线的话后台照样能建出
// 打不开的分站。这里断言 SavePlace 内部确实调用了它。
func TestSavePlaceChecksReservedToken(t *testing.T) {
	src := readFuncSourceByName(t, "place.go", "SavePlace")
	if !strings.Contains(src, "CheckPlaceUrlToken(") {
		t.Error("SavePlace 没有调用 CheckPlaceUrlToken：保留字分站会被建出来却永远 404")
	}
	// 校验必须在写库之前
	if strings.Index(src, "CheckPlaceUrlToken(") > strings.Index(src, "w.DB.Save(") {
		if strings.Index(src, "w.DB.Save(") > 0 {
			t.Error("保留字校验必须放在写库之前")
		}
	}
}

// TestPlaceReservedTokensCoverRewritePatterns 锁定保留字表与伪静态规则同步。
//
// 规则默认值在 provider/rewrite.go：PatternPlaceIndex=/cities、PatternTagIndex=/tags、
// PatternTag=/tag/{id}。这些一旦改了默认规则，保留字表必须跟着改，
// 否则分站会与固定路由抢同一段 URL。
func TestPlaceReservedTokensCoverRewritePatterns(t *testing.T) {
	rules := readFuncSourceByName(t, "rewrite.go", "buildRewritePattern")
	for _, want := range []string{"/cities", "/tags", "/tag/"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("rewrite.go 的默认规则里找不到 %s，断言锚点失效（规则已改？）", want)
		}
	}
	for _, word := range []string{"cities", "tags", "tag"} {
		if !PlaceReservedTokens[word] {
			t.Errorf("保留字表缺少 %q：它与固定路由冲突，分站取该名会 404", word)
		}
	}
}
