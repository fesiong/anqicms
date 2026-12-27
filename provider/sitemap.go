package provider

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log/slog"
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

// sitemapDefaultPageSize 是每个分片的默认条数。
//
// 与站点设置里的默认值一致（provider/setting.go 的 LoadSitemapSetting）。
// 单独兜一份是因为 PageSize 为 0 时分片循环会原地打转（无限循环），
// 这里不能跟着一起转 —— 分站分片那边也踩过同一个坑（placeSitemapDefaultPageSize）。
const sitemapDefaultPageSize = 20000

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

// DeleteSitemap 删除某个类型的 sitemap 文件。
//
// 进站点级锁：删文件与生成/追加是同一类「对外可见的产物」，
// 并发时可能把刚生成的新文件删掉（或漏删），对外表现就是 sitemap 时有时无。
func (w *Website) DeleteSitemap(sitemapType string) {
	_ = withSiteSitemapLock(w.Id, func() error {
		w.deleteSitemap(sitemapType)
		return nil
	})
}

// deleteSitemap 是删除的实现（调用方必须已持有站点级生成锁）。
func (w *Website) deleteSitemap(sitemapType string) {
	frontUrl := w.sitemapBaseUrl()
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

// EnsureSitemap 确保 sitemap 文件存在（不存在才生成）。
//
// 站点锁 → 路径锁的顺序全仓库固定（见 withSiteSitemapLock 的说明），
// 不存在加锁顺序反转导致的死锁。
func (w *Website) EnsureSitemap() error {
	path := filepath.Join(w.PublicPath, "sitemap."+w.PluginSitemap.Type)
	return withSiteSitemapLock(w.Id, func() error {
		return ensureSitemapFile(path, w.buildSitemap)
	})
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

// BuildSitemap 手动生成sitemap（全量重建）。
//
// 进站点级锁：全量重建会重写 index 与全部分片，
// 而增量追加（AddonSitemap）也会改 index —— 两者并发时
// 后写的把先写的覆盖掉，index 里少一条条目，对外就少一个可被抓到的地址。
func (w *Website) BuildSitemap() error {
	// 重建开始前排队的变更，由这次重建消费掉（重建期间新到的仍留在队列里）。
	snapshot := w.snapshotSitemapPending()
	err := withSiteSitemapLock(w.Id, w.buildSitemap)
	if err == nil {
		w.consumeSitemapPending(snapshot)
		// 手动生成同样刷新「上次全量重建时间」：排队的定时器到期后会因为
		// 没有待消费的变更 / 最小间隔而跳过，不会紧接着又全量跑一遍。
		w.markSitemapBuilt()
	}
	return err
}

// buildSitemap 是全量重建的实现（调用方必须已持有站点级生成锁）。
//
// 全量重建是 sitemap 的权威口径：从库里现算「已发布」的全集，
// 增量追加只是在既有分片尾部接一条，两条路径都可能与真相不一致
// （草稿转发布的文章就曾经只走增量、结果永远没进 sitemap）。
func (w *Website) buildSitemap() error {
	// 半初始化站点（DB 为 nil）不能生成：延时重建的定时器可能在站点
	// 初始化完成前就到期，直接解引用会 panic（定时器 goroutine 里没人兜底）。
	if w == nil || w.DB == nil {
		return fmt.Errorf("sitemap 生成需要可用的数据库连接")
	}
	//每一个sitemap包含50000条记录
	//当所有数量少于50000的时候，生成到sitemap.txt文件中
	//如果所有数量多于50000，则按种类生成。
	//sitemap将包含首页、分类首页、文章页、产品页
	baseUrl := w.sitemapBaseUrl()
	// 分片大小兜底：PageSize 为 0 时下面的分片循环会原地打转（无限循环），
	// 一页都写不出去却永远停不下来。
	pageSize := w.PluginSitemap.PageSize
	if pageSize <= 0 {
		pageSize = sitemapDefaultPageSize
	}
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
		remainNum := pageSize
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
			remainNum := pageSize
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
	if err := w.UpdateSitemapTime(); err != nil {
		return err
	}
	// 记录「本次是全量重建」：定时兜底按这个时间判过期。
	// 写失败只记日志，不让整次重建失败（sitemap 文件已经写好了）。
	if err := w.UpdateSitemapRebuildTime(); err != nil {
		slog.Error("记录 sitemap 全量重建时间失败", "site_id", w.Id, "error", err)
	}
	return nil
}

// AddonSitemap 追加sitemap（增量路径）。
//
// 进站点级锁：增量追加是「读 index → 找最后一个分片 → 追加 → 写回」，
// 与全量重建并发时两个进程各改各的 index，后写的会把先写的覆盖掉 ——
// index 里少一条条目，对外就少一个可被抓到的地址。
func (w *Website) AddonSitemap(itemType string, link string, lastmod string, data interface{}) error {
	return withSiteSitemapLock(w.Id, func() error {
		return w.addonSitemap(itemType, link, lastmod, data)
	})
}

// addonSitemap 是增量追加的实现（调用方必须已持有站点级生成锁）。
//
// 增量只是「立刻可见」的快路径，不是权威口径：
// 全量重建（buildSitemap）才从库里现算真相，兜住增量盖不住的场景
// （草稿转发布、撤回发布、改名、删文章）。
func (w *Website) addonSitemap(itemType string, link string, lastmod string, data interface{}) error {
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
	frontUrl := w.sitemapBaseUrl()

	switch itemType {
	case "category":
		// category 分片只收栏目（R-601）。
		//
		// 过去 SavePlace 会调 AddonSitemap("category", 分站链接, ..., place)，
		// 把分站 URL 塞进栏目分片 —— 栏目分片的语义被挪用，
		// 分站 URL 与分站分片重复。现在分站走独立的分站分片，
		// 这里加一道类型校验：传进来的不是栏目就直接拒绝，
		// 免得以后又有人拿"category"这个槽位塞别的东西。
		// 校验放在建生成器之前：早退时不该把栏目分片重写一遍。
		var categoryItem interface{}
		if data != nil {
			category, ok := data.(*model.Category)
			if !ok {
				return fmt.Errorf("category 分片只接受栏目数据，收到 %T", data)
			}
			categoryItem = category
		}
		categoryPath := fmt.Sprintf("%ssitemap-category.%s", w.PublicPath, w.PluginSitemap.Type)
		if _, err := os.Stat(categoryPath); err != nil {
			if os.IsNotExist(err) {
				// 分片还不存在：全量重建（走不持站点锁的内部版本，否则自己锁自己）。
				return w.buildSitemap()
			}
			return err
		}
		categoryFile := NewSitemapGenerator(w, categoryPath, frontUrl, true)
		if categoryFile.Exists(link) {
			// 已经在里面了：重复追加会出现两条一样的记录。
			return nil
		}
		alternates := w.sitemapAlternateLinks("category", categoryItem, link, multiLang, multiLangSiteType, multiLangSites)
		categoryFile.AddLoc(link, lastmod, alternates)
		if err := categoryFile.Save(); err != nil {
			return err
		}
		_ = w.UpdateSitemapTime()
		return nil
	case "archive":
		var archiveItem interface{}
		if archive, ok := data.(*model.Archive); ok {
			archiveItem = archive
		}
		alternates := w.sitemapAlternateLinks("archive", archiveItem, link, multiLang, multiLangSiteType, multiLangSites)
		_, err := w.appendSitemapShard("archive", link, lastmod, alternates)
		return err
	case "tag":
		// 后台开启了「排除标签」（ExcludeTag）时，标签不进 sitemap：
		// buildSitemap 会跳过 tag 分片，但增量追加若不拦，第一条标签就会
		// 新建 sitemap-tag-1 并挂进 index —— 被排除的标签会短暂出现在
		// sitemap 里（直到下一次全量重建把 index 重写掉）。
		if w.PluginSitemap.ExcludeTag {
			return nil
		}
		var tagItem interface{}
		if tag, ok := data.(*model.Tag); ok {
			tagItem = tag
		}
		alternates := w.sitemapAlternateLinks("tag", tagItem, link, multiLang, multiLangSiteType, multiLangSites)
		_, err := w.appendSitemapShard("tag", link, lastmod, alternates)
		return err
	}
	return nil
}

// sitemapAlternateLinks 取某个条目的 hreflang 备用链接。
//
// 栏目/文章/标签三个分支的算法完全一样，只有 GetUrl 的类型参数不同，
// 收在一处算：以前是三份拷贝，各自演化（分站 site 为 nil 时解引用、
// System 没加载时解引用，都是三份拷贝里埋的坑）。
//
// item 为 nil 表示调用方拿不到对象（类型断言失败），这时不算备用地址：
// 没有对象就算不出 hreflang，硬算只会拿到空串。
func (w *Website) sitemapAlternateLinks(urlType string, item interface{}, defaultLink string, multiLang bool, multiLangSiteType string, multiLangSites []config.MultiLangSite) []AlternateLink {
	if !multiLang || item == nil {
		return nil
	}
	baseUrl := w.sitemapBaseUrl()
	alternates := make([]AlternateLink, 0, len(multiLangSites))
	for idx := range multiLangSites {
		var alternate AlternateLink
		if multiLangSiteType == config.MultiLangSiteTypeMulti {
			site := GetWebsite(multiLangSites[idx].Id)
			// site 为 nil（多语言子站被删、站点重载的间隙）或 System 没加载时跳过：
			// 解引用会 panic，一条 hreflang 写崩整个进程。
			if site == nil || site.System == nil {
				continue
			}
			if site.Id == w.Id {
				continue
			}
			alternate = AlternateLink{
				Href:     site.GetUrl(urlType, item, 0),
				Hreflang: site.System.Language,
			}
		} else {
			// single
			if w.MultiLanguage == nil {
				continue
			}
			alternate = AlternateLink{
				Href:     w.MultiLanguage.GetUrl(defaultLink, baseUrl, &multiLangSites[idx]),
				Hreflang: multiLangSites[idx].Language,
			}
		}
		alternates = append(alternates, alternate)
	}
	return alternates
}

// appendSitemapShard 往某个 kind（archive/tag）的最后一个分片追加一条 URL；
// 分片满了就换新分片，并把新分片挂进 index。
//
// 三条口径都在这里收口 —— 它们都是同一类丢数据：
// 「内容写进了没人引用的文件，等于没写」。
//
//  1. 追加前查重：同一条 URL 追加两次会出现两条一样的记录。
//  2. 换分片时 index 条目与文件名必须用同一个序号：
//     过去 archive 分支写成「index 指向 N、内容写进 N+1」，
//     文章就落在那个没人引用的文件里 —— 等于没进 sitemap（2026-12-27 用户反馈）。
//  3. 先写分片文件、再挂 index：顺序反了会产出「index 指向一个还不存在的文件」。
//
// 返回 false 表示这条 URL 已经在分片里（被去重挡掉，没有写盘）。
func (w *Website) appendSitemapShard(kind string, link string, lastmod string, alternates []AlternateLink) (bool, error) {
	sitemapType := w.PluginSitemap.Type
	frontUrl := w.sitemapBaseUrl()
	indexPath := fmt.Sprintf("%ssitemap.%s", w.PublicPath, sitemapType)
	if _, err := os.Stat(indexPath); err != nil {
		if os.IsNotExist(err) {
			// 整个 sitemap 都还没有：先全量重建，别只写一个孤零零的分片。
			return false, w.buildSitemap()
		}
		return false, err
	}

	indexFile := NewSitemapIndexGenerator(w, sitemapType, indexPath, frontUrl, true)

	// 找出这个 kind 的最后一个分片。
	prefix := fmt.Sprintf("sitemap-%s-", kind)
	re := regexp.MustCompile(fmt.Sprintf(`sitemap-%s-(\d+)`, regexp.QuoteMeta(kind)))
	latestId := 0
	hasShard := false
	for _, item := range indexFile.Sitemaps {
		if !strings.Contains(item.Loc, prefix) {
			continue
		}
		match := re.FindStringSubmatch(item.Loc)
		if len(match) != 2 {
			continue
		}
		id, err := strconv.Atoi(match[1])
		if err != nil {
			continue
		}
		hasShard = true
		if id > latestId {
			latestId = id
		}
	}
	firstShard := !hasShard
	if firstShard {
		// index 里还没有这个 kind 的分片：这是第一个，写成 1 号。
		//
		// 过去 tag 分支在这里用 0 号（sitemap-tag-0.txt）：文件确实写了，
		// 但 index 里没人引用它 —— tag 的 URL 等于没进 sitemap。
		latestId = 1
	}

	shardPath := fmt.Sprintf("%ssitemap-%s-%d.%s", w.PublicPath, kind, latestId, sitemapType)
	shard := NewSitemapGenerator(w, shardPath, frontUrl, true)
	if shard.Exists(link) {
		// 已经在里面了：重复追加会出现两条一样的记录。
		return false, nil
	}
	if len(shard.Urls) >= w.sitemapPageSize() {
		// 分片满了 → 换新分片。
		newId := latestId + 1
		newPath := fmt.Sprintf("%ssitemap-%s-%d.%s", w.PublicPath, kind, newId, sitemapType)
		newShard := NewSitemapGenerator(w, newPath, frontUrl, false)
		newShard.AddLoc(link, lastmod, alternates)
		// 先写分片，再挂 index：顺序反了会产出「index 指向一个还不存在的文件」。
		if err := newShard.Save(); err != nil {
			return false, err
		}
		indexFile.AddIndex(fmt.Sprintf("%s/sitemap-%s-%d.%s", frontUrl, kind, newId, sitemapType))
		if err := indexFile.Save(); err != nil {
			return false, err
		}
		_ = w.UpdateSitemapTime()
		return true, nil
	}
	shard.AddLoc(link, lastmod, alternates)
	if err := shard.Save(); err != nil {
		return false, err
	}
	if firstShard {
		// 第一个分片：写完文件再挂进 index
		// （顺序反了会产出「index 指向一个还不存在的文件」）。
		indexFile.AddIndex(fmt.Sprintf("%s/sitemap-%s-%d.%s", frontUrl, kind, latestId, sitemapType))
		if err := indexFile.Save(); err != nil {
			return false, err
		}
	}
	_ = w.UpdateSitemapTime()
	return true, nil
}

// sitemapPageSize 取分片大小；0/负数回落到默认值。
//
// PageSize 为 0 时分片循环会原地打转（无限循环），
// 增量路径上也一样：每追加一条就换一个新分片，index 无限膨胀。
func (w *Website) sitemapPageSize() int {
	if w == nil || w.PluginSitemap == nil || w.PluginSitemap.PageSize <= 0 {
		return sitemapDefaultPageSize
	}
	return w.PluginSitemap.PageSize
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
