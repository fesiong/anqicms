package provider

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"kandaoni.com/anqicms/config"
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

// 自动生成的 robots.txt 里逐个点名的爬虫名单。
//
// 名单来自 library（AICrawlers / searchEngineNames 的 RobotsAgent 字段），
// 与 HTTP 层 spiderBanKind 的 GetSpiderKind 同源（R-1002/R-1005）：
// 新增 UA 只在 library 登记一处，robots 分组与 403 判定自动保持一致。
var (
	robotsExplicitSearchBots = library.RobotsAgentsByKind(library.SpiderKindSearch)
	robotsTrainingBots       = library.RobotsAgentsByKind(library.SpiderKindTrain)
	robotsUserFetchers       = library.RobotsAgentsByKind(library.SpiderKindUser)
)

// robotsTrackPaths 是前台 PV 追踪类端点（R-1004）：自动生成中恒为 Disallow，
// 它们只消耗配额、没有可索引内容。补在兜底组与放行组里，避免具体分组覆盖 * 后失效。
// 事件上报端点（/api/stats/*）与旧 /api/log 同属纯打点；tracker.js 不列入，
// 避免爬虫渲染页面时取不到脚本而误判页面可用性（其自身也无索引价值）。
var robotsTrackPaths = []string{"/api/log", "/api/stats/collect", "/api/stats/pixel.gif"}

// RobotsPreset 是 robots 预设档位（R-1001）。预设只写既有开关，不新增 mode 配置。
const (
	RobotsPresetCustom   = "custom"
	RobotsPresetGeoOpen  = "geo_open"
	RobotsPresetAllBlock = "all_block"
)

// RobotsPresetOptions 是全部合法预设档位（供校验与文档）。
var RobotsPresetOptions = []string{RobotsPresetCustom, RobotsPresetGeoOpen, RobotsPresetAllBlock}

// normalizeRobotsPreset 统一预设名的大小写与空白。
func normalizeRobotsPreset(preset string) string {
	return strings.ToLower(strings.TrimSpace(preset))
}

// ApplyRobotsPreset 把预设档位一次性写进既有开关（R-1001/R-1002）。
//
//   - custom：不动（现状，由站长逐项调整）；
//   - geo_open：BanSpider=0，SpiderBanKinds=["train"]。等价于 R-1002：
//     检索类（含 Bytespider）显式放行，训练类整组 Disallow，* 兜底保留
//     /system、/static（并含追踪端点）。PerplexityBot 在 library 中归类为
//     检索类，因此按 R-1005 与 HTTP 403 一致的约束保持放行；
//   - all_block：BanSpider=1（等价于全部拒绝）。
//
// 返回是否产生实际改动；未知档位返回错误且不修改 system。
func ApplyRobotsPreset(system *config.SystemConfig, preset string) (bool, error) {
	if system == nil {
		return false, errors.New("站点配置不存在")
	}
	preset = normalizeRobotsPreset(preset)
	switch preset {
	case RobotsPresetCustom:
		return false, nil
	case RobotsPresetGeoOpen:
		changed := system.BanSpider != 0 || len(system.SpiderBanKinds) != 1 ||
			system.SpiderBanKinds[0] != library.SpiderKindTrain
		system.BanSpider = 0
		// R-1002 只要求拦截训练类抓取器；保留 * 兜底 /system /static，
		// 且不误伤用户触发抓取（ChatGPT-User/Claude-User）与未识别爬虫。
		system.SpiderBanKinds = []string{library.SpiderKindTrain}
		return changed, nil
	case RobotsPresetAllBlock:
		changed := system.BanSpider != 1
		system.BanSpider = 1
		return changed, nil
	default:
		return false, fmt.Errorf("不支持的 robots 预设档位：%s（可选：%s）",
			preset, strings.Join(RobotsPresetOptions, " / "))
	}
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
		for _, path := range robotsTrackPaths {
			builder.WriteString("Disallow: ")
			builder.WriteString(path)
			builder.WriteString("\n")
		}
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
	// 训练类 / 用户触发类：开启对应类别时整组 Disallow: /。
	if banKinds[library.SpiderKindTrain] {
		writeRobotsGroup(&builder, robotsTrainingBots, false)
	} else if banKinds[library.SpiderKindOther] {
		// 拦未识别时 * 组是 Disallow: /（覆盖所有未显式分组 UA），
		// 未拦截的训练类必须显式放行，否则会出现「robots 拒抓但 HTTP 200」
		// —— 违反 R-1005 的一致性要求。
		writeRobotsGroup(&builder, robotsTrainingBots, true)
	}
	if banKinds[library.SpiderKindUser] {
		writeRobotsGroup(&builder, robotsUserFetchers, false)
	} else if banKinds[library.SpiderKindOther] {
		writeRobotsGroup(&builder, robotsUserFetchers, true)
	}

	// 兜底组。拦「未识别」时 Disallow: /，已显式登记的分组不受影响
	// （robots 协议里具体分组覆盖 *）。放行时保留核心禁区与追踪端点（R-1004）。
	builder.WriteString("User-agent: *\n")
	if banKinds[library.SpiderKindOther] {
		builder.WriteString("Disallow: /\n")
	} else {
		builder.WriteString("Disallow: /system\nDisallow: /static\n")
		for _, path := range robotsTrackPaths {
			builder.WriteString("Disallow: ")
			builder.WriteString(path)
			builder.WriteString("\n")
		}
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
