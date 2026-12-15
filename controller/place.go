package controller

import (
	"strings"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/library"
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
	cacheFile, ok := currentSite.LoadCachedHtml(ctx)
	if ok {
		writeCachedHTML(ctx, cacheFile)
		return
	}

	urlToken := ctx.Params().GetString("filename")

	var place *model.Place
	place = currentSite.GetPlaceFromCacheByToken(urlToken)
	if place == nil {
		NotFound(ctx)
		return
	}

	if webInfo, ok := ctx.Value("webInfo").(*response.WebInfo); ok {
		webInfo.Title = place.Title
		if place.SeoTitle != "" {
			webInfo.Title = place.SeoTitle
		}
		webInfo.Keywords = place.Keywords
		webInfo.Description = place.Description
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
			mobileTemplate := ctx.Values().GetBoolDefault("mobileTemplate", false)
			_ = currentSite.CacheHtmlData(ctx.RequestPath(false), ctx.Request().URL.RawQuery, mobileTemplate, recorder.Body(), library.GetHost(ctx))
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
