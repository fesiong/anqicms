package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 分站页面 ETag 与缓存元数据（B11，R-623 ~ R-626）。
//
// 设计要点：
//   - ETag 是弱 ETag：W/"{place_id}-{content_version}-{pathHash}"；
//   - pathHash 取「请求路径(+query)」的 sha256 前 8 位，不同页面/查询串互不冲突；
//   - 手工分站（Level=0 && BizId=0）不输出 ETag（R-901 / R-221）；
//   - 缓存页同目录落盘 .etag 元数据（JSON），避免每次请求回查分站版本；
//   - content_version 为 0 时按 R-625 兜底取 UpdatedTime（老数据未初始化版本）。

// placeCacheMetaSuffix 是分站缓存元数据文件后缀。
//
// 规格 R-626 写作「同目录 .etag」，方案 §5.5 写作「同目录 .meta」；
// 以规格为准，落成 <cacheFile>.etag，内容是 JSON {place_id, content_version}。
const placeCacheMetaSuffix = ".etag"

// placeCacheMeta 是分站缓存页旁落盘的元数据（R-626）。
//
// VirtualToken 仅用于不落库的长尾虚拟分站：真实分站 PlaceId>0；
// 虚拟分站 PlaceId=0，按 virtual_token 重新解析并比对内容指纹。
type placeCacheMeta struct {
	PlaceId        uint   `json:"place_id"`
	ContentVersion int64  `json:"content_version"`
	VirtualToken   string `json:"virtual_token,omitempty"`
}

// placeCacheMetaPath 返回缓存文件对应的元数据文件路径。
func placeCacheMetaPath(cacheFile string) string {
	return cacheFile + placeCacheMetaSuffix
}

// cachePathWithinRoot 校验目标路径是否位于站点缓存根目录之内（防路径穿越）。
//
// 缓存文件路径由请求路径/query 拼接而来，必须确保清理或写入不会落到 CachePath 之外。
func (w *Website) cachePathWithinRoot(target string) bool {
	if w == nil || w.CachePath == "" || target == "" {
		return false
	}
	root := filepath.Clean(w.CachePath)
	cleaned := filepath.Clean(target)
	rel, err := filepath.Rel(root, cleaned)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// isManualPlace 判断是否为存量手工分站（非批量站群站点）。
//
// R-901 / R-221：手工分站不参与 ETag、JSON-LD、llms.txt、sitemap 分片等
// 站群新行为。后台手工建的分站 BizId/Level 都是 0。
func isManualPlace(place *model.Place) bool {
	return place == nil || (place.Level == 0 && place.BizId == 0)
}

// placeETagVersion 返回参与 ETag 的内容版本号。
//
// R-625：content_version 只 +1 不重置；0 值兜底置为 UpdatedTime
// （老数据在版本列补齐后从 0 开始，直接暴露 0 会丢失更新时间信息）。
func placeETagVersion(place *model.Place) int64 {
	if place == nil {
		return 0
	}
	if place.ContentVersion > 0 {
		return place.ContentVersion
	}
	if place.UpdatedTime > 0 {
		return place.UpdatedTime
	}
	return place.CreatedTime
}

// PlaceETagFor 按 R-623 生成分站页面弱 ETag。
//
// path 是用于路径哈希的字符串：请求路径（含 query 时拼 "?query"）。
// 手工分站返回空串（不输出 ETag）。
// 虚拟分站使用独立格式 W/"v-{url_token}-{version}-{pathHash}"，
// 避免与真实分站 Id=0 的口径混淆。
func PlaceETagFor(place *model.Place, path string) string {
	if isManualPlace(place) {
		return ""
	}
	sum := sha256.Sum256([]byte(path))
	pathHash := hex.EncodeToString(sum[:])[:8]
	if place.IsVirtual {
		return fmt.Sprintf(`W/"v-%s-%d-%s"`, place.UrlToken, placeETagVersion(place), pathHash)
	}
	return fmt.Sprintf(`W/"%d-%d-%s"`, place.Id, placeETagVersion(place), pathHash)
}

// PlaceETag 是 Website 上的 ETag 生成入口（与 PlaceETagFor 同源）。
func (w *Website) PlaceETag(place *model.Place, path string) string {
	return PlaceETagFor(place, path)
}

// CachePlaceHtmlData 写入分站页面缓存，并在同目录落盘元数据（R-626）。
//
// 普通页面继续走 CacheHtmlData；分站页面（含分站下列表/详情）走本方法，
// 使缓存文件旁边带有 {place_id, content_version}，用于缓存新鲜度校验。
func (w *Website) CachePlaceHtmlData(oriPath, oriQuery string, isMobile bool, body []byte, host string, place *model.Place) error {
	if err := w.CacheHtmlData(oriPath, oriQuery, isMobile, body, host); err != nil {
		return err
	}
	if w.PluginHtmlCache == nil || !w.PluginHtmlCache.Open {
		return nil
	}
	if isManualPlace(place) {
		return nil
	}
	cacheFile := w.cacheFilePath(isMobile, host, transToLocalPath(oriPath, oriQuery))
	if !w.cachePathWithinRoot(cacheFile) {
		return fmt.Errorf("缓存路径越界")
	}
	metaPath := placeCacheMetaPath(cacheFile)
	if !w.cachePathWithinRoot(metaPath) {
		return fmt.Errorf("缓存元数据路径越界")
	}
	meta := placeCacheMeta{
		ContentVersion: placeETagVersion(place),
	}
	if place.IsVirtual {
		// 虚拟分站不落库：按 token 重新解析校验，PlaceId 留 0。
		meta.VirtualToken = place.UrlToken
	} else {
		meta.PlaceId = place.Id
	}
	buf, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	return os.WriteFile(metaPath, buf, os.ModePerm)
}

// placeCacheMetaValid 判断缓存文件的元数据是否仍然新鲜。
//
// 语义：
//   - 没有元数据文件：不是分站缓存（或老版本缓存），保持原有行为（返回 true）；
//   - 有元数据但解析失败 / 分站已不存在 / 版本号不一致：视为过期（返回 false）。
func (w *Website) placeCacheMetaValid(cacheFile string) bool {
	if !w.cachePathWithinRoot(cacheFile) {
		return false
	}
	metaPath := placeCacheMetaPath(cacheFile)
	if !w.cachePathWithinRoot(metaPath) {
		return false
	}
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return true
	}
	var meta placeCacheMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return false
	}
	// 虚拟分站：按 token 重新解析，开关关闭/区域或业务线停用/指纹变化即判过期。
	if meta.VirtualToken != "" {
		virtual := w.ResolveVirtualPlaceByToken(meta.VirtualToken)
		return virtual != nil && placeETagVersion(virtual) == meta.ContentVersion
	}
	if meta.PlaceId == 0 {
		return false
	}
	place := w.GetPlaceFromCache(meta.PlaceId)
	if place == nil || isManualPlace(place) {
		return false
	}
	return placeETagVersion(place) == meta.ContentVersion
}

// dropStalePlaceCache 删除已过期的分站缓存文件与元数据。
//
// 只允许删除缓存根目录内的文件，越界路径直接忽略。
func (w *Website) dropStalePlaceCache(cacheFile string) {
	if !w.cachePathWithinRoot(cacheFile) {
		return
	}
	metaPath := placeCacheMetaPath(cacheFile)
	if !w.cachePathWithinRoot(metaPath) {
		return
	}
	_ = os.Remove(cacheFile)
	_ = os.Remove(metaPath)
}

// placeCacheFileFresh 判断指定分站缓存文件是否仍是当前版本的新鲜缓存。
//
// 与 placeCacheMetaValid 的区别：这里要求缓存文件与 .etag 元数据同时存在，
// 且 place_id/content_version 与当前分站完全一致。
// 批量缓存构建（BuildPlaceCache）用它跳过未变更的分站页面（P3 D3）；
// 没有元数据的普通页面缓存不算分站缓存，返回 false 以便每次重建。
func (w *Website) placeCacheFileFresh(cacheFile string, place *model.Place) bool {
	if place == nil || cacheFile == "" || !w.cachePathWithinRoot(cacheFile) {
		return false
	}
	if _, err := os.Stat(cacheFile); err != nil {
		return false
	}
	metaPath := placeCacheMetaPath(cacheFile)
	if !w.cachePathWithinRoot(metaPath) {
		return false
	}
	data, err := os.ReadFile(metaPath)
	if err != nil {
		return false
	}
	var meta placeCacheMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return false
	}
	if place.IsVirtual {
		if meta.VirtualToken != place.UrlToken {
			return false
		}
	} else if meta.PlaceId != place.Id {
		return false
	}
	return meta.ContentVersion == placeETagVersion(place)
}

// RemovePlaceHtmlCache 清理某个分站的全部页面缓存（含元数据）与内存缓存。
//
// 内容版本推进后必须调用：否则缓存页会以新版本号继续吐旧正文。
// 目录模式按 /{url_token} 前缀清理；子域名模式按 host 缓存目录清理。
func (w *Website) RemovePlaceHtmlCache(place *model.Place) {
	if place == nil || w.CachePath == "" {
		return
	}
	if w.PluginPlace != nil && w.PluginPlace.UrlType == config.PlaceUrlTypeSubdomain {
		host := w.placeSubdomainHost(place)
		if host == "" {
			return
		}
		hostDir := w.cacheHostDir(host)
		if hostDir == "" {
			return
		}
		for _, kind := range []string{"pc", "mobile"} {
			targetDir := w.CachePath + kind + "/" + hostDir
			if !w.cachePathWithinRoot(targetDir) {
				continue
			}
			_ = os.RemoveAll(targetDir)
		}
		if w.Cache != nil {
			w.Cache.CleanAll(htmlCacheMemKey(false, hostDir, ""))
			w.Cache.CleanAll(htmlCacheMemKey(true, hostDir, ""))
		}
		return
	}
	token := strings.Trim(place.UrlToken, "/")
	// 防御：UrlToken 来自库记录，历史脏数据不能把清理路径带出缓存目录。
	if token == "" || strings.Contains(token, "..") || strings.ContainsAny(token, `/\`) {
		return
	}
	for _, kind := range []string{"pc", "mobile"} {
		targetDir := w.CachePath + kind + "/" + token
		if !w.cachePathWithinRoot(targetDir) {
			continue
		}
		_ = os.RemoveAll(targetDir)
	}
	if w.Cache != nil {
		prefix := "/" + token + "/"
		w.Cache.CleanAll(htmlCacheMemKey(false, "", prefix))
		w.Cache.CleanAll(htmlCacheMemKey(true, "", prefix))
	}
}
