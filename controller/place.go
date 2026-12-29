package controller

import (
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/response"
)

func PlacePage(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	if !currentSite.PluginPlace.Open {
		NotFound(ctx)
		return
	}
	urlToken := ctx.Params().GetString("filename")
	var place *model.Place
	place = currentSite.GetPlaceFromCacheByToken(urlToken)
	if place == nil {
		if p, ok := ctx.Values().Get("place").(*model.Place); ok {
			place = p
		}
	}
	if place == nil {
		// 真实分站与上下文均未命中：尝试长尾虚拟分站（开关关闭时解析为 nil）。
		place = currentSite.ResolveVirtualPlaceByToken(urlToken)
	}
	if place == nil {
		NotFound(ctx)
		return
	}

	// R-920：发布/到期状态机必须在 ETag 判定与读取 HTML 缓存之前完成。
	now := time.Now()
	state := currentSite.PlacePublishState(place, now)
	if state == provider.PlaceStateUnpublished && place.Level == 0 && place.BizId == 0 && place.PublishedAt == 0 {
		// 存量手工分站兼容（R-221）：published_at 是后加的列，
		// 历史手工分站该列为 0 不能被当成未发布而整站 404。
		legacy := *place
		legacy.PublishedAt = 1
		state = currentSite.PlacePublishState(&legacy, now)
	}
	switch state {
	case provider.PlaceStateUnpublished, provider.PlaceStateDisabled:
		NotFound(ctx)
		return
	case provider.PlaceStateGone:
		ctx.StatusCode(config.StatusGone)
		return
	case provider.PlaceStateNoIndex:
		ctx.Header("X-Robots-Tag", "noindex, follow")
	}

	// R-623：分站详情页的 ETag 判定必须在读取 HTML 缓存之前完成。
	// 命中 If-None-Match 直接 304；命中缓存也要带 ETag，所以先算 ETag 再读缓存。
	if applyPlaceETag(ctx, currentSite.PlaceETag(place, placeETagRequestPath(ctx))) {
		return
	}

	cacheFile, ok := currentSite.LoadCachedHtml(ctx)
	if ok {
		writeCachedHTML(ctx, cacheFile)
		return
	}

	// 缓存里的分站省略了 content/extra（GetCachePlaces 的大字段瘦身），
	// 但详情页模板要渲染分站正文与自定义字段，必须在渲染前补齐。
	place = currentSite.HydratePlaceDetail(place)

	ctx.Values().Set("place", place)

	if webInfo, ok := ctx.Value("webInfo").(*response.WebInfo); ok {
		// 分站 TDK 统一走 provider.ParsePlaceTdk（唯一解析入口）：
		// 标题/关键词/描述的回落链与变量替换都在那里，
		// 直出页、静态缓存、模板标签三处必须得到同一份结果。
		currentSite.ParsePlaceTdk(place, webInfo)
		webInfo.NavBar = int64(place.Id)
		webInfo.PageName = "placeDetail"
		webInfo.CanonicalUrl = place.Link
		ctx.ViewData("webInfo", webInfo)
	}

	ctx.ViewData("place", place)

	// 模板优先级链统一由 provider.ResolvePlaceTemplate 维护，
	// 直出页面与静态缓存（provider/htmlCache.go）必须用同一条链，
	// 否则命中缓存时渲染的是另一个模板。
	tplName := currentSite.ResolvePlaceTemplate(place, func(name string) bool {
		return ViewExists(ctx, name)
	})
	if !strings.HasSuffix(tplName, ".html") {
		tplName += ".html"
	}
	// 当前模板可能根本没实现城市站页面（例如商城模板只有 account/order/product）。
	// 这种情况必须按 404 处理：直接 View 会渲染出模板错误页，
	// 而错误页渲染是"成功"的，会被当成正常内容写进 HTML 缓存，整站跟着坏。
	if _, ok := currentSite.TemplateExist(GetViewPath(ctx, tplName)); !ok {
		NotFound(ctx)
		return
	}

	recorder := ctx.Recorder()
	err := renderView(ctx, GetViewPath(ctx, tplName))
	if err != nil {
		ctx.Values().Set("message", err.Error())
	} else {
		if currentSite.PluginHtmlCache.Open && currentSite.PluginHtmlCache.ListCache > 0 {
			cacheRenderedHtml(ctx, currentSite, recorder.Body())
		}
	}
}

func PlaceIndex(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	if !currentSite.PluginPlace.Open {
		NotFound(ctx)
		return
	}
	if webInfo, ok := ctx.Value("webInfo").(*response.WebInfo); ok {
		webInfo.Title = currentSite.TplTr("PlaceIndex")
		webInfo.PageName = "placeIndex"
		webInfo.CanonicalUrl = currentSite.GetUrl("placeIndex", nil, 0)
		ctx.ViewData("webInfo", webInfo)
	}
	// R-703：/cities 枢纽页的互链区块由 AreaSitesPage 开关控制。
	// 关闭时页面仍正常 200，但不渲染互链区块。
	areaSitesPage := currentSite.PluginPlace != nil && currentSite.PluginPlace.AreaSitesPage
	ctx.ViewData("areaSitesPage", areaSitesPage)
	areaSites := make([]model.Place, 0, 16)
	if areaSitesPage {
		for _, item := range currentSite.PlaceHubPlaces() {
			if item == nil {
				continue
			}
			areaSites = append(areaSites, *item)
		}
	}
	ctx.ViewData("areaSites", areaSites)

	tplName := "place/index.html"
	// 同 PlacePage：模板没实现城市站列表页时按 404 处理，不能吐模板错误页。
	if _, ok := currentSite.TemplateExist(GetViewPath(ctx, tplName)); !ok {
		NotFound(ctx)
		return
	}

	err := renderView(ctx, GetViewPath(ctx, tplName))
	if err != nil {
		ctx.Values().Set("message", err.Error())
	}
}
