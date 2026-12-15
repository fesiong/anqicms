package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// TestCacheHostDirKeepsMainHostLegacyPath 锁定缓存 host 维度的目录口径：
// 主域与移动主域必须返回空目录（历史路径不变，存量缓存不失效），
// 其它 host（城市分站子域）必须返回非空且互不相同。
func TestCacheHostDirKeepsMainHostLegacyPath(t *testing.T) {
	w := &Website{
		Host: "www.example.com",
		System: &config.SystemConfig{
			BaseUrl:   "https://www.example.com/",
			MobileUrl: "https://m.example.com/",
		},
	}

	if got := w.cacheHostDir("www.example.com"); got != "" {
		t.Errorf("主域应返回空目录（保持历史缓存路径），实际 %q", got)
	}
	if got := w.cacheHostDir("m.example.com"); got != "" {
		t.Errorf("移动主域应返回空目录，实际 %q", got)
	}
	if got := w.cacheHostDir("localhost"); got != "" {
		t.Errorf("localhost 应返回空目录，实际 %q", got)
	}

	sub := w.cacheHostDir("siming.example.com")
	if sub == "" {
		t.Fatal("分站子域必须返回独立目录，否则与主站首页写同一个缓存文件")
	}
	if other := w.cacheHostDir("shenyang.example.com"); other == sub {
		t.Errorf("不同分站的缓存目录必须不同，两者都是 %q", sub)
	}
	// 清洗后可能同名（a_b.com / a-b.com），靠短哈希区分
	if a, b := w.cacheHostDir("a_b.example.com"), w.cacheHostDir("a-b.example.com"); a == b {
		t.Errorf("清洗后同名的 host 必须靠哈希区分，两者都是 %q", a)
	}
	// 目录名不能带路径分隔符等危险字符
	if strings.ContainsAny(sub, "/\\") {
		t.Errorf("缓存目录名不得包含路径分隔符：%q", sub)
	}
}

// TestCacheHtmlDataIsolatesHostsBetweenSubdomainAndMainSite 锁定核心行为：
// 主站首页与分站首页路径相同（/），必须落到不同文件。
//
// 这正是城市分站上线前的隐形地雷：主站首页写 cache/pc/index.html，
// 分站首页（子域）也写 cache/pc/index.html —— 后写的覆盖先写的，
// 而且只在命中缓存时显形（主站首页突然变成某个分站的内容）。
func TestCacheHtmlDataIsolatesHostsBetweenSubdomainAndMainSite(t *testing.T) {
	dir := t.TempDir()
	w := &Website{
		Host:      "www.example.com",
		CachePath: dir + string(os.PathSeparator),
		System: &config.SystemConfig{
			BaseUrl: "https://www.example.com/",
		},
	}

	mainBody := []byte("<html>main site</html>")
	subBody := []byte("<html>siming subsite</html>")

	if err := w.CacheHtmlData("/", "", false, mainBody, "www.example.com"); err != nil {
		t.Fatalf("写主站缓存失败：%v", err)
	}
	if err := w.CacheHtmlData("/", "", false, subBody, "siming.example.com"); err != nil {
		t.Fatalf("写分站缓存失败：%v", err)
	}

	// 主域落历史路径
	mainFile := filepath.Join(dir, "pc", "index.html")
	got, err := os.ReadFile(mainFile)
	if err != nil {
		t.Fatalf("主站缓存未落在历史路径 %s：%v", mainFile, err)
	}
	if string(got) != string(mainBody) {
		t.Errorf("主站缓存内容被覆盖：期望 %q，实际 %q", mainBody, got)
	}

	// 分站落在自己的目录
	subDir := w.cacheHostDir("siming.example.com")
	if subDir == "" {
		t.Fatal("分站未获得独立缓存目录")
	}
	subFile := filepath.Join(dir, "pc", subDir, "index.html")
	got, err = os.ReadFile(subFile)
	if err != nil {
		t.Fatalf("分站缓存未落在独立目录 %s：%v", subFile, err)
	}
	if string(got) != string(subBody) {
		t.Errorf("分站缓存内容不对：期望 %q，实际 %q", subBody, got)
	}

	// 反向对照：如果 host 维度被去掉，两个站会写同一个文件，主站内容必然被覆盖。
	if string(got) == string(mainBody) {
		t.Error("分站与主站缓存内容相同，说明 host 维度没有生效")
	}
}
