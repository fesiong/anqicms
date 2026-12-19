package middleware

// 启动失败处理的 middleware 侧护栏：
//   - 全部站点失败时必须 503（业务与 /__startup 都是 503），响应体列出失败站点；
//   - 启动页在 failed / degraded 阶段分别给出正确标题、失败站点列表与提示语。

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"kandaoni.com/anqicms/provider"
)

func TestStartupGateAllSitesFailedReturns503WithFailedSites(t *testing.T) {
	app := newStartupGateApp()

	// 收尾：复位进程级启动状态（阶段落回 idle），避免污染同包其它用例。
	// 不能只调用 FinishStartup(false)：那会把阶段留成 ready，导致后续
	// BeginStartup 的 Idle→Running CAS 失败。
	defer provider.ResetStartupStateForTest()

	provider.ResetStartupStateForTest()
	provider.BeginStartup()
	provider.BeginSiteMigrationRound(2)
	provider.RecordStartupFailedSite(1, "主站", "Error 1071: Specified key was too long")
	provider.RecordStartupFailedSite(2, "二号站", "Error 1071: Specified key was too long")
	provider.FinishStartup(false)

	// 业务请求：503，不能被执行。
	rec := doRequest(app, "/hello", "application/json")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("全部站点失败时业务请求应 503，实际 %d（body=%s）", rec.Code, rec.Body.String())
	}
	var snap provider.StartupSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("JSON 请求应返回启动快照：%v（body=%s）", err, rec.Body.String())
	}
	if snap.Phase != "failed" || snap.Ready {
		t.Fatalf("快照应报 failed/未就绪：%+v", snap)
	}
	if len(snap.FailedSites) != 2 {
		t.Fatalf("快照应列出 2 个失败站点：%+v", snap.FailedSites)
	}
	if strings.Contains(snap.Message, "服务已就绪") {
		t.Fatalf("全部失败时文案不能报就绪：%q", snap.Message)
	}

	// 就绪探针：503（负载均衡不会把没有任何可用站点的节点当健康节点）。
	rec = doRequest(app, provider.StartupStatusPath, "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("全部站点失败时 /__startup 应 503，实际 %d（body=%s）", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("/__startup 不是合法 JSON：%v（body=%s）", err, rec.Body.String())
	}
	if snap.Phase != "failed" || snap.Ready || len(snap.FailedSites) != 2 {
		t.Fatalf("/__startup 快照不对：%+v", snap)
	}

	// HTML 页面：展示失败站点列表与修复提示。
	rec = doRequest(app, "/hello", "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("HTML 请求应 503，实际 %d", rec.Code)
	}
	page := rec.Body.String()
	for _, want := range []string{"站点初始化失败", "主站", "二号站", "Error 1071", "修复后重启"} {
		if !strings.Contains(page, want) {
			t.Fatalf("启动页缺少 %q：%s", want, page)
		}
	}
}

func TestStartupPageShowsFailedSitesForDegraded(t *testing.T) {
	snap := provider.StartupSnapshot{
		Phase:    "degraded",
		Ready:    true,
		Total:    2,
		Servable: 1,
		Message:  "站点初始化完成：1 个站点可正常访问，1 个站点初始化失败（失败站点保持 503），请查看日志修复后重启",
		FailedSites: []provider.StartupFailedSite{
			{Id: 2, Name: "二号站<script>alert(1)</script>", Reason: "Error 1071: Specified key was too long"},
		},
	}
	page := startupPage(snap)
	for _, want := range []string{
		"部分站点初始化失败",
		"其余站点不受影响，可正常访问",
		"二号站&lt;script&gt;alert(1)&lt;/script&gt;",
		"Error 1071",
		"#2「",
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("degraded 启动页缺少 %q：%s", want, page)
		}
	}
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Fatal("失败站点名称必须经过 HTML 转义")
	}
}
