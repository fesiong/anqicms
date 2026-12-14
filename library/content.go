package library

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/gomarkdown/markdown"
	"github.com/gomarkdown/markdown/html"
	"github.com/gomarkdown/markdown/parser"
	"github.com/kataras/iris/v12"
)

func StripTags(src string) string {
	//将HTML标签全转换成小写
	re, _ := regexp.Compile("\\<[\\S\\s]+?\\>")
	src = re.ReplaceAllStringFunc(src, strings.ToLower)
	//去除STYLE
	re, _ = regexp.Compile("\\<style[\\S\\s]+?\\</style\\>")
	src = re.ReplaceAllString(src, "")
	//去除SCRIPT
	re, _ = regexp.Compile("\\<script[\\S\\s]+?\\</script\\>")
	src = re.ReplaceAllString(src, "")
	//去除所有尖括号内的HTML代码，并换成换行符
	re, _ = regexp.Compile("\\<[\\S\\s]+?\\>")
	src = re.ReplaceAllString(src, "\n")
	//去除连续的换行符
	re, _ = regexp.Compile("\\s{2,}")
	src = re.ReplaceAllString(src, "\n")
	return strings.TrimSpace(src)
}

func Case2Camel(name string) string {
	name = strings.Replace(name, "_", " ", -1)
	name = strings.Title(name)
	return strings.Replace(name, " ", "", -1)
}

func ParseUrlToken(name string) string {
	if name == "" {
		return name
	}
	name = strings.ToLower(name)
	name = strings.Replace(name, " ", "-", -1)
	name = strings.Replace(name, "_", "-", -1)
	if name == "" {
		return name
	}
	names := []rune(name)
	for i := 0; i < len(names); i++ {
		if (names[i] >= 48 && names[i] <= 57) || (names[i] >= 97 && names[i] <= 122) || names[i] == 45 {
			// 这个范围是对的
		} else {
			// 需要删除
			names = append(names[:i], names[i+1:]...)
			i--
		}
	}
	//去除连续的换行符
	re, _ := regexp.Compile("-{2,}")
	name = re.ReplaceAllString(name, "-")
	if len(name) > 150 {
		name = name[:150]
	}
	return name
}

func IsNumericEnding(s string) bool {
	// 使用正则表达式判断是否以数字结尾
	re := regexp.MustCompile(`\d+$`)
	return re.MatchString(s)
}

func ReplaceSingleSpace(content string) string {
	// 将单个&nbsp;替换为空格
	re, _ := regexp.Compile(`(&nbsp;|\xA0)+`)
	content = re.ReplaceAllStringFunc(content, func(s string) string {
		if s == "&nbsp;" || s == "\xA0" {
			return " "
		}
		return s
	})

	return content
}

func EscapeString(v string) string {
	var pos = 0
	if len(v) == 0 {
		return ""
	}
	buf := make([]byte, len(v[:])*2)
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch c {
		case '\x00':
			buf[pos] = '\\'
			buf[pos+1] = '0'
			pos += 2
		case '\n':
			buf[pos] = '\\'
			buf[pos+1] = 'n'
			pos += 2
		case '\r':
			buf[pos] = '\\'
			buf[pos+1] = 'r'
			pos += 2
		case '\x1a':
			buf[pos] = '\\'
			buf[pos+1] = 'Z'
			pos += 2
		case '\'':
			buf[pos] = '\\'
			buf[pos+1] = '\''
			pos += 2
		case '"':
			buf[pos] = '\\'
			buf[pos+1] = '"'
			pos += 2
		case '\\':
			buf[pos] = '\\'
			buf[pos+1] = '\\'
			pos += 2
		default:
			buf[pos] = c
			pos++
		}
	}
	return string(buf[:pos])
}

func GetHost(ctx iris.Context) string {
	// maybe real host in X-Host
	host := ctx.GetHeader("X-Host")
	if host == "" {
		host = ctx.Host()
	}
	// remove port from host
	if tmp, _, err := net.SplitHostPort(host); err == nil {
		host = tmp
	}

	switch host {
	// We could use the netutil.LoopbackRegex but leave it as it's for now, it's faster.
	case "localhost", "127.0.0.1", "0.0.0.0", "::1", "[::1]", "0:0:0:0:0:0:0:0", "0:0:0:0:0:0:0:1":
		// loopback.
		return "localhost"
	default:
		return host
	}
}

// ParseDescription 对于超过250字的描述，截取的时候，以标点符号为准
func ParseDescription(content string, num int) (description string) {
	if utf8.RuneCountInString(content) > num {
		content = string([]rune(content)[:num])
	}
	lastIndex := strings.LastIndexAny(content, " !,.:;?~。？！，、；：…")
	if lastIndex >= num-50 {
		description = content[:lastIndex]
	} else {
		description = content
	}

	return
}

// MarkdownToHTML 将markdown转换为html
// args[0] = baseUrl
// args[1] = filterOutLink
func MarkdownToHTML(mdStr string, args ...interface{}) string {
	if len(mdStr) == 0 {
		return ""
	}
	// 换行转换成p
	//mdStr = strings.ReplaceAll(mdStr, "\n", "  \n")
	md := []byte(mdStr)
	// create Markdown parser with extensions
	extensions := parser.CommonExtensions | parser.NoEmptyLineBeforeBlock
	p := parser.NewWithExtensions(extensions)
	doc := p.Parse(md)

	// create HTML renderer with extensions
	htmlFlags := html.CommonFlags | html.HrefTargetBlank
	opts := html.RendererOptions{Flags: htmlFlags}
	renderer := html.NewRenderer(opts)

	md = markdown.Render(doc, renderer)
	// 不转换 mermaid 的 code
	re, _ := regexp.Compile(`(?is)<pre><code class="language-mermaid">(.*?)</code></pre>`)
	md = re.ReplaceAllFunc(md, func(bs []byte) []byte {
		match := re.FindSubmatch(bs)
		if len(match) < 2 {
			return bs
		}
		buff := bytes.NewBuffer(nil)
		buff.WriteString("<pre class=\"mermaid\">")
		buff.Write(match[1])
		buff.WriteString("</pre>")
		return buff.Bytes()
	})
	if len(args) == 2 {
		baseUrl, _ := args[0].(string)
		filterOutLink, _ := args[1].(int)
		if filterOutLink == 2 {
			baseHost := ""
			urls, err := url.Parse(baseUrl)
			if err == nil {
				baseHost = urls.Host
			}
			// 添加 nofollow
			re, _ = regexp.Compile(`(?is)<a.*?href="(.+?)".*?>`)
			md = re.ReplaceAllFunc(md, func(bs []byte) []byte {
				match := re.FindSubmatch(bs)
				if len(match) < 2 {
					return bs
				}
				if bytes.HasPrefix(match[1], []byte("http")) || bytes.HasPrefix(match[1], []byte("//")) {
					aUrl, err2 := url.Parse(string(match[1]))
					if err2 == nil {
						if aUrl.Host != "" && aUrl.Host != baseHost {
							//过滤外链
							newUrl := append(match[1], []byte(`" rel="nofollow`)...)
							bs = bytes.Replace(bs, match[1], newUrl, 1)
						}
					}
				}

				return bs
			})
		}
	}

	return string(md)
}

func HtmlToMarkdown(htmlStr string) string {
	// 如果本身就是Markdown，直接返回
	if !strings.HasPrefix(strings.TrimSpace(htmlStr), "<") {
		return htmlStr
	}
	markdown, err := htmltomarkdown.ConvertString(htmlStr)
	if err != nil {
		return htmlStr
	}

	return markdown
}

type ContentTitle struct {
	Anchor   string          `json:"anchor"`
	Title    string          `json:"title"`
	Tag      string          `json:"tag"`
	Level    int             `json:"level"`
	Prefix   string          `json:"prefix"`
	Children []*ContentTitle `json:"children,omitempty"`
}

// ParseContentTitles 获取toc，showType = list|children
func ParseContentTitles(content, showType string) ([]*ContentTitle, string) {
	re, _ := regexp.Compile(`(?is)<(h\d)([^>]*)>(.*?)</h\d>`)
	re2, _ := regexp.Compile(`<(h\d)([^>]*)>`)
	var titles []*ContentTitle
	var rootTitles []*ContentTitle
	var levelStack []int
	var prefix []int64
	content = re.ReplaceAllStringFunc(content, func(s string) string {
		match := re.FindStringSubmatch(s)
		tag := strings.ToLower(match[1])
		currentLevel, _ := strconv.Atoi(strings.TrimLeft(tag, "h"))

		// 计算标题层级关系
		if len(levelStack) == 0 {
			levelStack = append(levelStack, currentLevel)
		} else {
			// 如果当前标题等级更高（数字更小），移除栈中比它高的等级
			for len(levelStack) > 0 && currentLevel <= levelStack[len(levelStack)-1] {
				levelStack = levelStack[:len(levelStack)-1]
			}
			levelStack = append(levelStack, currentLevel)
		}

		// 构建前缀编号
		if len(levelStack) <= len(prefix) {
			prefix = prefix[:len(levelStack)]
			if len(prefix) > 0 {
				prefix[len(prefix)-1]++
			} else {
				prefix = append(prefix, 1)
			}
		} else {
			prefix = append(prefix, 1)
		}

		title := strings.TrimSpace(strings.ReplaceAll(StripTags(match[3]), "\n", " "))
		itemPrefix := JoinInt(prefix, ".")
		anchor := strings.ReplaceAll(itemPrefix, ".", "-") + "-" + GetPinyin(title, true)
		cTitle := &ContentTitle{
			Anchor:   "#" + anchor,
			Title:    title,
			Tag:      tag,
			Level:    len(levelStack),
			Prefix:   itemPrefix,
			Children: make([]*ContentTitle, 0),
		}

		// 根据展示类型构建结构
		if showType == "list" {
			titles = append(titles, cTitle)
		} else { // children模式
			if len(levelStack) == 1 {
				// 顶级标题作为根节点
				rootTitles = append(rootTitles, cTitle)
				titles = append(titles, rootTitles[len(rootTitles)-1])
			} else {
				// 找到最近的父级标题并添加为子节点
				for i := len(titles) - 1; i >= 0; i-- {
					if titles[i].Level == len(levelStack)-1 {
						titles[i].Children = append(titles[i].Children, cTitle)
						break
					}
				}
				// 将当前标题也添加到扁平列表中，以便后续查找
				titles = append(titles, cTitle)
			}
		}

		// 替换原始HTML中的标题标签，添加锚点ID
		s = re2.ReplaceAllStringFunc(s, func(s2 string) string {
			if strings.Contains(s2, "id=\"") {
				// 先删除原始的id属性
				re3, _ := regexp.Compile(`(?is)id=".*?"`)
				s2 = re3.ReplaceAllString(s2, "")
			}

			return strings.TrimSuffix(s2, ">") + fmt.Sprintf(` id="%s">`, anchor)
		})

		return s
	})

	if showType != "list" {
		return rootTitles, content
	}
	return titles, content
}

// 蜘蛛类别。后台「按类别拦截」与自动生成 robots.txt 都读这里，
// 不再各自维护第二份名单。
const (
	// SpiderKindSearch 检索类：搜索引擎，以及为用户提问去检索/引用网页的 AI 机器人。
	// 拦掉等于放弃搜索收录与 AI 引用流量，是四个类别里代价最大的。
	SpiderKindSearch = "search"
	// SpiderKindTrain 训练类：抓取语料用于模型训练。拦掉不影响收录。
	SpiderKindTrain = "train"
	// SpiderKindUser 用户触发：用户当场让 AI 读这一页（浏览器/插件发起的抓取）。
	// UA 里通常既没有 bot 也没有 spider，靠通用兜底抓不到。
	SpiderKindUser = "user"
	// SpiderKindOther 未识别：命中通用 spider/bot 兜底的 UA，或用途未公开的爬虫。
	SpiderKindOther = "other"
)

// SpiderKinds 是全部合法类别，用于配置白名单校验。
var SpiderKinds = []string{SpiderKindSearch, SpiderKindTrain, SpiderKindUser, SpiderKindOther}

type NameVal struct {
	Name string
	Val  string
	// Kind 是蜘蛛类别，取值见 SpiderKind* 常量。DeviceNames 不使用该字段。
	Kind string
}

// SpiderNames 是默认蜘蛛识别表。AI 蜘蛛必须排在通用 spider/bot 兜底之前，
// 否则会被兜底规则先截获成 "other"，后台蜘蛛记录看不到具体 AI 来源。
// Val 会作为蜘蛛名写进日志与统计图表，保持简短且可辨识。
var SpiderNames = []NameVal{
	// 搜索引擎。Bytespider 同时被字节用于头条/抖音的搜索索引，
	// 按检索归类：拦「训练类」时不该顺手把它拦掉。
	{Name: "googlebot", Val: "google", Kind: SpiderKindSearch},
	{Name: "bingbot", Val: "bing", Kind: SpiderKindSearch},
	{Name: "baiduspider", Val: "baidu", Kind: SpiderKindSearch},
	{Name: "360spider", Val: "360", Kind: SpiderKindSearch},
	{Name: "yahoo!", Val: "yahoo", Kind: SpiderKindSearch},
	{Name: "sogou", Val: "sogou", Kind: SpiderKindSearch},
	{Name: "bytespider", Val: "byte", Kind: SpiderKindSearch},
	{Name: "yisouspider", Val: "yisou", Kind: SpiderKindSearch},
	{Name: "yandexbot", Val: "yandex", Kind: SpiderKindSearch},
	// AI 蜘蛛：训练/索引与用户触发两类 UA 都归到同一品牌，便于后台按来源聚合。
	// 但类别必须按 token 分别标：同名品牌下 GPTBot 是训练、OAI-SearchBot 是检索、
	// ChatGPT-User 是用户触发，按品牌归类会把三者混成一类。
	{Name: "gptbot", Val: "GPTBot", Kind: SpiderKindTrain},
	{Name: "oai-searchbot", Val: "GPTBot", Kind: SpiderKindSearch},
	{Name: "oai-adsbot", Val: "GPTBot", Kind: SpiderKindOther},
	{Name: "chatgpt-user", Val: "GPTBot", Kind: SpiderKindUser},
	{Name: "claudebot", Val: "ClaudeBot", Kind: SpiderKindTrain},
	{Name: "claude-searchbot", Val: "ClaudeBot", Kind: SpiderKindSearch},
	{Name: "anthropic-ai", Val: "ClaudeBot", Kind: SpiderKindTrain},
	{Name: "claude-web", Val: "ClaudeBot", Kind: SpiderKindUser},
	// Claude-User 是用户触发抓取（网页浏览/扩展），UA 原文里既没有 bot 也没有 spider，
	// 且联系串是 Claude-User@ 而非 claudebot@，蹭不到上面任何一条，必须单列。
	{Name: "claude-user", Val: "ClaudeBot", Kind: SpiderKindUser},
	{Name: "perplexitybot", Val: "PerplexityBot", Kind: SpiderKindSearch},
	{Name: "perplexity-user", Val: "PerplexityBot", Kind: SpiderKindUser},
	{Name: "google-extended", Val: "GoogleAI", Kind: SpiderKindTrain},
	{Name: "applebot-extended", Val: "AppleAI", Kind: SpiderKindTrain},
	{Name: "meta-externalagent", Val: "MetaAI", Kind: SpiderKindTrain},
	{Name: "amazonbot", Val: "Amazonbot", Kind: SpiderKindTrain},
	{Name: "ccbot", Val: "CCBot", Kind: SpiderKindTrain},
	{Name: "cohere-ai", Val: "Cohere", Kind: SpiderKindTrain},
	{Name: "youbot", Val: "YouBot", Kind: SpiderKindSearch},
	{Name: "mistralai-user", Val: "MistralAI", Kind: SpiderKindUser},
	// 国内 AI 蜘蛛。豆包/DeepSeek/百度的 token 有 UA 自报与多家目录交叉印证；
	// 元宝、通义、Kimi 部分 token 来自第三方目录，官方披露不稳定，仅用于日志归类，
	// 匹配不到仍由末尾的 spider/bot 兜底为 other，不影响功能。
	// 用途没有官方说明的一律归 other：分类开关会直接改抓取策略，
	// 不能按猜测把「可能只是检索」的爬虫塞进训练类。
	{Name: "doubaobot", Val: "DoubaoBot", Kind: SpiderKindTrain},
	{Name: "doubao-user", Val: "DoubaoBot", Kind: SpiderKindUser},
	{Name: "deepseekbot", Val: "DeepSeekBot", Kind: SpiderKindTrain},
	{Name: "deepseek-bot", Val: "DeepSeekBot", Kind: SpiderKindTrain},
	{Name: "deepseek-user", Val: "DeepSeekBot", Kind: SpiderKindUser},
	{Name: "erniebot", Val: "ERNIEBot", Kind: SpiderKindOther},
	{Name: "yiyanbot", Val: "ERNIEBot", Kind: SpiderKindOther},
	{Name: "yuanbaobot", Val: "YuanbaoBot", Kind: SpiderKindOther},
	{Name: "tencentaispider", Val: "YuanbaoBot", Kind: SpiderKindOther},
	{Name: "qwenbot", Val: "QwenBot", Kind: SpiderKindOther},
	{Name: "moonshotbot", Val: "KimiBot", Kind: SpiderKindOther},
	{Name: "kimibot", Val: "KimiBot", Kind: SpiderKindOther},
	{Name: "kimi-user", Val: "KimiBot", Kind: SpiderKindUser},
	{Name: "kimi-searchbot", Val: "KimiBot", Kind: SpiderKindSearch},
	{Name: "chatglm-spider", Val: "ChatGLM", Kind: SpiderKindOther},
	// 线上 access.log 实况确认：这些 UA 不含上面任一品牌的旧 token，
	// 旧规则下全部落 other。token 与展示名均按日志里抓到的 UA 原文登记。
	{Name: "linkupbot", Val: "LinkupBot", Kind: SpiderKindSearch},
	{Name: "exasearchbot", Val: "ExaBot", Kind: SpiderKindSearch},
	{Name: "dataforseobot", Val: "DataForSeoBot", Kind: SpiderKindSearch},
	{Name: "elevenlabscrawler", Val: "ElevenLabs", Kind: SpiderKindOther},
	// DuckAssistBot 由用户提问触发（DuckDuckGo 官方说明），不是常驻训练爬虫。
	{Name: "duckassistbot", Val: "DuckAssist", Kind: SpiderKindUser},
	{Name: "bravebot", Val: "BraveBot", Kind: SpiderKindSearch},
	{Name: "grokbot", Val: "GrokBot", Kind: SpiderKindOther},
	{Name: "azureai-searchbot", Val: "AzureAI", Kind: SpiderKindSearch},
	{Name: "spider", Val: "other", Kind: SpiderKindOther},
	{Name: "bot", Val: "other", Kind: SpiderKindOther},
}

var DeviceNames = []NameVal{
	{Name: "android", Val: "android"},
	{Name: "iphone", Val: "iphone"},
	{Name: "windows", Val: "windows"},
	{Name: "macintosh", Val: "mac"},
	{Name: "linux", Val: "linux"},
	{Name: "mobile", Val: "mobile"},
	{Name: "curl", Val: "curl"},
	{Name: "python", Val: "python"},
	{Name: "client", Val: "client"},
	{Name: "spider", Val: "spider"},
	{Name: "bot", Val: "spider"},
}

// resolveSpider 按给定规则表识别 UA。抽出来是为了让测试能用旧规则表做反向对照。
func resolveSpider(names []NameVal, ua string) string {
	brand, _ := resolveSpiderKind(names, ua)
	return brand
}

// resolveSpiderKind 同时返回品牌与类别：两件事共用同一张规则表，
// 避免「识别名单」和「拦截名单」各维护一份后悄悄漂移。
// 先转小写再比：UA 大小写不规范时也能命中。
func resolveSpiderKind(names []NameVal, ua string) (string, string) {
	ua = strings.ToLower(ua)
	//获取蜘蛛
	for _, v := range names {
		if strings.Contains(ua, v.Name) {
			return v.Val, v.Kind
		}
	}

	return "", ""
}

func GetSpider(ua string) string {
	return resolveSpider(SpiderNames, ua)
}

// GetSpiderKind 返回 UA 的蜘蛛类别，取值见 SpiderKind* 常量；非蜘蛛返回空串。
// 命中通用 spider/bot 兜底（识别不出具体来源）的返回 SpiderKindOther。
func GetSpiderKind(ua string) string {
	_, kind := resolveSpiderKind(SpiderNames, ua)
	return kind
}

func GetDevice(ua string) string {
	ua = strings.ToLower(ua)

	for _, v := range DeviceNames {
		if strings.Contains(ua, v.Name) {
			return v.Val
		}
	}

	return "proxy"
}
