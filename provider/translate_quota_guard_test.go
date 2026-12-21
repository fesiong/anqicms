package provider

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
)

// 这一组护栏打的是「翻译烧额度」的真实机制：
//   1. 单页文本节点被无限并发地送去翻译；
//   2. 永久错误（401/429/空结果）也会重试；
//   3. 失败不留标记，下一次访问（爬虫）完整重跑。

func newTestTranslateSite(t *testing.T, aiURL string) *Website {
	t.Helper()
	return &Website{
		Id:              9201,
		Host:            "probe.example.com",
		CachePath:       t.TempDir() + "/",
		System:          &config.SystemConfig{Language: "zh"},
		PluginTranslate: &config.PluginTranslateConfig{Engine: config.TranslateEngineAi},
		AiGenerateConfig: &config.AiGenerateConfig{
			AiEngine:    config.AiEngineOpenAI,
			ApiValid:    true,
			OpenAiApi:   aiURL,
			OpenAIModel: "probe-model",
			OpenAIKeys:  []config.OpenAIKey{{Key: "sk-probe"}},
		},
	}
}

// TestTranslateBatchConcurrencyIsBounded 证明并发有上限。
// 反向对照：把 sem 去掉，peak 会等于文本数（100），断言立即变红。
func TestTranslateBatchConcurrencyIsBounded(t *testing.T) {
	var inFlight, peak int64
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		cur := atomic.AddInt64(&inFlight, 1)
		for {
			p := atomic.LoadInt64(&peak)
			if cur <= p || atomic.CompareAndSwapInt64(&peak, p, cur) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		atomic.AddInt64(&inFlight, -1)
		rw.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(rw, `{"choices":[{"message":{"role":"assistant","content":"x"}}],"usage":{"total_tokens":1}}`)
	}))
	defer srv.Close()

	w := newTestTranslateSite(t, srv.URL)
	texts := make([]string, 100)
	for i := range texts {
		texts[i] = fmt.Sprintf("文本-%d", i)
	}
	result, err := w.translateBatch(texts, "zh", "en")
	if err != nil {
		t.Fatalf("批量翻译不应报错: %v", err)
	}
	if len(result) != len(texts) {
		t.Fatalf("结果条数 = %d, 期望 %d", len(result), len(texts))
	}
	if got := atomic.LoadInt64(&peak); got > translateConcurrency {
		t.Fatalf("最大并发 = %d, 超过上限 %d", got, translateConcurrency)
	}
}

// TestTranslatePermanentErrorsAreNotRetried 证明 401 与空结果只打一次接口。
// 原来这两种都属于"重试 10 次"的路径：一次页面翻译会白买 10 份失败/空结果。
func TestTranslatePermanentErrorsAreNotRetried(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "401 unauthorized",
			handler: func(rw http.ResponseWriter, r *http.Request) {
				rw.WriteHeader(http.StatusUnauthorized)
				_, _ = io.WriteString(rw, `{"error":{"message":"invalid key"}}`)
			},
		},
		{
			name: "empty content",
			handler: func(rw http.ResponseWriter, r *http.Request) {
				rw.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(rw, `{"choices":[{"message":{"role":"assistant","content":""}}],"usage":{"total_tokens":7}}`)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits int64
			inner := tc.handler
			srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
				atomic.AddInt64(&hits, 1)
				inner(rw, r)
			}))
			defer srv.Close()

			w := newTestTranslateSite(t, srv.URL)
			start := time.Now()
			if _, err := w.translateBatch([]string{"hello"}, "zh", "en"); err == nil {
				t.Fatal("永久错误必须返回失败，不能伪装成功")
			}
			if got := atomic.LoadInt64(&hits); got != 1 {
				t.Fatalf("接口命中 %d 次，永久错误应只打 1 次", got)
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Fatalf("永久错误仍触发了退避等待：%v", elapsed)
			}
		})
	}
}

// TestTranslateTransientErrorsRetryTwice 证明 5xx 仍然重试，但上限是 1+2 次。
// 反向对照：把 translateMaxRetries 改回 10，命中数会变 11，断言变红。
func TestTranslateTransientErrorsRetryTwice(t *testing.T) {
	var hits int64
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		rw.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(rw, `{"error":{"message":"boom"}}`)
	}))
	defer srv.Close()

	w := newTestTranslateSite(t, srv.URL)
	if _, err := w.translateTextWithRetry("hello", "zh", "en"); err == nil {
		t.Fatal("持续 500 必须返回失败")
	}
	want := int64(translateMaxRetries + 1)
	if got := atomic.LoadInt64(&hits); got != want {
		t.Fatalf("接口命中 %d 次，期望 %d 次（1 次首试 + %d 次重试）", got, want, translateMaxRetries)
	}
}

// TestMultiLangFailCooldownStopsRetryStorm 证明一次失败后，同一页面的后续访问
// 不再打翻译接口。原来失败既不写缓存也不留标记，10 个访问就是 10×3 次请求。
func TestMultiLangFailCooldownStopsRetryStorm(t *testing.T) {
	pageSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(rw, "<html><body><p>你好</p></body></html>")
	}))
	defer pageSrv.Close()
	parsed, err := url.Parse(pageSrv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(parsed.Port())
	oldPort := config.Server.Server.Port
	config.Server.Server.Port = port
	defer func() { config.Server.Server.Port = oldPort }()

	var hits int64
	aiSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		rw.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(rw, `{"error":{"message":"boom"}}`)
	}))
	defer aiSrv.Close()

	w := newTestTranslateSite(t, aiSrv.URL)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = w.GetOrSetMultiLangCache("/", "en", map[string]string{"match": "index"})
		}()
	}
	wg.Wait()

	if got := atomic.LoadInt64(&hits); got != 3 {
		t.Fatalf("接口命中 %d 次；期望 3 次（首个访问失败后进入冷却，其余访问不再打接口）", got)
	}
	// 冷却标记必须落在真实缓存路径旁，否则重启后（同进程之外）就失效了。
	markPath := multiLangFailMarkPath(w.CachePath + "multiLang/en/" + library.Md5("/"))
	if !multiLangFailCoolingDown(markPath) {
		t.Fatalf("失败后未写入冷却标记：%s", markPath)
	}

	// no-cache 必须绕过冷却：后台强制刷新不能被冷却挡住。
	before := atomic.LoadInt64(&hits)
	_, _ = w.GetOrSetMultiLangCache("/", "en", map[string]string{"match": "index", "Cache-Control": "no-cache"})
	if atomic.LoadInt64(&hits) <= before {
		t.Fatal("Cache-Control: no-cache 应绕过冷却重新尝试翻译")
	}

	// 预缓存内部参数也必须绕过冷却：它是管理员显式发起的重试，
	// 否则上次失败的页面会被冷却直接挡住、任务却显示“跑完”。
	before = atomic.LoadInt64(&hits)
	_, _ = w.GetOrSetMultiLangCache("/", "en", map[string]string{"match": "index", multiLangPrewarmBypassParam: "1"})
	if atomic.LoadInt64(&hits) <= before {
		t.Fatal("预缓存参数应绕过冷却重新尝试翻译")
	}
}

// TestMultiLangFailCooldownExpires 证明标记会过期，不会永久卡住页面。
func TestMultiLangFailCooldownExpires(t *testing.T) {
	markPath := t.TempDir() + "/page.fail"
	markMultiLangTranslateFailed(markPath)
	if !multiLangFailCoolingDown(markPath) {
		t.Fatal("刚写入的失败标记应处于冷却期")
	}
	stale := time.Now().Add(-multiLangFailCooldown - time.Minute)
	if err := os.Chtimes(markPath, stale, stale); err != nil {
		t.Fatal(err)
	}
	if multiLangFailCoolingDown(markPath) {
		t.Fatal("超过冷却时间的标记必须失效，否则页面永远刷不出来")
	}
}

// TestAnqiTranslateHtmlRejectsShortResult 证明接口少回条数时整页失败，
// 不会拿空串把页面文字清空。
func TestAnqiTranslateHtmlRejectsShortResult(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(rw, `{"code":0,"msg":"","data":{"text":["only-one"]}}`)
	}))
	defer srv.Close()

	oldAPI := AnqiApi
	AnqiApi = srv.URL
	defer func() { AnqiApi = oldAPI }()

	w := &Website{
		Id:              9202,
		System:          &config.SystemConfig{Language: "zh"},
		PluginTranslate: &config.PluginTranslateConfig{Engine: config.TranslateEngineDefault},
	}
	_, err := w.AnqiTranslateHtml(&AnqiTranslateHtmlRequest{
		Uri:        "/probe",
		Html:       "<html><body><p>第一段</p><p>第二段</p></body></html>",
		Language:   "zh",
		ToLanguage: "en",
	})
	if err == nil {
		t.Fatal("返回条数少于请求条数时必须报错")
	}
	if !strings.Contains(err.Error(), "条数不足") {
		t.Fatalf("错误信息应说明条数不足，实际：%v", err)
	}
}

// TestGroupBaiduTexts 覆盖合并边界：不能超上限，超长单条独立成组。
func TestGroupBaiduTexts(t *testing.T) {
	short := []string{"a", "b", "c"}
	if groups := groupBaiduTexts(short); len(groups) != 1 || len(groups[0]) != 3 {
		t.Fatalf("短文本应合并成 1 组，实际 %v", groups)
	}

	big := strings.Repeat("x", 2000)
	groups := groupBaiduTexts([]string{big, big})
	if len(groups) != 2 {
		t.Fatalf("两条 2000 字节必须拆成 2 组（上限 %d），实际 %d 组", baiduBatchLimit, len(groups))
	}

	huge := strings.Repeat("y", baiduBatchLimit+500)
	groups = groupBaiduTexts([]string{huge})
	if len(groups) != 1 || len(groups[0]) != 1 {
		t.Fatalf("超长单条应独立成组，实际 %v", groups)
	}
}

// TestTranslateFileGuards 是源码级护栏：这几处一旦被人"顺手改回去"就会变红。
// 用关键语句断言，锚点从真实文件取，避免依赖函数体行号。
func TestTranslateFileGuards(t *testing.T) {
	read := func(name string) string {
		buf, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		return string(buf)
	}

	// 1) 锁必须是固定分片：按 URI 累积的锁表会随访问过的路径无限增长。
	if src := read("multiLang.go"); !strings.Contains(src, "multiLangLockFor(") {
		t.Fatal("翻译锁必须走 multiLangLockFor 的固定分片，不能恢复按 URI 累积的锁表")
	}
	// 2) 重试不再写死 10 次。
	if src := read("translate.go"); strings.Contains(src, "retries < 10") {
		t.Fatal("重试次数不允许写死 10 次，应走 translateMaxRetries")
	}
	// 3) 条数校验必须在（原本只有 AnqiTranslateString 有）。
	if src := read("anqi.go"); !strings.Contains(src, "翻译接口返回条数不足") {
		t.Fatal("AnqiTranslateHtml 缺少返回条数校验，少回条数会把页面文字清空")
	}
	// 4) md5 唯一索引必须由模型 tag 进入 AutoMigrateDB 的迁移链路。
	models := autoMigrateModels(t)
	if !models["TranslateTextLog"] {
		t.Fatal("TranslateTextLog 未注册到 AutoMigrateDB 的 models 清单，翻译缓存表不会被迁移")
	}
	if src := read("../model/translateLog.go"); !strings.Contains(src, "uniqueIndex:idx_md5") {
		t.Fatal("TranslateTextLog.Md5 缺少 uniqueIndex:idx_md5，AutoMigrate 不会建出唯一索引")
	}
	if src := read("translateIndex.go"); !strings.Contains(src, "ADD UNIQUE INDEX") {
		t.Fatal("ensureTranslateTextUniqueIndex 必须真正创建唯一索引")
	}
	// 5) Deepl 不再每条都白跑一次 /glossaries。
	if src := read("translate.go"); strings.Contains(src, "client.GetGlossaries()") {
		t.Fatal("TranslateText 的 Deepl 分支不应再调用 GetGlossaries（该函数从不读响应体）")
	}
}

// TestMultiLangLocksAreBounded 证明翻译锁不随 URI 数量增长。
//
// 旧实现按 (uri, lang) 往 sync.Map 里塞 Mutex 且从不回收：任意带随机 query 的
// 404/爬虫路径都会留下一个条目，长跑进程内存线性上升。分片锁必须是常量上限，
// 同时同一 (uri, lang) 仍命中同一把锁（否则同页会被并发翻译两次）。
func TestMultiLangLocksAreBounded(t *testing.T) {
	check := func(lockFor func(uriHash, lang string) *sync.Mutex) error {
		seen := make(map[*sync.Mutex]struct{}, multiLangLockStripeCount)
		for i := 0; i < 10000; i++ {
			lock := lockFor(library.Md5(fmt.Sprintf("/page/%d?probe=1", i)), "en")
			seen[lock] = struct{}{}
		}
		if len(seen) > multiLangLockStripeCount {
			return fmt.Errorf("出现了 %d 把锁，超过固定分片数 %d：锁表又变成按 URI 累积了", len(seen), multiLangLockStripeCount)
		}
		if len(seen) < 2 {
			return fmt.Errorf("只命中 %d 个分片，所有页面都被串行化了", len(seen))
		}
		if lockFor("same-uri-hash", "en") != lockFor("same-uri-hash", "en") {
			return errors.New("同一页面必须命中同一把锁，否则同一页会被并发翻译两次")
		}
		return nil
	}

	if err := check(multiLangLockFor); err != nil {
		t.Fatal(err)
	}
	// 反向对照：每次新建锁（等价于旧实现无上限地累积）必须被判红。
	if err := check(func(string, string) *sync.Mutex { return new(sync.Mutex) }); err == nil {
		t.Fatal("反向对照未变红：无上限的锁实现没有被拦住")
	}
}

// TestBaiduTransientErrorsAreRetryable 证明百度/有道的瞬时错误码真的会重试。
//
// 原来 baiduRetryable 判为可重试后返回的是普通 errors.New，而 translateRetryable
// 只认网络错误与 go-openai 的 5xx，普通 error 一律不重试 —— 分类函数等于死代码，
// 注释却写着会重试。这里直接测“分类 → 包装 → 判定”这条实际调用链。
func TestBaiduTransientErrorsAreRetryable(t *testing.T) {
	for _, code := range []string{"52001", "52002", "54003", "54005"} {
		if err := baiduTranslateError(code, "transient"); !translateRetryable(err) {
			t.Fatalf("百度错误码 %s 应可重试", code)
		}
	}
	for _, code := range []string{"54001", "54004", "58000", "58001"} {
		if err := baiduTranslateError(code, "fatal"); translateRetryable(err) {
			t.Fatalf("百度错误码 %s 不应重试（重试只会重复计费）", code)
		}
	}
	// 有道 411（频率受限）必须带着“可重试”标记返回。
	if err := transientTranslateError(fmt.Errorf("有道翻译访问频率受限: 411")); !translateRetryable(err) {
		t.Fatal("有道 411 应可重试")
	}
	// 反向对照：同样文案但没带标记时不可重试，证明放行来自标记而不是错误文本。
	if translateRetryable(fmt.Errorf("百度翻译失败: transient (54003)")) {
		t.Fatal("未标记的普通错误不应重试：默认不重试是防烧额度的底线")
	}
}
