package provider

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"kandaoni.com/anqicms/provider/storage"

	"github.com/kataras/iris/v12"
	iriscontext "github.com/kataras/iris/v12/context"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// SpecialCharsMap 查询参数中的特殊字符
var SpecialCharsMap = map[string]string{
	"\\": "xg",
	":":  "mh",
	"*":  "xh",
	"?":  "wh",
	"<":  "xy",
	">":  "dy",
	"|":  "sx",
	" ":  "kg",
}

type HtmlCacheStatus struct {
	Total         int    `json:"total"`
	FinishedCount int    `json:"finished_count"`
	ErrorCount    int    `json:"error_count"`
	StartTime     int64  `json:"start_time"`
	FinishedTime  int64  `json:"finished_time"`
	Current       string `json:"current"` // 当前执行任务
	ErrorMsg      string `json:"error_msg"`
	Removing      bool   `json:"-"`
}

func (w *Website) GetHtmlCacheStatus() *HtmlCacheStatus {

	return w.HtmlCacheStatus
}

func (w *Website) GetHtmlCachePushStatus() *HtmlCacheStatus {

	return w.HtmlCachePushStatus
}

// MarkHtmlCacheFinished 记录一次缓存构建的完成时间，nil 安全。
//
// 为什么要它：Build*Cache 系列在 PluginHtmlCache.Open == false 时**直接 return**，
// 不会分配 HtmlCacheStatus。而四个手动构建入口在调用 Build 之后都无条件写
// `w2.HtmlCacheStatus.FinishedTime` —— 静态缓存未开启时该指针字段是 nil，
// 于是 nil pointer dereference 打挂整个进程（实测 2026-10-03，SIGSEGV @ pluginHtmlCache.go:147）。
//
// 异步任务里的 panic 会带走整个进程（不只是这次构建失败），所以必须在这里兜住。
func (w *Website) MarkHtmlCacheFinished() {
	if w == nil {
		return
	}
	if w.HtmlCacheStatus == nil {
		w.HtmlCacheStatus = &HtmlCacheStatus{StartTime: time.Now().Unix()}
	}
	w.HtmlCacheStatus.FinishedTime = time.Now().Unix()
}

// htmlCacheBuildLocks 按站点串行化静态缓存生成任务。
// 状态挂在 Website.HtmlCacheStatus 上（且会被状态查询接口读写），
// 多次点击同时跑两个构建既会重复累加计数，也会并发写同一批缓存文件。
var htmlCacheBuildLocks sync.Map // map[uint]*sync.Mutex

func (w *Website) htmlCacheBuildLock() *sync.Mutex {
	value, _ := htmlCacheBuildLocks.LoadOrStore(w.Id, &sync.Mutex{})
	return value.(*sync.Mutex)
}

// BeginHtmlCacheBuild 抢占当前站点的构建任务并重置进度状态。
// 每次手动/自动触发新任务前都必须调用，否则上一轮任务的 Total/FinishedCount/ErrorMsg
// 会残留下来，每点一次生成计数就累加一次（直到上一次的错误文案永远挂在界面上）。
// 返回 false 表示该站点已有构建任务在执行中。
func (w *Website) BeginHtmlCacheBuild() bool {
	if w == nil {
		return false
	}
	if !w.htmlCacheBuildLock().TryLock() {
		return false
	}
	w.HtmlCacheStatus = &HtmlCacheStatus{
		StartTime: time.Now().Unix(),
	}
	return true
}

// EndHtmlCacheBuild 释放 BeginHtmlCacheBuild 抢占的构建锁。
func (w *Website) EndHtmlCacheBuild() {
	if w == nil {
		return
	}
	w.htmlCacheBuildLock().Unlock()
}

func (w *Website) BuildHtmlCache(ctx iris.Context) {
	if w.PluginHtmlCache.Open == false {
		return
	}

	// 正常入口（BeginHtmlCacheBuild）已经重置过状态；直接调用时也要保证
	// 不把上一轮已完成的计数继续累加下去。
	if w.HtmlCacheStatus == nil || w.HtmlCacheStatus.FinishedTime > 0 {
		w.HtmlCacheStatus = &HtmlCacheStatus{
			StartTime: time.Now().Unix(),
		}
	}

	// 先生成首页
	w.BuildIndexCache()
	// 生成模型
	w.BuildModuleCache(ctx)
	//// 生成栏目页
	w.BuildCategoryCache(ctx)
	// 生成详情页
	w.BuildTagIndexCache(ctx)
	w.BuildTagCache(ctx)
	w.BuildArchiveCache()
	if w.HtmlCacheStatus != nil {
		w.HtmlCacheStatus.Current = w.Tr("AllGenerated")
		w.HtmlCacheStatus.FinishedTime = time.Now().Unix()
	}
	w.PluginHtmlCache.LastBuildTime = time.Now().Unix()
	_ = w.SaveSettingValue(HtmlCacheSettingKey, w.PluginHtmlCache)
	// 如果开启了静态服务器，则执行传输
	_ = w.SyncHtmlCacheToStorage("", "")
}

// NewCacheTaskContext 克隆请求 ctx 并切断与请求生命周期的绑定，供后台缓存构建使用。
//
// 必须在 handler 尚未返回时**同步**调用：Iris 在请求结束后会把 ctx 放回 pool 并
// 在下一次 BeginRequest 时清空 values（`ctx.values = ctx.values[0:0]`），
// 直接在 goroutine 里拿原请求 ctx 会拿到其他请求的上下文甚至已失效的数据。
func (w *Website) NewCacheTaskContext(ctx iris.Context) iris.Context {
	if ctx == nil {
		return nil
	}
	newCtx := ctx.Clone()
	if req := newCtx.Request(); req != nil {
		// WithoutCancel 去掉 Done/Err/Deadline，但保留 context 上的值（trace、logger 等）。
		newCtx.ResetRequest(req.WithContext(context.WithoutCancel(req.Context())))
	}
	newCtx.ResetResponseWriter(&responseWriter{ResponseWriter: newResponseWriter()})
	w.rebindCacheRenderSite(newCtx)
	return newCtx
}

// rebindCacheRenderSite 把渲染上下文里的站点对象重新绑定到当前 newCtx。
//
// 模板标签（archiveList 等）读的是 ctx.Public["website"] 里的 *Website，并用
// w.Ctx() 作为查询数据库的 context。handler 在请求开始时注入的 website 是
// cloneWithContext(站点, 原请求ctx)：即使 newCtx 脱钩了请求 context，
// 若不同步替换 website，标签里的 DB 查询仍带着已 cancel 的原请求 ctx，
// 列表查询全部失败（日志 context canceled）→ 分页数恒为 0 → 列表只生成第一页。
// 另外 ViewData 的 map 在 ctx.Clone() 时按引用共享，这里必须换一份新 map 再写，
// 避免改到原请求的 ViewData。
func (w *Website) rebindCacheRenderSite(newCtx iris.Context) {
	if w == nil {
		return
	}
	if w.Id > 0 {
		newCtx.Values().Set("siteId", w.Id)
	}
	data := make(iriscontext.Map, 8)
	for k, v := range newCtx.GetViewData() {
		data[k] = v
	}
	data["website"] = cloneWithContext(w, newCtx)
	newCtx.ViewData("", data)
}

// newCacheRenderContext 是 NewCacheTaskContext 的包内快捷方式（构建循环里逐页复用）。
func (w *Website) newCacheRenderContext(ctx iris.Context) iris.Context {
	return w.NewCacheTaskContext(ctx)
}

// renderCacheTemplate 渲染一次模板，只为让标签把分页数写回 webInfo。
// 渲染失败必须留痕：失败时 webInfo.TotalPages 保持 0，列表页会静默地只生成第一页。
func (w *Website) renderCacheTemplate(ctx iris.Context, tplName string) {
	if err := ctx.Application().View(ctx, tplName, "", ctx.GetViewData()); err != nil {
		log.Printf("[htmlCache] 模板渲染失败，分页将缺失 site=%d tpl=%s err=%v", w.Id, tplName, err)
	}
}

func (w *Website) BuildIndexCache() {
	if w.PluginHtmlCache.Open == false {
		return
	}
	if w.HtmlCacheStatus == nil {
		w.HtmlCacheStatus = &HtmlCacheStatus{
			StartTime: time.Now().Unix(),
		}
	}
	w.HtmlCacheStatus.FinishedTime = 0
	w.HtmlCacheStatus.Current = w.Tr("StartGeneratingHomepage")
	w.HtmlCacheStatus.Total += 1
	// 先生成首页
	err := w.GetAndCacheHtmlData("/", false)
	if err != nil {
		w.HtmlCacheStatus.ErrorMsg = w.Tr("FailedToGenerateHomepage") + err.Error()
		return
	}
	w.HtmlCacheStatus.FinishedCount += 1
	if w.System.TemplateType != config.TemplateTypeAuto {
		w.HtmlCacheStatus.Total += 1
		err = w.GetAndCacheHtmlData("/", true)
		if err == nil {
			w.HtmlCacheStatus.FinishedCount += 1
		} else {
			w.HtmlCacheStatus.ErrorMsg = w.Tr("FailedToGenerateHomepage") + err.Error()
		}
	}
	w.HtmlCacheStatus.Current = w.Tr("HomepageGenerationCompleted")
}

func (w *Website) BuildModuleCache(ctx iris.Context) {
	if w.PluginHtmlCache.Open == false {
		return
	}
	if w.HtmlCacheStatus == nil {
		w.HtmlCacheStatus = &HtmlCacheStatus{
			StartTime: time.Now().Unix(),
		}
	}
	w.HtmlCacheStatus.FinishedTime = 0

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	// 生成栏目
	w.HtmlCacheStatus.Current = w.Tr("StartGeneratingModel")
	var modules []*model.Module
	w.DB.Model(&model.Module{}).Where("`status` = 1").Order("id asc").Find(&modules)
	w.HtmlCacheStatus.Total += len(modules)
	for _, module := range modules {
		w.HtmlCacheStatus.Current = w.Tr("GeneratingModelLog", module.Title)
		// 模型只生成第一页
		link := w.GetUrl("archiveIndex", module, 0)
		link = strings.TrimPrefix(link, frontUrl)
		// firstLink 必须在分页循环之前固定下来：循环会把 link 改写成最后一页，
		// 而移动端第一页只有用第一页链接去请求，才会落到 cache/mobile/<path>/index.html。
		// 之前移动端第一页直接复用了 link，导致手机端首页始终没有静态文件，
		// 只有末页被反复写入（护栏见 TestMobileCacheUsesFirstPageLink）。
		firstLink := link
		err := w.GetAndCacheHtmlData(link, false)
		if err != nil {
			w.HtmlCacheStatus.ErrorMsg = w.Tr("GenerateModelFailed", module.Title, err.Error())
			continue
		}
		w.HtmlCacheStatus.FinishedCount += 1
		// 检查模型是否有分页，如果有，则继续生成分页
		newCtx := w.newCacheRenderContext(ctx)
		newCtx.ViewData("module", module)
		newCtx.ViewData("pageName", "archiveIndex")
		webInfo := &response.WebInfo{
			Title:    module.Title,
			PageName: "archiveIndex",
			NavBar:   int64(module.Id),
		}
		newCtx.ViewData("webInfo", webInfo)
		tplName := module.TableName + "/index.html"
		tplName2 := module.TableName + "_index.html"
		if ViewExists(newCtx, tplName2) {
			tplName = tplName2
		}
		w.renderCacheTemplate(newCtx, tplName)
		if webInfo.TotalPages > 1 {
			w.HtmlCacheStatus.Total += webInfo.TotalPages - 1
			// 当存在多页的时候，则循环生成
			for page := 2; page <= webInfo.TotalPages; page++ {
				link = w.GetUrl("archiveIndex", module, page)
				link = strings.TrimPrefix(link, frontUrl)
				err = w.GetAndCacheHtmlData(link, false)
				if err != nil {
					w.HtmlCacheStatus.ErrorMsg = w.Tr("GenerateModelFailed", module.Title, err.Error())
					continue
				}
				w.HtmlCacheStatus.FinishedCount += 1
			}
		}
		// mobile
		if w.System.TemplateType != config.TemplateTypeAuto {
			w.HtmlCacheStatus.Total += 1
			err = w.GetAndCacheHtmlData(firstLink, true)
			if err == nil {
				w.HtmlCacheStatus.FinishedCount += 1
			}
			// 移动端模板的分页数可能与 PC 不同，重置后重新渲染取一次
			tplName = "mobile/" + tplName
			webInfo.TotalPages = 0
			w.renderCacheTemplate(newCtx, tplName)
			if webInfo.TotalPages > 1 {
				w.HtmlCacheStatus.Total += webInfo.TotalPages - 1
				// 当存在多页的时候，则循环生成
				for page := 2; page <= webInfo.TotalPages; page++ {
					link = w.GetUrl("archiveIndex", module, page)
					link = strings.TrimPrefix(link, frontUrl)
					err = w.GetAndCacheHtmlData(link, true)
					if err != nil {
						w.HtmlCacheStatus.ErrorMsg = w.Tr("GenerateModelFailed", module.Title, err.Error())
						continue
					}
					w.HtmlCacheStatus.FinishedCount += 1
				}
			}
		}
	}
	w.HtmlCacheStatus.Current = w.Tr("ModelGenerationCompleted")
}

func (w *Website) BuildCategoryCache(ctx iris.Context) {
	if w.PluginHtmlCache.Open == false {
		return
	}
	if w.HtmlCacheStatus == nil {
		w.HtmlCacheStatus = &HtmlCacheStatus{
			StartTime: time.Now().Unix(),
		}
	}
	w.HtmlCacheStatus.FinishedTime = 0
	// 生成栏目
	w.HtmlCacheStatus.Current = w.Tr("StartGeneratingColumns")
	var categories []*model.Category
	w.DB.Model(&model.Category{}).Where("`status` = 1").Order("id asc").Find(&categories)
	w.HtmlCacheStatus.Total += len(categories)
	for _, category := range categories {
		w.BuildSingleCategoryCache(ctx, category)
	}
	w.HtmlCacheStatus.Current = w.Tr("ColumnGenerationCompleted")
}

func (w *Website) BuildSingleCategoryCache(ctx iris.Context, category *model.Category) {
	if w.HtmlCacheStatus != nil {
		w.HtmlCacheStatus.Current = w.Tr("GeneratingColumnsLog", category.Title)
	}

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	// 栏目只生成第一页
	link := w.GetUrl("category", category, 0)
	link = strings.TrimPrefix(link, frontUrl)
	// firstLink 固定第一页链接，供移动端第一页使用（分页循环会改写 link）
	firstLink := link
	err := w.GetAndCacheHtmlData(link, false)
	if err != nil {
		if w.HtmlCacheStatus != nil {
			w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingColumnFailed", category.Title, err.Error())
		}
		return
	}
	if w.HtmlCacheStatus != nil {
		w.HtmlCacheStatus.FinishedCount += 1
	}
	// 检查模型是否有分页，如果有，则继续生成分页
	module := w.GetModuleFromCache(category.ModuleId)
	if module == nil {
		return
	}
	if category.Link == "" {
		category.Link = w.GetUrl("category", category, 0)
	}
	newCtx := w.newCacheRenderContext(ctx)
	newCtx.ViewData("category", category)
	newCtx.ViewData("module", module)
	newCtx.ViewData("pageName", "archiveList")
	webInfo := &response.WebInfo{
		Title:    category.Title,
		PageName: "archiveList",
		NavBar:   int64(category.Id),
	}
	newCtx.ViewData("webInfo", webInfo)
	// 模板优先级必须与前台 CategoryPage 完全一致，否则会出现「前台能渲染出分页、
	// 构建时却拿错模板（例如栏目继承模板 / 以栏目 UrlToken 命名的模板）导致
	// TotalPages 算不出来、分页一个都不生成」。
	// 顺序：1、栏目/继承的模板；2、以栏目 UrlToken 命名的模板；3、list-{id}.html；
	// 4、默认 list.html / {table}_list.html（见 controller/category.go CategoryPage）。
	catTpl := ""
	if categoryTemplate := w.GetCategoryTemplate(category); categoryTemplate != nil && len(categoryTemplate.Template) > 0 {
		catTpl = categoryTemplate.Template
		if !strings.HasSuffix(catTpl, ".html") {
			catTpl += ".html"
		}
	}
	tokenTpl := fmt.Sprintf("%s/%s.html", module.TableName, category.UrlToken)
	tmpTpl := fmt.Sprintf("%s/list-%d.html", module.TableName, category.Id)
	tplName, ok := w.TemplateExist(catTpl, tokenTpl, tmpTpl, module.TableName+"/list.html", module.TableName+"_list.html")
	if !ok {
		log.Printf("[htmlCache] 栏目模板不存在，跳过分页计算 site=%d category=%d", w.Id, category.Id)
		return
	}
	w.renderCacheTemplate(newCtx, tplName)
	if webInfo.TotalPages > 1 {
		if w.HtmlCacheStatus != nil {
			w.HtmlCacheStatus.Total += webInfo.TotalPages - 1
		}
		// 当存在多页的时候，则循环生成
		for page := 2; page <= webInfo.TotalPages; page++ {
			link = w.GetUrl("category", category, page)
			link = strings.TrimPrefix(link, frontUrl)
			err = w.GetAndCacheHtmlData(link, false)
			if err != nil {
				if w.HtmlCacheStatus != nil {
					w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingColumnFailed", category.Title, err.Error())
				}
				continue
			}
			if w.HtmlCacheStatus != nil {
				w.HtmlCacheStatus.FinishedCount += 1
			}
		}
	}
	// mobile
	if w.System.TemplateType != config.TemplateTypeAuto {
		if w.HtmlCacheStatus != nil {
			w.HtmlCacheStatus.Total += 1
		}
		err = w.GetAndCacheHtmlData(firstLink, true)
		if err == nil {
			if w.HtmlCacheStatus != nil {
				w.HtmlCacheStatus.FinishedCount += 1
			}
		}
		tplName = "mobile/" + tplName
		webInfo.TotalPages = 0
		w.renderCacheTemplate(newCtx, tplName)
		if webInfo.TotalPages > 1 {
			if w.HtmlCacheStatus != nil {
				w.HtmlCacheStatus.Total += webInfo.TotalPages - 1
			}
			// 当存在多页的时候，则循环生成
			for page := 2; page <= webInfo.TotalPages; page++ {
				link = w.GetUrl("category", category, page)
				link = strings.TrimPrefix(link, frontUrl)
				err = w.GetAndCacheHtmlData(link, true)
				if err != nil {
					if w.HtmlCacheStatus != nil {
						w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingColumnFailed", category.Title, err.Error())
					}
					continue
				}
				if w.HtmlCacheStatus != nil {
					w.HtmlCacheStatus.FinishedCount += 1
				}
			}
		}
	}
}

func (w *Website) BuildSinglePlaceCache(ctx iris.Context, place *model.Place) {
	if w.HtmlCacheStatus != nil {
		w.HtmlCacheStatus.Current = w.Tr("GeneratingPlacesLog", place.Title)
	}

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	// 栏目只生成第一页
	link := w.GetUrl("place", place, 0)
	link = strings.TrimPrefix(link, frontUrl)
	err := w.GetAndCacheHtmlData(link, false)
	if err != nil {
		if w.HtmlCacheStatus != nil {
			w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingPlaceFailed", place.Title, err.Error())
		}
		return
	}
	if w.HtmlCacheStatus != nil {
		w.HtmlCacheStatus.FinishedCount += 1
	}
	newCtx := w.newCacheRenderContext(ctx)
	newCtx.ViewData("place", place)
	newCtx.ViewData("pageName", "placeDetail")
	webInfo := &response.WebInfo{
		Title:    place.Title,
		PageName: "placeDetail",
		NavBar:   int64(place.Id),
	}
	newCtx.ViewData("webInfo", webInfo)
	tplName := "place/detail.html"
	//模板优先级：1、设置的template；2、存在分类id为名称的模板；3、继承的上级模板；4、默认模板，如果发现上一级不继承，则不需要处理
	tmpName := fmt.Sprintf("place/detail-%d.html", place.Id)
	if place.Template != "" {
		tplName = place.Template
	} else if ViewExists(newCtx, tmpName) {
		tplName = tmpName
	} else {
		placeTemplate := w.GetPlaceTemplate(place)
		if placeTemplate != "" {
			tplName = placeTemplate
		}
	}
	if !strings.HasSuffix(tplName, ".html") {
		tplName += ".html"
	}
	// 模板没实现城市站页面时直接跳过：内部请求只会拿到 404 页，
	// 而 404 页会被当成正常内容写进 HTML 缓存。
	if _, ok := w.TemplateExist(tplName); !ok {
		return
	}
	w.renderCacheTemplate(newCtx, tplName)

	// mobile
	if w.System.TemplateType != config.TemplateTypeAuto {
		if w.HtmlCacheStatus != nil {
			w.HtmlCacheStatus.Total += 1
		}
		err = w.GetAndCacheHtmlData(link, true)
		if err == nil {
			if w.HtmlCacheStatus != nil {
				w.HtmlCacheStatus.FinishedCount += 1
			}
		}
		tplName = "mobile/" + tplName
		webInfo.TotalPages = 0
		w.renderCacheTemplate(newCtx, tplName)
	}
}

func (w *Website) BuildArchiveCache() {
	if w.PluginHtmlCache.Open == false {
		return
	}
	if w.HtmlCacheStatus == nil {
		w.HtmlCacheStatus = &HtmlCacheStatus{
			StartTime: time.Now().Unix(),
		}
	}
	w.HtmlCacheStatus.FinishedTime = 0
	w.HtmlCacheStatus.Current = w.Tr("StartGeneratingDocuments")

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	// 生成详情
	lastId := int64(0)
	for {
		var archives []*model.Archive
		w.DB.Model(&model.Archive{}).Where("`id` > ?", lastId).Limit(1000).Order("id asc").Find(&archives)
		if len(archives) == 0 {
			break
		}
		w.HtmlCacheStatus.Total += len(archives)
		lastId = archives[len(archives)-1].Id
		for _, arc := range archives {
			w.HtmlCacheStatus.Current = w.Tr("GeneratingDocuments:s", arc.Title)
			link := w.GetUrl("archive", arc, 0)
			link = strings.TrimPrefix(link, frontUrl)
			err := w.GetAndCacheHtmlData(link, false)
			if err != nil {
				w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingDocumentFailed", arc.Title, err.Error())
				continue
			}
			w.HtmlCacheStatus.FinishedCount += 1
			if w.System.TemplateType != config.TemplateTypeAuto {
				w.HtmlCacheStatus.Total += 1
				err = w.GetAndCacheHtmlData(link, true)
				if err == nil {
					w.HtmlCacheStatus.FinishedCount += 1
				}
			}
		}
	}
	w.HtmlCacheStatus.Current = w.Tr("DocumentGenerationCompleted")
}

func (w *Website) BuildTagIndexCache(ctx iris.Context) {
	if w.PluginHtmlCache.Open == false {
		return
	}
	if w.HtmlCacheStatus == nil {
		w.HtmlCacheStatus = &HtmlCacheStatus{
			StartTime: time.Now().Unix(),
		}
	}
	w.HtmlCacheStatus.FinishedTime = 0
	w.HtmlCacheStatus.Current = w.Tr("StartGeneratingTagHomepage")
	w.HtmlCacheStatus.Total += 1
	link := w.GetUrl("tagIndex", nil, 0)
	// firstLink 固定第一页链接，供移动端第一页使用（分页循环会改写 link）
	firstLink := link
	// 先生成首页
	err := w.GetAndCacheHtmlData(link, false)
	if err != nil {
		w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingTagHomepageFailed") + err.Error()
		return
	}

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	// 检查模型是否有分页，如果有，则继续生成分页
	newCtx := w.newCacheRenderContext(ctx)
	newCtx.ViewData("pageName", "tagIndex")
	webInfo := &response.WebInfo{
		Title:    w.Tr("TagList"),
		PageName: "tagIndex",
	}
	newCtx.ViewData("webInfo", webInfo)
	tplName := "tag/index.html"
	if ViewExists(newCtx, "tag_index.html") {
		tplName = "tag_index.html"
	}
	w.renderCacheTemplate(newCtx, tplName)
	if webInfo.TotalPages > 1 {
		w.HtmlCacheStatus.Total += webInfo.TotalPages - 1
		// 当存在多页的时候，则循环生成
		for page := 2; page <= webInfo.TotalPages; page++ {
			link = w.GetUrl("tagIndex", nil, page)
			link = strings.TrimPrefix(link, frontUrl)
			err = w.GetAndCacheHtmlData(link, false)
			if err != nil {
				w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingTagHomepageFailed") + err.Error()
				continue
			}
			w.HtmlCacheStatus.FinishedCount += 1
		}
	}
	// mobile
	if w.System.TemplateType != config.TemplateTypeAuto {
		w.HtmlCacheStatus.Total += 1
		err = w.GetAndCacheHtmlData(firstLink, true)
		if err == nil {
			w.HtmlCacheStatus.FinishedCount += 1
		}
		// 检查模型是否有分页，如果有，则继续生成分页
		tplName = "mobile/" + tplName
		webInfo.TotalPages = 0
		w.renderCacheTemplate(newCtx, tplName)
		if webInfo.TotalPages > 1 {
			w.HtmlCacheStatus.Total += webInfo.TotalPages - 1
			// 当存在多页的时候，则循环生成
			for page := 2; page <= webInfo.TotalPages; page++ {
				link = w.GetUrl("tagIndex", nil, page)
				link = strings.TrimPrefix(link, frontUrl)
				err = w.GetAndCacheHtmlData(link, true)
				if err != nil {
					w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingTagHomepageFailed") + err.Error()
					continue
				}
				w.HtmlCacheStatus.FinishedCount += 1
			}
		}
	}
	// end
	w.HtmlCacheStatus.FinishedCount += 1
	w.HtmlCacheStatus.Current = w.Tr("HomepageTagGenerationCompleted")
}

func (w *Website) BuildTagCache(ctx iris.Context) {
	if w.PluginHtmlCache.Open == false {
		return
	}
	if w.HtmlCacheStatus == nil {
		w.HtmlCacheStatus = &HtmlCacheStatus{
			StartTime: time.Now().Unix(),
		}
	}
	w.HtmlCacheStatus.FinishedTime = 0
	w.HtmlCacheStatus.Current = w.Tr("StartGeneratingTags")
	// 生成标签
	lastId := uint(0)
	for {
		var tags []*model.Tag
		w.DB.Model(&model.Tag{}).Where("`status` = 1 and `id` > ?", lastId).Limit(1000).Order("id asc").Find(&tags)
		if len(tags) == 0 {
			break
		}
		w.HtmlCacheStatus.Total += len(tags)
		lastId = tags[len(tags)-1].Id
		for _, tag := range tags {
			w.BuildSingleTagCache(ctx, tag)
		}
	}
	w.HtmlCacheStatus.Current = w.Tr("TagGenerationCompleted")
}

func (w *Website) BuildSingleTagCache(ctx iris.Context, tag *model.Tag) {
	if w.PluginHtmlCache.Open == false {
		return
	}
	if w.HtmlCacheStatus != nil {
		w.HtmlCacheStatus.Current = w.Tr("GeneratingTagsLog", tag.Title)
	}

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	link := w.GetUrl("tag", tag, 0)
	link = strings.TrimPrefix(link, frontUrl)
	// firstLink 固定第一页链接，供移动端第一页使用（分页循环会改写 link）
	firstLink := link
	err := w.GetAndCacheHtmlData(link, false)
	if err != nil {
		if w.HtmlCacheStatus != nil {
			w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingTagsFailed", tag.Title, err.Error())
		}
		return
	}
	if w.HtmlCacheStatus != nil {
		w.HtmlCacheStatus.FinishedCount += 1
	}
	// 检查模型是否有分页，如果有，则继续生成分页
	newCtx := w.newCacheRenderContext(ctx)
	newCtx.ViewData("tag", tag)
	newCtx.ViewData("pageName", "tag")
	webInfo := &response.WebInfo{
		Title:    tag.Title,
		PageName: "tag",
		NavBar:   int64(tag.Id),
	}
	newCtx.ViewData("webInfo", webInfo)
	tplName := "tag/list.html"
	if ViewExists(ctx, "tag_list.html") {
		tplName = "tag_list.html"
	}
	w.renderCacheTemplate(newCtx, tplName)
	if webInfo.TotalPages > 1 {
		if w.HtmlCacheStatus != nil {
			w.HtmlCacheStatus.Total += webInfo.TotalPages - 1
		}
		// 当存在多页的时候，则循环生成
		for page := 2; page <= webInfo.TotalPages; page++ {
			link = w.GetUrl("tag", tag, page)
			link = strings.TrimPrefix(link, frontUrl)
			err = w.GetAndCacheHtmlData(link, false)
			if err != nil {
				if w.HtmlCacheStatus != nil {
					w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingTagsFailed", tag.Title, err.Error())
				}
				continue
			}
			if w.HtmlCacheStatus != nil {
				w.HtmlCacheStatus.FinishedCount += 1
			}
		}
	}
	// mobile
	if w.System.TemplateType != config.TemplateTypeAuto {
		if w.HtmlCacheStatus != nil {
			w.HtmlCacheStatus.Total += 1
		}
		err = w.GetAndCacheHtmlData(firstLink, true)
		if err == nil {
			if w.HtmlCacheStatus != nil {
				w.HtmlCacheStatus.FinishedCount += 1
			}
		}
		tplName = "mobile/" + tplName
		webInfo.TotalPages = 0
		w.renderCacheTemplate(newCtx, tplName)
		if webInfo.TotalPages > 1 {
			if w.HtmlCacheStatus != nil {
				w.HtmlCacheStatus.Total += webInfo.TotalPages - 1
			}
			// 当存在多页的时候，则循环生成
			for page := 2; page <= webInfo.TotalPages; page++ {
				link = w.GetUrl("tag", tag, page)
				link = strings.TrimPrefix(link, frontUrl)
				err = w.GetAndCacheHtmlData(link, true)
				if err != nil {
					if w.HtmlCacheStatus != nil {
						w.HtmlCacheStatus.ErrorMsg = w.Tr("GeneratingTagsFailed", tag.Title, err.Error())
					}
					continue
				}
				if w.HtmlCacheStatus != nil {
					w.HtmlCacheStatus.FinishedCount += 1
				}
			}
		}
	}
}

func (w *Website) GetAndCacheHtmlData(urlPath string, isMobile bool) error {
	if w.PluginHtmlCache.Open == false {
		return errors.New(w.Tr("StaticCacheFunctionIsNotEnabled"))
	}

	_, err := w.GetHtmlDataByLocal(urlPath, "", isMobile)

	return err
}

func (w *Website) GetHtmlDataByLocal(urlPath string, lang string, isMobile bool) ([]byte, error) {
	if strings.HasPrefix(urlPath, "http") {
		parsed, err := url.Parse(urlPath)
		if err == nil {
			urlPath = parsed.Path
			if len(parsed.RawQuery) > 0 {
				urlPath += "?" + parsed.RawQuery
			}
		}
	}
	host := w.Host
	if isMobile && w.System.TemplateType == config.TemplateTypeSeparate {
		mobileUrl, err := url.Parse(w.System.MobileUrl)
		if err != nil {
			return nil, errors.New(w.Tr("MobileDomainNameResolutionFailed"))
		}
		host = mobileUrl.Hostname()
	}
	ua := library.GetUserAgent(isMobile)
	baseUrl := fmt.Sprintf("http://127.0.0.1:%d", config.Server.Server.Port)

	// 10秒超时
	client := &http.Client{
		Timeout: 10 * time.Second,
	}
	req, err := http.NewRequest("GET", baseUrl+urlPath, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("X-Host", host)
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Cache", "true")
	if lang != "" {
		req.Header.Set("Language", lang)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	content, _ := io.ReadAll(resp.Body)

	return content, nil
}

func (w *Website) CacheHtmlData(oriPath, oriQuery string, isMobile bool, body []byte) error {
	cachePath := w.CachePath
	if isMobile {
		cachePath += "mobile"
	} else {
		cachePath += "pc"
	}
	localPath := transToLocalPath(oriPath, oriQuery)
	cacheFile := cachePath + localPath
	if len(oriQuery) > 0 {
		// 有查询，判断是否无效查询
		tmpLocalPath := transToLocalPath(oriPath, "")
		cacheNoQueryFile := cachePath + tmpLocalPath
		_, err := os.Stat(cacheNoQueryFile)
		if err == nil {
			// 对比文件内容是否一致，一致则引用
			cacheNoQueryData, err := os.ReadFile(cacheNoQueryFile)
			if err == nil {
				if bytes.Equal(body, cacheNoQueryData) {
					body = []byte(tmpLocalPath)
				}
			}
		}
	}

	// 创建目录
	info, err := os.Stat(filepath.Dir(cacheFile))
	if os.IsNotExist(err) {
		err = os.MkdirAll(filepath.Dir(cacheFile), os.ModePerm)
		if err != nil {
			return err
		}
	} else if !info.IsDir() {
		_ = os.Remove(filepath.Dir(cacheFile))
		err = os.MkdirAll(filepath.Dir(cacheFile), os.ModePerm)
		if err != nil {
			return err
		}
	}

	return os.WriteFile(cacheFile, body, os.ModePerm)
}

func (w *Website) LoadCachedHtml(ctx iris.Context) (cacheData []byte, ok bool) {
	if w.PluginHtmlCache.Open == false {
		return nil, false
	}
	// 获得路由
	match := ctx.Params().Get("match")
	// 首页不允许通过 no-cache 跳过缓存
	if ctx.GetHeader("Cache-Control") == "no-cache" {
		return nil, false
	}
	// 用户登录后，也不缓存
	userId := ctx.Values().GetUintDefault("userId", 0)
	if userId > 0 {
		return nil, false
	}
	if match == "index" {
		if w.PluginHtmlCache.IndexCache == 0 {
			return nil, false
		}
	} else if match == "archive" {
		if w.PluginHtmlCache.DetailCache == 0 {
			return nil, false
		}
	} else if w.PluginHtmlCache.ListCache == 0 {
		return nil, false
	}

	cachePath := w.CachePath
	// 根据实际情况读取缓存
	mobileTemplate := ctx.Values().GetBoolDefault("mobileTemplate", false)
	if mobileTemplate {
		cachePath += "mobile"
	} else {
		cachePath += "pc"
	}
	localPath := transToLocalPath(ctx.RequestPath(false), ctx.Request().URL.RawQuery)
	cacheFile := cachePath + localPath
	// 优先读取内存缓存
	memCacheKey := fmt.Sprintf("html-%v-%s", mobileTemplate, localPath)
	err := w.Cache.Get(memCacheKey, &cacheData)
	if err == nil {
		buf := bytes.NewBuffer(cacheData)
		gzr, err := gzip.NewReader(buf)
		if err == nil {
			cacheData, _ = io.ReadAll(gzr)
			_ = gzr.Close()
		}
		// 关于缓存的引用
		if bytes.HasPrefix(cacheData, []byte{'/'}) && len(ctx.Request().URL.RawQuery) > 0 {
			cacheFile = cachePath + string(cacheData)
			memCacheKey = fmt.Sprintf("html-%v-%s", mobileTemplate, string(cacheData))
			err = w.Cache.Get(memCacheKey, &cacheData)
			if err == nil {
				buf = bytes.NewBuffer(cacheData)
				gzr, err = gzip.NewReader(buf)
				if err == nil {
					cacheData, _ = io.ReadAll(gzr)
					_ = gzr.Close()
				}
				return cacheData, true
			}
		} else {
			return cacheData, true
		}
	}

	info, err := os.Stat(cacheFile)
	if err != nil {
		return nil, false
	}
	// 部分缓存文件是引用别的文件，文件长度小于 500 的就做引用检查，只有有query的时候，才会有可能是引用文件，引用文件内容开头是 /
	if len(ctx.Request().URL.RawQuery) > 0 && info.Size() < 500 {
		tmpData, err := os.ReadFile(cacheFile)
		if err != nil {
			return nil, false
		}
		if bytes.HasPrefix(tmpData, []byte{'/'}) {
			cacheFile = cachePath + string(tmpData)
			memCacheKey = fmt.Sprintf("html-%v-%s", mobileTemplate, string(tmpData))
			info, err = os.Stat(cacheFile)
			if err != nil {
				return nil, false
			}
		}
	}
	// 检查是否过期
	if match == "index" {
		if info.ModTime().Before(time.Now().Add(time.Duration(-w.PluginHtmlCache.IndexCache) * time.Second)) {
			return nil, false
		}
	} else if match == "archive" {
		if info.ModTime().Before(time.Now().Add(time.Duration(-w.PluginHtmlCache.DetailCache) * time.Second)) {
			return nil, false
		}
	} else if info.ModTime().Before(time.Now().Add(time.Duration(-w.PluginHtmlCache.ListCache) * time.Second)) {
		return nil, false
	}
	// 重新缓存一份到内存,5分钟，详情页和tag不缓存到内存
	body, _ := os.ReadFile(cacheFile)
	if match != "archive" && match != "tag" {
		buf := bytes.NewBuffer(nil)
		gzw := gzip.NewWriter(buf)
		_, _ = gzw.Write(body)
		_ = gzw.Close()
		_ = w.Cache.Set(memCacheKey, buf.Bytes(), 300)
	}

	return body, true
}

func (w *Website) RemoveHtmlCache(oriPaths ...string) {
	cacheFilePc := w.CachePath + "mobile"
	cacheFileMobile := w.CachePath + "pc"

	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	if len(oriPaths) > 0 {
		for _, oriPath := range oriPaths {
			if after, ok := strings.CutPrefix(oriPath, frontUrl); ok {
				oriPath = after
			}
			oriPath = transToLocalPath(oriPath, "")
			_ = os.Remove(cacheFilePc + oriPath)
			_ = os.Remove(cacheFileMobile + oriPath)
			memCacheKey := fmt.Sprintf("html-%v-%s", true, oriPath)
			w.Cache.Delete(memCacheKey)
			memCacheKey = fmt.Sprintf("html-%v-%s", false, oriPath)
			w.Cache.Delete(memCacheKey)
		}
	} else {
		_ = os.RemoveAll(cacheFilePc)
		_ = os.RemoveAll(cacheFileMobile)
		w.Cache.CleanAll("html-")
	}
}

func transToLocalPath(oriPath string, oriQuery string) string {
	localLink := oriPath
	// 如果path以/结尾
	boolean := strings.HasSuffix(localLink, "/")
	if boolean && oriQuery == "" {
		localLink += "index.html"
	}
	// 替换query参数中的特殊字符
	if oriQuery != "" {
		queryStr := oriQuery
		for key, val := range SpecialCharsMap {
			queryStr = strings.Replace(queryStr, key, val, -1)
		}
		localLink = localLink + SpecialCharsMap["?"] + queryStr + ".html"
	} else if !strings.Contains(filepath.Base(localLink), ".") {
		localLink += "/index.html"
	}

	return localLink
}

func ViewExists(ctx iris.Context, tplName string) bool {
	//tpl 存放目录，在bootstrap中有
	currentSite := CurrentSite(ctx)
	baseDir := currentSite.GetTemplateDir()
	tplFile := baseDir + "/" + tplName

	_, err := os.Stat(tplFile)
	if err == nil {
		return true
	}
	if os.IsNotExist(err) {
		return false
	}

	return false
}

// SyncHtmlCacheToStorage
// 传输远程文件
// 如果近期没有生成静态文件，则需要先生成
func (w *Website) SyncHtmlCacheToStorage(localPath, remotePath string) error {
	if localPath == "" {
		// 整站传输
		if w.CacheStorage != nil {
			w.HtmlCachePushStatus = &HtmlCacheStatus{
				StartTime: time.Now().Unix(),
			}
			// send public fist
			err := w.ReadAndSendLocalFiles(w.PublicPath)
			if err != nil {
				log.Println("send public file err", err)
			}
			// and then send cache/pc
			err = w.ReadAndSendLocalFiles(w.CachePath + "pc")

			if w.HtmlCachePushStatus != nil {
				w.HtmlCachePushStatus.Current = w.Tr("AllPushesCompleted")
				w.HtmlCachePushStatus.FinishedTime = time.Now().Unix()
			}
			w.PluginHtmlCache.LastPushTime = time.Now().Unix()
			_ = w.SaveSettingValue(HtmlCacheSettingKey, w.PluginHtmlCache)
		} else {
			return errors.New(w.Tr("StaticServerUndefined"))
		}
	} else {
		// 只传输单个
		if w.CacheStorage != nil {
			info, err := os.Stat(localPath)
			if err != nil {
				return err
			}
			buf, err := os.ReadFile(localPath)
			if err != nil {
				return err
			}

			err = w.ReplaceAndSendCacheFile(remotePath, buf)
			// log
			pushLog := model.HtmlPushLog{
				LocalFile:  strings.TrimPrefix(localPath, w.RootPath),
				RemoteFile: remotePath,
				ModTime:    info.ModTime().Unix(),
				Status:     1,
			}
			if err != nil {
				// 记录错误
				pushLog.Status = 0
				pushLog.ErrorMsg = err.Error()
			}
			w.DB.Save(&pushLog)
			return err
		} else {
			return errors.New(w.Tr("StaticServerUndefined"))
		}
	}
	return nil
}

func (w *Website) ReadAndSendLocalFiles(baseDir string) (err error) {
	if w.CacheStorage == nil {
		return errors.New(w.Tr("StaticServerUndefined"))
	}
	if w.HtmlCachePushStatus == nil {
		w.HtmlCachePushStatus = &HtmlCacheStatus{
			StartTime: time.Now().Unix(),
		}
	}
	baseDir = strings.TrimSuffix(baseDir, "/")
	files, _ := os.ReadDir(baseDir)
	for _, file := range files {
		// .开头的，除了 .htaccess 其他都排除
		if strings.HasPrefix(file.Name(), ".") && file.Name() != ".htaccess" {
			continue
		}
		fullName := baseDir + "/" + file.Name()

		if file.IsDir() {
			// 是目录，继续读取目录内的文件
			err = w.ReadAndSendLocalFiles(fullName)
		} else {
			var buf []byte
			buf, err = os.ReadFile(fullName)
			if err != nil {
				continue
			}
			var remotePath string
			if strings.HasPrefix(fullName, w.PublicPath) {
				// 来自public目录
				remotePath = strings.TrimPrefix(fullName, w.PublicPath)
			} else {
				// 来自cache目录, 只传PC目录
				cachePath := w.CachePath + "pc"
				remotePath = strings.TrimPrefix(fullName, cachePath)
			}

			if len(remotePath) > 0 {
				w.HtmlCachePushStatus.Total++
				w.HtmlCachePushStatus.Current = w.Tr("PushLog", remotePath)
				remotePath = strings.TrimLeft(remotePath, "/")
				// log
				// 如果是记录已存在，并比等待推送的更新，则不推送
				var info fs.FileInfo
				info, err = file.Info()
				if err != nil {
					continue
				}
				// log
				localFile := strings.TrimPrefix(fullName, w.RootPath)
				pushLog, err2 := w.GetHtmlPushLog(localFile)
				if err2 == nil && pushLog.Status == 1 && pushLog.ModTime > info.ModTime().Unix() {
					// 旧文件，忽略
					err = err2
					continue
				}
				if pushLog == nil {
					pushLog = &model.HtmlPushLog{
						LocalFile:  localFile,
						RemoteFile: remotePath,
					}
				}
				pushLog.Status = 1
				pushLog.ModTime = info.ModTime().Unix()
				err = w.ReplaceAndSendCacheFile(remotePath, buf)
				if err == nil {
					w.HtmlCachePushStatus.FinishedCount++
				} else {
					w.HtmlCachePushStatus.ErrorCount++
					w.HtmlCachePushStatus.ErrorMsg = w.Tr("PushFailed:") + remotePath + err.Error()
					// 记录错误
					pushLog.Status = 0
					pushLog.ErrorMsg = err.Error()
				}
				w.DB.Save(&pushLog)
			}
		}
	}

	return err
}

func (w *Website) ReplaceAndSendCacheFile(remotePath string, buf []byte) error {
	// 开始执行一些替换操作
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	localUrl := strings.TrimRight(frontUrl, "/")
	remoteUrl := strings.TrimRight(w.PluginHtmlCache.StorageUrl, "/")

	if len(localUrl) > 0 && bytes.Contains(buf, []byte(localUrl)) {
		buf = bytes.ReplaceAll(buf, []byte(localUrl), []byte(remoteUrl))
	}
	// 替换为绝对地址
	if len(remoteUrl) > 0 {
		re, _ := regexp.Compile(`(?i)href=["'](/[^/]?.*?)["']`)
		buf = re.ReplaceAllFunc(buf, func(i []byte) []byte {
			matches := re.FindStringSubmatch(string(i))
			if len(matches) < 2 {
				return i
			}
			res := remoteUrl + matches[1]
			str := strings.Replace(matches[0], matches[1], res, 1)
			return []byte(str)
		})
	}

	err := w.CacheStorage.Put(context.Background(), remotePath, bytes.NewReader(buf))

	return err
}

func (w *Website) GetCacheBucket() (bucket storage.Storage, err error) {
	bucket, err = w.GetBucket(&w.PluginHtmlCache.PluginStorageConfig)
	if err != nil {
		// 退回到local
		log.Println(err.Error())
		return nil, err
	}

	return
}

func (w *Website) InitCacheBucket() {
	if !w.PluginHtmlCache.Open || w.PluginHtmlCache.StorageType == "" {
		// 没设置的不需要
		return
	}
	s, err := w.GetCacheBucket()
	if err != nil {
		w.PluginHtmlCache.ErrorMsg = err.Error()
		log.Println("静态服务器连接失败", err.Error())
		return
	} else {
		w.PluginHtmlCache.ErrorMsg = ""
	}
	w.CacheStorage = s
}

func (w *Website) CleanHtmlPushLog() {
	w.DB.Exec("TRUNCATE `html_push_logs`")
}

func (w *Website) GetHtmlPushLog(localFile string) (*model.HtmlPushLog, error) {
	var pushLog model.HtmlPushLog
	err := w.DB.Where("`local_file` = ?", localFile).Take(&pushLog).Error
	if err != nil {
		return nil, err
	}

	return &pushLog, nil
}

type responseWriterJustWriter struct {
	buf *bytes.Buffer
	io.Writer
}

func newResponseWriter() responseWriterJustWriter {
	buf := &bytes.Buffer{}
	return responseWriterJustWriter{
		buf:    buf,
		Writer: buf,
	}
}

func (responseWriterJustWriter) Header() http.Header {
	log.Println("should not be called")
	return http.Header{}
}
func (responseWriterJustWriter) WriteHeader(int) {
	log.Println("should not be called")
}

func (r responseWriterJustWriter) Bytes() []byte {
	return r.buf.Bytes()
}

func (r responseWriterJustWriter) Reset() {
	r.buf.Reset()
}
