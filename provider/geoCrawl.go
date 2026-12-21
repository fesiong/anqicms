package provider

import (
	"bufio"
	"encoding/json"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"net"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jinzhu/now"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

const geoCrawlTopPaths = 20

type geoCrawlPathAgg struct {
	path     string
	requests int
	bytes    int64
	codes    map[string]int
}

type geoCrawlAgg struct {
	vendor   string
	kind     string
	placeId  uint
	requests int
	bytes    int64
	codes    map[string]int
	paths    map[string]*geoCrawlPathAgg
}

// firstHostLabel 取 Host 的第一段子域名（去掉端口并转小写）。
// Host 不带点（localhost、纯 IP）时没有子域名，返回空串，避免误归因。
func firstHostLabel(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(host)
	idx := strings.IndexByte(host, '.')
	if idx <= 0 {
		return ""
	}
	return host[:idx]
}

// firstPathSegment 取 Path 的第一段（去掉查询串/片段与多余斜杠）。
func firstPathSegment(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = strings.TrimLeft(p, "/")
	if p == "" {
		return ""
	}
	if i := strings.IndexByte(p, '/'); i >= 0 {
		p = p[:i]
	}
	return p
}

// resolvePlaceFromRecord 把一条访问日志归因到分站（R-1102）。
//   - subdomain 模式：Host 第一段查分站；
//   - directory 模式：Path 第一段查分站；
//   - 只读分站缓存，不查库；未命中或分站功能未开启返回 0（主站/未归因）。
//
// 旧日志没有 Host 时，directory 模式仍可按 Path 归因；subdomain 模式归 0（R-1105）。
func (w *Website) resolvePlaceFromRecord(rec *Statistic) uint {
	if w == nil || rec == nil || w.PluginPlace == nil || !w.PluginPlace.Open {
		return 0
	}
	var token string
	switch w.PluginPlace.UrlType {
	case config.PlaceUrlTypeSubdomain:
		token = firstHostLabel(rec.Host)
	case config.PlaceUrlTypeDirectory:
		token = firstPathSegment(rec.Path)
	default:
		return 0
	}
	if token == "" {
		return 0
	}
	place := w.GetPlaceFromCacheByToken(token)
	if place == nil {
		return 0
	}
	return place.Id
}

// aggregateAICrawls 是纯函数，便于用固定日志行测试归类口径。
// 只统计 AICrawlers 登记过的厂商：传统搜索引擎继续走 SpiderCount，
// 两个口径互不覆盖，也不改 statistic_logs.spider_count 的列宽。
// resolvePlace 为 nil 时全部归到 place_id=0（主站行）。
func aggregateAICrawls(records []Statistic, date string, resolvePlace func(rec *Statistic) uint) []*model.GeoCrawlDaily {
	buckets := make(map[string]*geoCrawlAgg)
	for i := range records {
		rec := &records[i]
		if !library.IsAICrawlerVendor(rec.Spider) {
			continue
		}
		kind := rec.SpiderKind
		if kind == "" {
			// 老日志没有 spider_kind 字段，按 UA 补算；新日志以写入时的归类为准，
			// 避免名单升级后历史数据被追溯改写。
			kind = library.GetSpiderKind(rec.UserAgent)
		}
		if kind == "" {
			kind = library.SpiderKindOther
		}
		placeId := uint(0)
		if resolvePlace != nil {
			placeId = resolvePlace(rec)
		}
		key := rec.Spider + "\x00" + kind + "\x00" + strconv.FormatUint(uint64(placeId), 10)
		bucket, ok := buckets[key]
		if !ok {
			bucket = &geoCrawlAgg{
				vendor:  rec.Spider,
				kind:    kind,
				placeId: placeId,
				codes:   make(map[string]int),
				paths:   make(map[string]*geoCrawlPathAgg),
			}
			buckets[key] = bucket
		}
		code := strconv.Itoa(rec.HttpCode)
		bucket.requests++
		bucket.codes[code]++
		if rec.Bytes > 0 {
			bucket.bytes += int64(rec.Bytes)
		}
		// 老日志没记 Path，不能拿 Url 顶替：Url 里装的是 referrer，
		// 拿它当路径会把「谁在抓」显示成「从哪来」。
		if rec.Path == "" {
			continue
		}
		p, ok := bucket.paths[rec.Path]
		if !ok {
			p = &geoCrawlPathAgg{path: rec.Path, codes: make(map[string]int)}
			bucket.paths[rec.Path] = p
		}
		p.requests++
		p.codes[code]++
		if rec.Bytes > 0 {
			p.bytes += int64(rec.Bytes)
		}
	}

	keys := make([]string, 0, len(buckets))
	for k := range buckets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	rows := make([]*model.GeoCrawlDaily, 0, len(keys))
	for _, k := range keys {
		b := buckets[k]
		codes, _ := json.Marshal(b.codes)
		paths := make([]*geoCrawlPathAgg, 0, len(b.paths))
		for _, p := range b.paths {
			paths = append(paths, p)
		}
		sort.Slice(paths, func(i, j int) bool {
			if paths[i].requests != paths[j].requests {
				return paths[i].requests > paths[j].requests
			}
			if paths[i].bytes != paths[j].bytes {
				return paths[i].bytes > paths[j].bytes
			}
			return paths[i].path < paths[j].path
		})
		if len(paths) > geoCrawlTopPaths {
			paths = paths[:geoCrawlTopPaths]
		}
		detail := make([]response.GeoCrawlPath, 0, len(paths))
		for _, p := range paths {
			detail = append(detail, response.GeoCrawlPath{
				Path:     p.path,
				Requests: p.requests,
				Bytes:    p.bytes,
				Codes:    p.codes,
			})
		}
		pathJSON, _ := json.Marshal(detail)
		rows = append(rows, &model.GeoCrawlDaily{
			StatisticDate: date,
			Vendor:        b.vendor,
			Kind:          b.kind,
			PlaceId:       b.placeId,
			Requests:      b.requests,
			Bytes:         b.bytes,
			Codes:         string(codes),
			Paths:         string(pathJSON),
		})
	}
	return rows
}

// readStatisticDay 读取某天的访问日志。日志是事实源，日聚合与引荐统计共用。
func (s *StatisticLog) readStatisticDay(lt time.Time) ([]Statistic, error) {
	if s == nil || !s.initial {
		return nil, fmt.Errorf("log not initialized")
	}
	path := fmt.Sprintf("%s%s.log", s.Path, lt.Format("20060102"))
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	records := make([]Statistic, 0, 512)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec Statistic
		if json.Unmarshal(line, &rec) != nil {
			continue
		}
		records = append(records, rec)
	}
	return records, scanner.Err()
}

// CalcGeoCrawlDaily 重算某天的 AI 抓取聚合，返回待落库的行。
func (s *StatisticLog) CalcGeoCrawlDaily(lt time.Time) ([]*model.GeoCrawlDaily, error) {
	records, err := s.readStatisticDay(lt)
	if err != nil {
		return nil, err
	}
	return aggregateAICrawls(records, lt.Format("2006-01-02"), s.placeResolver), nil
}

// storeGeoCrawlDaily 用当天日志重算结果覆盖旧聚合。
// 删除再 upsert 而不是只 upsert：某类抓取停止后不能留下永远不动的僵尸行。
func (s *StatisticLog) storeGeoCrawlDaily(db *gorm.DB, lt time.Time) {
	if db == nil {
		return
	}
	date := lt.Format("2006-01-02")
	rows, err := s.CalcGeoCrawlDaily(lt)
	if err != nil {
		return // 日志文件不存在是正常情况，不影响既有统计
	}
	tx := db.Begin()
	if tx.Error != nil {
		return
	}
	tx.Where(dialect.Q(tx, "`statistic_date` = ?"), date).Delete(&model.GeoCrawlDaily{})
	if len(rows) > 0 {
		tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "statistic_date"}, {Name: "vendor"}, {Name: "kind"}, {Name: "place_id"},
			},
			UpdateAll: true,
		}).Create(&rows)
	}
	_ = tx.Commit().Error
}

func geoCrawlRowToResponse(row *model.GeoCrawlDaily) response.GeoCrawlDailyRow {
	result := response.GeoCrawlDailyRow{
		StatisticDate: row.StatisticDate,
		Vendor:        row.Vendor,
		Kind:          row.Kind,
		PlaceId:       row.PlaceId,
		Requests:      row.Requests,
		Bytes:         row.Bytes,
		Codes:         make(map[string]int),
		Paths:         make([]response.GeoCrawlPath, 0),
	}
	_ = json.Unmarshal([]byte(row.Codes), &result.Codes)
	_ = json.Unmarshal([]byte(row.Paths), &result.Paths)
	return result
}

// fillGeoCrawlPlaceInfo 用分站缓存补齐分站标题与链接，仅用于展示（R-1104）。
func (w *Website) fillGeoCrawlPlaceInfo(row *response.GeoCrawlDailyRow) {
	if row == nil || row.PlaceId == 0 || w == nil || w.Cache == nil {
		return
	}
	place := w.GetPlaceFromCache(row.PlaceId)
	if place == nil {
		return
	}
	row.PlaceTitle = place.Title
	row.PlaceLink = place.Link
}

// GeoCrawlDailyRows 返回最近 days 天的 AI 抓取聚合，供后台列表使用。
// placeId 为 nil 表示不过滤；非 nil 时按分站过滤，0 表示主站汇总行（R-329）。
func (w *Website) GeoCrawlDailyRows(days int, vendor, kind string, placeId *uint) []response.GeoCrawlDailyRow {
	result := make([]response.GeoCrawlDailyRow, 0)
	if w.DB == nil {
		return result
	}
	if days <= 0 || days > 30 {
		days = 30
	}
	cutoff := now.BeginningOfDay().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	builder := w.DB.Model(&model.GeoCrawlDaily{}).Where(dialect.Q(w.DB, "`statistic_date` >= ?"), cutoff)
	if vendor != "" {
		builder = builder.Where(dialect.Q(builder, "`vendor` = ?"), vendor)
	}
	if kind != "" {
		builder = builder.Where(dialect.Q(builder, "`kind` = ?"), kind)
	}
	if placeId != nil {
		builder = builder.Where(dialect.Q(builder, "`place_id` = ?"), *placeId)
	}
	var rows []*model.GeoCrawlDaily
	builder.Order(dialect.Q(builder, "`statistic_date` DESC, `requests` DESC, `vendor` ASC, `place_id` ASC")).Find(&rows)
	for _, row := range rows {
		item := geoCrawlRowToResponse(row)
		w.fillGeoCrawlPlaceInfo(&item)
		result = append(result, item)
	}
	return result
}

// GeoCrawlDetail 返回某天某厂商某类别某分站的路径明细。
func (w *Website) GeoCrawlDetail(date, vendor, kind string, placeId uint) *response.GeoCrawlDailyRow {
	if w.DB == nil {
		return nil
	}
	var row model.GeoCrawlDaily
	err := w.DB.Model(&model.GeoCrawlDaily{}).
		Where(dialect.Q(w.DB, "`statistic_date` = ? AND `vendor` = ? AND `kind` = ? AND `place_id` = ?"), date, vendor, kind, placeId).
		Take(&row).Error
	if err != nil {
		return nil
	}
	result := geoCrawlRowToResponse(&row)
	w.fillGeoCrawlPlaceInfo(&result)
	return &result
}

// GeoReferrerRows 从日志聚合 AI 引荐来源。旧日志没有 referer_source 时按 Referer
// （再回退 Url，历史上它就是 referrer）现算，保证升级前的数据也能统计到。
func (w *Website) GeoReferrerRows(date string) []response.GeoReferrerRow {
	result := make([]response.GeoReferrerRow, 0)
	if w.StatisticLog == nil {
		return result
	}
	lt, err := time.Parse("20060102", date)
	if err != nil {
		lt = now.BeginningOfDay()
	}
	records, err := w.StatisticLog.readStatisticDay(lt)
	if err != nil {
		return result
	}
	type referrerAgg struct {
		source   string
		requests int
		bytes    int64
		hosts    map[string]int
	}
	buckets := make(map[string]*referrerAgg)
	for _, rec := range records {
		source := rec.RefererSource
		if source == "" {
			raw := rec.Referer
			if raw == "" {
				raw = rec.Url
			}
			source = library.GetAIReferrer(raw)
		}
		if source == "" {
			continue
		}
		b, ok := buckets[source]
		if !ok {
			b = &referrerAgg{source: source, hosts: make(map[string]int)}
			buckets[source] = b
		}
		b.requests++
		if rec.Bytes > 0 {
			b.bytes += int64(rec.Bytes)
		}
		if host := referrerHost(rec.Referer, rec.Url); host != "" {
			b.hosts[host]++
		}
	}
	sources := make([]string, 0, len(buckets))
	for k := range buckets {
		sources = append(sources, k)
	}
	sort.Strings(sources)
	for _, source := range sources {
		b := buckets[source]
		result = append(result, response.GeoReferrerRow{
			Source:   b.source,
			Requests: b.requests,
			Bytes:    b.bytes,
			Hosts:    b.hosts,
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Requests > result[j].Requests })
	return result
}

func referrerHost(referer, legacyURL string) string {
	raw := referer
	if raw == "" {
		raw = legacyURL
	}
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(parsed.Hostname())
	return strings.TrimPrefix(host, "www.")
}
