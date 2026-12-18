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
	return markdownToHTML(mdStr, false, args...)
}

// MarkdownToHTMLWithBreaks 与 MarkdownToHTML 相同，但把单个换行也渲染成 <br>。
// 邮件模板常用单个换行分隔字段，HTML 邮件不能靠空白折叠来保留这种换行。
func MarkdownToHTMLWithBreaks(mdStr string, args ...interface{}) string {
	return markdownToHTML(mdStr, true, args...)
}

// markdownHardBreaks 给非代码块的单行末尾补两个空格，让 Markdown 解析成硬换行。
// 空行保持原样（仍然分段），围栏代码块内的换行不能改动。
func markdownHardBreaks(src string) string {
	src = strings.ReplaceAll(src, "\r\n", "\n")
	lines := strings.Split(src, "\n")
	inFence := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || i == len(lines)-1 || trimmed == "" || strings.HasSuffix(line, "  ") {
			continue
		}
		lines[i] = line + "  "
	}
	return strings.Join(lines, "\n")
}

func markdownToHTML(mdStr string, withBreaks bool, args ...interface{}) string {
	if len(mdStr) == 0 {
		return ""
	}
	if withBreaks {
		mdStr = markdownHardBreaks(mdStr)
	}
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
	// RobotsAgent 是 robots.txt 显式分组里使用的 User-agent 名称（空串不输出）。
	RobotsAgent string
}

// SpiderNames 是默认蜘蛛识别表。AI 规则由 library.AICrawlers 生成（单一事实源），
// 并整体排在通用 spider/bot 兜底之前；兜底规则由 buildSpiderNames 放在表尾。
// Val 会作为蜘蛛名写进日志与统计图表，保持简短且可辨识。
var SpiderNames = buildSpiderNames()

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
