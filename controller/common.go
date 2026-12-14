package controller

import (
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/kataras/iris/v12/context"
	"kandaoni.com/anqicms/request"

	"github.com/jinzhu/now"
	"github.com/kataras/iris/v12"
	captcha "github.com/mojocn/base64Captcha"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/response"
)

var Store = captcha.DefaultMemStore

type Button struct {
	Name string
	Link string
}

func NotFound(ctx iris.Context) {
	webInfo := &response.WebInfo{}
	currentSite := provider.CurrentSite(ctx)
	if currentSite != nil {
		webInfo.Title = currentSite.TplTr("404NotFound")
	} else {
		webInfo.Title = "404 Not Found"
	}
	ctx.ViewData("webInfo", webInfo)

	tplName := "errors/404.html"
	ctx.StatusCode(404)
	err := renderView(ctx, GetViewPath(ctx, tplName))
	if err != nil {
		ctx.StatusCode(404)
		ShowMessage(ctx, "404 Not Found", nil)
	}
}

func CommonPage(ctx iris.Context) {
	webInfo := &response.WebInfo{}

	currentSite := provider.CurrentSite(ctx)
	ctx.ViewData("webInfo", webInfo)

	tplName := "common/index.html"
	urlToken := ctx.Params().GetString("filename")
	if urlToken != "" {
		urlToken = filepath.Clean(urlToken)
		if !strings.HasSuffix(urlToken, ".html") {
			urlToken += ".html"
		}
		tplName = "common/" + urlToken
		tplName = filepath.Clean(tplName)
		if !strings.HasPrefix(tplName, "common") {
			ctx.StatusCode(iris.StatusNotFound)
			return
		}
	}
	var ok bool
	tplName, ok = currentSite.TemplateExist(tplName, "common/index.html", "common/detail.html")
	if !ok {
		NotFound(ctx)
		return
	}

	err := renderView(ctx, GetViewPath(ctx, tplName))
	if err != nil {
		ctx.StatusCode(404)
		ShowMessage(ctx, "common/index.html Not Found", nil)
	}
}

func ShowMessage(ctx iris.Context, message string, buttons []Button) {
	currentSite := provider.CurrentSite(ctx)
	var tr func(str string, args ...interface{}) string
	if currentSite != nil {
		tr = currentSite.TplTr
	} else {
		tr = func(str string, args ...interface{}) string {
			return str
		}
	}
	str := "<!DOCTYPE html><html><head><meta charset=utf-8><meta name=\"viewport\" content=\"width=device-width,height=device-height,initial-scale=1.0, minimum-scale=1.0, maximum-scale=1.0, user-scalable=no,viewport-fit=cover\"><meta http-equiv=X-UA-Compatible content=\"IE=edge,chrome=1\"><title>" + tr("Info") + "</title><style>a{text-decoration: none;color: #777;}</style></head><body style=\"background: #f4f5f7;margin: 0;padding: 20px;\"><div style=\"margin-left: auto;margin-right: auto;margin-top: 50px;padding: 20px;border: 1px solid #eee;background:#fff;max-width: 640px;\"><div>" + message + "</div><div style=\"margin-top: 30px;text-align: right;\"><a style=\"display: inline-block;border:1px solid #777;padding: 8px 16px;\" href=\"javascript:history.back();\">" + tr("Back") + "</a>"

	if len(buttons) > 0 {
		for _, btn := range buttons {
			str += "<a style=\"display: inline-block;border:1px solid #29d;color: #29d;padding: 8px 16px;margin-left: 16px;\" href=\"" + btn.Link + "\">" + tr(btn.Name) + "</a><script type=\"text/javascript\">setTimeout(function(){window.location.href=\"" + btn.Link + "\"}, 3000);</script>"
		}
		str += "<script type=\"text/javascript\">setTimeout(function(){window.location.href=\"" + buttons[0].Link + "\"}, 3000);</script>"
	}
	if currentSite != nil && currentSite.PluginPush != nil {
		var jsCodes string
		for _, v := range currentSite.PluginPush.JsCodes {
			jsCodes += v.Value + "\n"
		}
		if jsCodes != "" {
			str += jsCodes
		}
	}

	str += "</div></body></html>"

	ctx.WriteString(str)
}

func InternalServerError(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	webInfo := &response.WebInfo{}
	webInfo.Title = currentSite.TplTr("500InternalError")
	ctx.ViewData("webInfo", webInfo)
	var errMessage string
	err := ctx.GetErr()
	message := ctx.Values().GetString("message")
	if err != nil {
		errMessage = err.Error()
	} else if message != "" {
		errMessage = message
	} else {
		errMessage = "(Unexpected) internal server error"
	}
	ctx.ViewData("errMessage", errMessage)
	tplName := "errors/500.html"
	ctx.StatusCode(500)
	err = renderView(ctx, GetViewPath(ctx, tplName))
	if err != nil {
		ShowMessage(ctx, errMessage, nil)
	}
}

func CheckCloseSite(ctx iris.Context) bool {
	currentSite := provider.CurrentSite(ctx)
	if currentSite.Id == 0 {
		return false
	}
	if !strings.HasPrefix(ctx.GetCurrentRoute().Path(), "/system") {
		// 闭站
		siteClose := currentSite.System.SiteClose == 1
		if currentSite.System.SiteClose == 2 {
			ua := strings.ToLower(ctx.GetHeader("User-Agent"))
			if !strings.Contains(ua, "spider") && !strings.Contains(ua, "bot") {
				// 仅蜘蛛可见
				siteClose = true
			}
		}
		if siteClose {
			closeTips := currentSite.System.SiteCloseTips
			ctx.ViewData("closeTips", closeTips)
			tplName := "errors/close.html"
			if webInfo, ok := ctx.Value("webInfo").(*response.WebInfo); ok {
				webInfo.Title = closeTips
				ctx.ViewData("webInfo", webInfo)
			}

			ctx.StatusCode(403)
			err := renderView(ctx, GetViewPath(ctx, tplName))
			if err != nil {
				ShowMessage(ctx, closeTips, nil)
			}
			return true
		}
		// 禁止蜘蛛抓取（可按类别）
		if _, banned := spiderBanKind(currentSite.System, ctx.GetHeader("User-Agent")); banned {
			ctx.StatusCode(403)
			ShowMessage(ctx, currentSite.TplTr("YouHaveBeenBanned"), nil)
			return true
		}
		// UA 禁止
		if currentSite.Safe.UAForbidden != "" {
			ua := ctx.GetHeader("User-Agent")
			forbiddens := strings.Split(currentSite.Safe.UAForbidden, "\n")
			for _, v := range forbiddens {
				v = strings.TrimSpace(v)
				if v == "" {
					continue
				}
				if strings.Contains(ua, v) {
					ctx.StatusCode(403)
					ShowMessage(ctx, currentSite.TplTr("YouHaveBeenBanned"), nil)
					return true
				}
			}
		}
		// ip禁止
		if currentSite.Safe.IPForbidden != "" {
			ip := ctx.RemoteAddr()
			if ip != "127.0.0.1" {
				forbiddens := strings.Split(currentSite.Safe.IPForbidden, "\n")
				for _, v := range forbiddens {
					v = strings.TrimSpace(v)
					if v == "" {
						continue
					}
					// 移除子网掩码
					vs := strings.SplitN(v, "/", 2)
					v = vs[0]
					// 移除后缀.0
					for strings.HasSuffix(v, ".0") {
						v = strings.TrimSuffix(v, ".0")
					}
					if strings.HasPrefix(ip, v) {
						ctx.StatusCode(403)
						ShowMessage(ctx, currentSite.TplTr("YouHaveBeenBanned"), nil)
						return true
					}
				}
			}
		}
	}

	return false
}

func Common(ctx iris.Context) {
	lang := ctx.URLParam("lang")
	if lang != "" {
		// 将lang设置到cookie,并维持1周
		ctx.SetCookieKV("lang", lang, iris.CookieExpires(7*24*time.Hour))
		// 然后301跳回原页面
		query := ctx.Request().URL.Query()
		query.Del("lang")
		ctx.Request().URL.RawQuery = query.Encode()
		ctx.Header("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
		ctx.Header("Cache-Control", "post-check=0, pre-check=0") // 部分旧版浏览器需要
		ctx.Header("Pragma", "no-cache")                         // HTTP 1.0 兼容
		ctx.Header("Expires", "Thu, 01 Jan 1970 00:00:00 GMT")   // 过期时间设为过去
		ctx.Redirect(ctx.Request().URL.String(), iris.StatusTemporaryRedirect)
	}
	headerLang := ctx.GetHeader("Language")
	if headerLang != "" {
		ctx.ViewData("language", headerLang)
	}
	currentSite := provider.CurrentSite(ctx)
	//inject ctx
	ctx.ViewData("requestParams", ctx.Params())
	ctx.ViewData("urlParams", ctx.URLParams())
	//version
	ctx.ViewData("version", config.Version)
	// is mobile
	ctx.ViewData("isMobile", ctx.IsMobile())
	//修正baseUrl
	if currentSite.System.BaseUrl == "" {
		urlPath, err := url.Parse(ctx.FullRequestURI())
		if err == nil {
			if ctx.GetHeader("X-Server-Port") == "443" {
				urlPath.Scheme = "https"
			} else if ctx.GetHeader("X-Scheme") == "https" {
				urlPath.Scheme = "https"
			}
			host := urlPath.Host
			if strings.HasSuffix(host, ":80") || strings.HasSuffix(host, ":443") {
				host = strings.Split(host, ":")[0]
			}
			currentSite.System.BaseUrl = urlPath.Scheme + "://" + host
			if currentSite.PluginStorage != nil {
				currentSite.PluginStorage.StorageUrl = currentSite.System.BaseUrl
			}
		}
	}
	if currentSite.PluginPush != nil {
		//js code
		var jsCodes string
		for _, v := range currentSite.PluginPush.JsCodes {
			jsCodes += v.Value + "\n"
		}
		ctx.ViewData("pluginJsCode", jsCodes)
	}

	// 全局提供recaptcha site key
	setting := currentSite.GetAkismetSetting(false)
	if setting.RecaptchaOpen && setting.RecaptchaSiteKey != "" {
		ctx.ViewData("recaptcha_key", setting.RecaptchaSiteKey)
	}

	// 设置分页
	currentPage := ctx.URLParamIntDefault("page", 1)
	paramPage := ctx.Params().GetIntDefault("page", 0)
	if paramPage > 0 {
		currentPage = paramPage
	}
	ctx.Values().Set("page", currentPage)
	ctx.ViewData("currentPage", currentPage)

	// invite code
	inviteCode := ctx.URLParam("invite")
	if inviteCode != "" {
		_, err := currentSite.CheckUserInviteCode(inviteCode)
		if err != nil {
			inviteCode = ""
		}
	}
	if inviteCode != "" {
		// 生成一个cookie
		ctx.SetCookieKV("invite", inviteCode, iris.CookiePath("/"), iris.CookieExpires(24*30*time.Hour))
	} else {
		// 尝试读取cookie中的数据
		inviteCode = ctx.GetCookie("invite")
	}
	ctx.ViewData("inviteCode", inviteCode)

	ctx.Next()
}

func Inspect(ctx iris.Context) {
	uri := ctx.RequestPath(false)
	website := provider.CurrentSite(ctx)
	var siteName string
	if !strings.HasPrefix(uri, "/static") && !strings.HasPrefix(uri, "/install") {
		if provider.GetDefaultDB() == nil {
			ctx.Redirect("/install")
			return
		}

		if website == nil {
			ShowMessage(ctx, ctx.Tr("WebsiteConfigurationError"), nil)
			return
		}
		if !website.Initialed {
			ShowMessage(ctx, ctx.Tr("WebsiteIsClosed"), nil)
			return
		}
		siteName = website.System.SiteName
		// 如果有后台域名，则后台后台将链接跳转到后台
		if strings.HasPrefix(website.System.AdminUrl, "http") {
			parsedUrl, err := url.Parse(website.System.AdminUrl)
			// 如果解析失败，则跳过
			if err == nil {
				if parsedUrl.Hostname() == library.GetHost(ctx) && !strings.HasPrefix(uri, "/system") {
					// 来自后端的域名，但访问的不是后端的业务，则强制跳转到后端。
					ctx.Redirect(strings.TrimRight(website.System.AdminUrl, "/") + "/system")
					return
				}
			}
		}
		// 限流器
		blocked := UseLimiter(ctx)
		if blocked {
			return
		}
	}

	ctx.Values().Set("webInfo", &response.WebInfo{Title: siteName, NavBar: 0})
	ctx.ViewData("website", website)
	ctx.Next()
}

// autoRobotsSitemapAddress 返回当前站点 sitemap 的绝对地址。
//
// 取值口径与 sitemap 文件里 Loc 一致（见 provider/sitemap.go）：优先前台网址
// （CDN / 前后端分离），未设置则回落到站点网址。配置缺失或格式非法时返回空串
// —— robots.txt 的 Sitemap 必须是绝对地址，写相对路径或写一个 404 地址都不如
// 不写，所以这里宁可返回空也不拼半条指令出来。
func autoRobotsSitemapAddress(currentSite *provider.Website) string {
	// 未初始化站点会留 System == nil（见 provider/website.go 的 DB == nil 分支），
	// 裸解引用会直接打崩进程。
	if currentSite == nil || currentSite.System == nil || currentSite.PluginSitemap == nil {
		return ""
	}
	kind := currentSite.PluginSitemap.Type
	// 只有这两种格式真正对外提供（见本文件上方的 sitemap 分发分支）。
	if kind != "xml" && kind != "txt" {
		return ""
	}
	frontUrl := currentSite.System.BaseUrl
	if currentSite.System.FrontUrl != "" {
		frontUrl = currentSite.System.FrontUrl
	}
	frontUrl = strings.TrimRight(strings.TrimSpace(frontUrl), "/")
	if frontUrl == "" {
		return ""
	}

	return frontUrl + "/sitemap." + kind
}

// spiderBanKind 判断该 UA 是否被站点配置拦截，并返回命中的类别。
//
// 兼容旧配置：ban_spider=1 仍是「拦截全部爬虫」，此时类别返回空串。
// 这里用 library.GetSpiderKind 而不是直接找 UA 里的 bot/spider 子串：
// Claude-User、ChatGPT-User 这类「用户触发抓取」的 UA 两个词都没有，
// 按子串判断会漏掉它们 —— 开关打开了却照常被抓，日志里也看不到。
func spiderBanKind(system *config.SystemConfig, ua string) (string, bool) {
	// 未初始化站点可能留 System == nil（见 provider/website.go 的 DB == nil 分支）。
	if system == nil || strings.TrimSpace(ua) == "" {
		return "", false
	}
	kind := library.GetSpiderKind(ua)
	if kind == "" {
		// 不是蜘蛛：普通浏览器、curl 之类不归这里管，走 UA 黑名单。
		return "", false
	}
	if system.BanSpider == 1 {
		return "", true
	}
	for _, v := range system.SpiderBanKinds {
		if strings.EqualFold(strings.TrimSpace(v), kind) {
			return kind, true
		}
	}

	return kind, false
}

// 自动生成的 robots.txt 里逐个点名的检索类爬虫。
//
// 为什么不只写 `User-agent: *`：`*` 只是兜底，无法表达「这些是希望来的」；
// 显式分组还能让「检索类放行、训练类可拦」这两件事分开配置。
var robotsExplicitSearchBots = []string{
	"Googlebot",
	"bingbot",
	"Baiduspider",
	"OAI-SearchBot",
	"Claude-SearchBot",
	"PerplexityBot",
}

// robotsTrainingBots 是抓语料训练模型的爬虫，只在开启「拦截训练类」时成组输出
// Disallow: /。拦它们不影响搜索收录，这是 GEO 场景最常见的组合。
var robotsTrainingBots = []string{
	"GPTBot",
	"ClaudeBot",
	"CCBot",
	"Google-Extended",
	"Applebot-Extended",
	"meta-externalagent",
	"Amazonbot",
}

// robotsUserFetchers 是用户当场触发抓取的 AI 浏览器 UA，只在开启
// 「拦截用户触发抓取」时成组输出。
var robotsUserFetchers = []string{
	"ChatGPT-User",
	"Claude-User",
	"Perplexity-User",
	"MistralAI-User",
	"DuckAssistBot",
}

// writeRobotsGroup 输出一个 User-agent 分组。allowed=false 时整组 Disallow: /。
func writeRobotsGroup(builder *strings.Builder, agents []string, allowed bool) {
	for _, agent := range agents {
		builder.WriteString("User-agent: ")
		builder.WriteString(agent)
		builder.WriteString("\n")
	}
	if allowed {
		builder.WriteString("Allow: /\n")
		builder.WriteString("Disallow: /system\n")
		builder.WriteString("Disallow: /static\n")
	} else {
		builder.WriteString("Disallow: /\n")
	}
	builder.WriteString("\n")
}

// buildAutoRobots 生成默认 robots.txt。
//
// 背景（2026-12-12）：这里原本是写死的
// "User-agent: *\nDisallow: /system\nDisallow: /static\nSitemap: "，
// 末尾那条 Sitemap 指令后面没有任何地址 —— 注释里说要接站点 URL，代码始终
// 没写。结果是自动生成的 robots.txt 等于没声明 sitemap，爬虫不会顺着它去抓。
// 现在地址由 autoRobotsSitemapAddress 拼；拿不到合法地址时整条指令省略，
// 而不是留一个空值。
//
// 背景（2026-12-14）：只有一条 `User-agent: *` 时，后台「禁止蜘蛛抓取」开关
// 和 robots 完全脱钩，而且无法表达「检索类可以来、训练类别来」。现在按
// spider_ban_kinds 分类输出，与 HTTP 层的 403 判定共用同一份类别定义。
func buildAutoRobots(currentSite *provider.Website) string {
	var builder strings.Builder

	banAll := false
	banKinds := make(map[string]bool, len(library.SpiderKinds))
	if currentSite != nil && currentSite.System != nil {
		banAll = currentSite.System.BanSpider == 1
		for _, kind := range currentSite.System.SpiderBanKinds {
			banKinds[strings.ToLower(strings.TrimSpace(kind))] = true
		}
	}

	// 全量拦截：其余分组已无意义，一条 Disallow: / 就是全部策略。
	if banAll {
		builder.WriteString("User-agent: *\nDisallow: /\n")
		return builder.String()
	}

	// 检索类默认显式放行；开启「拦截检索类」时整组 Disallow: /，
	// 与 HTTP 层的 403 保持一致。
	writeRobotsGroup(&builder, robotsExplicitSearchBots, !banKinds[library.SpiderKindSearch])
	if banKinds[library.SpiderKindTrain] {
		writeRobotsGroup(&builder, robotsTrainingBots, false)
	}
	if banKinds[library.SpiderKindUser] {
		writeRobotsGroup(&builder, robotsUserFetchers, false)
	}

	// 兜底组。拦「未识别」时 Disallow: /，已显式登记的分组不受影响
	// （robots 协议里具体分组覆盖 *）。
	builder.WriteString("User-agent: *\n")
	if banKinds[library.SpiderKindOther] {
		builder.WriteString("Disallow: /\n")
	} else {
		builder.WriteString("Disallow: /system\nDisallow: /static\n")
	}

	if address := autoRobotsSitemapAddress(currentSite); address != "" {
		builder.WriteString("\nSitemap: ")
		builder.WriteString(address)
	}
	builder.WriteString("\n")

	return builder.String()
}

func FileServe(ctx iris.Context) bool {
	return fileServe(ctx, provider.CurrentSite(ctx))
}

func fileServe(ctx iris.Context, currentSite *provider.Website) bool {
	uri := ctx.RequestPath(false)
	// 旧的Sitemap重定向
	if (strings.HasPrefix(uri, "/archive") || strings.HasPrefix(uri, "/tag") || strings.HasPrefix(uri, "/category")) && (strings.HasSuffix(uri, ".xml") || strings.HasSuffix(uri, ".txt")) {
		uri = "/sitemap-" + strings.TrimPrefix(uri, "/")
	}
	if uri != currentSite.BaseURI && !strings.HasSuffix(uri, "/") {
		baseDir := currentSite.RootPath + "public"
		uriFile := baseDir + strings.TrimPrefix(uri, strings.TrimRight(currentSite.BaseURI, "/"))
		// 防止路径遍历
		uriFile = filepath.Clean(uriFile)
		if strings.HasPrefix(uriFile, baseDir) {
			info, err := os.Stat(uriFile)
			if err == nil && !info.IsDir() {
				ctx.ServeFile(uriFile)
				return true
			}
		}
		// 多语言站点目录支持
		mainSite := currentSite.GetMainWebsite()
		if mainSite.MultiLanguage != nil && mainSite.MultiLanguage.Open && mainSite.MultiLanguage.Type != config.MultiLangTypeDomain {
			if mainSite.MultiLanguage.Type == config.MultiLangTypeSame {
				baseDir2 := mainSite.RootPath + "public"
				uriFile2 := baseDir2 + strings.TrimPrefix(uri, strings.TrimRight(mainSite.BaseURI, "/"))
				uriFile2 = filepath.Clean(uriFile2)
				if strings.HasPrefix(uriFile2, baseDir2) {
					info2, err2 := os.Stat(uriFile2)
					if err2 == nil && !info2.IsDir() {
						ctx.ServeFile(uriFile2)
						return true
					}
				}
			}
			for i := range mainSite.MultiLanguage.SubSites {
				lang := mainSite.MultiLanguage.SubSites[i].Language
				if strings.HasPrefix(uri, "/"+lang+"/") {
					uriFile = baseDir + uri[len(lang)+1:]
					uriFile = filepath.Clean(uriFile)
					if strings.HasPrefix(uriFile, baseDir) {
						info3, err3 := os.Stat(uriFile)
						if err3 == nil && !info3.IsDir() {
							_ = ctx.ServeFile(uriFile)
							return true
						}
					}
					break
				}
			}
		}
	}
	// 避开 favicon.ico
	if strings.HasSuffix(uri, "favicon.ico") {
		ctx.StatusCode(400)
		return true
	}
	// 自动生成Sitemap
	sitemapURI := uri
	mainSite := currentSite.GetMainWebsite()
	if sitemapURI != strings.TrimRight(currentSite.BaseURI, "/")+"/sitemap.xml" &&
		sitemapURI != strings.TrimRight(currentSite.BaseURI, "/")+"/sitemap.txt" &&
		mainSite.MultiLanguage != nil && mainSite.MultiLanguage.Open && mainSite.MultiLanguage.Type != config.MultiLangTypeDomain {
		for _, site := range mainSite.MultiLanguage.SubSites {
			if strings.HasPrefix(sitemapURI, "/"+site.Language+"/") {
				sitemapURI = strings.TrimPrefix(sitemapURI, "/"+site.Language)
				break
			}
		}
	}
	if currentSite.PluginSitemap != nil && ((sitemapURI == strings.TrimRight(currentSite.BaseURI, "/")+"/sitemap.xml" && currentSite.PluginSitemap.Type == "xml") ||
		(sitemapURI == strings.TrimRight(currentSite.BaseURI, "/")+"/sitemap.txt" && currentSite.PluginSitemap.Type == "txt")) &&
		!ctx.Values().GetBoolDefault("sitemap", false) {
		if err := currentSite.EnsureSitemap(); err != nil {
			log.Printf("site %d: sitemap generation failed: %v", currentSite.Id, err)
			ctx.StatusCode(http.StatusServiceUnavailable)
			return true
		}
		ctx.Values().Set("sitemap", true)
		return fileServe(ctx, currentSite)
	}
	// 自动生成robots.txt
	if strings.HasSuffix(uri, "robots.txt") && !ctx.Values().GetBoolDefault("robots", false) {
		robots := buildAutoRobots(currentSite)
		//	_ = currentSite.SaveRobots(robots)
		ctx.Values().Set("robots", true)
		//return FileServe(ctx)
		// 必须用 WriteString 而不是 Text：Text(format, args...) 内部走
		// fmt.Fprintf，即使不传 args 也会对 format 做 Sprintf 解析。
		// 本串是运行时拼的（后面还会接站点 URL），一旦其中含 % 就会被
		// 当格式符吞掉或输出 %!x(NOVERB) 之类的噪声。
		// iris 的 Writef 注释也明确要求：format 可能含 % 时改用 WriteString。
		ctx.ContentType(context.ContentTextHeaderValue)
		ctx.WriteString(robots)
		return true
	}

	return false
}

func ReRouteContext(ctx iris.Context) {
	// 先验证文件是否真的存在，如果存在，则fileServe
	exists := FileServe(ctx)
	if exists {
		return
	}
	// 只在蜘蛛请求上包一层计数写入器：defer 里 Iris 还没 Flush 响应，
	// Written() 仍是 -1，直接读会漏掉全部字节数。普通请求零开销。
	counter := &countedResponseWriter{ResponseWriter: ctx.ResponseWriter()}
	ctx.ResetResponseWriter(counter)
	defer func() {
		// 这里只记录蜘蛛行为
		userAgent := ctx.GetHeader("User-Agent")
		//获取蜘蛛
		spider := library.GetSpider(userAgent)
		if spider != "" {
			req := request.LogStatisticRequest{
				Action: request.LogActionViews,
				Code:   ctx.GetStatusCode(),
				Path:   ctx.FullRequestURI(),
				Type:   request.LogTypeArchive,
			}
			LogAccess(ctx, &req, counter.bytes)
		}
	}()
	closed := CheckCloseSite(ctx)
	if closed {
		return
	}
	params, _ := ParseRoute(ctx)
	for i, v := range params {
		if len(i) == 0 {
			continue
		}
		ctx.Params().Set(i, v)
		if i == "page" && v > "0" {
			ctx.Values().Set("page", v)
			ctx.ViewData("currentPage", v)
		}
	}

	currentSite := provider.CurrentSite(ctx)
	mainSite := currentSite.GetMainWebsite()
	if mainSite.MultiLanguage != nil && mainSite.MultiLanguage.Open {
		if mainSite.MultiLanguage.SiteType == config.MultiLangSiteTypeSingle {
			// 解析当前站点的语言
			var langSite *config.MultiLangSite
			if mainSite.MultiLanguage.Type == config.MultiLangTypeDomain {
				curHost := library.GetHost(ctx)
				if curHost != mainSite.Host {
					langSite = mainSite.MultiLanguage.GetSiteByBaseUrl(curHost)
				}
			} else {
				var lang string
				if mainSite.MultiLanguage.Type == config.MultiLangTypeDirectory {
					uri := strings.TrimPrefix(ctx.Request().RequestURI, "/")
					uris := strings.SplitN(uri, "/", 2)
					if len(uris) > 1 {
						lang = uris[0]
					}
				} else {
					lang = ctx.GetLocale().Language()
				}
				langSite = mainSite.MultiLanguage.GetSite(lang)
			}

			// 如果不是主域名的语言，则翻译
			if langSite != nil && langSite.Language != mainSite.System.Language {
				uri := ctx.Request().RequestURI
				// 先检查前缀
				if mainSite.MultiLanguage.Type == config.MultiLangTypeDirectory {
					// 去掉前缀
					uri = strings.TrimPrefix(uri, "/"+langSite.Language)
				} else if mainSite.MultiLanguage.Type == config.MultiLangTypeSame {
					// 去掉 ?lang=xxxx 或 &lang=xxx
					// ?_pjax=%23pjax-container
					parsed, err := url.Parse(uri)
					if err == nil {
						query := parsed.Query()
						if query.Has("lang") {
							// 去掉 lang 参数
							query.Del("lang")
						}
						if query.Has("_pjax") {
							// 去掉 _pjax 参数
							query.Del("_pjax")
						}
						parsed.RawQuery = query.Encode()
						uri = parsed.String()
					}
				}
				// 多语言站点下，static 目录 和 uploads 目录需特殊处理
				if strings.HasPrefix(uri, "/static/") || strings.HasPrefix(uri, "/uploads/") {
					// 能走到这里的，就表示这些资源不存在，直接跳过翻译环节，减少资源消耗
				} else if strings.HasPrefix(uri, "/") {
					params["Cache-Control"] = ctx.GetHeader("Cache-Control")
					content, err := mainSite.GetOrSetMultiLangCache(uri, langSite.Language, params)
					if err != nil {
						// 冷却期属于"暂时回退原文"，不是新故障：仍标 noindex，
						// 但不刷错误日志（爬虫每抓一次都会进来一次）。
						if !errors.Is(err, provider.ErrTranslateCoolingDown) {
							log.Println("translate err", err)
						}
						// 翻译错误的时候，就设置 no-index
						// x-robots-tag: noindex, follow
						ctx.Header("X-Robots-Tag", "noindex, follow")
					}
					ctx.ContentType(context.ContentHTMLHeaderValue)
					ctx.Header("Content-Language", langSite.Language)
					ctx.WriteString(content)
					return
				}
			}
		}
		if mainSite.MultiLanguage.Type == config.MultiLangTypeDirectory {
			// 采用目录形式，检查是否需要跳转
			if ctx.RequestPath(false) == "/" {
				// 跳转到 主域名 + lang
				//ctx.Redirect(currentSite.System.BaseUrl+"/"+mainSite.System.Language+"/", 301)
				//return
			}
		}
		ctx.Header("Content-Language", currentSite.System.Language)
	}
	// 注入 getUrl
	ctx.ViewData("getUrl", currentSite.GetUrl)

	switch params["match"] {
	case "notfound":
		// 走到 not Found
		break
	case provider.PatternArchive:
		ArchiveDetail(ctx)
		return
	case provider.PatternArchiveIndex:
		ArchiveIndex(ctx)
		return
	case provider.PatternCategory:
		CategoryPage(ctx)
		return
	case provider.PatternPage:
		PagePage(ctx)
		return
	case provider.PatternSearch:
		SearchPage(ctx)
		return
	case provider.PatternTagIndex:
		TagIndexPage(ctx)
		return
	case provider.PatternTag:
		TagPage(ctx)
		return
	case "index":
		IndexPage(ctx)
		return
	case provider.PatternPeople:
		UserPage(ctx)
		return
	case provider.PatternPlaceIndex:
		PlaceIndex(ctx)
		return
	case provider.PatternPlace:
		PlacePage(ctx)
		return
	case provider.PatternCommon:
		Common(ctx)
		return
	}

	//如果没有合适的路由，则报错
	NotFound(ctx)
}

func ParseRoute(ctx iris.Context) (map[string]string, bool) {
	currentSite := provider.CurrentSite(ctx)
	//这里总共有6条正则规则，需要逐一匹配
	// 由于用户可能会采用相同的配置，因此这里需要尝试多次读取
	var useSite = currentSite
	baseURI := strings.Trim(currentSite.BaseURI, "/")
	mainSite := currentSite.GetMainWebsite()
	if mainSite.MultiLanguage.Open {
		// 使用主站点的URL形式
		useSite = mainSite
		if mainSite.MultiLanguage.Type != config.MultiLangTypeDomain {
			if mainSite.MultiLanguage.Type == config.MultiLangTypeDirectory {
				// 采用目录形式
				baseURI = currentSite.System.Language
			}
		}
	}

	matchMap := map[string]string{}
	paramValue := ctx.Params().Get("path")
	paramValue = strings.TrimLeft(strings.TrimPrefix(paramValue, baseURI), "/")
	// index
	if paramValue == "" {
		matchMap["match"] = "index"
		// 判断是否是城市分站
		if currentSite.PluginPlace.Open && currentSite.PluginPlace.UrlType == config.PlaceUrlTypeSubdomain {
			// 子域名
			place, ok := ctx.Values().Get("place").(*model.Place)
			if ok {
				matchMap["match"] = provider.PatternPlace
				matchMap["filename"] = place.UrlToken
			}
		}
		return matchMap, true
	}
	// 静态资源直接返回
	if strings.HasPrefix(paramValue, "uploads/") ||
		strings.HasPrefix(paramValue, "static/") ||
		strings.HasPrefix(paramValue, "system/") {
		return matchMap, true
	}
	// 如果匹配到固化链接，则直接返回
	archiveId := currentSite.GetFixedLinkFromCache("/" + paramValue)
	if archiveId > 0 {
		matchMap["match"] = provider.PatternArchive
		matchMap["id"] = strconv.FormatInt(archiveId, 10)
		return matchMap, true
	}
	rewritePattern := useSite.ParsePattern(false)
	// 处理顺序
	ruleNames := []string{
		provider.PatternSearch,       // 搜索
		provider.PatternArchiveIndex, // 模型页面
		provider.PatternPeopleIndex,  // 用户列表
		provider.PatternPeople,       // 用户
		provider.PatternTagIndex,     // 标签列表
		provider.PatternTag,          // 标签详情
		provider.PatternPage,         // 单页
		provider.PatternCategory,     // 分类列表
		//	provider.PatternCommon,       // common 处理逻辑
	}
	// 匹配place，放在最开头解析
	if currentSite.PluginPlace.Open {
		placePattern := []string{provider.PatternPlaceIndex}
		if currentSite.PluginPlace.UrlType == config.PlaceUrlTypeDirectory {
			// 检查place
			if strings.Index(paramValue, "/") > 0 {
				splitValue := strings.SplitN(paramValue, "/", 2)
				place := currentSite.GetPlaceFromCacheByToken(splitValue[0])
				if place != nil {
					// 匹配place
					ctx.Values().Set("place", place)
					ctx.ViewData("place", place)
					paramValue = splitValue[1]
				}
			}
			// end

			placePattern = append(placePattern, provider.PatternPlace)
		}

		ruleNames = append(placePattern, ruleNames...)
	}

	// 添加自定义模块规则
	modules := currentSite.GetCacheModules()
	for x := range modules {
		diyName := modules[x].UrlToken + ":archive"
		_, ok := rewritePattern.Rules[diyName]
		if ok {
			ruleNames = append(ruleNames, diyName)
		}
	}
	// 文章详情放最后解析
	ruleNames = append(ruleNames, provider.PatternArchive)

	// end
	for _, ruleName := range ruleNames {
		reg := regexp.MustCompile(rewritePattern.Rules[ruleName])
		match := reg.FindStringSubmatch(paramValue)
		if len(match) == 0 && strings.Contains(rewritePattern.Rules[ruleName], "\\?") {
			// 支持带问号的规则
			paramValueWithArgs := strings.TrimPrefix(ctx.Request().RequestURI, "/")
			// 去掉末尾的$,带问号的，后面只能跟&，否则就不匹配
			reg = regexp.MustCompile(strings.TrimSuffix(rewritePattern.Rules[ruleName], "$") + "([&#].*)?$")
			match = reg.FindStringSubmatch(paramValueWithArgs)
		}
		if len(match) > 0 {
			matchMap["pattern"] = rewritePattern.Rules[ruleName]
			matchMap["match"] = ruleName
			for i, v := range match {
				key := rewritePattern.Tags[ruleName][i]
				if i == 0 {
					key = "route"
				}
				matchMap[key] = v
			}
			if ruleName == provider.PatternSearch {
				if len(match) == 3 {
					matchMap["module"] = match[2]
				}
			}
			if ruleName == provider.PatternPlace {
				// 检查第一个是否是place
				place := currentSite.GetPlaceFromCacheByToken(matchMap["filename"])
				if place != nil {
					return matchMap, true
				}
				matchMap = map[string]string{}
				continue
			}
			if ruleName == provider.PatternArchiveIndex {
				// 这个规则可能与下面的冲突，因此检查一遍
				module := currentSite.GetModuleFromCacheByToken(matchMap["module"])
				if module != nil {
					return matchMap, true
				}
				matchMap = map[string]string{}
				continue
			}
			if ruleName == provider.PatternPage {
				if matchMap["filename"] != "" {
					// 这个规则可能与下面的冲突，因此检查一遍
					category := currentSite.GetCategoryFromCacheByToken(matchMap["filename"])
					if category != nil && category.Type == config.CategoryTypePage {
						return matchMap, true
					}
				} else {
					return matchMap, true
				}
				matchMap = map[string]string{}
				continue
			}
			if ruleName == provider.PatternCategory {
				if matchMap["catname"] != "" {
					matchMap["filename"] = matchMap["catname"]
				}
				if matchMap["multicatname"] != "" {
					chunkCatNames := strings.Split(matchMap["multicatname"], "/")
					matchMap["filename"] = chunkCatNames[len(chunkCatNames)-1]
				}
				if matchMap["module"] != "" {
					// 需要先验证是否是module
					module := currentSite.GetModuleFromCacheByToken(matchMap["module"])
					if module != nil {
						if matchMap["filename"] != "" {
							// 这个规则可能与下面的冲突，因此检查一遍
							category := currentSite.GetCategoryFromCacheByToken(matchMap["filename"])
							if category != nil && category.Type != config.CategoryTypePage {
								return matchMap, true
							}
						} else {
							return matchMap, true
						}
					}
				} else {
					if matchMap["filename"] != "" {
						// 这个规则可能与下面的冲突，因此检查一遍
						category := currentSite.GetCategoryFromCacheByToken(matchMap["filename"])
						if category != nil && category.Type != config.CategoryTypePage {
							return matchMap, true
						}
					} else {
						return matchMap, true
					}
				}
				matchMap = map[string]string{}
				continue
			}
			if ruleName == provider.PatternArchive {
				if matchMap["module"] != "" {
					// 需要先验证是否是module
					module := currentSite.GetModuleFromCacheByToken(matchMap["module"])
					if module != nil && module.UrlToken == matchMap["module"] {
						return matchMap, true
					} else {
						matchMap = map[string]string{}
						continue
					}
				} else {
					return matchMap, true
				}
			}
			if strings.HasSuffix(ruleName, ":archive") {
				matchMap["match"] = provider.PatternArchive
				tmpToken := strings.TrimSuffix(ruleName, ":archive")
				if matchMap["module"] != "" && matchMap["module"] == tmpToken {
					// 需要先验证是否是module
					return matchMap, true
				} else {
					// 由于可能导致重复，因此需要验证module
					if matchMap["id"] != "" {
						id, _ := strconv.ParseInt(matchMap["id"], 10, 64)
						if id > 0 {
							archive, err := currentSite.GetArchiveById(id)
							if err == nil {
								module := currentSite.GetModuleFromCache(archive.ModuleId)
								if module != nil && module.UrlToken == tmpToken {
									return matchMap, true
								}
							}
						}
					} else if matchMap["filename"] != "" {
						archive, err := currentSite.GetArchiveByUrlToken(matchMap["filename"])
						if err == nil {
							module := currentSite.GetModuleFromCache(archive.ModuleId)
							if module != nil && module.UrlToken == tmpToken {
								return matchMap, true
							}
						}
					}
					// end
				}
				matchMap = map[string]string{}
				continue
			}

			return matchMap, true
		}
	}
	// 处理common，默认规则6条，超过就额外处理
	if 6 < len(rewritePattern.Rules) {
		for ruleName := range rewritePattern.Rules {
			// 在 ruleNames 之外的算 common
			exist := false
			for _, key := range ruleNames {
				if key == ruleName {
					exist = true
					break
				}
			}
			if !exist {
				// 城市站规则不能当通用规则兜底：它的 pattern 是 `/{filename}`，
				// 谁都能匹配。子域名模式下城市站 URL 靠子域名解析，目录模式下
				// 上面的主循环已带"记录存在"校验处理过；落到这里会把任何未命中
				// 的 URL 都当城市站详情页（/blog、/about-us 一律 404）。
				if ruleName == provider.PatternPlace || ruleName == provider.PatternPlaceIndex {
					continue
				}
				reg := regexp.MustCompile(rewritePattern.Rules[ruleName])
				match := reg.FindStringSubmatch(paramValue)
				if len(match) == 0 && strings.Contains(rewritePattern.Rules[ruleName], "\\?") {
					// 支持带问号的规则
					paramValueWithArgs := strings.TrimPrefix(ctx.Request().RequestURI, "/")
					// 去掉末尾的$,带问号的，后面只能跟&，否则就不匹配
					reg = regexp.MustCompile(strings.TrimSuffix(rewritePattern.Rules[ruleName], "$") + "([&#].*)?$")
					match = reg.FindStringSubmatch(paramValueWithArgs)
				}
				if len(match) > 0 {
					matchMap["pattern"] = rewritePattern.Rules[ruleName]
					matchMap["match"] = ruleName
					for i, v := range match {
						key := rewritePattern.Tags[ruleName][i]
						if i == 0 {
							key = "route"
						}
						matchMap[key] = v
					}

					return matchMap, true
				}
			}
		}
	}

	//不存在，定义到notfound
	matchMap["match"] = "notfound"
	return matchMap, true
}

// GetViewPath
// 区分mobile的模板和pc的模板
func GetViewPath(ctx iris.Context, tplName string) string {
	mobileTemplate := ctx.Values().GetBoolDefault("mobileTemplate", false)
	if mobileTemplate {
		tplName = "mobile/" + tplName
	}
	return tplName
}

func ViewExists(ctx iris.Context, tplName string) bool {
	//tpl 存放目录，在bootstrap中有
	currentSite := provider.CurrentSite(ctx)
	baseDir := currentSite.GetTemplateDir()
	tplFile := baseDir + "/" + GetViewPath(ctx, tplName)

	_, err := os.Stat(tplFile)
	if err == nil {
		return true
	}
	if os.IsNotExist(err) {
		return false
	}

	return false
}

func CheckTemplateType(ctx iris.Context) {
	//后台不需要处理
	if strings.HasPrefix(ctx.GetCurrentRoute().Path(), "/system") {
		ctx.Next()
		return
	}

	currentSite := provider.CurrentSite(ctx)
	mobileTemplate := false
	switch currentSite.System.TemplateType {
	case config.TemplateTypeSeparate:
		// 电脑+手机，需要根据当前的域名情况来处理模板
		// 三种情况要处理：手机端访问pc端域名，需要执行301操作
		// 手机端访问手机端域名，加载手机端模板
		// pc端访问访问移动端域名，加载手机端模板
		// 特殊情况，没有填写手机端域名
		if currentSite.System.MobileUrl == "" {
			break
		}
		//解析mobileUrl
		mobileUrl, err := url.Parse(currentSite.System.MobileUrl)
		if err != nil {
			break
		}

		if !strings.EqualFold(library.GetHost(ctx), mobileUrl.Hostname()) {
			// 电脑端访问，检查是否需要301
			if ctx.IsMobile() {
				ctx.Redirect(currentSite.System.MobileUrl+ctx.Request().RequestURI, 301)
				return
			}
		} else {
			// 这个时候，访问的是mobile域名，不管什么端访问mobile域名，都直接使用手机模板
			mobileTemplate = true
		}
	case config.TemplateTypeAdapt:
		// 代码适配，如果发现是手机端访问，则启用手机模板
		if ctx.IsMobile() {
			mobileTemplate = true
		}
	default:
		// 自适应，不需要处理
	}

	ctx.Values().Set("mobileTemplate", mobileTemplate)

	ctx.Next()
}

// countedResponseWriter 只多记一个写入字节数，其余行为全部委托给 Iris 原写入器。
// 不能只靠 ResponseWriter().Written()：日志在 defer 里写，那时响应还没 Flush。
type countedResponseWriter struct {
	context.ResponseWriter
	bytes int
}

func (w *countedResponseWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, err
}

// truncateStatisticValue 沿用原来的按字节截断：日志文件是 append-only 的，
// 改成按 rune 会让同一条日志在新旧版本里长度口径不一致。
func truncateStatisticValue(v string, max int) string {
	if len(v) > max {
		return v[:max]
	}
	return v
}

func LogAccess(ctx iris.Context, req *request.LogStatisticRequest, writtenBytes ...int) {
	currentSite := provider.CurrentSite(ctx)
	if currentSite == nil || currentSite.StatisticLog == nil {
		return
	}
	refer := ctx.GetReferrer().String()
	// Url 历史上写的是 referrer，旧统计和详情页都按这个语义读，不能改。
	// 真正请求的路径单独放 Path；Referer 是同一份值的显式字段，供新统计使用。
	referer := truncateStatisticValue(refer, 250)
	path := req.Path
	if path == "" {
		path = ctx.FullRequestURI()
	}
	path = truncateStatisticValue(path, 250)
	userAgent := ctx.GetHeader("User-Agent")
	// 获取蜘蛛与用途类别：同一 UA 下不同 token 类别不同，按 token 归类。
	spider := library.GetSpider(userAgent)
	spiderKind := library.GetSpiderKind(userAgent)
	// 获取设备
	device := library.GetDevice(userAgent)
	// 最多只存储250字符
	userAgent = truncateStatisticValue(userAgent, 250)
	// 蜘蛛请求由入口处的计数写入器提供字节数；其它入口（前端上报）在 defer
	// 阶段读 Written() 还是 -1，按 0 记，不把日志端点的响应大小当成页面大小。
	bytesWritten := 0
	if len(writtenBytes) > 0 {
		bytesWritten = writtenBytes[0]
	}
	if bytesWritten < 0 {
		bytesWritten = 0
	}
	// 命中页面缓存时 Iris 会把 writer 换成 ResponseRecorder，计数写入器收不到数据；
	// 但此时 Content-Length 已经是最终正文长度（实测与响应字节一致），用它兜底。
	if bytesWritten == 0 {
		if n, err := strconv.Atoi(ctx.ResponseWriter().Header().Get("Content-Length")); err == nil && n > 0 {
			bytesWritten = n
		}
	}

	host := ctx.Host()
	if tmp, _, err := net.SplitHostPort(host); err == nil {
		host = tmp
	}
	statistic := &provider.Statistic{
		Spider:        spider,
		SpiderKind:    spiderKind,
		Host:          host,
		Url:           referer,
		Referer:       referer,
		RefererSource: library.GetAIReferrer(referer),
		Path:          path,
		Ip:            ctx.RemoteAddr(),
		Device:        device,
		HttpCode:      req.Code,
		Bytes:         bytesWritten,
		UserAgent:     userAgent,
	}
	// 这里不需要等待
	go currentSite.StatisticLog.Write(statistic)
}

func NewDriver() *captcha.DriverString {
	driver := new(captcha.DriverString)
	driver.Height = 76
	driver.Width = 240
	//driver.NoiseCount = 4
	//driver.ShowLineOptions = captcha.OptionShowSineLine | captcha.OptionShowSlimeLine | captcha.OptionShowHollowLine
	driver.Fonts = []string{"Flim-Flam.ttf", "RitaSmith.ttf"}
	driver.Length = 4
	driver.Source = "1234567890qwertyuipkjhgfdsazxcvbnm"

	return driver
}

func GenerateCaptcha(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	safeSetting := currentSite.Safe
	// 验证码是一次性凭据，绝不能被任何一层缓存回放：
	// 命中缓存会让前端拿到已作废的 captcha_id，表现为"点了图片不换"或验证码永远校验失败。
	ctx.Header("Cache-Control", "no-store, no-cache, must-revalidate, max-age=0")
	ctx.Header("Pragma", "no-cache")                       // HTTP 1.0 兼容
	ctx.Header("Expires", "Thu, 01 Jan 1970 00:00:00 GMT") // 过期时间设为过去
	if safeSetting == nil || safeSetting.Captcha != 1 {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": iris.Map{
				"captcha_off": true,
			},
		})
		return
	}

	var driver = NewDriver().ConvertFonts()
	c := captcha.NewCaptcha(driver, Store)
	id, content, answer := c.Driver.GenerateIdQuestionAnswer()
	item, _ := c.Driver.DrawCaptcha(content)
	c.Store.Set(id, answer)

	bs64 := item.EncodeB64string()

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"captcha_off": false,
			"captcha_id":  id,
			"captcha":     bs64,
		},
	})
}

func SafeVerify(ctx iris.Context, req map[string]string, returnType string, from string) bool {
	currentSite := provider.CurrentSite(ctx)
	if currentSite.Safe == nil {
		return true
	}
	// 检查如果用户是否登录
	// 是否需要验证码
	var contentCaptcha = currentSite.Safe.Captcha == 1
	userGroup := ctx.Values().Get("userGroup")
	if userGroup != nil {
		group, ok := userGroup.(*model.UserGroup)
		if ok && group != nil && group.Setting.ContentNoCaptcha {
			contentCaptcha = !group.Setting.ContentNoCaptcha
		}
	}
	// 检查验证码
	if contentCaptcha {
		captchaId := ctx.PostValueTrim("captcha_id")
		captchaValue := ctx.PostValueTrim("captcha")
		if req != nil && (req["captcha_id"] != "" || req["captcha"] != "") {
			captchaId = req["captcha_id"]
			captchaValue = req["captcha"]
		}
		// 验证 captcha
		if captchaId == "" {
			if returnType == "json" {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  currentSite.TplTr("VerificationCodeIsIncorrect"),
				})
			} else {
				ShowMessage(ctx, currentSite.TplTr("VerificationCodeIsIncorrect"), nil)
			}
			return false
		}
		if ok := Store.Verify(captchaId, captchaValue, true); !ok {
			if returnType == "json" {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  currentSite.TplTr("VerificationCodeIsIncorrect"),
				})
			} else {
				ShowMessage(ctx, currentSite.TplTr("VerificationCodeIsIncorrect"), nil)
			}
			return false
		}
	}
	// 内容长度现在 ContentLimit
	content := ctx.PostValueTrim("content")
	if req != nil && req["content"] != "" {
		content = req["content"]
	}
	if currentSite.Safe.ContentLimit > 0 {
		if utf8.RuneCountInString(content) < currentSite.Safe.ContentLimit {
			if returnType == "json" {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  currentSite.TplTr("TheContentYouSubmittedIsTooShort"),
				})
			} else {
				ShowMessage(ctx, currentSite.TplTr("TheContentYouSubmittedIsTooShort"), nil)
			}
			return false
		}
	}
	// 禁止的内容
	if currentSite.Safe.ContentForbidden != "" {
		forbidden := strings.Split(currentSite.Safe.ContentForbidden, "\n")
		for _, v := range forbidden {
			v = strings.TrimSpace(v)
			if v == "" {
				continue
			}
			if strings.Contains(content, v) {
				if returnType == "json" {
					ctx.JSON(iris.Map{
						"code": config.StatusFailed,
						"msg":  currentSite.TplTr("TheContentYouSubmittedContainsCharactersThatAreNotAllowed"),
					})
				} else {
					ShowMessage(ctx, currentSite.TplTr("TheContentYouSubmittedContainsCharactersThatAreNotAllowed"), nil)
				}
				return false
			}
			if req != nil {
				// 对于req的所有内容都进行判断
				for k, rv := range req {
					if k == "captcha_id" || k == "captcha" || len(rv) == 0 {
						continue
					}
					if strings.Contains(rv, v) {
						if returnType == "json" {
							ctx.JSON(iris.Map{
								"code": config.StatusFailed,
								"msg":  currentSite.TplTr("TheContentYouSubmittedContainsCharactersThatAreNotAllowed"),
							})
						} else {
							ShowMessage(ctx, currentSite.TplTr("TheContentYouSubmittedContainsCharactersThatAreNotAllowed"), nil)
						}
						return false
					}
				}
			}
		}
	}

	ip := ctx.RemoteAddr()
	if ip != "127.0.0.1" {
		// 检查每日限制
		if currentSite.Safe.DailyLimit > 0 {
			var todayCount int64
			if from == "guestbook" {
				currentSite.DB.Model(&model.Guestbook{}).Where("`ip` = ? and `created_time` >= ?", ip, now.BeginningOfDay().Unix()).Count(&todayCount)
			} else if from == "comment" {
				currentSite.DB.Model(&model.Comment{}).Where("`ip` = ? and `created_time` >= ?", ip, now.BeginningOfDay().Unix()).Count(&todayCount)
			}
			if int(todayCount) >= currentSite.Safe.DailyLimit {
				if returnType == "json" {
					ctx.JSON(iris.Map{
						"code": config.StatusFailed,
						"msg":  currentSite.TplTr("TheUpperLimitOfSubmissionsHasBeenReached"),
					})
				} else {
					ShowMessage(ctx, currentSite.TplTr("TheUpperLimitOfSubmissionsHasBeenReached"), nil)
				}
				return false
			}
		}
		// 检查提交间隔
		if currentSite.Safe.IntervalLimit > 0 {
			var lastTime int64
			if from == "guestbook" {
				if userName, ok := req["user_name"]; ok {
					// if username is longer then normal
					if len(userName) > 50 {
						if returnType == "json" {
							ctx.JSON(iris.Map{
								"code": config.StatusFailed,
								"msg":  currentSite.TplTr("IllegalRequest"),
							})
						} else {
							ShowMessage(ctx, currentSite.TplTr("IllegalRequest"), nil)
						}
						return false
					}
				}
				err := currentSite.DB.Model(&model.Guestbook{}).Where("`ip` = ?", ip).Order("id desc").Pluck("created_time", &lastTime).Error
				if err != nil {
					if contact, ok := req["contact"]; ok {
						err = currentSite.DB.Model(&model.Guestbook{}).Where("`contact` = ?", contact).Order("id desc").Pluck("created_time", &lastTime).Error
					}
				}
				if err != nil {
					if userName, ok := req["user_name"]; ok {
						currentSite.DB.Model(&model.Guestbook{}).Where("`user_name` = ?", userName).Order("id desc").Pluck("created_time", &lastTime)
					}
				}
			} else if from == "comment" {
				currentSite.DB.Model(&model.Comment{}).Where("`ip` = ?", ip).Order("id desc").Pluck("created_time", &lastTime)
			}
			if lastTime > 0 && lastTime >= time.Now().Unix()-int64(currentSite.Safe.IntervalLimit) {
				if returnType == "json" {
					ctx.JSON(iris.Map{
						"code": config.StatusFailed,
						"msg":  currentSite.TplTr("PleaseDoNotSubmitMultipleTimesInAShortPeriodOfTime"),
					})
				} else {
					ShowMessage(ctx, currentSite.TplTr("PleaseDoNotSubmitMultipleTimesInAShortPeriodOfTime"), nil)
				}
				return false
			}
		}
	}

	return true
}

var isLimiting int32 = 0 // 原子操作标识

func UseLimiter(ctx iris.Context) bool {
	// 后台地址跳过，静态文件跳过
	uri := ctx.RequestPath(false)
	if strings.HasPrefix(uri, "/static") || strings.HasPrefix(uri, "/system") || strings.HasPrefix(uri, "/uploads") || strings.HasPrefix(uri, "/favicon.ico") || strings.HasSuffix(uri, "/api/import") {
		// 这两个特殊处理
		if strings.HasPrefix(uri, "/static") || strings.HasPrefix(uri, "/uploads") {
			currentSite := provider.CurrentSite(ctx)
			// 没启用拦截器
			if currentSite.Limiter == nil {
				return false
			}
			// 是否禁止空refer，只对 uploads,static 目录生效
			if currentSite.Limiter.IsBanEmptyRefer() {
				refer := ctx.GetReferrer()
				if refer.Raw == "" {
					return true
				}
			}
		}
		return false
	}
	// 如果内存使用超过了阈值，则不给访问，在这个时间开始5秒内的所有链接不能访问
	if isLimiting == 1 {
		log.Println("isLimiting", isLimiting, "429")
		ctx.StatusCode(http.StatusTooManyRequests) // Too Many Requests
		return true
	}
	currentSite := provider.CurrentSite(ctx)
	if currentSite.Limiter != nil && currentSite.Limiter.MemPercent > 50 {
		_, appUsedPercent, sysFreePercent := library.GetSystemMemoryUsage()
		//触发限流条件（示例阈值，需根据服务器配置调整）
		if appUsedPercent > float64(currentSite.Limiter.MemPercent) || sysFreePercent < float64(100-currentSite.Limiter.MemPercent) {
			atomic.StoreInt32(&isLimiting, 1)
			time.AfterFunc(5*time.Second, func() {
				atomic.StoreInt32(&isLimiting, 0)
			})
			ctx.StatusCode(http.StatusTooManyRequests)
			return true
		}
	}
	atomic.StoreInt32(&isLimiting, 0)
	//end
	// 没启用拦截器
	if currentSite.Limiter == nil {
		return false
	}
	// 如果放行蜘蛛，就进行判断
	if currentSite.Limiter.IsAllowSpider() {
		// spider 跳过
		userAgent := ctx.GetHeader("User-Agent")
		//获取蜘蛛
		spider := library.GetSpider(userAgent)
		if spider != "" {
			return false
		}
	}

	ip := ctx.RemoteAddr()

	// 白名单跳过
	if currentSite.Limiter.IsWhiteIp(ip) {
		return false
	}

	// 是否禁止空ua
	if currentSite.Limiter.IsBanEmptyAgent() {
		userAgent := ctx.GetHeader("User-Agent")
		if userAgent == "" {
			return true
		}
	}

	// 检查IP是否已被封禁
	if currentSite.Limiter.IsIPBlocked(ip) {
		ctx.StatusCode(http.StatusForbidden)
		_, _ = ctx.WriteString("Your IP is blocked.")
		return true
	}

	// 记录IP访问，并检查是否超出阈值
	if !currentSite.Limiter.RecordIPVisit(ip) {
		currentSite.Limiter.BlockIP(ip)
		ctx.StatusCode(http.StatusTooManyRequests)
		_, _ = ctx.WriteString("Too many requests from this IP.")
		return true
	}

	// 正常处理请求
	return false
}
