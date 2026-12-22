package geomonitor

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestNormalizeQuestionCollapsesWhitespaceAndLowercases(t *testing.T) {
	cases := map[string]string{
		"  Hello   世界！  ": "hello 世界！",
		"WHAT is GEO":     "what is geo",
		"a　　b　c":          "a b c",
		"换行\n\t折叠":        "换行 折叠",
	}
	for in, want := range cases {
		if got := NormalizeQuestion(in); got != want {
			t.Errorf("NormalizeQuestion(%q) = %q, want %q", in, got, want)
		}
	}
}

// 反向对照：若规范化不去折叠空白 / 不去大小写，下面两条不同原文应得到相同 hash。
func TestNormalizeQuestionHashIgnoresSpacingAndCase(t *testing.T) {
	a := QuestionHash("What  is   GEO")
	b := QuestionHash("what is geo")
	if a != b {
		t.Errorf("空白折叠 / 大小写规范化失效：%s != %s", a, b)
	}
	c := QuestionHash("完全不同的问题")
	if c == a {
		t.Error("不同文本不应碰撞出相同 hash")
	}
	if len(a) != 64 {
		t.Errorf("question_hash 长度 = %d, want 64", len(a))
	}
}

func TestNormalizeCitationHost(t *testing.T) {
	cases := map[string]string{
		"  WWW.Example.COM.": "example.com",
		"www.example.com":    "example.com",
		"example.com":        "example.com",
		"WWW.www.x.cn":       "www.x.cn", // 只去掉恰好一个 www.
	}
	for in, want := range cases {
		if got := NormalizeCitationHost(in); got != want {
			t.Errorf("NormalizeCitationHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeHostAcceptsBareAndURL(t *testing.T) {
	got, err := NormalizeHost("https://WWW.Example.com:443/path")
	if err != nil {
		t.Fatalf("URL host 提取失败: %v", err)
	}
	if got != "example.com" {
		t.Errorf("got %q, want example.com", got)
	}
	got, err = NormalizeHost("Example.COM")
	if err != nil {
		t.Fatalf("裸 host 归一失败: %v", err)
	}
	if got != "example.com" {
		t.Errorf("got %q, want example.com", got)
	}
}

func TestNormalizeHostRejectsInvalid(t *testing.T) {
	invalid := []string{"", "   ", "https://", "ftp://example.com", "中文域名.cn", "example.com/a"}
	for _, in := range invalid {
		if _, err := NormalizeHost(in); err == nil {
			t.Errorf("NormalizeHost(%q) 应返回 error", in)
		}
	}
}

func TestNormalizeURLNormalization(t *testing.T) {
	cases := []struct {
		in       string
		wantURL  string
		wantHost string
	}{
		{
			"https://WWW.Example.com:443/A/?b=2&a=1#frag",
			"https://www.example.com/A?b=2&a=1",
			"example.com",
		},
		{
			"http://example.com",
			"http://example.com/",
			"example.com",
		},
		{
			"https://example.com/blog/post/",
			"https://example.com/blog/post",
			"example.com",
		},
		{
			"https://example.com:8080/?x=1",
			"https://example.com:8080/?x=1",
			"example.com",
		},
		{
			"HTTP://Example.COM/?",
			"http://example.com/",
			"example.com",
		},
	}
	for _, c := range cases {
		norm, hash, host, err := NormalizeURL(c.in)
		if err != nil {
			t.Errorf("NormalizeURL(%q) 报错: %v", c.in, err)
			continue
		}
		if norm != c.wantURL {
			t.Errorf("NormalizeURL(%q) = %q, want %q", c.in, norm, c.wantURL)
		}
		if host != c.wantHost {
			t.Errorf("host = %q, want %q", host, c.wantHost)
		}
		// urlHash 必须是归一化 URL 的 sha256 小写 hex。
		sum := sha256.Sum256([]byte(norm))
		wantHash := hex.EncodeToString(sum[:])
		if hash != wantHash {
			t.Errorf("urlHash = %q, want %q", hash, wantHash)
		}
	}
}

// 反向对照：normalized URL 不剥离 www.，因此 www.example.com/x 与 example.com/x
// 必须得到不同的 normalized 与 urlHash；只有返回的 host 字段会剥 www. 用于归属匹配。
func TestNormalizeURLKeepsWWW(t *testing.T) {
	wwwNorm, wwwHash, wwwHost, err := NormalizeURL("https://www.example.com/x")
	if err != nil {
		t.Fatal(err)
	}
	bareNorm, bareHash, bareHost, err := NormalizeURL("https://example.com/x")
	if err != nil {
		t.Fatal(err)
	}
	if wwwNorm != "https://www.example.com/x" {
		t.Errorf("normalized 应保留 www.，got %q", wwwNorm)
	}
	if wwwNorm == bareNorm || wwwHash == bareHash {
		t.Error("www 与非 www 的 normalized/urlHash 不应相同（www. 被错误剥离）")
	}
	if wwwHost != "example.com" || bareHost != "example.com" {
		t.Errorf("host 字段应剥 www.：www=%q bare=%q", wwwHost, bareHost)
	}
}

func TestNormalizeURLRejects(t *testing.T) {
	invalid := []string{"", "   ", "ftp://example.com", "javascript:alert(1)", "https://中文域名.cn/"}
	for _, in := range invalid {
		if _, _, _, err := NormalizeURL(in); err == nil {
			t.Errorf("NormalizeURL(%q) 应返回 error", in)
		}
	}
}

func TestOwnedDomainSetExactMatch(t *testing.T) {
	owned := BuildOwnedDomainSet("https://example.com", []string{"www.example.cn", "shop.example.net"}, nil)

	// 精确命中（含 www. 归一化后命中）。
	hit := []string{"example.com", "www.example.com", "example.cn", "www.example.cn", "shop.example.net"}
	for _, h := range hit {
		if !IsOwnDomain(h, owned) {
			t.Errorf("IsOwnDomain(%q) 应判为自有", h)
		}
	}

	// 反向对照：改成包含 / 后缀匹配会把下面这些误判为自有，必须全部 false。
	miss := []string{
		"evil-example.com",
		"example.com.evil.com",
		"sub.example.com",
		"notexample.com",
		"example.cn.evil.com",
		"example.net",
	}
	for _, h := range miss {
		if IsOwnDomain(h, owned) {
			t.Errorf("IsOwnDomain(%q) 不应判为自有（精确匹配被破坏）", h)
		}
	}

	if IsOwnDomain("example.com", nil) {
		t.Error("空集合不应判为自有")
	}
}

func TestBuildOwnedDomainSetSkipsInvalid(t *testing.T) {
	owned := BuildOwnedDomainSet("", []string{"", "   ", "ftp://bad.com", "中文.cn"}, []string{"place.example.org"})
	if !IsOwnDomain("place.example.org", owned) {
		t.Error("合法分站 host 应进入集合")
	}
	if IsOwnDomain("bad.com", owned) {
		t.Error("非法条目不应进入集合")
	}
}
