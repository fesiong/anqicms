package provider

import (
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
)

func newRobotsFallbackSite(t *testing.T) *Website {
	t.Helper()
	dir := t.TempDir()
	return &Website{
		PublicPath:    dir + string(os.PathSeparator),
		System:        &config.SystemConfig{BaseUrl: "https://example.com"},
		PluginSitemap: &config.PluginSitemapConfig{Type: "xml"},
	}
}

// TestGetRobotsFallsBackToDefaultWhenMissingOrBlank 锁住「后台看到的就是前台返回的」：
// 文件不存在或为空（历史上清空保存留下的 0 字节文件）时应返回默认生成内容，
// 而不是空串。
func TestGetRobotsFallsBackToDefaultWhenMissingOrBlank(t *testing.T) {
	w := newRobotsFallbackSite(t)
	want := BuildAutoRobots(w)
	if strings.TrimSpace(want) == "" {
		t.Fatal("默认 robots 内容不应为空，否则本用例空转")
	}

	if got := w.GetRobots(); got != want {
		t.Fatalf("文件不存在时应返回默认生成内容，实际 %q", got)
	}

	path := w.PublicPath + "robots.txt"
	for _, blank := range []string{"", "  \n\t"} {
		if err := os.WriteFile(path, []byte(blank), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := w.GetRobots(); got != want {
			t.Fatalf("空白文件 %q 应回退到默认生成内容，实际 %q", blank, got)
		}
	}

	custom := "User-agent: *\nDisallow: /private\n"
	if err := os.WriteFile(path, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := w.GetRobots(); got != custom {
		t.Fatalf("自定义内容应原样返回，实际 %q", got)
	}
}

// TestSaveRobotsBlankDeletesFileAndRestoresDefault 对应「Robots 内容清空后应触发默认生成」：
// 清空保存不能再写 0 字节文件，而是删除自定义文件、回退到动态生成。
func TestSaveRobotsBlankDeletesFileAndRestoresDefault(t *testing.T) {
	w := newRobotsFallbackSite(t)
	path := w.PublicPath + "robots.txt"

	custom := "User-agent: *\nDisallow: /private\n"
	if err := w.SaveRobots(custom); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != custom {
		t.Fatalf("非空内容应写入文件，实际 %q err=%v", got, err)
	}

	if err := w.SaveRobots("  \n"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("清空后应删除自定义文件（交回自动生成），实际 stat err=%v", err)
	}
	if got := w.GetRobots(); got != BuildAutoRobots(w) {
		t.Fatalf("清空后应得到默认生成内容，实际 %q", got)
	}

	// 文件本来就不存在时再次清空应幂等。
	if err := w.SaveRobots(""); err != nil {
		t.Fatalf("文件不存在时清空应成功，实际 %v", err)
	}
}

// TestSyncAutoRobotsFollowsCategorySwitch 对应「调整按类别拦截蜘蛛后 Robots 内容要更新」：
// 已保存的自动生成版 robots（内容等于旧默认值）应跟随新配置重写。
func TestSyncAutoRobotsFollowsCategorySwitch(t *testing.T) {
	w := newRobotsFallbackSite(t)
	oldAuto := BuildAutoRobots(w)
	path := w.PublicPath + "robots.txt"
	if err := os.WriteFile(path, []byte(oldAuto), 0o644); err != nil {
		t.Fatal(err)
	}

	w.System.SpiderBanKinds = []string{library.SpiderKindTrain}
	if err := w.SyncAutoRobots(oldAuto); err != nil {
		t.Fatal(err)
	}

	want := BuildAutoRobots(w)
	if want == oldAuto {
		t.Fatal("前置条件失败：改类别后默认 robots 应发生变化")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("自动生成版 robots 未跟随配置更新：got %q want %q", got, want)
	}
	if !strings.Contains(string(got), "GPTBot") || !strings.Contains(string(got), "Disallow: /") {
		t.Fatalf("新内容应包含训练类拦截分组：%q", got)
	}
}

// TestSyncAutoRobotsLeavesCustomContentAlone 保护用户手写规则不被开关覆盖。
func TestSyncAutoRobotsLeavesCustomContentAlone(t *testing.T) {
	w := newRobotsFallbackSite(t)
	oldAuto := BuildAutoRobots(w)
	path := w.PublicPath + "robots.txt"
	custom := "User-agent: *\nDisallow: /admin\n"
	if err := os.WriteFile(path, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}

	w.System.SpiderBanKinds = []string{library.SpiderKindTrain}
	if err := w.SyncAutoRobots(oldAuto); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != custom {
		t.Fatalf("用户自定义 robots 不应被开关覆盖，实际 %q", got)
	}
}

// TestSyncAutoRobotsRemovesBlankFileAndToleratesMissing 锁住旧空文件清理与无文件场景。
func TestSyncAutoRobotsRemovesBlankFileAndToleratesMissing(t *testing.T) {
	w := newRobotsFallbackSite(t)
	oldAuto := BuildAutoRobots(w)
	path := w.PublicPath + "robots.txt"
	if err := os.WriteFile(path, []byte(" \n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := w.SyncAutoRobots(oldAuto); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("空白文件应被清掉交回动态生成，stat err=%v", err)
	}

	// 没有本地文件时不应新建：动态生成本来就会跟随配置。
	if err := w.SyncAutoRobots(oldAuto); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("无文件时不应写入快照，stat err=%v", err)
	}
}
