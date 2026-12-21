package controller

import (
	"strings"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
)

// requestPlace 返回当前请求归属的城市分站（如果有）。
//
// 来源：
//   - 目录模式：ParseRoute 识别到 /{url_token}/... 前缀时写入；
//   - 子域名模式：站点匹配阶段按子域名写入；
//   - 分站详情页：PlacePage 解析后写入。
func requestPlace(ctx iris.Context) *model.Place {
	if v := ctx.Values().Get("place"); v != nil {
		if place, ok := v.(*model.Place); ok {
			return place
		}
	}
	return nil
}

// placeETagRequestPath 返回参与 ETag 路径哈希的字符串：请求路径 + query（R-623）。
func placeETagRequestPath(ctx iris.Context) string {
	path := ctx.RequestPath(false)
	if query := ctx.Request().URL.RawQuery; query != "" {
		return path + "?" + query
	}
	return path
}

// placeIfNoneMatch 按 RFC 7232 对 If-None-Match 做弱比较（GET/HEAD 语义）。
//
// 支持：
//   - "*"；
//   - 逗号分隔的多个实体标签；
//   - 弱/强前缀差异（W/"x" 与 "x" 视为匹配）。
func placeIfNoneMatch(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" || etag == "" {
		return false
	}
	if header == "*" {
		return true
	}
	normalize := func(tag string) string {
		tag = strings.TrimSpace(tag)
		return strings.TrimPrefix(tag, "W/")
	}
	target := normalize(etag)
	for _, candidate := range strings.Split(header, ",") {
		if normalize(candidate) == target {
			return true
		}
	}
	return false
}

// applyPlaceETag 输出分站 ETag 头，并在 If-None-Match 命中时直接回 304。
//
// 返回 true 表示已写回 304，调用方必须立即 return（R-623）。
// 判定必须在读取 HTML 缓存之前执行：命中缓存也要校验，否则缓存页永远 200。
func applyPlaceETag(ctx iris.Context, etag string) bool {
	if etag == "" {
		return false
	}
	ctx.Header("ETag", etag)
	if placeIfNoneMatch(ctx.GetHeader("If-None-Match"), etag) {
		ctx.WriteNotModified()
		return true
	}
	return false
}

// cacheRenderedHtml 写入当前请求的页面缓存（分站页自动附带 R-626 元数据）。
func cacheRenderedHtml(ctx iris.Context, currentSite *provider.Website, body []byte) {
	// 仅主站点模式下的非主语言是内部渲染请求（带 Language 头），
	// 渲染结果只用于翻译成目标语言，不能覆盖主站同路径的 HTML 缓存
	// （否则按该语言时区格式化出的日期会污染主站缓存）。
	if currentSite != nil && currentSite.IsSingleModeLanguageRender(ctx) {
		return
	}
	mobileTemplate := ctx.Values().GetBoolDefault("mobileTemplate", false)
	host := library.GetHost(ctx)
	if place := requestPlace(ctx); place != nil {
		// 分站页走 CachePlaceHtmlData，在缓存文件同目录落盘 {place_id, content_version}。
		_ = currentSite.CachePlaceHtmlData(ctx.RequestPath(false), ctx.Request().URL.RawQuery, mobileTemplate, body, host, place)
		return
	}
	_ = currentSite.CacheHtmlData(ctx.RequestPath(false), ctx.Request().URL.RawQuery, mobileTemplate, body, host)
}
