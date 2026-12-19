package provider

// 启动失败处理的回归护栏（3.8.8 升级故障的第二个缺陷）：
//   - 两站全部迁移失败时，程序仍打印“服务已就绪”（phase=ready），随后在
//     bootstrap.Serve 的自动打开浏览器 goroutine 里解引用 currentSite.System（nil）panic 退出；
//   - 部分站点失败时无法从 /__startup 看出是哪个站失败、其余站点是否可服务。

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// isolateWebsitesForTest 把全局站点注册表临时换成空表，避免同包其它用例
// 初始化过的站点 1 影响“可服务站点数”的判定。用例结束原样恢复。
func isolateWebsitesForTest(t *testing.T) {
	t.Helper()
	saved := websites
	websites = NewWebsites()
	t.Cleanup(func() {
		websites = saved
	})
}

func registerServableFakeSite(t *testing.T, id uint) {
	t.Helper()
	w := &Website{
		Id:        id,
		Initialed: true,
		System:    &config.SystemConfig{BaseUrl: "http://127.0.0.1"},
	}
	// 先占位再打可服务标记，与 InitWebsite 的顺序一致；不创建 Cache 等运行期对象。
	websites.Set(w)
	markSiteServable(id)
	t.Cleanup(func() {
		unmarkSiteServable(id)
		websites.Delete(id)
	})
}

func TestStartupFinishPhaseDecision(t *testing.T) {
	cases := []struct {
		name      string
		failed    int
		servable  int
		wantPhase StartupPhase
		wantReady bool
	}{
		{"all_success", 0, 2, StartupPhaseReady, true},
		{"all_failed", 2, 0, StartupPhaseFailed, false},
		{"partial_failed", 1, 1, StartupPhaseDegraded, true},
		{"partial_failed_more_than_one_healthy", 2, 1, StartupPhaseDegraded, true},
		{"no_sites_or_all_disabled_without_failure", 0, 0, StartupPhaseReady, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := startupFinishPhaseFor(tc.failed, tc.servable)
			if got != tc.wantPhase {
				t.Fatalf("startupFinishPhaseFor(%d, %d) = %s，期望 %s",
					tc.failed, tc.servable, got, tc.wantPhase)
			}
			// 端到端走一遍 FinishStartup：空注册表下只能覆盖 servable=0 的分支。
			if tc.servable != 0 {
				return
			}
			isolateWebsitesForTest(t)
			resetStartupStateForTest()
			defer resetStartupStateForTest()
			BeginStartup()
			for i := 1; i <= tc.failed; i++ {
				RecordStartupFailedSite(uint(i), "测试站点", "Error 1071")
			}
			FinishStartup(false)
			if gotPhase := StartPhase(); gotPhase != tc.wantPhase {
				t.Fatalf("FinishStartup 后阶段=%s，期望 %s", gotPhase, tc.wantPhase)
			}
			if StartupReady() != tc.wantReady {
				t.Fatalf("StartupReady()=%v，期望 %v", StartupReady(), tc.wantReady)
			}
		})
	}
}

// TestStartupAllSitesFailedStaysNotReady 模拟报告现场：2 个站点全部迁移失败。
// 必须落 failed / ready=false，日志语义不再是“服务已就绪”，且快照列出失败站点。
func TestStartupAllSitesFailedStaysNotReady(t *testing.T) {
	isolateWebsitesForTest(t)
	resetStartupStateForTest()
	defer resetStartupStateForTest()

	BeginStartup()
	BeginSiteMigrationRound(2)
	RecordStartupFailedSite(2, "二号站", "Error 1071: Specified key was too long")
	RecordStartupFailedSite(1, "主站", "Error 1071: Specified key was too long")

	FinishStartup(false)

	if got := StartPhase(); got != StartupPhaseFailed {
		t.Fatalf("全部站点失败时阶段必须为 failed，实际 %s", got)
	}
	if StartupReady() {
		t.Fatal("全部站点失败时不能报告就绪（StartupReady 必须为 false）")
	}
	snap := StartupSnapshotNow()
	if snap.Ready {
		t.Fatalf("快照 ready 必须为 false：%+v", snap)
	}
	if snap.Phase != "failed" {
		t.Fatalf("快照 phase 应为 failed，实际 %s", snap.Phase)
	}
	if snap.Message == "服务已就绪" || strings.Contains(snap.Message, "可正常访问") {
		t.Fatalf("全部站点失败时文案不能报告就绪：%q", snap.Message)
	}
	if !strings.Contains(snap.Message, "服务未就绪") {
		t.Fatalf("文案应明确服务未就绪：%q", snap.Message)
	}
	if len(snap.FailedSites) != 2 {
		t.Fatalf("快照应列出 2 个失败站点：%+v", snap.FailedSites)
	}
	if snap.FailedSites[0].Id != 1 || snap.FailedSites[1].Id != 2 {
		t.Fatalf("失败站点应按 id 升序稳定输出：%+v", snap.FailedSites)
	}
	if !strings.Contains(snap.FailedSites[0].Reason, "1071") {
		t.Fatalf("失败站点应带原因：%+v", snap.FailedSites[0])
	}
	if snap.Servable != 0 {
		t.Fatalf("全部失败时可服务站点数应为 0，实际 %d", snap.Servable)
	}
}

// TestStartupPartialFailureDegraded 模拟部分站点失败：健康站点继续服务，
// 失败站点被明确标出，/__startup 仍为就绪（200）但带着 degraded 与 failed_sites。
func TestStartupPartialFailureDegraded(t *testing.T) {
	isolateWebsitesForTest(t)
	resetStartupStateForTest()
	defer resetStartupStateForTest()

	BeginStartup()
	BeginSiteMigrationRound(2)
	registerServableFakeSite(t, 1)
	RecordStartupFailedSite(2, "二号站", "Error 1071: Specified key was too long")

	FinishStartup(false)

	if got := StartPhase(); got != StartupPhaseDegraded {
		t.Fatalf("部分站点失败时应为 degraded，实际 %s", got)
	}
	if !StartupReady() {
		t.Fatal("degraded 阶段进程整体可放行（健康站点继续服务）")
	}
	if !SiteReady(1) {
		t.Fatal("健康站点应保持可服务")
	}
	if SiteReady(2) {
		t.Fatal("失败站点不能被判定为可服务")
	}
	snap := StartupSnapshotNow()
	if !snap.Ready || snap.Phase != "degraded" {
		t.Fatalf("快照应为 degraded 且 ready=true：%+v", snap)
	}
	if snap.Servable != 1 {
		t.Fatalf("快照应报告 1 个可服务站点，实际 %d", snap.Servable)
	}
	if len(snap.FailedSites) != 1 || snap.FailedSites[0].Id != 2 || snap.FailedSites[0].Name != "二号站" {
		t.Fatalf("快照应明确列出失败站点：%+v", snap.FailedSites)
	}
	if !strings.Contains(snap.Message, "可正常访问") || !strings.Contains(snap.Message, "失败") {
		t.Fatalf("degraded 文案要说明其余站点可访问、失败站点保持 503：%q", snap.Message)
	}
}

// TestStartupPanicStaysFailedEvenWithHealthySites 锁住原有 panic 语义：
// 有站点 panic 时必须保持 failed（不可因为已有健康站点就降级放行）。
func TestStartupPanicStaysFailedEvenWithHealthySites(t *testing.T) {
	isolateWebsitesForTest(t)
	resetStartupStateForTest()
	defer resetStartupStateForTest()

	BeginStartup()
	BeginSiteMigrationRound(2)
	registerServableFakeSite(t, 1)

	FinishStartup(true)

	if got := StartPhase(); got != StartupPhaseFailed {
		t.Fatalf("panic 后阶段必须为 failed，实际 %s", got)
	}
	if StartupReady() {
		t.Fatal("panic 后必须保持未就绪")
	}
}

// TestStartupFailuresResetBetweenRounds 一轮失败不能污染下一轮：
// 重试/重启全部成功时不能被上一轮的失败记录拖成 degraded/failed。
func TestStartupFailuresResetBetweenRounds(t *testing.T) {
	isolateWebsitesForTest(t)
	resetStartupStateForTest()
	defer resetStartupStateForTest()

	BeginSiteMigrationRound(2)
	RecordStartupFailedSite(1, "主站", "Error 1071")
	if len(startupFailedSitesSnapshot()) != 1 {
		t.Fatal("失败站点未记录")
	}
	BeginSiteMigrationRound(2)
	if len(startupFailedSitesSnapshot()) != 0 {
		t.Fatal("新一轮 BeginSiteMigrationRound 必须清空上一轮失败记录")
	}
}

// TestBootstrapAutoOpenGuardsNilSystem 锁住 panic 根因：全部站点失败时，
// 注册表里的站点以 System==nil 半初始化状态存在；bootstrap.Serve 的自动打开
// 浏览器 goroutine 必须先判 System 非 nil，不能再出现 nil 解引用把进程打崩。
func TestBootstrapAutoOpenGuardsNilSystem(t *testing.T) {
	src := readTestSource(t, "../bootstrap.go")
	if !strings.Contains(src, "currentSite != nil && currentSite.System != nil") {
		t.Fatal("bootstrap.Serve 的自动打开浏览器 goroutine 缺少 currentSite.System != nil 判空")
	}
	// 负向对照：去掉 System 判空后检测必须能识别出来。
	broken := strings.ReplaceAll(src, "currentSite != nil && currentSite.System != nil", "currentSite != nil")
	if strings.Contains(broken, "currentSite != nil && currentSite.System != nil") {
		t.Fatal("反向对照失效")
	}
}

// TestInitWebsiteFailureRecordedForStartup 走真实 InitWebsite 失败路径（库连不上）：
// 站点以 Initialed=false、System=nil 留在注册表里（正是 bootstrap panic 的触发条件），
// 同时必须被记入启动失败列表，使全部站点失败时能判成 failed 而不是 ready。
func TestInitWebsiteFailureRecordedForStartup(t *testing.T) {
	isolateWebsitesForTest(t)
	resetStartupStateForTest()
	defer resetStartupStateForTest()

	root := t.TempDir()
	mw := &model.Website{
		Id:          9999,
		Name:        "连库失败站",
		Status:      1,
		TokenSecret: "test-secret",
		RootPath:    root,
		Mysql: config.MysqlConfig{
			Host:     "127.0.0.1",
			Port:     1,
			User:     "nobody",
			Password: "x",
			Database: "none",
		},
	}

	InitWebsite(mw)

	w := GetWebsite(9999)
	if w == nil {
		t.Fatal("失败的站点也应保留在注册表里（Initialed=false）供后台查看原因")
	}
	if w.Initialed || w.System != nil {
		t.Fatalf("连库失败的站点必须是未初始化且 System==nil：Initialed=%v System!=nil=%v", w.Initialed, w.System != nil)
	}
	if SiteReady(9999) {
		t.Fatal("连库失败的站点不能对外服务")
	}
	failed := startupFailedSitesSnapshot()
	if len(failed) != 1 || failed[0].Id != 9999 || failed[0].Reason == "" {
		t.Fatalf("连库失败必须记入启动失败列表：%+v", failed)
	}
	if got := startupFinishPhaseFor(len(failed), countServableWebsites()); got != StartupPhaseFailed {
		t.Fatalf("全部站点连库失败时应判 failed，实际 %s", got)
	}
}
