package provider

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"path"
	"strings"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// ============================================================================
// P3 CDN 日志导入（缓存命中页 PV 补齐）
//
// 场景：CDN 缓存命中的 HTML 页不回源，服务端访问日志缺这部分 PV；导入 CDN
// 访问日志可补出合成 pageview 事件（extra_json 标记 src=cdn_log）。
//
// 幂等：事件 event_id = "cdn-" + sha256(ip|ua|url|时间分钟桶) 前 24 位，
// 依赖 stat_event 的 uk_stat_event_event_id 唯一索引，重复导入自动跳过。
// ============================================================================

const (
	// StatCdnImportMaxLines 是单次导入的日志行数上限。
	StatCdnImportMaxLines = 50000
	// StatCdnImportMaxBytes 是单次导入的日志文本字节上限（handler 预读后此处再校验）。
	StatCdnImportMaxBytes = 8 << 20
	// statCdnSourceTag 写入 extra_json 的来源标记。
	statCdnSourceTag = "cdn_log"
)

// StatCdnLogEntry 是一行 CDN 日志解析结果（纯数据，不含策略）。
type StatCdnLogEntry struct {
	Time        time.Time
	Method      string
	Url         string
	Status      int
	CacheStatus string
	Ip          string
	UserAgent   string
	Referrer    string
}

// StatCdnImportResult 是导入结果（preview=true 时不入库）。
type StatCdnImportResult struct {
	Preview    bool     `json:"preview"`
	Parsed     int      `json:"parsed"`     // 成功解析行数
	Skipped    int      `json:"skipped"`    // 策略跳过（非 GET/非 HTML/非缓存命中/机器人等）
	Imported   int      `json:"imported"`   // 实际入库（或预览命中）条数
	Duplicates int      `json:"duplicates"` // event_id 已存在被跳过
	Failed     int      `json:"failed"`     // 入库失败
	Samples    []string `json:"samples"`    // 前 10 条被跳过原因（诊断用）
}

// statCdnCacheHit 判断缓存状态是否属于「缓存命中（未回源或已缓存副本）」。
// HIT/EXPIRED/STALE/REVALIDATED/UPDATING/UPDATING? 等视为命中；MISS/— 视为回源（已有采集链路覆盖）。
func statCdnCacheHit(status string) bool {
	s := strings.ToUpper(strings.TrimSpace(status))
	switch s {
	case "HIT", "EXPIRED", "STALE", "REVALIDATED", "UPDATING", "SCARCE":
		return true
	}
	// 部分 CDN 用 "TCP_HIT"/"TCP_MEM_HIT" 等前缀。
	return strings.HasSuffix(s, "_HIT") || strings.Contains(s, "HIT")
}

// statCdnHTMLPath 判断 URL 路径是否为 HTML 页面（排除静态资源）。
func statCdnHTMLPath(urlPath string) bool {
	ext := strings.ToLower(path.Ext(urlPath))
	switch ext {
	case "", ".html", ".htm", ".shtml", ".php", ".asp", ".aspx", ".jsp":
		return true
	}
	return false
}

// ParseStatCdnLog 解析 CDN 日志文本（format=json|combined）。
// 纯函数：不访问数据库；解析失败行计入 skipped 并记录样例。
func ParseStatCdnLog(content, format string) (entries []StatCdnLogEntry, skipped int, samples []string) {
	lines := strings.Split(content, "\n")
	if len(lines) > StatCdnImportMaxLines {
		lines = lines[:StatCdnImportMaxLines]
	}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry StatCdnLogEntry
		var ok bool
		if strings.EqualFold(format, "combined") {
			entry, ok = parseStatCdnCombinedLine(line)
		} else {
			entry, ok = parseStatCdnJSONLine(line)
		}
		if !ok {
			skipped++
			if len(samples) < 10 {
				samples = append(samples, "parse_fail: "+statTruncateRunes(line, 120))
			}
			continue
		}
		entries = append(entries, entry)
	}
	return entries, skipped, samples
}

// parseStatCdnJSONLine 解析 nginx/CDN JSON 日志行。
// 兼容字段名：time/timestamp/time_local/@timestamp、request/uri/request_uri、
// status、upstream_cache_status/cache_status/x-cache、remote_addr/client_ip、
// http_user_agent/user_agent、http_referer/referer。
func parseStatCdnJSONLine(line string) (StatCdnLogEntry, bool) {
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(line), &raw); err != nil {
		return StatCdnLogEntry{}, false
	}
	get := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := raw[k]; ok {
				if s, ok := v.(string); ok && s != "" {
					return s
				}
				// 数字类型的状态/时间戳。
				if f, ok := v.(float64); ok {
					return fmt.Sprintf("%g", f)
				}
			}
		}
		return ""
	}
	entry := StatCdnLogEntry{
		Ip:          get("remote_addr", "client_ip", "ip", "clientip"),
		UserAgent:   get("http_user_agent", "user_agent", "ua", "http_user_agent"),
		Referrer:    get("http_referer", "referer", "referrer"),
		CacheStatus: get("upstream_cache_status", "cache_status", "x-cache", "x_cache", "cache"),
	}
	statusRaw := get("status", "status_code")
	if statusRaw == "" {
		return StatCdnLogEntry{}, false
	}
	fmt.Sscanf(statusRaw, "%d", &entry.Status)
	reqRaw := get("request", "request_uri", "uri", "url")
	if reqRaw == "" {
		return StatCdnLogEntry{}, false
	}
	// request 可能是 "GET /path HTTP/1.1"，也可能是纯路径。
	fields := strings.Fields(reqRaw)
	if len(fields) >= 2 && (fields[0] == "GET" || fields[0] == "HEAD" || fields[0] == "POST") {
		entry.Method = fields[0]
		entry.Url = fields[1]
	} else {
		entry.Method = "GET"
		entry.Url = fields[0]
	}
	timeRaw := get("time_local", "time_iso8601", "time", "timestamp", "@timestamp", "time_local")
	entry.Time = parseStatCdnTime(timeRaw)
	return entry, entry.Time.Unix() > 0
}

// parseStatCdnCombinedLine 解析 combined 格式：
// IP - user [time] "GET /path HTTP/1.1" status bytes "referer" "ua"
func parseStatCdnCombinedLine(line string) (StatCdnLogEntry, bool) {
	entry := StatCdnLogEntry{Method: "GET"}
	// 找到第一个引号块（请求行）。
	q1 := strings.Index(line, `"`)
	if q1 < 0 {
		return StatCdnLogEntry{}, false
	}
	// 请求前：IP … [time]。head 可能为空或只有空白（行以引号开头），
	// Fields(head)[0] 直接取会 panic —— 无 IP 按解析失败跳过。
	head := line[:q1]
	headFields := strings.Fields(head)
	if len(headFields) == 0 {
		return StatCdnLogEntry{}, false
	}
	entry.Ip = headFields[0]
	if t1 := strings.Index(head, "["); t1 >= 0 {
		if t2 := strings.Index(head[t1:], "]"); t2 > 0 {
			entry.Time = parseStatCdnTime(head[t1+1 : t1+t2])
		}
	}
	q2 := strings.Index(line[q1+1:], `"`)
	if q2 < 0 {
		return StatCdnLogEntry{}, false
	}
	req := line[q1+1 : q1+1+q2]
	reqFields := strings.Fields(req)
	if len(reqFields) >= 2 {
		entry.Method = reqFields[0]
		entry.Url = reqFields[1]
	}
	// 请求后：status bytes "referer" "ua"
	tail := line[q1+1+q2+1:]
	tailFields := strings.Fields(tail)
	if len(tailFields) == 0 {
		return StatCdnLogEntry{}, false
	}
	fmt.Sscanf(tailFields[0], "%d", &entry.Status)
	// 引用串（referer / ua）按引号提取。
	quotes := make([]string, 0, 2)
	rest := tail
	for i := 0; i < 2; i++ {
		a := strings.Index(rest, `"`)
		if a < 0 {
			break
		}
		b := strings.Index(rest[a+1:], `"`)
		if b < 0 {
			break
		}
		quotes = append(quotes, rest[a+1:a+1+b])
		rest = rest[a+1+b+1:]
	}
	if len(quotes) > 0 {
		entry.Referrer = quotes[0]
	}
	if len(quotes) > 1 {
		entry.UserAgent = quotes[1]
	}
	// 末尾可能跟缓存状态字段（自定义 log_format 追加）。
	if f := strings.Fields(rest); len(f) > 0 {
		if statCdnCacheHit(f[len(f)-1]) {
			entry.CacheStatus = f[len(f)-1]
		}
	}
	return entry, entry.Time.Unix() > 0 && entry.Url != ""
}

// parseStatCdnTime 兼容多种时间格式。
func parseStatCdnTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	// Unix 秒 / 毫秒。
	if n := len(raw); n >= 10 && strings.IndexFunc(raw, func(r rune) bool { return r < '0' || r > '9' }) == -1 {
		var sec int64
		fmt.Sscanf(raw, "%d", &sec)
		if n >= 13 {
			sec /= 1000
		}
		if sec > 1_000_000_000 && sec < 4_000_000_000 {
			return time.Unix(sec, 0)
		}
	}
	layouts := []string{
		"02/Jan/2006:15:04:05 -0700",
		time.RFC3339,
		time.RFC3339Nano,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02 15:04:05 -0700",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t
		}
	}
	return time.Time{}
}

// statCdnEventID 生成确定性 event_id（分钟桶粒度）：同一条日志重复导入命中唯一索引。
//
// 已知口径：同一 ip+ua+url 在同一分钟内的多条真实命中会折叠成 1 条（去重键不含
// 秒级时间），对并发同页访问是轻微低估；换来的是重复导入天然幂等、不依赖行序。
// 需要秒级精度时可换哈希输入格式（会失去重复导入幂等），v1 不做。
func statCdnEventID(entry StatCdnLogEntry) string {
	minuteBucket := entry.Time.Truncate(time.Minute).Unix()
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%d", entry.Ip, entry.UserAgent, entry.Url, minuteBucket)))
	return "cdn-" + hex.EncodeToString(sum[:])[:24]
}

// ImportStatCdnLog 解析并导入 CDN 日志（preview=true 只统计不入库）。
//
// 策略：
//   - 只收 GET/HEAD、状态 200、HTML 路径、缓存命中的行；
//   - 机器人 UA 在 BotFilter 开启时跳过；
//   - 事件名 pageview，extra_json 标记 src=cdn_log，访客哈希与无 Cookie 口径一致
//     （statVisitorHash），保持与现有采集链路同口径可加总；
//   - 幂等：event_id 确定性生成，重复行不入库。
func (w *Website) ImportStatCdnLog(req request.StatCdnImportRequest) *StatCdnImportResult {
	result := &StatCdnImportResult{Preview: req.Preview, Samples: []string{}}
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.StatEvent{}) {
		result.Samples = append(result.Samples, "stat_event 表不可用")
		return result
	}
	if len(req.Content) > StatCdnImportMaxBytes {
		result.Samples = append(result.Samples, fmt.Sprintf("日志文本超过 %d 字节上限", StatCdnImportMaxBytes))
		return result
	}
	entries, parseSkipped, parseSamples := ParseStatCdnLog(req.Content, req.Format)
	result.Skipped += parseSkipped
	result.Samples = append(result.Samples, parseSamples...)
	cfg := w.GetStatisticSetting()
	secret := w.EnsureStatisticSecret()
	loc := w.statLocation()
	now := time.Now()
	batch := make([]*model.StatEvent, 0, 256)

	flush := func() {
		if len(batch) == 0 {
			return
		}
		if req.Preview {
			result.Imported += len(batch)
			batch = batch[:0]
			return
		}
		// 逐条插入 + 唯一键冲突判定实现幂等（uk_stat_event_event_id）。
		// 不用 OnConflict DoNothing：双引擎差异大，且需要区分 duplicates 与 failed。
		for _, rec := range batch {
			err := w.DB.Create(rec).Error
			if err != nil {
				// 唯一键冲突 = 已导入；其它错误计 failed。
				if dialect.IsDuplicateKey(err) {
					result.Duplicates++
					continue
				}
				result.Failed++
				if len(result.Samples) < 10 {
					result.Samples = append(result.Samples, "insert_fail: "+statTruncateRunes(err.Error(), 120))
				}
				continue
			}
			result.Imported++
		}
		batch = batch[:0]
	}

	for _, entry := range entries {
		result.Parsed++
		method := strings.ToUpper(entry.Method)
		if method != "GET" && method != "HEAD" {
			result.Skipped++
			continue
		}
		if entry.Status != 200 {
			result.Skipped++
			continue
		}
		if !statCdnCacheHit(entry.CacheStatus) {
			result.Skipped++
			if len(result.Samples) < 10 {
				result.Samples = append(result.Samples, "not_cache_hit: "+entry.Url)
			}
			continue
		}
		_, urlPath, urlKey := NormalizeStatURL(entry.Url)
		if urlKey == "" || !statCdnHTMLPath(urlPath) {
			result.Skipped++
			continue
		}
		if cfg.BotFilter && strings.TrimSpace(entry.UserAgent) != "" && library.GetSpider(entry.UserAgent) != "" {
			result.Skipped++
			continue
		}
		// 时间窗保护：不接受未来时间；超过保留期的行也不回填（避免污染 rollup）。
		if entry.Time.After(now.Add(5 * time.Minute)) {
			result.Skipped++
			continue
		}
		if cfg.RetentionDays > 0 && entry.Time.Before(now.AddDate(0, 0, -cfg.RetentionDays)) {
			result.Skipped++
			continue
		}
		dayKey := StatDayKey(entry.Time.In(loc), loc)
		visitorHash := statVisitorHash(secret, w.Id, entry.Ip, entry.UserAgent, dayKey)
		extra, _ := json.Marshal(map[string]string{"src": statCdnSourceTag, "cache": entry.CacheStatus})
		rec := &model.StatEvent{
			EventId:      statCdnEventID(entry),
			EventName:    StatEventPageView,
			VisitorHash:  visitorHash,
			SessionId:    visitorHash,
			Url:          statTruncateRunes(entry.Url, statMaxURL),
			UrlKey:       urlKey,
			UrlPath:      urlPath,
			Ip:           MaskStatIP(entry.Ip, cfg.IpMode),
			UaHash:       statHMAC(secret, entry.UserAgent)[:32],
			Referrer:     statTruncateRunes(entry.Referrer, statMaxURL),
			ReferrerHost: statTruncateRunes(StatHostOf(entry.Referrer), 120),
			// consent_state="cdn_log" 是来源标记而非同意决定：CDN 回填是服务端
			// 日志补数，没有浏览器侧同意动作。resolveStatIdentity 会把它当
			// 「未知同意」（清空）处理，避免污染 RequireConsent 门控下的业务事件。
			// 来源识别以 extra_json.src=cdn_log 为准。
			ConsentState: "cdn_log",
			EventAt:      entry.Time.Unix(),
			CreatedTime:  now.Unix(),
			DayKey:       dayKey,
			ExtraJson:    string(extra),
		}
		// 渠道归因（复用现网分类器，保持口径一致）。
		siteHost := ""
		if w.System != nil {
			siteHost = w.System.BaseUrl
		}
		attr := ResolveStatAttribution(entry.Url, entry.Referrer, request.StatCollectEvent{
			Referrer: entry.Referrer,
		}, siteHost)
		rec.Channel = ClassifyStatChannel(rec.Referrer, rec.ReferrerHost, attr.UtmSource, attr.UtmMedium, attr.Platform, attr.ClickId)
		rec.UtmSource = statTruncateRunes(attr.UtmSource, 120)
		rec.UtmMedium = statTruncateRunes(attr.UtmMedium, 120)
		rec.UtmCampaign = statTruncateRunes(attr.UtmCampaign, 120)
		rec.UtmContent = statTruncateRunes(attr.UtmContent, 120)
		rec.UtmTerm = statTruncateRunes(attr.UtmTerm, 120)
		rec.Device = statTruncateRunes(library.GetDevice(entry.UserAgent), 24)
		batch = append(batch, rec)
		if len(batch) >= 256 {
			flush()
		}
	}
	flush()
	if result.Failed > 0 {
		log.Printf("站点 %d CDN 日志导入完成：parsed=%d imported=%d duplicates=%d failed=%d skipped=%d",
			w.Id, result.Parsed, result.Imported, result.Duplicates, result.Failed, result.Skipped)
	}
	return result
}
