package provider

import (
	"os"
	"strings"

	"kandaoni.com/anqicms/library"
)

// autoRobotsSitemapAddress 返回当前站点 sitemap 的绝对地址。
//
// 取值口径与 sitemap 文件里 Loc 一致（见 provider/sitemap.go）：优先前台网址
// （CDN / 前后端分离），未设置则回落到站点网址。配置缺失或格式非法时返回空串
// —— robots.txt 的 Sitemap 必须是绝对地址，写相对路径或写一个 404 地址都不如
// 不写，所以这里宁可返回空也不拼半条指令出来。
func autoRobotsSitemapAddress(currentSite *Website) string {
	// 未初始化站点会留 System == nil（见 provider/website.go 的 DB == nil 分支），
	// 裸解引用会直接打崩进程。
	if currentSite == nil || currentSite.System == nil || currentSite.PluginSitemap == nil {
		return ""
	}
	kind := currentSite.PluginSitemap.Type
	// 只有这两种格式真正对外提供（见 controller/common.go 的 sitemap 分发分支）。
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

// BuildAutoRobots 生成默认 robots.txt。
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
func BuildAutoRobots(currentSite *Website) string {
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

// pushRobotsToStorage 把 robots 内容推送到静态服务器（若已配置）。
func (w *Website) pushRobotsToStorage(content string) {
	if w == nil || w.CacheStorage == nil || w.PluginHtmlCache == nil {
		return
	}
	_ = w.ReplaceAndSendCacheFile("robots.txt", []byte(content))
}

// SyncAutoRobots 在影响默认 robots 的配置（按类别拦截、站点网址、sitemap 格式等）
// 保存后调用。
//
// oldAuto 是配置变更前 BuildAutoRobots 的结果。处理规则：
//   - 本地 robots.txt 等于旧默认内容（用户没改写过这份默认值）→ 跟随新配置重写；
//   - 本地是用户自定义内容 → 保持原样，避免覆盖站长手写规则；
//   - 本地文件不存在或为空 → 前台本来就走动态生成，只需刷新静态服务器上的副本。
func (w *Website) SyncAutoRobots(oldAuto string) error {
	if w == nil || w.PublicPath == "" {
		return nil
	}
	nextAuto := BuildAutoRobots(w)
	robotsPath := w.PublicPath + "robots.txt"

	data, err := os.ReadFile(robotsPath)
	if err != nil {
		w.pushRobotsToStorage(nextAuto)
		return nil
	}
	current := string(data)
	if strings.TrimSpace(current) == "" {
		if err := os.Remove(robotsPath); err != nil && !os.IsNotExist(err) {
			return err
		}
		w.pushRobotsToStorage(nextAuto)
		return nil
	}
	if current != oldAuto || current == nextAuto {
		return nil
	}

	if err := w.saveRobotsFile(nextAuto, maxRobotsTxtBytes); err != nil {
		return err
	}
	_ = w.SyncHtmlCacheToStorage(robotsPath, "robots.txt")

	return nil
}
