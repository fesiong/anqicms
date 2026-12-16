package provider

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// B12 护栏：分站缓存批量构建（P3 D3）。
//
// 断言三件事：
//  1. BuildPlaceCache 覆盖全部启用已发布分站（含分站下列表页），未发布的不生成；
//  2. 二次构建跳过未变更分站（不再发起内部渲染请求）；
//  3. 内容版本推进后缓存失效，只重建受影响分站。

func newTestIrisContext(t *testing.T) iris.Context {
	t.Helper()
	app := iris.New()
	if err := app.I18n.Load("../locales/*/*.yml", config.LoadLocales()...); err != nil {
		t.Logf("测试 i18n 加载失败（不影响断言）：%v", err)
	}
	var captured iris.Context
	app.Get("/__test_ctx", func(c iris.Context) {
		captured = c.Clone()
		c.StatusCode(http.StatusOK)
	})
	if err := app.Build(); err != nil {
		t.Fatalf("构建测试 iris 应用失败：%v", err)
	}
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/__test_ctx", nil))
	if captured == nil {
		t.Fatal("未捕获到测试 iris ctx")
	}
	return captured
}

func TestBuildPlaceCacheCoversPlacesAndSkipsUnchanged(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	oldHtml := w.PluginHtmlCache
	w.PluginHtmlCache = &config.PluginHtmlCache{
		Open:        true,
		IndexCache:  3600,
		DetailCache: 3600,
		ListCache:   3600,
	}
	oldHost := w.Host
	w.Host = "sitemap.example.com"
	oldTemplateType := w.System.TemplateType
	w.System.TemplateType = config.TemplateTypeAuto
	t.Cleanup(func() {
		w.PluginHtmlCache = oldHtml
		w.Host = oldHost
		w.System.TemplateType = oldTemplateType
	})

	byToken := make(map[string]uint, len(env.places))
	for _, p := range env.places {
		byToken[p.UrlToken] = p.Id
	}

	var mu sync.Mutex
	var requested []string
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested = append(requested, r.URL.Path)
		mu.Unlock()
		host := r.Header.Get("X-Host")
		seg := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)[0]
		placeID := byToken[seg]
		if placeID == 0 {
			http.NotFound(rw, r)
			return
		}
		// 与真实渲染 handler 一致：从库里取最新版本号写入 .etag 元数据。
		var place model.Place
		if err := w.DB.Where("`id` = ?", placeID).Take(&place).Error; err != nil {
			http.NotFound(rw, r)
			return
		}
		body := []byte("<html>" + r.URL.Path + "</html>")
		if err := w.CachePlaceHtmlData(r.URL.Path, r.URL.RawQuery, false, body, host, &place); err != nil {
			http.Error(rw, err.Error(), http.StatusInternalServerError)
			return
		}
		rw.Header().Set("Content-Type", "text/html")
		_, _ = rw.Write(body)
	}))
	defer srv.Close()
	parsedSrv, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("解析测试服务地址失败：%v", err)
	}
	port, err := strconv.Atoi(parsedSrv.Port())
	if err != nil {
		t.Fatalf("解析测试服务端口失败：%v", err)
	}
	oldPort := config.Server.Server.Port
	config.Server.Server.Port = port
	t.Cleanup(func() {
		config.Server.Server.Port = oldPort
	})

	ctx := newTestIrisContext(t)

	// 第一次构建：两个已发布分站，各生成详情页 + 绑定栏目列表页 = 4 个内部请求。
	w.HtmlCacheStatus = &HtmlCacheStatus{}
	w.BuildPlaceCache(ctx)
	mu.Lock()
	firstRequests := append([]string(nil), requested...)
	requested = nil
	mu.Unlock()
	if len(firstRequests) != 4 {
		t.Fatalf("首次缓存构建请求数 = %d, want 4（2 分站 × (详情+列表)），实际 %v", len(firstRequests), firstRequests)
	}
	for _, p := range env.places {
		detailPath := "/" + p.UrlToken
		foundDetail := false
		foundList := false
		for _, path := range firstRequests {
			if path == detailPath {
				foundDetail = true
			}
			if strings.HasPrefix(path, detailPath+"/") {
				foundList = true
			}
		}
		if !foundDetail {
			t.Errorf("分站 %d 的详情页未被缓存构建覆盖：%v", p.Id, firstRequests)
		}
		if !foundList {
			t.Errorf("分站 %d 下的列表页未被缓存构建覆盖（D3 要求含分站下列表页）：%v", p.Id, firstRequests)
		}
		// 验证缓存落盘且元数据新鲜。
		detailLink := w.GetUrl("place", p, 0)
		cacheFile := w.placeCacheFilePathForLink(detailLink, false)
		var freshPlace model.Place
		if err := w.DB.Where("`id` = ?", p.Id).Take(&freshPlace).Error; err != nil {
			t.Fatalf("读取分站 %d 失败：%v", p.Id, err)
		}
		if !w.placeCacheFileFresh(cacheFile, &freshPlace) {
			t.Errorf("分站 %d 详情页缓存未落盘或元数据不新鲜：%s", p.Id, cacheFile)
		}
	}
	// 未发布分站（draft）不得进入缓存构建。
	for _, path := range firstRequests {
		if strings.HasPrefix(path, "/"+env.draft.UrlToken) {
			t.Errorf("未发布分站不应进入缓存构建：%v", firstRequests)
		}
	}

	// 第二次构建：所有分站都未变更 → 不应再发起任何内部请求。
	w.BuildPlaceCache(ctx)
	mu.Lock()
	secondRequests := append([]string(nil), requested...)
	requested = nil
	mu.Unlock()
	if len(secondRequests) != 0 {
		t.Fatalf("二次构建应跳过未变更分站，实际仍请求：%v", secondRequests)
	}

	// 反向对照：推进其中一个分站的版本 → 只有它的详情+列表页被重建。
	if err := w.BumpPlaceContentVersion(env.places[0].Id); err != nil {
		t.Fatalf("推进分站版本失败：%v", err)
	}
	w.BuildPlaceCache(ctx)
	mu.Lock()
	thirdRequests := append([]string(nil), requested...)
	mu.Unlock()
	if len(thirdRequests) != 2 {
		t.Fatalf("版本变化后应只重建受影响分站（2 页），实际 %v", thirdRequests)
	}
	for _, path := range thirdRequests {
		if !strings.HasPrefix(path, "/"+env.places[0].UrlToken) {
			t.Errorf("版本未变的分站不应被重建：%v", thirdRequests)
		}
	}
}
