package library

import (
	"net"
	"net/url"
	"strings"
)

// AICrawler 是一条 AI 抓取器登记项。
//
// Token 用于 UA 子串匹配（小写），Vendor 是后台聚合展示名，Kind 是用途类别：
// search=检索/引用、user=用户当场触发、train=训练语料、other=用途未公开。
// 同一厂商的不同 token 类别可以不同（GPTBot 是 train、OAI-SearchBot 是 search、
// ChatGPT-User 是 user），所以类别必须挂在 token 上而不是厂商上。
type AICrawler struct {
	Token  string
	Vendor string
	Kind   string
	// RobotsAgent 是 robots.txt 显式分组里使用的 User-agent 名称（空串表示只靠 * 兜底）。
	// 与 Kind 同表维护：新增爬虫只改 AICrawlers 一处，HTTP 拦截与 robots 输出自动同源。
	RobotsAgent string
}

// AICrawlers 是 AI 抓取器的单一事实源。SpiderNames 里的 AI 规则由它生成，
// 日志归类与 robots 分类都读这里，避免两份名单悄悄漂移。
//
// 顺序有意义：更具体的 token 必须排在通用子串之前（anthropic-ai 与
// anthropic 之类），同时全部排在 SpiderNames 的 spider/bot 兜底之前。
var AICrawlers = []AICrawler{
	{Token: "gptbot", Vendor: "GPTBot", Kind: SpiderKindTrain, RobotsAgent: "GPTBot"},
	{Token: "oai-searchbot", Vendor: "GPTBot", Kind: SpiderKindSearch, RobotsAgent: "OAI-SearchBot"},
	{Token: "oai-adsbot", Vendor: "GPTBot", Kind: SpiderKindOther},
	{Token: "chatgpt-user", Vendor: "GPTBot", Kind: SpiderKindUser, RobotsAgent: "ChatGPT-User"},
	{Token: "claudebot", Vendor: "ClaudeBot", Kind: SpiderKindTrain, RobotsAgent: "ClaudeBot"},
	{Token: "claude-searchbot", Vendor: "ClaudeBot", Kind: SpiderKindSearch, RobotsAgent: "Claude-SearchBot"},
	{Token: "anthropic-ai", Vendor: "ClaudeBot", Kind: SpiderKindTrain, RobotsAgent: "anthropic-ai"},
	{Token: "claude-web", Vendor: "ClaudeBot", Kind: SpiderKindUser, RobotsAgent: "Claude-Web"},
	// Claude-User 的 UA 既没有 bot 也没有 spider，联系串也不是 claudebot@。
	{Token: "claude-user", Vendor: "ClaudeBot", Kind: SpiderKindUser, RobotsAgent: "Claude-User"},
	{Token: "perplexitybot", Vendor: "PerplexityBot", Kind: SpiderKindSearch, RobotsAgent: "PerplexityBot"},
	{Token: "perplexity-user", Vendor: "PerplexityBot", Kind: SpiderKindUser, RobotsAgent: "Perplexity-User"},
	{Token: "google-extended", Vendor: "GoogleAI", Kind: SpiderKindTrain, RobotsAgent: "Google-Extended"},
	{Token: "applebot-extended", Vendor: "AppleAI", Kind: SpiderKindTrain, RobotsAgent: "Applebot-Extended"},
	{Token: "meta-externalagent", Vendor: "MetaAI", Kind: SpiderKindTrain, RobotsAgent: "meta-externalagent"},
	{Token: "amazonbot", Vendor: "Amazonbot", Kind: SpiderKindTrain, RobotsAgent: "Amazonbot"},
	{Token: "ccbot", Vendor: "CCBot", Kind: SpiderKindTrain, RobotsAgent: "CCBot"},
	// R-1002 明确点名的第三方数据抓取器；与训练类同口径（robots + HTTP 403 一致）。
	{Token: "omgili", Vendor: "Omgili", Kind: SpiderKindTrain, RobotsAgent: "omgili"},
	{Token: "imagesiftbot", Vendor: "ImagesiftBot", Kind: SpiderKindTrain, RobotsAgent: "ImagesiftBot"},
	{Token: "cohere-ai", Vendor: "Cohere", Kind: SpiderKindTrain, RobotsAgent: "cohere-ai"},
	{Token: "youbot", Vendor: "YouBot", Kind: SpiderKindSearch, RobotsAgent: "YouBot"},
	{Token: "mistralai-user", Vendor: "MistralAI", Kind: SpiderKindUser, RobotsAgent: "MistralAI-User"},
	// 国内 AI 蜘蛛。用途没有官方说明的一律 other：分类会直接影响抓取策略，
	// 不能靠猜测把「可能只是检索」的爬虫标成检索类。
	{Token: "doubaobot", Vendor: "DoubaoBot", Kind: SpiderKindTrain, RobotsAgent: "DoubaoBot"},
	{Token: "doubao-user", Vendor: "DoubaoBot", Kind: SpiderKindUser, RobotsAgent: "Doubao-User"},
	{Token: "deepseekbot", Vendor: "DeepSeekBot", Kind: SpiderKindTrain, RobotsAgent: "DeepSeekBot"},
	{Token: "deepseek-bot", Vendor: "DeepSeekBot", Kind: SpiderKindTrain, RobotsAgent: "deepseek-bot"},
	{Token: "deepseek-user", Vendor: "DeepSeekBot", Kind: SpiderKindUser, RobotsAgent: "DeepSeek-User"},
	{Token: "erniebot", Vendor: "ERNIEBot", Kind: SpiderKindOther},
	{Token: "yiyanbot", Vendor: "ERNIEBot", Kind: SpiderKindOther},
	{Token: "yuanbaobot", Vendor: "YuanbaoBot", Kind: SpiderKindOther},
	{Token: "tencentaispider", Vendor: "YuanbaoBot", Kind: SpiderKindOther},
	{Token: "qwenbot", Vendor: "QwenBot", Kind: SpiderKindOther},
	{Token: "moonshotbot", Vendor: "KimiBot", Kind: SpiderKindOther},
	{Token: "kimibot", Vendor: "KimiBot", Kind: SpiderKindOther},
	{Token: "kimi-user", Vendor: "KimiBot", Kind: SpiderKindUser, RobotsAgent: "Kimi-User"},
	{Token: "kimi-searchbot", Vendor: "KimiBot", Kind: SpiderKindSearch, RobotsAgent: "Kimi-SearchBot"},
	{Token: "chatglm-spider", Vendor: "ChatGLM", Kind: SpiderKindOther},
	// 以下来自线上 access.log 实况，旧规则下全部落 other。
	{Token: "linkupbot", Vendor: "LinkupBot", Kind: SpiderKindSearch, RobotsAgent: "LinkupBot"},
	{Token: "exasearchbot", Vendor: "ExaBot", Kind: SpiderKindSearch, RobotsAgent: "ExaSearchBot"},
	{Token: "dataforseobot", Vendor: "DataForSeoBot", Kind: SpiderKindSearch, RobotsAgent: "DataForSeoBot"},
	{Token: "elevenlabscrawler", Vendor: "ElevenLabs", Kind: SpiderKindOther},
	{Token: "duckassistbot", Vendor: "DuckAssist", Kind: SpiderKindUser, RobotsAgent: "DuckAssistBot"},
	{Token: "bravebot", Vendor: "BraveBot", Kind: SpiderKindSearch, RobotsAgent: "BraveBot"},
	{Token: "grokbot", Vendor: "GrokBot", Kind: SpiderKindOther},
	{Token: "azureai-searchbot", Vendor: "AzureAI", Kind: SpiderKindSearch, RobotsAgent: "AzureAI-SearchBot"},
}

// searchEngineNames 是传统搜索引擎识别规则，排在 AI 规则之前。
// Bytespider 归检索：字节同时也用它做头条/抖音索引，拦训练类不该顺手拦掉。
var searchEngineNames = []NameVal{
	{Name: "googlebot", Val: "google", Kind: SpiderKindSearch, RobotsAgent: "Googlebot"},
	{Name: "bingbot", Val: "bing", Kind: SpiderKindSearch, RobotsAgent: "bingbot"},
	{Name: "baiduspider", Val: "baidu", Kind: SpiderKindSearch, RobotsAgent: "Baiduspider"},
	{Name: "360spider", Val: "360", Kind: SpiderKindSearch, RobotsAgent: "360Spider"},
	{Name: "yahoo!", Val: "yahoo", Kind: SpiderKindSearch, RobotsAgent: "Yahoo!"},
	{Name: "sogou", Val: "sogou", Kind: SpiderKindSearch, RobotsAgent: "Sogou"},
	{Name: "bytespider", Val: "byte", Kind: SpiderKindSearch, RobotsAgent: "Bytespider"},
	{Name: "yisouspider", Val: "yisou", Kind: SpiderKindSearch, RobotsAgent: "YisouSpider"},
	{Name: "yandexbot", Val: "yandex", Kind: SpiderKindSearch, RobotsAgent: "YandexBot"},
}

// genericSpiderNames 必须留在表尾：识别不出具体来源时才落 other。
var genericSpiderNames = []NameVal{
	{Name: "spider", Val: "other", Kind: SpiderKindOther},
	{Name: "bot", Val: "other", Kind: SpiderKindOther},
}

func buildSpiderNames() []NameVal {
	names := make([]NameVal, 0, len(searchEngineNames)+len(AICrawlers)+len(genericSpiderNames))
	names = append(names, searchEngineNames...)
	for _, c := range AICrawlers {
		names = append(names, NameVal{Name: c.Token, Val: c.Vendor, Kind: c.Kind, RobotsAgent: c.RobotsAgent})
	}
	return append(names, genericSpiderNames...)
}

// GetAICrawler 返回 UA 命中的第一条 AI 抓取器规则。只查 AI 名单，
// 所以传统搜索引擎（googlebot 等）不会混进 AI 抓取统计。
func GetAICrawler(ua string) (AICrawler, bool) {
	ua = strings.ToLower(ua)
	for _, c := range AICrawlers {
		if strings.Contains(ua, c.Token) {
			return c, true
		}
	}
	return AICrawler{}, false
}

// IsAICrawlerVendor 判断日志里的蜘蛛名是否属于 AI 抓取器。
// 用厂商名而不是 UA 再匹配一遍：日志里已经归类过，重算会让两个口径漂移。
func IsAICrawlerVendor(vendor string) bool {
	for _, c := range AICrawlers {
		if c.Vendor == vendor {
			return true
		}
	}
	return false
}

// AIReferrer 是「访问来自哪个 AI」的域名归类规则。
// Source 是稳定的英文 key，前端按语种显示名称；不要在这里放中文文案。
type AIReferrer struct {
	Domain string
	Source string
}

// AIReferrers 按域名后缀匹配（带点边界），从具体子域到主域都可归类。
var AIReferrers = []AIReferrer{
	{Domain: "chatgpt.com", Source: "chatgpt"},
	{Domain: "openai.com", Source: "chatgpt"},
	{Domain: "perplexity.ai", Source: "perplexity"},
	{Domain: "doubao.com", Source: "doubao"},
	{Domain: "doubao.cn", Source: "doubao"},
	{Domain: "kimi.ai", Source: "kimi"},
	{Domain: "moonshot.cn", Source: "kimi"},
	{Domain: "deepseek.com", Source: "deepseek"},
	{Domain: "yuanbao.tencent.com", Source: "yuanbao"},
	{Domain: "claude.ai", Source: "claude"},
	{Domain: "anthropic.com", Source: "claude"},
	{Domain: "gemini.google.com", Source: "gemini"},
	{Domain: "copilot.microsoft.com", Source: "copilot"},
	{Domain: "you.com", Source: "you"},
	{Domain: "x.ai", Source: "grok"},
	{Domain: "yiyan.baidu.com", Source: "yiyan"},
	{Domain: "chatglm.cn", Source: "chatglm"},
	{Domain: "zhipuai.cn", Source: "chatglm"},
}

// GetAIReferrer 从 referrer 原文归类出 AI 来源 key，非 AI 返回空串。
// 常见输入是完整 URL，也可能是只有 host 的旧日志值；没有 scheme 时补一个再解析。
func GetAIReferrer(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	candidate := raw
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return ""
	}
	// Hostname() 已去掉端口；再剥掉 www. 以避免重复登记。
	host = strings.TrimPrefix(host, "www.")
	for _, r := range AIReferrers {
		if host == r.Domain || strings.HasSuffix(host, "."+r.Domain) {
			return r.Source
		}
	}
	return ""
}

// HostWithoutPort 供日志与统计共用：只取 host，不带端口。
func HostWithoutPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return strings.ToLower(h)
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}
