package provider

import (
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 分站 sitemap 分片（R-601 ~ R-604）。
//
// 本文件只管"分站"这一类 URL 的 sitemap 出口。四条口径写在前面，免得后人重踩：
//
//  1. **只有 directory 模式产出分片**（R-604）。sitemap 协议要求同一个 sitemap 里的
//     URL 都在同一个 host 下。subdomain 模式下分站 URL 属于子域，
//     收进主域 sitemap 就是跨 host 违规；子域自己的 sitemap 要等 R-620 的
//     host 维度落盘才能做，在那之前 subdomain 模式一律不产出分片。
//     UrlType 为空（"不分站域名"）时前端根本没有分站路由，同样不产出。
//
//  2. **分片内容一律现算现写**（R-602）。sitemap 生成器没有 RemoveLoc，
//     删除或停用一个分站之后没法"逐条删"，只能把受影响的分片整体重建。
//     所以分片内容不落库、不增量维护，每次都从库里现算。
//
//  3. **index 必须跟着重建**。旧实现里 sitemap index 只追加不删除，
//     分片数量变少时旧的 sitemap-place-N 仍挂在 index 上 ——
//     搜索引擎会去抓一个已经不存在的文件。
//
//  4. **分站 URL 不得进 category 分片**。SavePlace 过去调
//     AddonSitemap("category", 分站链接) 把分站 URL 塞进栏目分片，
//     与分站分片重复。那层调用已删除，AddonSitemap 的 category 分支
//     也补了类型校验（见 provider/sitemap.go）。

// placeSitemapFilePrefix 是分站分片文件名前缀。
const placeSitemapFilePrefix = "sitemap-place-"

// placeSitemapDefaultPageSize 是分片大小的兜底值。
//
// 与站点设置里的默认值一致（provider/setting.go 的 LoadSitemapSetting）。
// 单独兜一份是因为 PageSize 为 0 时 archive 分片的循环会原地打转，
// 这里不能跟着一起转。
const placeSitemapDefaultPageSize = 20000

// placeSitemapEnabled 判断当前站点是否产出分站分片（R-604）。
func (w *Website) placeSitemapEnabled() bool {
	if w == nil || w.PluginPlace == nil || !w.PluginPlace.Open {
		return false
	}
	return w.PluginPlace.UrlType == config.PlaceUrlTypeDirectory
}

// placeSitemapSafeType 返回可安全用作 sitemap 文件扩展名的类型（仅 xml/txt）。
//
// PluginSitemap.Type 来自站点设置，虽然加载/保存时已规整，但拼文件名前仍收口一次，
// 避免脏配置（如 "../x" 或带路径分隔符）造成路径穿越。
func placeSitemapSafeType(w *Website) string {
	if w != nil && w.PluginSitemap != nil && w.PluginSitemap.Type == "xml" {
		return "xml"
	}
	return "txt"
}

// sitemapPathWithinBase 校验目标路径位于 base 根目录内（防路径穿越/Slip）。
func sitemapPathWithinBase(base, target string) bool {
	if base == "" || target == "" {
		return false
	}
	cleanedBase := filepath.Clean(base)
	cleanedTarget := filepath.Clean(target)
	rel, err := filepath.Rel(cleanedBase, cleanedTarget)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// placeSitemapPlaces 取本次要收录进 sitemap 的分站（R-601 的收录条件）。
//
// 三件套缺一不可：启用（status=1）、已发布（published_at>0）、
// 站群分站（level>0 或 biz_id>0）。手工分站这两个都是 0，不进 sitemap ——
// 它没有"地区 × 关键词"的语义，分站 llms.txt 用的是同一口径（R-501）。
func (w *Website) placeSitemapPlaces() ([]*model.Place, error) {
	if w == nil || w.DB == nil {
		return nil, nil
	}
	// 老库可能还没有 places 表（AutoMigrate 只在版本变化时跑）。
	// 缺表时按"没有分站"处理，不能让整份 sitemap 报错。
	if !w.DB.Migrator().HasTable(&model.Place{}) {
		return nil, nil
	}
	var places []*model.Place
	err := w.DB.Model(&model.Place{}).
		Where(dialect.Q(w.DB, "`status` = ?"), config.ContentStatusOK).
		Where(dialect.Q(w.DB, "`published_at` > ?"), 0).
		Where(dialect.Q(w.DB, "(`level` > ? OR `biz_id` > ?)"), 0, 0).
		Order(dialect.Q(w.DB, "`id` ASC")).
		Find(&places).Error
	if err != nil {
		return nil, err
	}
	// R-920：到期进入 410（Gone）的分站从 sitemap 移除；noindex 仍保留 200 因此保留。
	now := time.Now()
	kept := places[:0]
	for _, place := range places {
		if place == nil || w.PlacePublishState(place, now) == PlaceStateGone {
			continue
		}
		kept = append(kept, place)
	}
	return kept, nil
}

// placeSitemapPlacesForBuild 取本次要收录的分站；不产出分片时返回 nil。
//
// 返回 nil 而不是空切片是有意的：调用方靠它区分"这次不产出分片"
// （subdomain / 未开启分站插件）与"产出但一条都没有"。
func (w *Website) placeSitemapPlacesForBuild() ([]*model.Place, error) {
	if !w.placeSitemapEnabled() {
		return nil, nil
	}
	return w.placeSitemapPlaces()
}

// placeSitemapIds 取分站 id 列表。
func placeSitemapIds(places []*model.Place) []uint {
	ids := make([]uint, 0, len(places))
	for _, place := range places {
		if place == nil || place.Id == 0 {
			continue
		}
		ids = append(ids, place.Id)
	}
	return ids
}

// archivePlaceColumnReady 判断 archives 表有没有 place_id 列。
//
// 老库可能还没这一列（AutoMigrate 只在版本变化时才跑）。
// 缺列时不能加 place_id 相关的过滤条件 —— 那会让整份 sitemap 直接报错，
// 一条 URL 都提交不出去。
func (w *Website) archivePlaceColumnReady() bool {
	if w == nil || w.DB == nil {
		return false
	}
	return w.DB.Migrator().HasColumn(&model.Archive{}, "place_id")
}

// placeSitemapEntry 是分站 sitemap 里的一条 URL。
type placeSitemapEntry struct {
	Loc     string
	LastMod string
}

// collectPlaceSitemapEntries 收集分站相关的全部 URL（R-601）。
//
// 每个分站三条线索：分站首页、它有内容的栏目列表页、它绑定的文章页。
// 栏目页本身没有 place_id 字段，"分站下列表页"指的是这个分站有文章的栏目 ——
// 没有内容的栏目列出来只是噪声。
//
// 栏目清单复用 placeBoundCategories：与分站 llms.txt 的「Core Pages」段同源，
// 两边算出来的栏目必须一致，否则页面上列的栏目和 sitemap 里收录的不一样。
func (w *Website) collectPlaceSitemapEntries(places []*model.Place) []placeSitemapEntry {
	entries := make([]placeSitemapEntry, 0, len(places)*3)
	for _, place := range places {
		if place == nil {
			continue
		}
		link := w.placeLink(place)
		if link == "" {
			continue
		}
		entries = append(entries, placeSitemapEntry{
			Loc:     link,
			LastMod: placeSitemapLastMod(place.UpdatedTime),
		})
		for _, category := range w.placeBoundCategories(place) {
			categoryLink := w.placeCategoryLink(place, category)
			if categoryLink == "" {
				continue
			}
			entries = append(entries, placeSitemapEntry{
				Loc:     categoryLink,
				LastMod: placeSitemapLastMod(category.UpdatedTime),
			})
		}
		for _, archive := range w.placeSitemapArchives(place) {
			archiveLink := w.placeSitemapArchiveLink(place, archive)
			if archiveLink == "" {
				continue
			}
			entries = append(entries, placeSitemapEntry{
				Loc:     archiveLink,
				LastMod: placeSitemapLastMod(archive.UpdatedTime),
			})
		}
	}
	return entries
}

// placeSitemapArchives 取分站绑定的已发布文档（按 id 升序）。
//
// 与 placeBoundArchives 的区别有两个：
//   - 不限量：llms.txt 只需要前 N 条（Featured Products），
//     sitemap 必须收录全量，少一条就是少一个可被抓到的地址；
//   - 带 place_id：生成对外链接时要用。
//
// archives 表里只有已发布内容，草稿与定时发布在 archive_drafts，
// 所以这里不用再过滤 status —— archives 表根本没有 status 列。
func (w *Website) placeSitemapArchives(place *model.Place) []*model.Archive {
	if place == nil || place.Id == 0 || w.DB == nil {
		return nil
	}
	var archives []*model.Archive
	err := w.DB.Model(&model.Archive{}).
		Select("id", "created_time", "updated_time", "url_token", "module_id", "category_id", "fixed_link", "place_id").
		Where(dialect.Q(w.DB, "`place_id` = ?"), place.Id).
		Order(dialect.Q(w.DB, "`id` ASC")).
		Find(&archives).Error
	if err != nil {
		slog.Error("查询分站绑定的文档失败", "place_id", place.Id, "error", err)
		return nil
	}
	return archives
}

// placeSitemapArchiveLink 取分站绑定文章的对外链接（带分站前缀）。
//
// 这里不直接走 GetUrl 的 place 分支：那条路读的是分站缓存里的 Link，
// 缓存没刷新时会安静地退回主域地址 —— 同一篇文章出现两个地址，
// 等于告诉搜索引擎"这两篇是一篇"，canonical 被稀释。
// 所以显式拼：分站链接 + 文章的站内相对路径。
//
// 固定链接（fixed_link）的文章不进分站分片：它的 canonical 是那个固定地址，
// 不是分站前缀地址，挪过来反而会让固定地址从 sitemap 里消失。
func (w *Website) placeSitemapArchiveLink(place *model.Place, archive *model.Archive) string {
	if place == nil || archive == nil {
		return ""
	}
	if strings.TrimSpace(archive.FixedLink) != "" {
		return ""
	}
	base := strings.TrimSuffix(w.placeLink(place), "/")
	if base == "" {
		return ""
	}
	// 先按"没有绑定分站"的方式取站内地址，再挂到分站前缀下。
	item := *archive
	item.PlaceId = 0
	item.Link = ""
	link := w.GetUrl("archive", &item, 0)
	if link == "" {
		return ""
	}
	parsed, err := url.Parse(link)
	if err != nil || parsed.Path == "" {
		return ""
	}
	return base + w.siteRelativePath(parsed.Path)
}

// placeSitemapLastMod 把时间戳转成 sitemap 的 lastmod 格式。
func placeSitemapLastMod(ts int64) string {
	if ts <= 0 {
		return time.Now().Format("2006-01-02")
	}
	return time.Unix(ts, 0).Format("2006-01-02")
}

// buildPlaceSitemapShards 写分站分片，返回分片文件名列表（不含目录）。
//
// places 为 nil 表示"本次不产出分站分片"（subdomain 模式或分站插件未开启）：
// 这时只清理历史遗留的分片文件，不写新文件。
//
// 分片大小对齐 archive 机制（PluginSitemap.PageSize）。
// 写完顺手删掉多余的旧分片：分片数量变少时旧文件还留在目录里，
// 是一堆没人引用的死文件（index 里的条目会被清掉，文件不会）。
func (w *Website) buildPlaceSitemapShards(places []*model.Place) ([]string, error) {
	if w == nil || w.PluginSitemap == nil {
		return nil, nil
	}
	if len(places) == 0 {
		if err := w.removePlaceSitemapShards(0); err != nil {
			return nil, err
		}
		return nil, nil
	}
	entries := w.collectPlaceSitemapEntries(places)
	baseUrl := w.sitemapBaseUrl()
	pageSize := w.PluginSitemap.PageSize
	if pageSize <= 0 {
		pageSize = placeSitemapDefaultPageSize
	}
	shards := make([]string, 0, 1)
	sitemapType := placeSitemapSafeType(w)
	for start := 0; start < len(entries); start += pageSize {
		end := start + pageSize
		if end > len(entries) {
			end = len(entries)
		}
		name := fmt.Sprintf("%s%d.%s", placeSitemapFilePrefix, len(shards)+1, sitemapType)
		shardPath := filepath.Join(w.PublicPath, name)
		if !sitemapPathWithinBase(w.PublicPath, shardPath) {
			return nil, fmt.Errorf("分站 sitemap 分片路径越界：%s", name)
		}
		file := NewSitemapGenerator(w, shardPath, baseUrl, false)
		for _, entry := range entries[start:end] {
			file.AddLoc(entry.Loc, entry.LastMod, nil)
		}
		if err := file.Save(); err != nil {
			return nil, err
		}
		shards = append(shards, name)
	}
	if err := w.removePlaceSitemapShards(len(shards)); err != nil {
		return nil, err
	}
	return shards, nil
}

// removePlaceSitemapShards 删掉序号大于 keep 的分站分片文件。
//
// keep=0 表示"全删"（本次不产出分站分片时用）。
// 删除失败只记 ERROR 不中断：残留一个旧文件只是浪费磁盘，
// 但让整次重建失败会让对外的 sitemap 停留在旧版本。
func (w *Website) removePlaceSitemapShards(keep int) error {
	if w == nil || w.PluginSitemap == nil || w.PublicPath == "" {
		return nil
	}
	entries, err := os.ReadDir(w.PublicPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	// 同时匹配 xml 与 txt：站点切换 sitemap 类型后，旧类型的 sitemap-place-N.<旧类型>
	// 也必须被清掉，否则会长期滞留在 PublicPath 里。
	pattern := regexp.MustCompile(`^` + regexp.QuoteMeta(placeSitemapFilePrefix) + `(\d+)\.(xml|txt)$`)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		match := pattern.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		num, err := strconv.Atoi(match[1])
		if err != nil || num <= keep {
			continue
		}
		path := filepath.Join(w.PublicPath, entry.Name())
		if !sitemapPathWithinBase(w.PublicPath, path) {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			slog.Error("删除多余的分站 sitemap 分片失败", "file", path, "error", err)
		}
	}
	return nil
}

// RebuildPlaceSitemap 重建分站 sitemap 分片（R-601/R-602）。
//
// 整体重建，不做增量：sitemap 生成器没有逐条删除的能力，
// 删除或停用一个分站后只能把分片整体算一遍。
//
// 同时重建 index 里的分站条目：旧条目指向已经不存在的分片文件，
// 留着会让搜索引擎反复抓一个 404。
func (w *Website) RebuildPlaceSitemap() error {
	if w == nil || w.PluginSitemap == nil {
		return nil
	}
	baseUrl := w.sitemapBaseUrl()
	sitemapType := placeSitemapSafeType(w)
	indexPath := filepath.Join(w.PublicPath, fmt.Sprintf("sitemap.%s", sitemapType))
	if !sitemapPathWithinBase(w.PublicPath, indexPath) {
		return fmt.Errorf("sitemap index 路径越界：%s", indexPath)
	}
	// 整段（查分站 → 写分片 → 改 index → 落盘）都在同一把锁里：
	// 与全量生成并发时，两个进程各写各的分片文件、各改各的 index，
	// 后写的会把先写的覆盖掉 —— index 里少一条分站条目，
	// 对外就少一个可被抓到的地址。
	//
	// 站点锁在最外层：分站重建也要改 index，与增量追加（AddonSitemap）并发时
	// 同样会互相覆盖。锁的顺序恒为「站点锁 → 路径锁」，不会死锁。
	return withSiteSitemapLock(w.Id, func() error {
		return withSitemapLock(indexPath+".index", func() error {
			if _, err := os.Stat(indexPath); err != nil {
				if os.IsNotExist(err) {
					// 站点还没有 sitemap index：不做半截更新。
					// 半截更新会产出一堆没人引用的分片文件（index 里没有它们），
					// 下一次全量生成时会一并产出，这里只需要把遗留文件清掉。
					return w.removePlaceSitemapShards(0)
				}
				return err
			}
			places, err := w.placeSitemapPlacesForBuild()
			if err != nil {
				return err
			}
			shards, err := w.buildPlaceSitemapShards(places)
			if err != nil {
				return err
			}
			indexFile := NewSitemapIndexGenerator(w, sitemapType, indexPath, baseUrl, true)
			kept := make([]SitemapUrl, 0, len(indexFile.Sitemaps))
			for _, item := range indexFile.Sitemaps {
				if strings.Contains(item.Loc, placeSitemapFilePrefix) {
					continue
				}
				kept = append(kept, item)
			}
			indexFile.Sitemaps = kept
			for _, shard := range shards {
				indexFile.AddIndex(baseUrl + "/" + shard)
			}
			if err := indexFile.Save(); err != nil {
				return err
			}
			// 切换 sitemap 类型（xml ↔ txt）后，另一种格式的 index 里还残留着
			// 指向已删除旧分片的条目，一并摘掉。
			w.stripPlaceEntriesFromOtherSitemapIndexes(sitemapType, baseUrl)
			return nil
		})
	})
}

// stripPlaceEntriesFromOtherSitemapIndexes 清掉另一种格式 sitemap index 里残留的分站分片条目。
func (w *Website) stripPlaceEntriesFromOtherSitemapIndexes(currentType, baseUrl string) {
	for _, other := range []string{"xml", "txt"} {
		if other == currentType {
			continue
		}
		otherIndex := filepath.Join(w.PublicPath, fmt.Sprintf("sitemap.%s", other))
		if _, err := os.Stat(otherIndex); err != nil {
			continue
		}
		gen := NewSitemapIndexGenerator(w, other, otherIndex, baseUrl, true)
		kept := make([]SitemapUrl, 0, len(gen.Sitemaps))
		changed := false
		for _, item := range gen.Sitemaps {
			if strings.Contains(item.Loc, placeSitemapFilePrefix) {
				changed = true
				continue
			}
			kept = append(kept, item)
		}
		if !changed {
			continue
		}
		gen.Sitemaps = kept
		if err := gen.Save(); err != nil {
			slog.Error("清理旧格式 sitemap index 中的分站条目失败", "file", otherIndex, "error", err)
		}
	}
}

// rebuildPlaceSitemapAsync 异步重建分站 sitemap 分片。
//
// 失败只记日志，不影响调用方的主流程：保存/删除分站不该因为 sitemap 失败而失败
// （与分站 llms.txt 的处理一致）。
func (w *Website) rebuildPlaceSitemapAsync() {
	if w == nil {
		return
	}
	go func() {
		if err := w.RebuildPlaceSitemap(); err != nil {
			slog.Error("重建分站 sitemap 分片失败", "error", err)
		}
	}()
}
