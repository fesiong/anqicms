package view

import (
	"bytes"
	"errors"
	"hash/crc32"
	stdhtml "html"
	"io"
	"io/fs"
	"log"
	"os"
	stdPath "path"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/context"
	"github.com/kataras/iris/v12/i18n"
	view2 "github.com/kataras/iris/v12/view"
	"golang.org/x/net/html"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/middleware"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/response"

	"github.com/fatih/structs"
	"github.com/flosch/pongo2/v6"
)

type (
	// Value type alias for pongo2.Value
	Value = pongo2.Value
	// Error type alias for pongo2.Error
	Error = pongo2.Error
	// FilterFunction type alias for pongo2.FilterFunction
	FilterFunction = pongo2.FilterFunction

	// Parser type alias for pongo2.Parser
	Parser = pongo2.Parser
	// Token type alias for pongo2.Token
	Token = pongo2.Token
	// INodeTag type alias for pongo2.InodeTag
	INodeTag = pongo2.INodeTag
	// TagParser the function signature of the tag's parser you will have
	// to implement in order to create a new tag.
	//
	// 'doc' is providing access to the whole document while 'arguments'
	// is providing access to the user's arguments to the tag:
	//
	//     {% your_tag_name some "arguments" 123 %}
	//
	// start_token will be the *Token with the tag's name in it (here: your_tag_name).
	//
	// Please see the Parser documentation on how to use the parser.
	// See `RegisterTag` for more information about writing a tag as well.
	TagParser = pongo2.TagParser
)

// AsValue converts any given value to a pongo2.Value
// Usually being used within own functions passed to a template
// through a Context or within filter functions.
//
// Example:
//
//	AsValue("my string")
//
// Shortcut for `pongo2.AsValue`.
var AsValue = pongo2.AsValue

// AsSafeValue works like AsValue, but does not apply the 'escape' filter.
// Shortcut for `pongo2.AsSafeValue`.
var AsSafeValue = pongo2.AsSafeValue

var (
	mobileReplaceRegexCache sync.Map // map[string]*regexp.Regexp
	mobileIgnoreTagsPart    = `(?is)<a[^>]*data-ignore="true"[^>]*>.*?</a>|<link[^>]*data-ignore="true"[^>]*>`

	interferenceTagRegex   = regexp.MustCompile(`(?i)<(a|article|div|h1|h2|h3|h4|h5|h6|img|p|span|table|section)[\S\s]*?>`)
	interferenceClassRegex = regexp.MustCompile(`(?i)class="(.*?)"`)
	jsonLdRegex            = regexp.MustCompile(`<script.+?type="application/ld\+json".*?>`)
)

type tDjangoAssetLoader struct {
	rootDir string
	fs      fs.FS
}

// Abs calculates the path to a given template. Whenever a path must be resolved
// due to an import from another template, the base equals the parent template's path.
func (l *tDjangoAssetLoader) Abs(base, name string) string {
	if stdPath.IsAbs(name) {
		return name
	}

	return stdPath.Join(l.rootDir, name)
}

// Get returns an io.Reader where the template's content can be read from.
func (l *tDjangoAssetLoader) Get(path string) (io.Reader, error) {
	if stdPath.IsAbs(path) {
		path = path[1:]
	}

	res, err := asset(l.fs, path)
	if err != nil {
		return nil, err
	}

	return bytes.NewReader(res), nil
}

// DjangoEngine contains the django view engine structure.
type DjangoEngine struct {
	extension string
	reload    bool
	//
	rmu sync.RWMutex // locks for filters, globals and `ExecuteWiter` when `reload` is true.
	// filters for pongo2, map[name of the filter] the filter function . The filters are auto register
	filters map[string]FilterFunction
	// globals share context fields between templates.
	globals map[string]interface{}
	Set     map[uint]*pongo2.TemplateSet
	// multiple sites support
	templateCache map[uint]map[string]*pongo2.Template
}

var (
	_ view2.Engine       = (*DjangoEngine)(nil)
	_ view2.EngineFuncer = (*DjangoEngine)(nil)
)

// Django creates and returns a new django view engine.
// The given "extension" MUST begin with a dot.
//
// Usage:
// Django("./views", ".html") or
// Django(iris.Dir("./views"), ".html") or
// Django(embed.FS, ".html") or Django(AssetFile(), ".html") for embedded data.
func Django(extension string) *DjangoEngine {
	s := &DjangoEngine{
		extension:     extension,
		globals:       make(map[string]interface{}),
		filters:       make(map[string]FilterFunction),
		Set:           make(map[uint]*pongo2.TemplateSet),
		templateCache: make(map[uint]map[string]*pongo2.Template),
	}

	return s
}

// Name returns the django engine's name.
func (s *DjangoEngine) Name() string {
	return "Django"
}

// Ext returns the file extension which this view engine is responsible to render.
// If the filename extension on ExecuteWriter is empty then this is appended.
func (s *DjangoEngine) Ext() string {
	return s.extension
}

// Reload if set to true the templates are reloading on each render,
// use it when you're in development and you're boring of restarting
// the whole app when you edit a template file.
//
// Note that if `true` is passed then only one `View -> ExecuteWriter` will be render each time,
// no concurrent access across clients, use it only on development status.
// It's good to be used side by side with the https://github.com/kataras/rizla reloader for go source files.
func (s *DjangoEngine) Reload(developmentMode bool) *DjangoEngine {
	s.reload = developmentMode
	return s
}

// AddFunc adds the function to the template's Globals.
// It is legal to overwrite elements of the default actions:
// - url func(routeName string, args ...string) string
// - urlpath func(routeName string, args ...string) string
// - render func(fullPartialName string) (template.HTML, error).
func (s *DjangoEngine) AddFunc(funcName string, funcBody interface{}) {
	s.rmu.Lock()
	s.globals[funcName] = funcBody
	s.rmu.Unlock()
}

// AddFilter registers a new filter. If there's already a filter with the same
// name, RegisterFilter will panic. You usually want to call this
// function in the filter's init() function:
// http://golang.org/doc/effective_go.html#init
//
// Same as `RegisterFilter`.
func (s *DjangoEngine) AddFilter(filterName string, filterBody FilterFunction) *DjangoEngine {
	return s.registerFilter(filterName, filterBody)
}

// RegisterFilter registers a new filter. If there's already a filter with the same
// name, RegisterFilter will panic. You usually want to call this
// function in the filter's init() function:
// http://golang.org/doc/effective_go.html#init
//
// See http://www.florian-schlachter.de/post/pongo2/ for more about
// writing filters and tags.
func (s *DjangoEngine) RegisterFilter(filterName string, filterBody FilterFunction) *DjangoEngine {
	return s.registerFilter(filterName, filterBody)
}

func (s *DjangoEngine) registerFilter(filterName string, fn FilterFunction) *DjangoEngine {
	pongo2.RegisterFilter(filterName, fn)
	return s
}

// RegisterTag registers a new tag. You usually want to call this
// function in the tag's init() function:
// http://golang.org/doc/effective_go.html#init
//
// See http://www.florian-schlachter.de/post/pongo2/ for more about
// writing filters and tags.
func (s *DjangoEngine) RegisterTag(tagName string, fn TagParser) error {
	return pongo2.RegisterTag(tagName, fn)
}

func (s *DjangoEngine) ReplaceTag(tagName string, fn TagParser) error {
	return pongo2.ReplaceTag(tagName, fn)
}

// Load parses the templates to the engine.
// It is responsible to add the necessary global functions.
//
// Returns an error if something bad happens, user is responsible to catch it.
func (s *DjangoEngine) Load() error {
	_ = s.LoadStart(false)
	// 不返回错误，否则出错了程序无法启动
	return nil
}

func (s *DjangoEngine) LoadStart(throw bool) error {
	// multiple sites support
	websites := provider.GetWebsites()
	var err error
	for _, site := range websites {
		if !throw {
			s.Set[site.Id] = nil
		}
		if !site.Initialed {
			continue
		}
		err = s.LoadTemplates(site.Id, site)
		if err != nil && throw {
			return err
		}
	}

	return err
}

func (s *DjangoEngine) LoadTemplates(siteId uint, site *provider.Website) error {
	if site == nil {
		site = provider.GetWebsite(siteId)
	}
	if site == nil {
		return errors.New("Website not found")
	}
	// 每次重载都重建该站点的模板 Set：
	// loader 的 fs 在创建时绑定到 site.GetTemplateDir()（RootPath + template/<TemplateName>）。
	// 后台切换模板后 TemplateName 已变，必须用新目录重建 loader，
	// 否则渲染时 FromFile 读到的仍是旧模板目录，页面显示旧模板。
	newSet := pongo2.NewSet("", &tDjangoAssetLoader{fs: getFS(site.GetTemplateDir()), rootDir: "./"})
	newSet.Globals = getPongoContext(s.globals)
	newSet.Debug = s.reload
	s.rmu.Lock()
	s.Set[siteId] = newSet
	s.templateCache[siteId] = nil
	s.rmu.Unlock()

	var err error
	// 检查模板是否有多语言
	var mapLocales = map[string]struct{}{}
	var firstErr error
	sfs := getFS(site.GetTemplateDir())
	rootDirName := getRootDirName(sfs)
	var tplFiles = make(map[string]int64, 100)
	err = walk(sfs, "", func(path string, info os.FileInfo, err error) error {
		if err != nil {
			log.Println("walk template dir error:", path, err)
			if firstErr == nil {
				firstErr = err
			}
			// 单个文件读取失败不中断整体加载，避免后续模板全部失效
			return nil
		}

		if info == nil || info.IsDir() {
			return nil
		}
		// 判断是否有多语言
		if strings.HasPrefix(path, "locales") {
			pathSplit := strings.Split(path, "/")
			if len(pathSplit) > 2 {
				mapLocales[pathSplit[1]] = struct{}{}
			}
		}

		if s.extension != "" {
			if !strings.HasSuffix(path, s.extension) {
				return nil
			}
		}

		if site.RootPath == rootDirName {
			path = strings.TrimPrefix(path, rootDirName)
			path = strings.TrimPrefix(path, "/")
		}

		contents, err := asset(sfs, path)
		if err != nil {
			log.Println("read template file error:", path, err)
			if firstErr == nil {
				firstErr = err
			}
			// 单个文件读取失败不中断整体加载
			return nil
		}
		tplFiles[path] = info.Size()
		err = s.ParseTemplate(site, path, contents)
		if err != nil {
			// 模板语法错误不中断整体加载：错误详情已由 ParseTemplate
			// 缓存为伪模板，页面访问该模板时会显示具体错误而不是 404
			if firstErr == nil {
				firstErr = err
			}
			return nil
		}
		return nil
	})
	site.SetTemplates(tplFiles)
	if len(mapLocales) > 0 {
		var locales = make([]string, 0, len(mapLocales))
		for k := range mapLocales {
			locales = append(locales, k)
		}
		tplI18n := i18n.New()
		err = tplI18n.LoadFS(sfs, "./locales/*/*.yml", locales...)
		if err == nil {
			site.TplI18n = tplI18n
		}
	}
	// 模板语言包可能刚被换过，模板翻译缓存里的旧译文全部作废
	provider.ResetTplTrCache()
	return firstErr
}

// ParseTemplate adds a custom template from text.
// This parser does not support funcs per template. Use the `AddFunc` instead.
func (s *DjangoEngine) ParseTemplate(site *provider.Website, name string, contents []byte) error {
	s.rmu.Lock()
	defer s.rmu.Unlock()

	name = strings.TrimPrefix(name, "/")
	if s.templateCache[site.Id] == nil {
		s.templateCache[site.Id] = make(map[string]*pongo2.Template)
	}
	_, err := s.Set[site.Id].FromBytes(contents)
	if err != nil {
		// 模板解析失败：缓存一个展示错误信息的伪模板，
		// 页面访问该模板时直接显示具体错误，而不是 404 无提示。
		log.Println("parse template error:", name, err)
		s.templateCache[site.Id][name] = errorTemplate(s.Set[site.Id], name, err)
		return err
	}
	// 解析成功，清掉旧的错误展示模板，让修复后的模板立即恢复正常渲染
	delete(s.templateCache[site.Id], name)
	return nil
}

// errorTemplate 把模板编译错误包装成一个展示错误信息的伪模板。
// 错误文本会被转义，避免其中包含 {% {{ 等 pongo2 语法符导致伪模板自身解析失败。
func errorTemplate(set *pongo2.TemplateSet, name string, err error) *pongo2.Template {
	msg := err.Error()
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		"{", "&#123;",
	)
	tpl, tplErr := set.FromBytes([]byte(replacer.Replace(msg) + "<br/> on file " + name))
	if tplErr != nil {
		return nil
	}
	return tpl
}

// getPongoContext returns the pongo2.Context from map[string]interface{} or from pongo2.Context, used internaly
func getPongoContext(templateData interface{}) pongo2.Context {
	if templateData == nil {
		return nil
	}

	switch data := templateData.(type) {
	case pongo2.Context:
		return data
	case context.Map:
		return pongo2.Context(data)
	default:
		// if struct, convert it to map[string]interface{}
		if structs.IsStruct(data) {
			return pongo2.Context(structs.Map(data))
		}

		panic("django: template data: should be a map or struct")
	}
}

func (s *DjangoEngine) fromCache(siteId uint, relativeName string) *pongo2.Template {
	// LoadTemplates 可能正在切换模板目录（重建 Set），加锁取出引用后再使用，
	// 避免读写 map 竞争；pongo2 的 FromCache/FromFile 内部自持锁，线程安全。
	s.rmu.RLock()
	set := s.Set[siteId]
	errCache := s.templateCache[siteId]
	s.rmu.RUnlock()
	if set == nil {
		return nil
	}

	if s.reload {
		// reload the template from disk
		res, err := set.FromFile(relativeName)
		if err != nil {
			// 编译失败（通常是模板语法错误），返回错误展示模板，
			// 让页面显示具体错误，而不是 404 无提示。
			return errorTemplate(set, relativeName, err)
		}
		return res
	}

	if tmpl, err := set.FromCache(relativeName); err == nil {
		return tmpl
	}
	// 编译失败：回退到预解析（ParseTemplate）时缓存的错误展示模板
	if tmpl, ok := errCache[relativeName]; ok {
		return tmpl
	}
	return nil
}

type RenderData struct {
	Data []byte
}

// ExecuteWriter executes a templates and write its results to the w writer
// layout here is useless.
func (s *DjangoEngine) ExecuteWriter(w io.Writer, filename string, _ string, bindingData interface{}) error {
	ctx := w.(iris.Context)
	// 检查是否已经超时
	if err := ctx.Request().Context().Err(); err != nil {
		return err
	}
	currentSite := provider.CurrentSite(ctx)
	if tmpl := s.fromCache(currentSite.Id, filename); tmpl != nil {
		// 在执行模板渲染前再次检查超时状态
		if err := ctx.Request().Context().Err(); err != nil {
			return err
		}

		tokenString := ctx.GetHeader("Admin")
		_, err2 := middleware.ValidateToken(currentSite, tokenString)
		if err2 == nil {
			// 验证通过，通过 header 设置 template name
			ctx.Header("X-Template-Name", filename)
		}

		hookCtx := &provider.HookContext{
			Point: provider.BeforeViewRender,
			Site:  currentSite,
			Data:  bindingData,
			Extra: map[string]interface{}{
				"template": filename,
				"ctx":      ctx,
			},
		}
		_ = provider.TriggerHook(hookCtx)
		data, err := tmpl.ExecuteBytes(getPongoContext(bindingData))
		if err != nil {
			return err
		}
		// 再次检查是否超时
		if err = ctx.Request().Context().Err(); err != nil {
			return err
		}
		// 如果启用了防采集
		if currentSite.PluginInterference.Open {
			if currentSite.PluginInterference.DisableSelection ||
				currentSite.PluginInterference.DisableCopy ||
				currentSite.PluginInterference.DisableRightClick {
				var addonText bytes.Buffer
				addonText.WriteString("<script type=\"text/javascript\">\nwindow.onload = function() {\n")
				if currentSite.PluginInterference.DisableSelection {
					addonText.WriteString("document.onselectstart = function (e) {e.preventDefault();};\n")
				}
				if currentSite.PluginInterference.DisableCopy {
					addonText.WriteString("document.oncopy = function(e) {e.preventDefault();}\n")
				}
				if currentSite.PluginInterference.DisableRightClick {
					addonText.WriteString("document.oncontextmenu = function(e){e.preventDefault();}\n")
				}
				addonText.WriteString("}</script>")
				data = insertAtTag(data, []byte("</body>"), addonText.Bytes(), true, false)
			}
			// 基于每个页面独立不变，则这里需要根据页面URL确定唯一值
			if webInfo, ok := ctx.Value("webInfo").(*response.WebInfo); ok && len(webInfo.CanonicalUrl) > 0 {
				if currentSite.PluginInterference.Mode == config.InterferenceModeClass {
					// 添加随机class
					index := 0
					data = interferenceTagRegex.ReplaceAllFunc(data, func(b []byte) []byte {
						index++
						randClass := crc32.ChecksumIEEE([]byte(webInfo.CanonicalUrl + strconv.Itoa(index)))
						match := interferenceClassRegex.FindSubmatch(b)
						classStr := library.DecimalToLetter(int64(randClass))
						if len(match) == 2 {
							// 已经在 interferenceClassRegex.FindSubmatch 匹配了，直接替换
							oldClass := match[0]
							newClass := make([]byte, len(oldClass)+len(classStr)+1)
							copy(newClass, oldClass[:len(oldClass)-1])
							newClass[len(oldClass)-1] = ' '
							copy(newClass[len(oldClass):], classStr)
							newClass[len(newClass)-1] = '"'
							b = bytes.Replace(b, oldClass, newClass, 1)
						} else {
							b = bytes.Replace(b, []byte{'>'}, []byte(" class=\""+classStr+"\">"), 1)
						}
						return b
					})
				} else if currentSite.PluginInterference.Mode == config.InterferenceModeText {
					// 生成10个隐藏的class
					var addonStyle bytes.Buffer
					addonStyle.WriteString("<style type=\"text/css\">\n")
					hiddenStyles := []string{
						"{display: inline-block;width: .1px;height: .1px;overflow: hidden;visibility: hidden;}\n",
						"{display: inline-block;font-size: 0!important;width: 1em;height: 1em;visibility: hidden;line-height: 0;}\n",
						"{display: none!important;}\n",
					}
					for i := 0; i < 5; i++ {
						tmpClass := library.DecimalToLetter(int64(crc32.ChecksumIEEE([]byte(webInfo.CanonicalUrl + strconv.Itoa(i)))))
						addonStyle.WriteString("    .")
						addonStyle.WriteString(tmpClass)
						addonStyle.WriteString(hiddenStyles[i%len(hiddenStyles)])
					}
					addonStyle.WriteString("</style>\n")
					data = insertAtTag(data, []byte("</head>"), addonStyle.Bytes(), false, true)
				}
			}
		}
		// 对data进行敏感词替换
		data = currentSite.ReplaceSensitiveWords(data)
		pjax := ctx.GetHeader("X-Pjax")
		var pjaxContainer string
		if pjax == "true" {
			pjaxContainer = ctx.GetHeader("X-Pjax-Container")
			if pjaxContainer == "" {
				pjaxContainer = ctx.URLParam("_pjax")
			}
			if pjaxContainer == "" {
				pjaxContainer = "pjax-container"
			} else {
				pjaxContainer = strings.TrimLeft(pjaxContainer, "#")
			}
			doc, err := html.Parse(bytes.NewBuffer(data))
			if err == nil {
				// 查找 #pjax-container 节点
				node := findNodeByID(doc, pjaxContainer)
				if node != nil {
					data = getInnerHTML(node)
				}
			}
		}
		// 对于模板是pc+mobile的域名，需要做替换
		if len(currentSite.System.MobileUrl) > 0 {
			mobileTemplate := ctx.Values().GetBoolDefault("mobileTemplate", false)
			baseUrl := currentSite.System.BaseUrl
			if mobileTemplate && baseUrl != "" {
				mobileUrl := []byte(currentSite.System.MobileUrl)
				baseUrlBytes := []byte(baseUrl)
				re, ok := mobileReplaceRegexCache.Load(baseUrl)
				if !ok {
					re, _ = regexp.Compile(mobileIgnoreTagsPart + "|" + regexp.QuoteMeta(baseUrl))
					mobileReplaceRegexCache.Store(baseUrl, re)
				}
				data = re.(*regexp.Regexp).ReplaceAllFunc(data, func(match []byte) []byte {
					if bytes.Equal(match, baseUrlBytes) {
						return mobileUrl
					}
					return match
				})
			}
		}
		// 对开启了全站复用城市分站模式，进行URL替换
		if currentSite.PluginPlace.Open && currentSite.PluginPlace.ContentType == config.PlaceContentTypeFull {
			// 获取当前城市
			dataMap, ok := bindingData.(map[string]interface{})
			if ok {
				var urlPrefix string
				baseUrl := currentSite.System.BaseUrl
				place, ok := dataMap["place"].(*model.Place)
				if ok && place != nil {
					if currentSite.PluginPlace.UrlType == config.PlaceUrlTypeSubdomain {
						//
						topDomain := strings.SplitN(currentSite.Host, ".", 2)[1]
						if strings.Count(currentSite.Host, ".") == 1 {
							topDomain = currentSite.Host
						}
						urlPrefix = currentSite.Scheme + "://" + place.UrlToken + "." + topDomain
					} else {
						urlPrefix = baseUrl + "/" + place.UrlToken
					}
				}
				// 开始 replace
				if urlPrefix != "" && baseUrl != "" {
					placeUrl := []byte(urlPrefix)
					baseUrlBytes := []byte(baseUrl)
					escapedBaseUrl := regexp.QuoteMeta(baseUrl)
					re, ok := mobileReplaceRegexCache.Load(baseUrl)
					if !ok {
						re, _ = regexp.Compile(mobileIgnoreTagsPart + `|(?is)<a[^>]*href=["']` + escapedBaseUrl + `[^'"]*["'][^>]*>.*?</a>`)
						mobileReplaceRegexCache.Store(baseUrl, re)
					}
					data = re.(*regexp.Regexp).ReplaceAllFunc(data, func(match []byte) []byte {
						if bytes.HasPrefix(match, []byte("<a")) {
							return bytes.ReplaceAll(match, baseUrlBytes, placeUrl)
						}
						return match
					})
				}
			}
		}
		// 添加json-ld
		if currentSite.PluginJsonLd.Open {
			// 需要先检查页面是否存在ls+json,如果已存在，则不再添加
			if !jsonLdRegex.Match(data) {
				jsonLd := currentSite.GetJsonLd(ctx)
				if len(jsonLd) > 0 {
					jsonLdBuf := []byte("\n<script type=\"application/ld+json\">\n" + jsonLd + "\n</script>\n")
					data = insertAtTag(data, []byte("</body>"), jsonLdBuf, true, false)
				}
			}
		}
		// 运行时事件统计脚本：注入内容对同一页面的所有访客完全一致，
		// 页面 URL / 来源 / UTM 均由 tracker.js 在浏览器运行时读取。
		// 不能把请求 URI 或访客相关值烘进 HTML：CDN 缓存命中时
		// 不同访客会共用首次回源的 URL（归因与页面报表全串）。
		statisticSetting := currentSite.GetStatisticSetting()
		if statisticSetting != nil && statisticSetting.Open {
			pageType := ""
			var pageId int64
			if dataMap, ok := bindingData.(map[string]interface{}); ok {
				if webInfo, ok := dataMap["webInfo"].(*response.WebInfo); ok && webInfo != nil {
					switch webInfo.PageName {
					case "order":
						if route, ok := dataMap["route"].(string); ok && (route == "checkout" || route == "confirm") {
							pageType = route
						}
					case "archiveDetail":
						pageType = "archive"
						if archive, ok := dataMap["archive"].(*model.Archive); ok && archive != nil {
							pageId = archive.Id
						}
					}
				}
			}
			attrs := ""
			if pageType != "" {
				attrs += " data-type=\"" + pageType + "\""
			}
			if pageId > 0 {
				attrs += " data-id=\"" + strconv.FormatInt(pageId, 10) + "\""
			}
			if statisticSetting.RequireConsent {
				attrs += " data-require-consent=\"1\""
			}
			if statisticSetting.RequireCookieConsent {
				attrs += " data-require-cookie-consent=\"1\""
			}
			if statisticSetting.RespectGPC {
				attrs += " data-respect-gpc=\"1\""
			}
			// 极简同意横幅默认关闭；开启后只下发开关与可配文案（转义），
			// 横幅渲染与同意选择写入完全在浏览器运行时完成。
			if statisticSetting.ConsentBanner {
				attrs += " data-consent-banner=\"1\""
			}
			if statisticSetting.ConsentBannerText != "" {
				attrs += " data-consent-banner-text=\"" + stdhtml.EscapeString(statisticSetting.ConsentBannerText) + "\""
			}
			// P3 完整横幅管理：标题/按钮文案/隐私政策链接/位置。
			attrs += provider.BuildStatBannerAttrs(statisticSetting)
			// P3 跨域名：linker 域名 + 派生签名 key + cookie Domain 作用域。
			attrs += provider.BuildStatLinkerAttrs(currentSite)
			// 不对蜘蛛做渲染期分支：否则 CDN 缓存被蜘蛛回源填充的 HTML 会缺少脚本，
			// 之后命中该缓存的真人 PV 全部丢失。蜘蛛由服务端 ReRouteContext 单独记录，
			// 已知蜘蛛 UA 也会在 /api/stats/collect 被过滤。
			// 版本号随脚本内容递增，保证 CDN/浏览器缓存的旧脚本及时失效。
			logBuf := []byte("\n<script defer src=\"/api/stats/tracker.js?v=5\"" + attrs + "></script>\n")
			data = insertAtTag(data, []byte("</body>"), logBuf, true, false)
		}

		exData := &RenderData{
			Data: data,
		}
		hookCtx = &provider.HookContext{
			Point: provider.AfterViewRender,
			Site:  currentSite,
			Data:  exData,
			Extra: map[string]interface{}{
				"template": filename,
			},
		}
		_ = provider.TriggerHook(hookCtx)

		buf := bytes.NewBuffer(exData.Data)
		_, err = buf.WriteTo(w)
		return err
	}

	return view2.ErrNotExist{Name: filename, IsLayout: false, Data: bindingData}
}
func findNodeByID(n *html.Node, id string) *html.Node {
	if n.Type == html.ElementNode {
		for _, attr := range n.Attr {
			if attr.Key == "id" && attr.Val == id {
				return n
			}
		}
	}

	// 递归查找子节点
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if result := findNodeByID(child, id); result != nil {
			return result
		}
	}

	return nil
}

func getInnerHTML(n *html.Node) []byte {
	var buf bytes.Buffer
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		html.Render(&buf, child)
	}
	return buf.Bytes()
}

func insertAtTag(data []byte, tag []byte, content []byte, after bool, appendIfMissing bool) []byte {
	index := bytes.LastIndex(data, tag)
	if index != -1 {
		if after {
			index += len(tag)
		}
		tmpData := make([]byte, len(data)+len(content))
		copy(tmpData, data[:index])
		copy(tmpData[index:], content)
		copy(tmpData[index+len(content):], data[index:])
		return tmpData
	}
	if appendIfMissing {
		return append(data, content...)
	}
	return data
}
