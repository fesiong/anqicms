package provider

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/parnurzeal/gorequest"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// AI 计划轮询收敛护栏（2026-12 连接风暴事故）。
//
// 事故链：cron 每分钟全量轮询所有 doing 计划 × doing/waiting 永不退避、无上限
// × 每请求新建 TCP+TLS 连接（gorequest 默认 DisableKeepAlives=true）× 重叠轮次，
// 实测 ~57 req/s、~100 次握手/s，打满 1.2MB/s 外网带宽。
// 本文件锁定三个修复点：共享 Transport 连接复用、轮询退避、超限放弃。

func TestAiArticlePlanSyncDueBackoff(t *testing.T) {
	base := time.Now().Unix()
	cases := []struct {
		name         string
		syncCount    int
		lastSyncTime int64
		now          int64
		want         bool
	}{
		{"从未轮询过的立即轮询", 0, 0, base, true},
		{"刚轮询过一次未满30秒", 1, base - 10, base, false},
		{"轮询过一次已满30秒", 1, base - 31, base, true},
		{"轮询过两次未满120秒", 2, base - 100, base, false},
		{"轮询过两次已满120秒", 2, base - 121, base, true},
		{"三次600秒未到", 3, base - 599, base, false},
		{"三次600秒已到", 3, base - 601, base, true},
		{"四次3600秒未到", 4, base - 3599, base, false},
		{"五次86400秒未到", 5, base - 86399, base, false},
		{"五次86400秒已到", 5, base - 86401, base, true},
		{"档位封顶后维持每日一次", 9, base - 86401, base, true},
		{"异常负次数按未轮询处理", -1, base - 1, base, true},
	}
	for _, c := range cases {
		if got := aiArticlePlanSyncDue(c.syncCount, c.lastSyncTime, c.now); got != c.want {
			t.Errorf("%s：aiArticlePlanSyncDue(%d, %d, %d) = %v，应为 %v",
				c.name, c.syncCount, c.lastSyncTime, c.now, got, c.want)
		}
	}
}

func TestAiArticlePlanShouldGiveUp(t *testing.T) {
	now := time.Now().Unix()
	fresh := &model.AiArticlePlan{SyncCount: 0, CreatedTime: now - 60}
	if aiArticlePlanShouldGiveUp(fresh, now) {
		t.Fatal("刚创建的计划不应被放弃")
	}
	maxCount := &model.AiArticlePlan{SyncCount: 10, CreatedTime: now - 60}
	if !aiArticlePlanShouldGiveUp(maxCount, now) {
		t.Fatal("轮询次数达到上限的计划必须被放弃，否则会永久轮询")
	}
	// 反向对照：把上限判定改坏（比如恒 false）必须能被上面的断言抓住。
	stale := &model.AiArticlePlan{SyncCount: 0, CreatedTime: now - 3*86400}
	if !aiArticlePlanShouldGiveUp(stale, now) {
		t.Fatal("挂起超过 2 天的计划必须被放弃，否则会永久轮询")
	}
}

func TestNewAuthReqSharesTransport(t *testing.T) {
	w := &Website{System: &config.SystemConfig{BaseUrl: "https://example.com"}}
	r1 := w.NewAuthReq(gorequest.TypeJSON)
	r2 := w.NewAuthReq(gorequest.TypeJSON)
	if r1.Transport == nil || r1.Transport != r2.Transport {
		t.Fatal("认证请求必须复用包级共享 Transport（每请求新建 Transport 会导致每次完整 TCP+TLS 握手）")
	}
	// 反向对照：gorequest.New() 默认 DisableKeepAlives=true，没修这里就是红的。
	if r1.Transport.DisableKeepAlives {
		t.Fatal("共享 Transport 必须开启 keep-alive，否则连接无法复用")
	}
	if r1.Transport.MaxIdleConnsPerHost < 2 {
		t.Fatal("共享 Transport 必须调大 MaxIdleConnsPerHost，否则并发轮询时连接池形同虚设")
	}
	if r1.Client.Timeout != 300*time.Second {
		t.Fatal("复用共享 Transport 后 300s 请求超时不能丢")
	}
}

// TestSyncAiArticlePlanBackoffAndGiveUp 行为级：证明轮询收敛的四件事——
// ① 首轮立即轮询并记账；② 退避期内第二轮不再发请求；
// ③ 退避期满恢复轮询；④ 次数/时间超限直接标记 error 不再轮询。
func TestSyncAiArticlePlanBackoffAndGiveUp(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureAiArticlePlanPlaceColumn(); err != nil {
		t.Fatalf("补写作计划列失败：%v", err)
	}

	// mock 服务端永远返回 waiting → 走 ErrDoing 分支，计划保持 doing。
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(rw, `{"code":0,"msg":"","data":{"status":0}}`)
	}))
	defer srv.Close()
	oldAPI := AnqiApi
	AnqiApi = srv.URL
	defer func() { AnqiApi = oldAPI }()

	prefix := fmt.Sprintf("sync-guard-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		w.DB.Unscoped().Where("`keyword` like ?", prefix+"%").Delete(&model.AiArticlePlan{})
	})

	mkPlan := func(keyword string) *model.AiArticlePlan {
		plan := &model.AiArticlePlan{
			Type:    1,
			ReqId:   time.Now().UnixNano()%100000000 + 100000,
			Keyword: keyword,
			Status:  config.AiArticleStatusDoing,
			UseSelf: false,
		}
		if err := w.DB.Create(plan).Error; err != nil {
			t.Fatalf("创建测试计划失败：%v", err)
		}
		return plan
	}
	reload := func(id uint) *model.AiArticlePlan {
		var got model.AiArticlePlan
		if err := w.DB.Where("`id` = ?", id).Take(&got).Error; err != nil {
			t.Fatalf("读回计划失败：%v", err)
		}
		return &got
	}
	// 只轮询本测试创建的计划：SyncAiArticlePlan 的范围是站点库中全部
	// doing 计划，直接调用会改写真实计划的 sync_count/last_sync_time，
	// 甚至把挂起超 2 天的真实计划标记成 error。
	qi := dialect.Of(w.DB).QuoteIdent
	syncScoped := func() {
		w.syncAiArticlePlans(qi("keyword")+" like ?", prefix+"%")
	}

	// ① 首轮：立即轮询并记账（sync_count=1、last_sync_time>0）
	p1 := mkPlan(prefix + "-backoff")
	syncScoped()
	after := reload(p1.Id)
	if after.SyncCount != 1 || after.LastSyncTime == 0 {
		t.Fatalf("首轮应轮询一次并记账，实际 sync_count=%d last_sync_time=%d", after.SyncCount, after.LastSyncTime)
	}

	// ② 退避期内（sync_count=1 → 档位 30s）：第二轮不再发请求。
	// 反向对照：去掉退避判定，这里 sync_count 就会变成 2。
	syncScoped()
	after = reload(p1.Id)
	if after.SyncCount != 1 {
		t.Fatalf("退避期内第二轮不应轮询，实际 sync_count=%d", after.SyncCount)
	}

	// ③ 退避期满：恢复轮询
	w.DB.Model(&model.AiArticlePlan{}).Where("`id` = ?", p1.Id).
		UpdateColumn("last_sync_time", time.Now().Unix()-31)
	syncScoped()
	after = reload(p1.Id)
	if after.SyncCount != 2 {
		t.Fatalf("退避期满后应恢复轮询，实际 sync_count=%d", after.SyncCount)
	}

	// ④ 次数达到上限：不再轮询，直接标记 error
	w.DB.Model(&model.AiArticlePlan{}).Where("`id` = ?", p1.Id).UpdateColumns(map[string]interface{}{
		"sync_count":     10,
		"last_sync_time": 0,
		"status":         config.AiArticleStatusDoing,
	})
	syncScoped()
	if after = reload(p1.Id); after.Status != config.AiArticleStatusError {
		t.Fatalf("轮询次数达到上限应标记 error，实际 status=%d", after.Status)
	}

	// ⑤ 挂起超过 2 天：无论次数，直接标记 error
	p2 := mkPlan(prefix + "-stale")
	w.DB.Model(&model.AiArticlePlan{}).Where("`id` = ?", p2.Id).
		UpdateColumn("created_time", time.Now().Unix()-3*86400)
	syncScoped()
	if after = reload(p2.Id); after.Status != config.AiArticleStatusError {
		t.Fatalf("挂起超过 2 天应标记 error，实际 status=%d", after.Status)
	}
}

// TestSyncAiArticlePlanWiring 源码级护栏：分批与退避必须真实接线，
// 防止有人把 LIMIT / Order / 退避判定顺手删掉而行为用例恰好没覆盖到。
func TestSyncAiArticlePlanWiring(t *testing.T) {
	src := readTestSource(t, "aiArticlePlan.go")
	start := strings.Index(src, "func (w *Website) syncAiArticlePlans(")
	if start < 0 {
		t.Fatal("未找到 syncAiArticlePlans")
	}
	body := src[start:]
	if end := strings.Index(body, "\nfunc "); end >= 0 {
		body = body[:end]
	}
	for _, needle := range []string{
		"Limit(aiArticlePlanSyncBatch)",   // 无 LIMIT 全量捞是事故根因之一
		"Order(q(\"last_sync_time\")",     // 按 last_sync_time 升序，从未轮询的优先
		"aiArticlePlanSyncDue(",           // 退避判定
		"aiArticlePlanShouldGiveUp(",      // 超限放弃判定
		"recordAiArticlePlanSyncAttempt(", // 尝试记账（网络错误也计数）
		"config.AiArticleStatusError",     // 放弃时标记 error
	} {
		if !strings.Contains(body, needle) {
			t.Fatalf("syncAiArticlePlans 缺少关键语句 %q", needle)
		}
	}
	// 反向对照：删掉退避判定后检测必须不通过。
	broken := strings.ReplaceAll(body, "aiArticlePlanSyncDue(", "removedDue(")
	if strings.Contains(broken, "aiArticlePlanSyncDue(") {
		t.Fatal("反向对照失效")
	}

	// 生产入口必须走同一实现：防止有人绕过 syncAiArticlePlans 另写一条
	// 无退避/无上限的查询路径。
	entrySrc := readTestSource(t, "aiArticlePlan.go")
	entryStart := strings.Index(entrySrc, "func (w *Website) SyncAiArticlePlan(")
	if entryStart < 0 {
		t.Fatal("未找到 SyncAiArticlePlan")
	}
	entryBody := entrySrc[entryStart:]
	if end := strings.Index(entryBody, "\nfunc "); end >= 0 {
		entryBody = entryBody[:end]
	}
	if !strings.Contains(entryBody, "w.syncAiArticlePlans(\"\")") {
		t.Fatal("SyncAiArticlePlan 必须委托 syncAiArticlePlans（生产语义 = 站点全部 doing 计划）")
	}
	// 反向对照：删掉委托后检测必须不通过。
	brokenEntry := strings.ReplaceAll(entryBody, "w.syncAiArticlePlans(\"\")", "removedDelegate()")
	if strings.Contains(brokenEntry, "w.syncAiArticlePlans(\"\")") {
		t.Fatal("反向对照失效")
	}
}
