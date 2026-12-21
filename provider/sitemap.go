package provider

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

func (w *Website) UpdateSitemapTime() error {
	path := w.CachePath + "sitemap-time.log"

	nowTime := strconv.FormatInt(time.Now().Unix(), 10)
	err := os.WriteFile(path, []byte(nowTime), 0666)

	if err != nil {
		return err
	}

	return nil
}

func (w *Website) GetSitemapTime() int64 {
	path := w.CachePath + "sitemap-time.log"
	timeBytes, err := os.ReadFile(path)
	if err != nil {
		return 0
	}

	timeInt, err := strconv.ParseInt(string(timeBytes), 10, 64)
	if err != nil {
		return 0
	}

	return int64(timeInt)
}

func (w *Website) DeleteSitemap(sitemapType string) {
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	sitemapIndex := NewSitemapIndexGenerator(w, sitemapType, fmt.Sprintf("%ssitemap.%s", w.PublicPath, sitemapType), frontUrl, true)
	defer func() {
		_ = os.Remove(sitemapIndex.FilePath)
	}()
	if len(sitemapIndex.Sitemaps) == 0 {
		return
	}
	for _, sitemapUrl := range sitemapIndex.Sitemaps {
		parsed, err := url.Parse(sitemapUrl.Loc)
		if err != nil {
			continue
		}
		sitemapFile := w.PublicPath + strings.TrimPrefix(parsed.Path, "/")
		if err = os.Remove(sitemapFile); err != nil {
			continue
		}
	}
}

var sitemapGenerationLocks sync.Map

// withSitemapLock 串行化对某个 sitemap 文件的写入。
//
// 用于「读 → 改 → 写回」的路径（分站分片重建就是这种）：
// 两个并发请求各读一次旧 index、各改各的，后写的会把先写的改动覆盖掉
// —— index 里少一条分站条目，对外就是少一个可被抓到的地址。
func withSitemapLock(path string, fn func() error) error {
	value, _ := sitemapGenerationLocks.LoadOrStore(filepath.Clean(path), &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	return fn()
}

func ensureSitemapFile(path string, build func() error) error {
	value, _ := sitemapGenerationLocks.LoadOrStore(filepath.Clean(path), &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()

	info, err := os.Stat(path)
	if err == nil && !info.IsDir() {
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := build(); err != nil {
		return err
	}
	info, err = os.Stat(path)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("sitemap output is a directory: %s", path)
	}
	return nil
}

func (w *Website) EnsureSitemap() error {
	path := filepath.Join(w.PublicPath, "sitemap."+w.PluginSitemap.Type)
	return ensureSitemapFile(path, w.BuildSitemap)
}

// sitemapBaseUrl 取 sitemap 用的站点根地址。
//
// FrontUrl 优先：正式域名与后台配置的域名不一致时，sitemap 里必须是正式域名。
func (w *Website) sitemapBaseUrl() string {
	if w == nil || w.System == nil {
		return ""
	}
	baseUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		baseUrl = w.System.FrontUrl
	}
	return baseUrl
}

// BuildSitemap 手动生成sitemap
func (w *Website) BuildSitemap() error {
	//每一个sitemap包含50000条记录
	//当所有数量少于50000的时候，生成到sitemap.txt文件中
	//如果所有数量多于50000，则按种类生成。
	//sitemap将包含首页、分类首页、文章页、产品页
	baseUrl := w.sitemapBaseUrl()
	multiLang := false
	var multiLangSiteType string
	var multiLangSites []config.MultiLangSite
	if w.PluginSitemap.Type == "xml" {
		mainId := w.ParentId
		if mainId == 0 {
			mainId = w.Id
		}
		mainSite := GetWebsite(mainId)
		// mainSite 可能是 nil：站点从注册表里被移除后（多语言子站删除、
		// 站点重载的间隙）就会取不到。原来这里直接解引用，
		// 一条 sitemap 请求能把整个进程带崩。
		if mainSite != nil && mainSite.MultiLanguage.Open == true {
			multiLang = true
			multiLangSiteType = mainSite.MultiLanguage.SiteType
			multiLangSites = w.GetMultiLangSites(mainId, false)
		}
	}

	categoryBuilder := w.DB.Model(&model.Category{}).Where(dialect.Q(w.DB, "`status` = 1")).Order("id asc").Select("id", "updated_time", "type", "module_id", "url_token")
	archiveBuilder := w.DB.Model(&model.Archive{}).Order("id asc").Select("id", "created_time", "updated_time", "url_token", "module_id", "category_id", "fixed_link")
	tagBuilder := w.DB.Model(&model.Tag{}).Where(dialect.Q(w.DB, "`status` = 1")).Order("id asc").Select("id", "updated_time", "url_token")
	if len(w.PluginSitemap.ExcludeCategoryIds) > 0 || len(w.PluginSitemap.ExcludePageIds) > 0 {
		excludeIds := make([]uint, 0)
		excludeIds = append(excludeIds, w.PluginSitemap.ExcludeCategoryIds...)
		excludeIds = append(excludeIds, w.PluginSitemap.ExcludePageIds...)
		categoryBuilder = categoryBuilder.Where("id not in (?)", excludeIds)
		archiveBuilder = archiveBuilder.Where("category_id not in (?)", excludeIds)
	}
	if len(w.PluginSitemap.ExcludeModuleIds) > 0 {
		categoryBuilder = categoryBuilder.Where("module_id not in (?)", w.PluginSitemap.ExcludeModuleIds)
		archiveBuilder = archiveBuilder.Where("module_id not in (?)", w.PluginSitemap.ExcludeModuleIds)
	}

	// 分站分片（R-601）：本次要收录的分站。
	//
	// 只有 directory 模式产出；subdomain 模式下分站 URL 在别的 host 上，
	// 收进主域 sitemap 就是跨 host 违规（R-604）。
	placePlaces, err := w.placeSitemapPlacesForBuild()
	if err != nil {
		return err
	}
	if placeIds := placeSitemapIds(placePlaces); len(placeIds) > 0 && w.archivePlaceColumnReady() {
		// 绑定到这些分站的文章改由分站分片收录。
		//
		// 同一篇文章在两个分片里各出现一次，等于告诉搜索引擎"这两个地址是同一篇"，
		// canonical 被稀释；而且分站分片里的地址才是它对外的 canonical
		// （GetUrl 对绑定分站的文章会挂分站前缀）。
		//
		// 固定链接（fixed_link）的文章除外：它的 canonical 是那个固定地址，
		// 不在分站分片里，留在文章分片才对。
		archiveBuilder = archiveBuilder.Where(
			dialect.Q(archiveBuilder, "(`place_id` NOT IN (?) OR (`fixed_link` IS NOT NULL AND `fixed_link` != ''))"), placeIds)
	}

	//index 和 category 存放在同一个文件，文章单独一个文件
	indexFile := NewSitemapIndexGenerator(w, w.PluginSitemap.Type, fmt.Sprintf("%ssitemap.%s", w.PublicPath, w.PluginSitemap.Type), baseUrl, false)

	indexFile.AddIndex(fmt.Sprintf("%s/sitemap-category.%s", baseUrl, w.PluginSitemap.Type))

	categoryFile := NewSitemapGenerator(w, fmt.Sprintf("%ssitemap-category.%s", w.PublicPath, w.PluginSitemap.Type), baseUrl, false)
	//写入首页
	var alternates []AlternateLink
	if multiLang {
		for idx := range multiLangSites {
			var alternate AlternateLink
			if multiLangSiteType == config.MultiLangSiteTypeMulti {
				site := GetWebsite(multiLangSites[idx].Id)
				if site == nil {
					continue
				}
				if site.Id == w.Id {
					continue
				}
				frontUrl := site.System.BaseUrl
				if site.System.FrontUrl != "" {
					frontUrl = site.System.FrontUrl
				}
				alternate = AlternateLink{
					Href:     frontUrl,
					Hreflang: site.System.Language,
				}
			} else {
				// single
				link := baseUrl + "/"
				link = w.MultiLanguage.GetUrl(link, baseUrl, &multiLangSites[idx])
				alternate = AlternateLink{
					Href:     link,
					Hreflang: multiLangSites[idx].Language,
				}
			}
			alternates = append(alternates, alternate)
		}
	}
	categoryFile.AddLoc(baseUrl, time.Now().Format("2006-01-02"), alternates)
	//写入分类页
	var categories []*model.Category
	if err := categoryBuilder.Find(&categories).Error; err != nil {
		return err
	}
	for _, v := range categories {
		defaultLink := w.GetUrl("category", v, 0)
		alternates = alternates[:0]
		if multiLang {
			for idx := range multiLangSites {
				var alternate AlternateLink
				if multiLangSiteType == config.MultiLangSiteTypeMulti {
					site := GetWebsite(multiLangSites[idx].Id)
					if site == nil {
						continue
					}
					if site.Id == w.Id {
						continue
					}
					alternate = AlternateLink{
						Href:     site.GetUrl("category", v, 0),
						Hreflang: site.System.Language,
					}
				} else {
					// single
					alternate = AlternateLink{
						Href:     w.MultiLanguage.GetUrl(defaultLink, baseUrl, &multiLangSites[idx]),
						Hreflang: multiLangSites[idx].Language,
					}
				}
				alternates = append(alternates, alternate)
			}
		}
		categoryFile.AddLoc(defaultLink, time.Unix(v.UpdatedTime, 0).Format("2006-01-02"), alternates)
	}
	//写入文章
	var archives []*model.Archive
	lastId := int64(0)
	page := 0
	for {
		// 每次加1，累计将生成的页码
		page++
		//写入index
		indexFile.AddIndex(fmt.Sprintf("%s/sitemap-archive-%d.%s", baseUrl, page, w.PluginSitemap.Type))

		//写入archive-sitemap
		archiveFile := NewSitemapGenerator(w, fmt.Sprintf("%ssitemap-archive-%d.%s", w.PublicPath, page, w.PluginSitemap.Type), baseUrl, false)
		remainNum := w.PluginSitemap.PageSize
		finished := false
		for remainNum > 0 {
			// 单次查询2000条
			if err := archiveBuilder.WithContext(context.Background()).Where("id > ?", lastId).Limit(2000).Find(&archives).Error; err != nil {
				return err
			}
			if len(archives) == 0 {
				finished = true
				break
			}
			for _, v := range archives {
				defaultLink := w.GetUrl("archive", v, 0)
				alternates = alternates[:0]
				if multiLang {
					for idx := range multiLangSites {
						var alternate AlternateLink
						if multiLangSiteType == config.MultiLangSiteTypeMulti {
							site := GetWebsite(multiLangSites[idx].Id)
							if site == nil {
								continue
							}
							if site.Id == w.Id {
								continue
							}
							alternate = AlternateLink{
								Href:     site.GetUrl("archive", v, 0),
								Hreflang: site.System.Language,
							}
						} else {
							// single
							alternate = AlternateLink{
								Href:     w.MultiLanguage.GetUrl(defaultLink, baseUrl, &multiLangSites[idx]),
								Hreflang: multiLangSites[idx].Language,
							}
						}
						alternates = append(alternates, alternate)
					}
				}
				archiveFile.AddLoc(defaultLink, time.Unix(v.UpdatedTime, 0).Format("2006-01-02"), alternates)
			}
			remainNum -= len(archives)
			lastId = archives[len(archives)-1].Id
		}
		if err := archiveFile.Save(); err != nil {
			return err
		}
		if finished {
			break
		}
	}
	//写入tag
	if w.PluginSitemap.ExcludeTag == false {
		page = 0
		var tags []*model.Tag
		lastId = int64(0)
		for {
			page++
			//写入index
			indexFile.AddIndex(fmt.Sprintf("%s/sitemap-tag-%d.%s", baseUrl, page, w.PluginSitemap.Type))

			//写入tag-sitemap
			tagFile := NewSitemapGenerator(w, fmt.Sprintf("%ssitemap-tag-%d.%s", w.PublicPath, page, w.PluginSitemap.Type), baseUrl, false)
			remainNum := w.PluginSitemap.PageSize
			finished := false
			for remainNum > 0 {
				// 单次查询5000条
				if err := tagBuilder.WithContext(context.Background()).Where("id > ?", lastId).Limit(5000).Find(&tags).Error; err != nil {
					return err
				}
				if len(tags) == 0 {
					finished = true
					break
				}
				for _, v := range tags {
					defaultLink := w.GetUrl("tag", v, 0)
					alternates = alternates[:0]
					if multiLang {
						for idx := range multiLangSites {
							var alternate AlternateLink
							if multiLangSiteType == config.MultiLangSiteTypeMulti {
								site := GetWebsite(multiLangSites[idx].Id)
								if site == nil {
									continue
								}
								if site.Id == w.Id {
									continue
								}
								alternate = AlternateLink{
									Href:     site.GetUrl("tag", v, 0),
									Hreflang: site.System.Language,
								}
							} else {
								// single
								alternate = AlternateLink{
									Href:     w.MultiLanguage.GetUrl(defaultLink, baseUrl, &multiLangSites[idx]),
									Hreflang: multiLangSites[idx].Language,
								}
							}
							alternates = append(alternates, alternate)
						}
					}
					tagFile.AddLoc(defaultLink, time.Unix(v.UpdatedTime, 0).Format("2006-01-02"), alternates)
				}
				remainNum -= len(tags)
				lastId = int64(tags[len(tags)-1].Id)
			}
			if err := tagFile.Save(); err != nil {
				return err
			}
			if finished {
				break
			}
		}
	}

	if err := categoryFile.Save(); err != nil {
		return err
	}
	// 写分站分片并挂进 index（R-601）。
	//
	// 放在 index 保存之前：index 是最后落盘的那一份，
	// 分片先写完再挂条目，避免出现"index 指向一个还没写的文件"。
	//
	// 连同 index 的落盘一起进锁：分站重建是"读 index → 改 → 写回"，
	// 与全量生成并发时会互相覆盖（一个写全量、一个改增量）。
	// 锁键与 ensureSitemapFile 用的不是同一个（那边锁的是 sitemap.{type} 本身），
	// 否则 EnsureSitemap → BuildSitemap 会自己锁自己。
	indexPath := fmt.Sprintf("%ssitemap.%s", w.PublicPath, w.PluginSitemap.Type)
	if err := withSitemapLock(indexPath+".index", func() error {
		placeShards, err := w.buildPlaceSitemapShards(placePlaces)
		if err != nil {
			return err
		}
		for _, shard := range placeShards {
			indexFile.AddIndex(fmt.Sprintf("%s/%s", baseUrl, shard))
		}
		return indexFile.Save()
	}); err != nil {
		return err
	}
	return w.UpdateSitemapTime()
}

// AddonSitemap 追加sitemap
func (w *Website) AddonSitemap(itemType string, link string, lastmod string, data interface{}) error {
	multiLang := false
	var multiLangSiteType string
	var multiLangSites []config.MultiLangSite
	if w.PluginSitemap.Type == "xml" {
		mainId := w.ParentId
		if mainId == 0 {
			mainId = w.Id
		}
		mainSite := GetWebsite(mainId)
		// 同 BuildSitemap：取不到主站时不能解引用（见那里的说明）。
		if mainSite != nil && mainSite.MultiLanguage.Open == true {
			multiLang = true
			multiLangSiteType = mainSite.MultiLanguage.SiteType
			multiLangSites = w.GetMultiLangSites(mainId, false)
		}
	}
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	//index 和 category 存放在同一个文件，文章单独一个文件
	if itemType == "category" {
		// category 分片只收栏目（R-601）。
		//
		// 过去 SavePlace 会调 AddonSitemap("category", 分站链接, ..., place)，
		// 把分站 URL 塞进栏目分片 —— 栏目分片的语义被挪用，
		// 分站 URL 与分站分片重复。现在分站走独立的分站分片，
		// 这里加一道类型校验：传进来的不是栏目就直接拒绝，
		// 免得以后又有人拿"category"这个槽位塞别的东西。
		// 校验放在建生成器之前：早退时不该把栏目分片重写一遍。
		if data != nil {
			if _, ok := data.(*model.Category); !ok {
				return fmt.Errorf("category 分片只接受栏目数据，收到 %T", data)
			}
		}
		categoryPath := fmt.Sprintf("%ssitemap-category.%s", w.PublicPath, w.PluginSitemap.Type)
		_, err := os.Stat(categoryPath)
		if err != nil {
			if os.IsNotExist(err) {
				return w.BuildSitemap()
			} else {
				return err
			}
		}

		categoryFile := NewSitemapGenerator(w, categoryPath, frontUrl, true)
		defer categoryFile.Save()
		//写入分类页
		var alternates []AlternateLink
		if multiLang {
			item, ok := data.(*model.Category)
			if ok {
				for idx := range multiLangSites {
					var alternate AlternateLink
					if multiLangSiteType == config.MultiLangSiteTypeMulti {
						site := GetWebsite(multiLangSites[idx].Id)
						if site == nil {
							continue
						}
						if site.Id == w.Id {
							continue
						}
						alternate = AlternateLink{
							Href:     site.GetUrl("category", item, 0),
							Hreflang: site.System.Language,
						}
					} else {
						// single
						alternate = AlternateLink{
							Href:     w.MultiLanguage.GetUrl(link, frontUrl, &multiLangSites[idx]),
							Hreflang: multiLangSites[idx].Language,
						}
					}
					alternates = append(alternates, alternate)
				}
			}
		}
		categoryFile.AddLoc(link, lastmod, alternates)
		_ = w.UpdateSitemapTime()
	} else if itemType == "archive" {
		// 读取SitemapIndex，并找到最后一个
		indexFile := NewSitemapIndexGenerator(w, w.PluginSitemap.Type, fmt.Sprintf("%ssitemap.%s", w.PublicPath, w.PluginSitemap.Type), frontUrl, true)
		var latestSitemap string
		for _, v := range indexFile.Sitemaps {
			if strings.Contains(v.Loc, "sitemap-archive-") {
				latestSitemap = v.Loc
			}
		}
		re, _ := regexp.Compile(`sitemap-archive-(\d+)`)
		match := re.FindStringSubmatch(latestSitemap)
		if len(match) < 2 {
			// Sitemap不存在。生成一份
			return w.BuildSitemap()
		}
		latestSitemapId, _ := strconv.Atoi(match[1])
		archivePath := fmt.Sprintf("%ssitemap-archive-%d.%s", w.PublicPath, latestSitemapId, w.PluginSitemap.Type)
		archiveFile := NewSitemapGenerator(w, archivePath, frontUrl, true)
		var alternates []AlternateLink
		if multiLang {
			item, ok := data.(*model.Archive)
			if ok {
				for idx := range multiLangSites {
					var alternate AlternateLink
					if multiLangSiteType == config.MultiLangSiteTypeMulti {
						site := GetWebsite(multiLangSites[idx].Id)
						if site == nil {
							continue
						}
						if site.Id == w.Id {
							continue
						}
						alternate = AlternateLink{
							Href:     site.GetUrl("archive", item, 0),
							Hreflang: site.System.Language,
						}
					} else {
						// single
						alternate = AlternateLink{
							Href:     w.MultiLanguage.GetUrl(link, frontUrl, &multiLangSites[idx]),
							Hreflang: multiLangSites[idx].Language,
						}
					}
					alternates = append(alternates, alternate)
				}
			}
		}
		if len(archiveFile.Urls) >= w.PluginSitemap.PageSize {
			// 生成新文件
			latestSitemapId++
			//写入index
			indexFile.AddIndex(fmt.Sprintf("%s/sitemap-archive-%d.%s", frontUrl, latestSitemapId, w.PluginSitemap.Type))
			_ = indexFile.Save()
			archivePathNew := fmt.Sprintf("%ssitemap-archive-%d.%s", w.PublicPath, latestSitemapId+1, w.PluginSitemap.Type)
			archiveFile2 := NewSitemapGenerator(w, archivePathNew, frontUrl, false)
			archiveFile2.AddLoc(link, lastmod, alternates)
			_ = archiveFile2.Save()
		} else {
			archiveFile.AddLoc(link, lastmod, alternates)
			_ = archiveFile.Save()
		}
		_ = w.UpdateSitemapTime()
	} else if itemType == "tag" {
		// 读取SitemapIndex，并找到最后一个
		indexFile := NewSitemapIndexGenerator(w, w.PluginSitemap.Type, fmt.Sprintf("%ssitemap.%s", w.PublicPath, w.PluginSitemap.Type), frontUrl, true)
		var latestSitemap string
		for _, v := range indexFile.Sitemaps {
			if strings.Contains(v.Loc, "sitemap-tag-") {
				latestSitemap = v.Loc
			}
		}
		re, _ := regexp.Compile(`sitemap-tag-(\d+)`)
		match := re.FindStringSubmatch(latestSitemap)
		var latestSitemapId int
		if len(match) == 2 {
			latestSitemapId, _ = strconv.Atoi(match[1])
		}
		tagPath := fmt.Sprintf("%ssitemap-tag-%d.%s", w.PublicPath, latestSitemapId, w.PluginSitemap.Type)
		tagFile := NewSitemapGenerator(w, tagPath, frontUrl, true)
		var alternates []AlternateLink
		if multiLang {
			item, ok := data.(*model.Tag)
			if ok {
				for idx := range multiLangSites {
					var alternate AlternateLink
					if multiLangSiteType == config.MultiLangSiteTypeMulti {
						site := GetWebsite(multiLangSites[idx].Id)
						if site == nil {
							continue
						}
						if site.Id == w.Id {
							continue
						}
						alternate = AlternateLink{
							Href:     site.GetUrl("tag", item, 0),
							Hreflang: site.System.Language,
						}
					} else {
						// single
						alternate = AlternateLink{
							Href:     w.MultiLanguage.GetUrl(link, frontUrl, &multiLangSites[idx]),
							Hreflang: multiLangSites[idx].Language,
						}
					}
					alternates = append(alternates, alternate)
				}
			}
		}
		if len(tagFile.Urls) >= w.PluginSitemap.PageSize {
			latestSitemapId++
			indexFile.AddIndex(fmt.Sprintf("%s/sitemap-tag-%d.%s", frontUrl, latestSitemapId, w.PluginSitemap.Type))
			tagPathNew := fmt.Sprintf("%ssitemap-tag-%d.%s", w.PublicPath, latestSitemapId, w.PluginSitemap.Type)
			tagFile2 := NewSitemapGenerator(w, tagPathNew, frontUrl, false)
			tagFile2.AddLoc(link, lastmod, alternates)
			_ = tagFile2.Save()
		} else {
			tagFile.AddLoc(link, lastmod, alternates)
			_ = tagFile.Save()
		}

		_ = w.UpdateSitemapTime()
	}

	return nil
}

// AlternateLink 用于存储 hreflang 信息
type AlternateLink struct {
	Hreflang string `xml:"hreflang,attr"`
	Href     string `xml:"href,attr"`
}

type SitemapUrl struct {
	Loc        string          `xml:"loc"`
	Lastmod    string          `xml:"lastmod,omitempty"`
	ChangeFreq string          `xml:"changefreq,omitempty"`
	Priority   string          `xml:"priority,omitempty"`
	Alternates []AlternateLink `xml:"xhtml:link,omitempty"`
}

type SitemapGenerator struct {
	XMLName  xml.Name     `xml:"urlset"`
	Xmlns    string       `xml:"xmlns,attr"`
	XmlnsX   string       `xml:"xmlns:xhtml,attr"`
	Urls     []SitemapUrl `xml:"url"`
	Type     string       `xml:"-"`
	FilePath string       `xml:"-"`
	BaseUrl  string       `xml:"-"`
	w        *Website
}

type SitemapIndexGenerator struct {
	XMLName  xml.Name     `xml:"sitemapindex"`
	Xmlns    string       `xml:"xmlns,attr"`
	Type     string       `xml:"-"`
	Sitemaps []SitemapUrl `xml:"sitemap"`
	FilePath string       `xml:"-"`
	BaseUrl  string       `xml:"-"`
	w        *Website
}

func NewSitemapGenerator(w *Website, filePath, baseUrl string, load bool) *SitemapGenerator {
	generator := &SitemapGenerator{
		w:        w,
		Type:     w.PluginSitemap.Type,
		FilePath: filePath,
		BaseUrl:  baseUrl,
		Xmlns:    "http://www.sitemaps.org/schemas/sitemap/0.9",
		XmlnsX:   "http://www.w3.org/1999/xhtml",
	}
	if load {
		generator.Load()
	}

	return generator
}

func (g *SitemapGenerator) Load() {
	if g.Type == "xml" {
		data, err := os.ReadFile(g.FilePath)
		if err == nil {
			err = xml.Unmarshal(data, g)
			if err == nil {
				// nothing to do
			}
		}
	} else {
		data, err := os.ReadFile(g.FilePath)
		if err == nil {
			links := strings.Split(string(bytes.TrimSpace(data)), "\r\n")
			g.Urls = make([]SitemapUrl, 0, len(links))
			for i := range links {
				g.Urls = append(g.Urls, SitemapUrl{Loc: links[i]})
			}
		}
	}
}

func (g *SitemapGenerator) AddLoc(loc string, lastMod string, alternates []AlternateLink) {
	// hreflang 必须复制一份再保存。
	// 调用方（BuildSitemap/AddonSitemap）为了省分配，用的是
	// `alternates = alternates[:0]` + append 复用同一底层数组；
	// 直接存切片头会让已经写入的条目被后续 append 原地改写，
	// 结果是一个 sitemap 文件里所有 url 都指向最后一条的 alternate 地址。
	// 护栏：TestSitemapAddLocKeepsAlternates。
	alternates = append([]AlternateLink(nil), alternates...)
	g.Urls = append(g.Urls, SitemapUrl{
		Loc:     loc,
		Lastmod: lastMod,
		//ChangeFreq: "daily",
		//Priority:   "0.8",
		Alternates: alternates,
	})
}

func (g *SitemapGenerator) Exists(link string) bool {
	for i := range g.Urls {
		if g.Urls[i].Loc == link {
			return true
		}
	}

	return false
}

// Save 生成并写入 sitemap 文件（xml 或 txt）。
//
// 原实现是 os.OpenFile(O_TRUNC) / os.WriteFile 直写目标文件：一开写就先清空，
// 生成中途失败（查询报错、进程被重启）会把对外公开的 sitemap 留成半截 XML，
// 搜索引擎解析整份文件失败 —— 这段时间一条 URL 都提交不上去。
// 现在先拼完整 payload 再走 writeFileAtomic：写成功才 rename 覆盖，
// 失败保留上一版（不是「写了一半的新版」）。
func (g *SitemapGenerator) Save() error {
	var payload []byte
	if g.Type == "xml" {
		output, err := xml.Marshal(g)
		if err != nil {
			return err
		}
		// xml.Header +  Marshal 结果一次写入：分两次写等于把半截文件窗口
		// 又放大了一点（第二次写失败就只剩声明）。
		payload = make([]byte, 0, len(xml.Header)+len(output))
		payload = append(payload, xml.Header...)
		payload = append(payload, output...)
	} else {
		var links = make([]string, 0, len(g.Urls))
		for i := range g.Urls {
			links = append(links, g.Urls[i].Loc)
		}
		payload = []byte(strings.Join(links, "\r\n"))
	}
	if err := writeFileAtomic(g.FilePath, payload); err != nil {
		return err
	}
	// 只在写入成功后推送静态存储：失败时推上去的只会是上一版或空文件。
	syncSitemapToStorage(g.w, g.FilePath)

	return nil
}

// syncSitemapToStorage 把本地 sitemap 推送到静态存储（未配置存储时无事发生）。
func syncSitemapToStorage(w *Website, filePath string) {
	if w == nil {
		return
	}
	remotePath := strings.TrimPrefix(filePath, w.PublicPath)
	_ = w.SyncHtmlCacheToStorage(filePath, remotePath)
}

func NewSitemapIndexGenerator(w *Website, sitemapType, filePath, baseUrl string, load bool) *SitemapIndexGenerator {
	generator := &SitemapIndexGenerator{
		w:        w,
		Type:     sitemapType,
		Xmlns:    "http://www.sitemaps.org/schemas/sitemap/0.9",
		FilePath: filePath,
		BaseUrl:  baseUrl,
	}
	if load {
		generator.Load()
	}

	return generator
}

func (s *SitemapIndexGenerator) Load() {
	if s.Type == "xml" {
		data, err := os.ReadFile(s.FilePath)
		if err == nil {
			err = xml.Unmarshal(data, s)
			if err == nil {
				// nothing to do
			}
		}
	} else {
		data, err := os.ReadFile(s.FilePath)
		if err == nil {
			links := strings.Split(string(bytes.TrimSpace(data)), "\r\n")
			s.Sitemaps = make([]SitemapUrl, 0, len(links))
			for i := range links {
				s.Sitemaps = append(s.Sitemaps, SitemapUrl{Loc: links[i]})
			}
		}
	}
}

func (s *SitemapIndexGenerator) AddIndex(loc string) {
	s.Sitemaps = append(s.Sitemaps, SitemapUrl{
		Loc: loc,
	})
}

func (s *SitemapIndexGenerator) Exists(link string) bool {
	for i := range s.Sitemaps {
		if s.Sitemaps[i].Loc == link {
			return true
		}
	}

	return false
}

// Save 生成并写入 sitemap 索引文件。原子替换的理由同 SitemapGenerator.Save：
// 半截 sitemapindex 会让搜索引擎连子 sitemap 都找不到。
func (s *SitemapIndexGenerator) Save() error {
	var payload []byte
	if s.Type == "xml" {
		output, err := xml.Marshal(s)
		if err != nil {
			return err
		}
		payload = make([]byte, 0, len(xml.Header)+len(output))
		payload = append(payload, xml.Header...)
		payload = append(payload, output...)
	} else {
		var links = make([]string, 0, len(s.Sitemaps))
		for i := range s.Sitemaps {
			links = append(links, s.Sitemaps[i].Loc)
		}
		payload = []byte(strings.Join(links, "\r\n"))
	}
	if err := writeFileAtomic(s.FilePath, payload); err != nil {
		return err
	}
	syncSitemapToStorage(s.w, s.FilePath)

	return nil
}
