package provider

import (
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// MultiLangCachePrewarmStatus 是「提前缓存翻译结果」任务的实时进度。
// 字段由后台任务写、HTTP 轮询读，所有读写都必须经过 mu / Snapshot。
type MultiLangCachePrewarmStatus struct {
	mu          sync.Mutex
	Language    string   `json:"language"`
	Finished    bool     `json:"finished"`
	FinishCount int64    `json:"finish_count"`
	TotalCount  int64    `json:"total_count"`
	Percent     int64    `json:"percent"`
	Message     string   `json:"message"`
	ErrorCount  int64    `json:"error_count"`
	Errors      []string `json:"errors"`
}

type multiLangCachePrewarmSnapshot struct {
	Language    string   `json:"language"`
	Finished    bool     `json:"finished"`
	FinishCount int64    `json:"finish_count"`
	TotalCount  int64    `json:"total_count"`
	Percent     int64    `json:"percent"`
	Message     string   `json:"message"`
	ErrorCount  int64    `json:"error_count"`
	Errors      []string `json:"errors"`
}

const maxPrewarmErrors = 20

func (s *MultiLangCachePrewarmStatus) Snapshot() *multiLangCachePrewarmSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	errs := append([]string(nil), s.Errors...)
	if errs == nil {
		errs = []string{}
	}
	return &multiLangCachePrewarmSnapshot{
		Language:    s.Language,
		Finished:    s.Finished,
		FinishCount: s.FinishCount,
		TotalCount:  s.TotalCount,
		Percent:     s.Percent,
		Message:     s.Message,
		ErrorCount:  s.ErrorCount,
		Errors:      errs,
	}
}

func (s *MultiLangCachePrewarmStatus) setTotal(total int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.TotalCount = total
}

func (s *MultiLangCachePrewarmStatus) setProgress(done int64, uri string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.FinishCount = done
	if s.TotalCount > 0 {
		s.Percent = done * 100 / s.TotalCount
	}
	s.Message = fmt.Sprintf("%d/%d %s", done, s.TotalCount, uri)
}

func (s *MultiLangCachePrewarmStatus) addError(uri string, err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ErrorCount++
	if len(s.Errors) < maxPrewarmErrors {
		s.Errors = append(s.Errors, fmt.Sprintf("%s: %s", uri, err.Error()))
	}
}

func (s *MultiLangCachePrewarmStatus) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Finished = true
	s.FinishCount = s.TotalCount
	s.Percent = 100
	if s.ErrorCount > 0 {
		s.Message = fmt.Sprintf("完成，%d 个页面翻译失败", s.ErrorCount)
	} else {
		s.Message = "完成"
	}
}

var prewarmTaskMu sync.Mutex
var prewarmTasks = make(map[uint]*MultiLangCachePrewarmStatus)

// GetMultiLangCachePrewarmStatus 读取指定主站当前的预缓存任务（可能已结束）。
func GetMultiLangCachePrewarmStatus(siteId uint) *multiLangCachePrewarmSnapshot {
	prewarmTaskMu.Lock()
	task := prewarmTasks[siteId]
	prewarmTaskMu.Unlock()
	if task == nil {
		return nil
	}
	return task.Snapshot()
}

// NewMultiLangCachePrewarm 创建预缓存任务。一个主站同一时刻只允许一个任务，
// 避免多个语言同时打翻译接口和本地渲染服务。
func (w *Website) NewMultiLangCachePrewarm(language string, force bool) (*MultiLangCachePrewarmStatus, error) {
	mainSite := w.GetMainWebsite()
	if mainSite == nil || mainSite.DB == nil || mainSite.System == nil || mainSite.MultiLanguage == nil {
		return nil, errors.New("site is not ready")
	}
	if !mainSite.MultiLanguage.Open || mainSite.MultiLanguage.SiteType != config.MultiLangSiteTypeSingle {
		return nil, errors.New("pre-caching is only available in single-site mode")
	}
	language = strings.TrimSpace(language)
	if language == "" || language == mainSite.System.Language {
		return nil, errors.New("invalid target language")
	}
	found := false
	for i := range mainSite.MultiLanguage.SubSites {
		if mainSite.MultiLanguage.SubSites[i].Language == language {
			found = true
			break
		}
	}
	if !found {
		return nil, errors.New("target language is not configured")
	}
	// language 会参与缓存目录拼接，禁止路径分隔符。
	if filepath.Base(language) != language || language == "." || language == ".." {
		return nil, errors.New("invalid target language")
	}

	prewarmTaskMu.Lock()
	defer prewarmTaskMu.Unlock()
	if running := prewarmTasks[mainSite.Id]; running != nil && !running.Snapshot().Finished {
		return nil, errors.New(mainSite.Tr("TaskIsRunningPleaseWait"))
	}
	task := &MultiLangCachePrewarmStatus{
		Language: language,
		Message:  "准备中",
		Errors:   []string{},
	}
	prewarmTasks[mainSite.Id] = task
	return task, nil
}

type multiLangPrewarmPage struct {
	Uri    string
	Params map[string]string
}

// archiveUrlColumns 是枚举归档时**必须**取到的列，和 GetUrl(PatternArchive)
// 的读取点一一对应：
//   - id / module_id / category_id：路径占位符 {id}{catid}{catname}{module}；
//   - url_token：{filename}；
//   - title：url_token 为空时生成别名（GetUrl 会顺带回写数据库）；
//   - created_time：{year}{month}{day} 等时间占位符；
//   - place_id：城市站（place）会改写 baseUrl；
//   - fixed_link：固化的链接优先于伪静态。
//
// 改动这份清单前先看 provider/uri.go 的 PatternArchive 分支，别按“看起来没用”删。
// 任何按 GetUrl 生成归档链接的查询（多语言预缓存、GEO 就绪度审计采样）都必须复用它。
var archiveUrlColumns = []string{
	"id",
	"created_time",
	"title",
	"url_token",
	"module_id",
	"category_id",
	"place_id",
	"fixed_link",
}

// Run 在后台逐页翻译并写缓存。所有失败只记录、不中断，保证长任务能跑完。
func (s *MultiLangCachePrewarmStatus) Run(w *Website, force bool) {
	defer func() {
		if r := recover(); r != nil {
			s.addError("", fmt.Errorf("prewarm task panicked: %v", r))
			s.finish()
		}
	}()

	site := w.Async()
	pages, err := collectMultiLangPrewarmPages(site)
	if err != nil {
		s.addError("", err)
		s.finish()
		return
	}
	s.setTotal(int64(len(pages)))

	if force {
		cacheDir := filepath.Join(site.CachePath, "multiLang", s.Language)
		if err := os.RemoveAll(cacheDir); err != nil {
			s.addError(cacheDir, err)
		}
	}

	for i, page := range pages {
		s.setProgress(int64(i), page.Uri)
		params := page.Params
		if params == nil {
			params = make(map[string]string, 2)
		}
		// 预缓存是管理员显式发起的重试：必须绕过失败冷却，否则上次失败的页面
		// 会直接以 ErrTranslateCoolingDown 记错，任务显示“跑完”但页面仍是原文。
		params[multiLangPrewarmBypassParam] = "1"
		_, err := site.GetOrSetMultiLangCache(page.Uri, s.Language, params)
		if err != nil {
			s.addError(page.Uri, err)
		}
	}
	s.finish()
}

// collectMultiLangPrewarmPages 枚举当前站点的公开页面。
// 只取第一页（不展开列表分页），与 sitemap 的页面集合保持一致。
func collectMultiLangPrewarmPages(w *Website) ([]multiLangPrewarmPage, error) {
	if w.DB == nil || w.System == nil {
		return nil, errors.New("site is not ready")
	}

	pages := make([]multiLangPrewarmPage, 0, 1024)
	seen := make(map[string]bool)
	add := func(link, match string) {
		uri := normalizePrewarmUri(link, w)
		if uri == "" || seen[uri] {
			return
		}
		seen[uri] = true
		pages = append(pages, multiLangPrewarmPage{
			Uri:    uri,
			Params: map[string]string{"match": match},
		})
	}

	add(w.GetUrl("", nil, 0), "index")

	var modules []model.Module
	if err := w.DB.Order("id asc").Find(&modules).Error; err != nil {
		return nil, err
	}
	for i := range modules {
		add(w.GetUrl(PatternArchiveIndex, &modules[i], 0), PatternArchiveIndex)
	}

	var categories []model.Category
	if err := w.DB.Where(dialect.Q(w.DB, "`status` = ?"), config.ContentStatusOK).Order("id asc").Find(&categories).Error; err != nil {
		return nil, err
	}
	for i := range categories {
		category := &categories[i]
		if category.Type == config.CategoryTypePage {
			add(w.GetUrl(PatternPage, category, 0), PatternPage)
		} else {
			add(w.GetUrl(PatternCategory, category, 0), PatternCategory)
		}
	}

	lastId := int64(0)
	for {
		var archives []model.Archive
		// 这里不能只取 id/url_token：GetUrl(PatternArchive) 会读 title（空别名时
		// 生成别名并回写）、created_time（年/月/日伪静态）、place_id（城市站域名）、
		// category_id/module_id（路径占位符）。少一列都会算出错误的 URI，
		// 预缓存“跑完”了但真实地址仍未命中。
		err := w.DB.Model(&model.Archive{}).
			Select(strings.Join(archiveUrlColumns, ", ")).
			Where("id > ?", lastId).Order("id asc").Limit(1000).Find(&archives).Error
		if err != nil {
			return nil, err
		}
		if len(archives) == 0 {
			break
		}
		for i := range archives {
			add(w.GetUrl(PatternArchive, &archives[i], 0), PatternArchive)
		}
		lastId = archives[len(archives)-1].Id
	}

	lastTagId := uint(0)
	for {
		var tags []model.Tag
		err := w.DB.Model(&model.Tag{}).
			Select("id", "url_token").
			Where(dialect.Q(w.DB, "`status` = ? AND id > ?"), config.ContentStatusOK, lastTagId).
			Order("id asc").Limit(1000).Find(&tags).Error
		if err != nil {
			return nil, err
		}
		if len(tags) == 0 {
			break
		}
		for i := range tags {
			add(w.GetUrl(PatternTag, &tags[i], 0), PatternTag)
		}
		lastTagId = tags[len(tags)-1].Id
	}

	return pages, nil
}

// normalizePrewarmUri 把 GetUrl 生成的完整链接转换成翻译缓存使用的 URI。
// 缓存键是「主站语言的路径」，必须去掉主站语言目录前缀、外链和 query 中的 lang。
func normalizePrewarmUri(link string, w *Website) string {
	link = strings.TrimSpace(link)
	if link == "" {
		return ""
	}
	parsed, err := url.Parse(link)
	if err != nil {
		return ""
	}
	base := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		base = w.System.FrontUrl
	}
	if parsed.IsAbs() {
		baseParsed, err := url.Parse(base)
		if err != nil || !strings.EqualFold(parsed.Host, baseParsed.Host) {
			return ""
		}
	}
	uri := parsed.EscapedPath()
	if uri == "" {
		uri = "/"
	}
	query := parsed.Query()
	query.Del("lang")
	if encoded := query.Encode(); encoded != "" {
		uri += "?" + encoded
	}
	// 目录模式下主站带语言前缀时，缓存键仍是去掉语言前缀的路径。
	if w.MultiLanguage != nil && w.MultiLanguage.Open &&
		w.MultiLanguage.Type == config.MultiLangTypeDirectory && w.MultiLanguage.ShowMainDir &&
		w.System.Language != "" {
		prefix := "/" + w.System.Language
		if strings.HasPrefix(uri, prefix+"/") {
			uri = strings.TrimPrefix(uri, prefix)
		} else if uri == prefix {
			uri = "/"
		}
	}
	if !strings.HasPrefix(uri, "/") {
		uri = "/" + uri
	}
	return uri
}
