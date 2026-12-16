package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
)

// B11 护栏：分站 ETag（R-623 / R-624）。
//
// 锁三件事：
//  1. 同一 ETag 二次请求返回 304；ContentVersion+1 后返回 200 且 ETag 变化；
//  2. ETag 判定在 reading HTML cache 之前（源码顺序护栏）；
//  3. 手工分站（Level=0 && BizId=0）不输出 ETag（R-901）。

func TestPlaceIfNoneMatchWeakCompare(t *testing.T) {
	cases := []struct {
		header string
		etag   string
		want   bool
	}{
		{`W/"9-3-abcd1234"`, `W/"9-3-abcd1234"`, true},
		{`"9-3-abcd1234"`, `W/"9-3-abcd1234"`, true},
		{`W/"9-3-abcd1234"`, `"9-3-abcd1234"`, true},
		{`W/"old", W/"9-3-abcd1234"`, `W/"9-3-abcd1234"`, true},
		{`*`, `W/"9-3-abcd1234"`, true},
		{`W/"9-3-deadbeef"`, `W/"9-3-abcd1234"`, false},
		{``, `W/"9-3-abcd1234"`, false},
		{`W/"9-3-abcd1234"`, ``, false},
	}
	for _, c := range cases {
		if got := placeIfNoneMatch(c.header, c.etag); got != c.want {
			t.Errorf("placeIfNoneMatch(%q, %q) = %v, want %v", c.header, c.etag, got, c.want)
		}
	}
}

// TestPlaceETag304Flow 走真实 HTTP 语义验证 R-624：
// 同 ETag 二次请求 304；ContentVersion+1 后 200 且 ETag 变化；
// 两个 path/query 的 ETag 不同；手工分站不输出 ETag。
func TestPlaceETag304Flow(t *testing.T) {
	place := &model.Place{Id: 9, ContentVersion: 3, Level: 2, BizId: 4}
	site := &provider.Website{}

	app := iris.New()
	handler := func(p *model.Place, body string) iris.Handler {
		return func(ctx iris.Context) {
			if applyPlaceETag(ctx, site.PlaceETag(p, placeETagRequestPath(ctx))) {
				return
			}
			writeCachedHTML(ctx, []byte(body))
		}
	}
	app.Get("/place", handler(place, "<html>place</html>"))
	app.Get("/manual", handler(&model.Place{Id: 10, ContentVersion: 1}, "<html>manual</html>"))
	if err := app.Build(); err != nil {
		t.Fatalf("Build 失败：%v", err)
	}

	do := func(path, ifNoneMatch string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if ifNoneMatch != "" {
			req.Header.Set("If-None-Match", ifNoneMatch)
		}
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)
		return rec
	}

	// 期望的 ETag 独立按规格算出来，不复用实现里的哈希函数。
	sum := sha256.Sum256([]byte("/place?x=1"))
	wantETag := fmt.Sprintf(`W/"9-3-%s"`, hex.EncodeToString(sum[:])[:8])

	first := do("/place?x=1", "")
	if first.Code != http.StatusOK {
		t.Fatalf("首次请求状态码 = %d, want 200", first.Code)
	}
	if got := first.Header().Get("ETag"); got != wantETag {
		t.Fatalf("首次请求 ETag = %q, want %q", got, wantETag)
	}

	second := do("/place?x=1", wantETag)
	if second.Code != http.StatusNotModified {
		t.Fatalf("带匹配 If-None-Match 的状态码 = %d, want 304", second.Code)
	}
	if second.Body.Len() != 0 {
		t.Errorf("304 响应不应有 body，实际 %d 字节", second.Body.Len())
	}
	if got := second.Header().Get("ETag"); got != wantETag {
		t.Errorf("304 响应 ETag = %q, want %q", got, wantETag)
	}

	// ContentVersion +1 → 旧 ETag 必须失效，返回 200 + 新 ETag。
	place.ContentVersion++
	third := do("/place?x=1", wantETag)
	if third.Code != http.StatusOK {
		t.Fatalf("内容版本推进后旧 ETag 的状态码 = %d, want 200", third.Code)
	}
	newETag := third.Header().Get("ETag")
	if newETag == wantETag {
		t.Fatalf("ContentVersion+1 后 ETag 未变化：%q", newETag)
	}
	wantNew := fmt.Sprintf(`W/"9-4-%s"`, hex.EncodeToString(sum[:])[:8])
	if newETag != wantNew {
		t.Errorf("新 ETag = %q, want %q", newETag, wantNew)
	}
	if fourth := do("/place?x=1", newETag); fourth.Code != http.StatusNotModified {
		t.Errorf("新 ETag 二次请求状态码 = %d, want 304", fourth.Code)
	}

	// query 不同 → 路径哈希不同 → ETag 不同。
	otherQuery := do("/place?x=2", "")
	if got := otherQuery.Header().Get("ETag"); got == newETag {
		t.Errorf("不同 query 的 ETag 不应相同：%q", got)
	}

	// 手工分站不输出 ETag（R-901 / R-221）。
	manual := do("/manual", "")
	if manual.Code != http.StatusOK {
		t.Fatalf("手工分站页状态码 = %d, want 200", manual.Code)
	}
	if got := manual.Header().Get("ETag"); got != "" {
		t.Errorf("手工分站不应输出 ETag，实际 %q", got)
	}
}

// TestPlacePageETagCheckBeforeCacheRead 是源码顺序护栏（R-623）：
// PlacePage 必须先算 ETag / 比对 If-None-Match，再读 HTML 缓存。
// 顺序反了的话，缓存命中永远 200（ETag 判定被跳过）。
func TestPlacePageETagCheckBeforeCacheRead(t *testing.T) {
	src := readFuncSource(t, "place.go", "PlacePage")
	etagAt := strings.Index(src, "applyPlaceETag(")
	if etagAt < 0 {
		t.Fatal("PlacePage 没有调用 applyPlaceETag：分站详情页拿不到 ETag/304")
	}
	cacheAt := strings.Index(src, "LoadCachedHtml(")
	if cacheAt < 0 {
		t.Fatal("PlacePage 里找不到 LoadCachedHtml：缓存入口被改了，断言失效")
	}
	if etagAt > cacheAt {
		t.Fatalf("PlacePage 的 ETag 判定在 LoadCachedHtml 之后（ETag@%d, cache@%d）：缓存命中永远 200", etagAt, cacheAt)
	}
	if !strings.Contains(src, "PlaceETag(") {
		t.Error("PlacePage 没有调用 PlaceETag：无法生成 R-623 规定的 ETag 格式")
	}
}

// TestCommonAppliesETagToPlaceSubpages 锁定「分站下列表/详情」也有 ETag。
// 这些页面由 Common 分发到 CategoryPage/ArchiveDetail 等 handler，必须在
// 进入 handler（读缓存）之前完成 ETag 判定；分站详情页由 PlacePage 自行处理。
func TestCommonAppliesETagToPlaceSubpages(t *testing.T) {
	src := readFuncSource(t, "common.go", "ReRouteContext")
	etagAt := strings.Index(src, "applyPlaceETag(")
	if etagAt < 0 {
		t.Fatal("ReRouteContext 没有对分站子页面应用 ETag：分站下列表/详情页会缺 ETag")
	}
	switchAt := strings.Index(src, `switch params["match"]`)
	if switchAt < 0 {
		t.Fatal("ReRouteContext 里找不到路由分发 switch，断言失效")
	}
	if etagAt > switchAt {
		t.Fatalf("分站 ETag 判定必须在路由分发（进入 handler 读缓存）之前（ETag@%d, switch@%d）", etagAt, switchAt)
	}
	if !strings.Contains(src, "provider.PatternPlace") {
		t.Error("ReRouteContext 没有排除分站详情页（PatternPlace）：会与 PlacePage 的 ETag 判定重复")
	}
}
