package provider

import (
	"encoding/binary"
	"encoding/csv"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"kandaoni.com/anqicms/config"
)

// 离线 GeoIP 地域解析（§5.2 / §10 P1）：按站点配置二选一后端，不新增第三方依赖。
//
//   - ip2region：读取 ip2region v2 xdb 单个文件（默认 data/ip2region.xdb），整文件加载；
//   - geolite2：读取 MaxMind GeoLite2-City CSV 解压目录（默认 data/geolite2）里的
//     GeoLite2-City-Blocks-IPv4.csv 与 GeoLite2-City-Locations-en.csv。
//
// 约束：
//   - 只处理 IPv4；IPv6、私网/环回/保留地址、空 IP 直接返回空；
//   - 文件缺失 / 版本不符 / 解析失败一律降级为空（只记一次日志，不让采集报错或 panic）；
//   - 解析结果按（站点 id / backend / path / 文件 modtime+大小）缓存，文件变更自动重载，
//     不会每条事件都读盘。

const (
	// statGeoMaxField 是 country/region/city 落库与输出的最大字符数（列宽 varchar(64)）。
	statGeoMaxField = 64

	statGeoDefaultIp2RegionPath = "data/ip2region.xdb"
	statGeoDefaultGeoLite2Dir   = "data/geolite2"
	statGeoLite2BlocksFile      = "GeoLite2-City-Blocks-IPv4.csv"
	statGeoLite2LocationsFile   = "GeoLite2-City-Locations-en.csv"
)

// statGeoSource 是某站点当前生效的 GeoIP 解析器实例（不可变，构建完成后只读）。
type statGeoSource struct {
	sig  string
	ip2  *statIp2RegionDB
	geo2 *statGeoLite2DB
}

func (s *statGeoSource) lookup(ip []byte) (country, region, city string) {
	if s == nil {
		return "", "", ""
	}
	if s.ip2 != nil {
		country, region, city = s.ip2.LookupV4(ip)
	} else if s.geo2 != nil {
		country, region, city = s.geo2.LookupV4(ip)
	}
	return statGeoSanitizeField(country), statGeoSanitizeField(region), statGeoSanitizeField(city)
}

// statGeoCacheKey 缓存键：站点 id / backend / 解析后的绝对路径。
type statGeoCacheKey struct {
	siteID  uint
	backend string
	path    string
}

var (
	statGeoCacheMu sync.RWMutex
	statGeoCache   = map[statGeoCacheKey]*statGeoSource{}
	// statGeoLoadMu 串行化实际加载（文件缺失/变更时只让一个协程读盘，避免并发重复加载）。
	statGeoLoadMu sync.Mutex

	statGeoWarnMu sync.Mutex
	statGeoWarned = map[string]struct{}{}
)

// statGeoWarnOnce 同一 (站点/后端/路径/原因) 只打印一次日志，避免每条事件刷屏。
func statGeoWarnOnce(key, format string, args ...interface{}) {
	statGeoWarnMu.Lock()
	if _, ok := statGeoWarned[key]; ok {
		statGeoWarnMu.Unlock()
		return
	}
	statGeoWarned[key] = struct{}{}
	statGeoWarnMu.Unlock()
	log.Printf(format, args...)
}

// statGeoSanitizeField 去首尾空白并截断到 ≤64 字符。
func statGeoSanitizeField(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	return statTruncateRunes(v, statGeoMaxField)
}

// statGeoResolvePath 把配置的 geo_ip_path 转成绝对路径：空值回落默认相对路径；
// 相对路径基于 config.ExecPath（进程运行目录），绝对路径原样使用。
func statGeoResolvePath(raw, defaultRel string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		p = defaultRel
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	base := strings.TrimSpace(config.ExecPath)
	if base == "" {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(base, p))
}

// statGeoFileSig 返回文件的 modtime+大小签名；文件缺失或为目录时返回空串。
func statGeoFileSig(path string) string {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return ""
	}
	return strconv.FormatInt(info.ModTime().UnixNano(), 10) + ":" + strconv.FormatInt(info.Size(), 10)
}

// statGeoSourceFor 返回站点当前生效的 GeoIP 解析器；backend 为空/非法或文件不可用时返回降级实例。
func (w *Website) statGeoSourceFor(backend, geoPath string) *statGeoSource {
	if w == nil {
		return nil
	}
	var defaultRel string
	switch backend {
	case config.StatisticGeoIPBackendIp2Region:
		defaultRel = statGeoDefaultIp2RegionPath
	case config.StatisticGeoIPBackendGeoLite2:
		defaultRel = statGeoDefaultGeoLite2Dir
	default:
		return nil
	}
	resolved := statGeoResolvePath(geoPath, defaultRel)
	key := statGeoCacheKey{siteID: w.Id, backend: backend, path: resolved}

	var sig string
	var complete bool
	switch backend {
	case config.StatisticGeoIPBackendIp2Region:
		s := statGeoFileSig(resolved)
		sig = s
		complete = s != ""
	case config.StatisticGeoIPBackendGeoLite2:
		blocks := statGeoFileSig(filepath.Join(resolved, statGeoLite2BlocksFile))
		locations := statGeoFileSig(filepath.Join(resolved, statGeoLite2LocationsFile))
		sig = blocks + "|" + locations
		complete = blocks != "" && locations != ""
	}

	statGeoCacheMu.RLock()
	cached := statGeoCache[key]
	statGeoCacheMu.RUnlock()
	if cached != nil && cached.sig == sig {
		return cached
	}

	statGeoLoadMu.Lock()
	defer statGeoLoadMu.Unlock()
	statGeoCacheMu.RLock()
	cached = statGeoCache[key]
	statGeoCacheMu.RUnlock()
	if cached != nil && cached.sig == sig {
		return cached
	}

	src := statGeoBuildSource(key, backend, resolved, sig, complete)

	statGeoCacheMu.Lock()
	// 同站点只保留当前配置的那一份解析器，避免旧路径/旧后端长期占内存。
	for k := range statGeoCache {
		if k.siteID == key.siteID && k != key {
			delete(statGeoCache, k)
		}
	}
	statGeoCache[key] = src
	statGeoCacheMu.Unlock()
	return src
}

func statGeoWarnKey(key statGeoCacheKey, reason string) string {
	return fmt.Sprintf("%d|%s|%s|%s", key.siteID, key.backend, key.path, reason)
}

// statGeoBuildSource 构建解析器；任何失败都返回降级实例（lookup 恒为空）并只记一次日志。
func statGeoBuildSource(key statGeoCacheKey, backend, resolved, sig string, complete bool) *statGeoSource {
	src := &statGeoSource{sig: sig}
	if !complete {
		reason := "数据文件不存在"
		if backend == config.StatisticGeoIPBackendGeoLite2 {
			reason = "目录缺少 " + statGeoLite2BlocksFile + " 或 " + statGeoLite2LocationsFile
		}
		statGeoWarnOnce(statGeoWarnKey(key, "missing"),
			"站点 %d GeoIP(%s) %s：%s，地域统计降级为空", key.siteID, backend, reason, resolved)
		return src
	}
	switch backend {
	case config.StatisticGeoIPBackendIp2Region:
		db, err := statIp2RegionLoad(resolved)
		if err != nil {
			statGeoWarnOnce(statGeoWarnKey(key, "load"),
				"站点 %d GeoIP(ip2region) 加载失败：%s（%v），地域统计降级为空", key.siteID, resolved, err)
			return src
		}
		src.ip2 = db
	case config.StatisticGeoIPBackendGeoLite2:
		db, err := statGeoLite2Load(resolved)
		if err != nil {
			statGeoWarnOnce(statGeoWarnKey(key, "load"),
				"站点 %d GeoIP(geolite2) 加载失败：%s（%v），地域统计降级为空", key.siteID, resolved, err)
			return src
		}
		src.geo2 = db
	}
	return src
}

// statIPNonPublicV4 判断 IPv4 是否属于私网/环回/链路本地/CGNAT/组播/保留等不可定位地址。
// 注意不能把文档地址段（192.0.2.0/24、198.51.100.0/24、203.0.113.0/24）算进来：
// 单测与示例里常用它们作为「公网可查」的替身 IP。
func statIPNonPublicV4(v4 net.IP) bool {
	if len(v4) != net.IPv4len {
		return true
	}
	a, b := v4[0], v4[1]
	switch {
	case a == 0: // 0.0.0.0/8
		return true
	case a == 10: // 10.0.0.0/8
		return true
	case a == 100 && b >= 64 && b <= 127: // 100.64.0.0/10 CGNAT
		return true
	case a == 127: // 127.0.0.0/8
		return true
	case a == 169 && b == 254: // 169.254.0.0/16
		return true
	case a == 172 && b >= 16 && b <= 31: // 172.16.0.0/12
		return true
	case a == 192 && b == 168: // 192.168.0.0/16
		return true
	case a >= 224: // 224.0.0.0/4 组播 + 240.0.0.0/4 保留 + 广播
		return true
	}
	return false
}

// lookupStatGeo 查询 IP 的离线地域；后端关闭、IP 非公网 IPv4、文件缺失时返回空串。
func (w *Website) lookupStatGeo(ip string) (country, region, city string) {
	if w == nil {
		return "", "", ""
	}
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return "", "", ""
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return "", "", ""
	}
	v4 := parsed.To4()
	if v4 == nil || statIPNonPublicV4(v4) {
		return "", "", ""
	}
	cfg := w.GetStatisticSetting()
	if cfg == nil || cfg.GeoIPBackend == "" {
		return "", "", ""
	}
	src := w.statGeoSourceFor(cfg.GeoIPBackend, cfg.GeoIPPath)
	if src == nil {
		return "", "", ""
	}
	return src.lookup(v4)
}

// ===== ip2region v2 xdb（IPv4） =====

const (
	statIp2HeaderLen  = 256 // header 固定 256 字节
	statIp2VectorRows = 256
	statIp2VectorCols = 256
	statIp2VectorSize = 8 // 每格 startPtr/endPtr 各 4 字节（小端 uint32）
	statIp2VectorLen  = statIp2VectorRows * statIp2VectorCols * statIp2VectorSize
	statIp2SegmentLen = 14 // startIp(4) + endIp(4) + dataLen(2, LE) + dataPtr(4, LE)

	statIp2StructIPv4Only = 2 // xdb v2 旧结构：仅 IPv4
	statIp2StructWithIP   = 3 // xdb v3 结构：header[16:18] 为 IP 版本
	statIp2IPv4Version    = 4
)

type statIp2RegionDB struct {
	data []byte
}

// statIp2RegionLoad 读取并校验 xdb 文件（整文件加载；仅接受 IPv4 版本）。
func statIp2RegionLoad(path string) (*statIp2RegionDB, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(data) < statIp2HeaderLen+statIp2VectorLen {
		return nil, fmt.Errorf("xdb 文件过短（%d 字节）", len(data))
	}
	version := binary.LittleEndian.Uint16(data[0:2])
	switch version {
	case statIp2StructIPv4Only:
	case statIp2StructWithIP:
		if ipVer := binary.LittleEndian.Uint16(data[16:18]); ipVer != statIp2IPv4Version {
			return nil, fmt.Errorf("xdb IP 版本为 %d，仅支持 IPv4", ipVer)
		}
	default:
		return nil, fmt.Errorf("不支持的 xdb 结构版本 %d", version)
	}
	return &statIp2RegionDB{data: data}, nil
}

// statParseIp2RegionRegion 把 region 字符串解析为 country/region/city。
// ip2region IPv4 格式为「国家|区域|省份|城市|ISP」，「0」段视为空。
func statParseIp2RegionRegion(region string) (country, regionName, city string) {
	region = strings.TrimSpace(region)
	if region == "" {
		return "", "", ""
	}
	parts := strings.Split(region, "|")
	pick := func(i int) string {
		if i < 0 || i >= len(parts) {
			return ""
		}
		v := strings.TrimSpace(parts[i])
		if v == "0" {
			return ""
		}
		return v
	}
	return pick(0), pick(2), pick(3)
}

// LookupV4 查询 IPv4（4 字节网络序）对应的 country/region/city；未命中返回空。
func (db *statIp2RegionDB) LookupV4(ip []byte) (country, region, city string) {
	raw := db.searchV4(ip)
	if raw == "" {
		return "", "", ""
	}
	return statParseIp2RegionRegion(raw)
}

func (db *statIp2RegionDB) segmentAt(offset uint32) ([]byte, bool) {
	end := uint64(offset) + statIp2SegmentLen
	if end > uint64(len(db.data)) {
		return nil, false
	}
	return db.data[offset:end], true
}

// segmentsOrdered 抽样检查段索引是否按 order 解释递升（用于识别大端/小端存储）。
func (db *statIp2RegionDB) segmentsOrdered(sPtr uint32, count uint64, order binary.ByteOrder) bool {
	if count == 0 {
		return false
	}
	segAt := func(i uint64) (uint32, uint32, bool) {
		off := uint64(sPtr) + i*statIp2SegmentLen
		if off > uint64(^uint32(0)) {
			return 0, 0, false
		}
		seg, ok := db.segmentAt(uint32(off))
		if !ok {
			return 0, 0, false
		}
		return order.Uint32(seg[0:4]), order.Uint32(seg[4:8]), true
	}
	firstStart, firstEnd, ok := segAt(0)
	if !ok || firstStart > firstEnd {
		return false
	}
	lastStart, lastEnd, ok := segAt(count - 1)
	if !ok || lastStart > lastEnd || firstStart > lastStart {
		return false
	}
	if count >= 2 {
		secondStart, _, ok := segAt(1)
		if !ok || firstEnd > secondStart {
			return false
		}
		prevStart, prevEnd, ok := segAt(count - 2)
		if !ok || prevStart > prevEnd || prevEnd > lastStart {
			return false
		}
	}
	return true
}

// searchV4 在段索引中二分查找目标 IPv4。标准 xdb v2 的段索引把 IPv4 起止值
// 以小端字节序存放（参考实现 xdb/searcher.go 的 IPv4.IPCompare），这里先按小端
// 查找；若段索引按大端数值递增（非标准生成器），再按大端兜底。
func (db *statIp2RegionDB) searchV4(ip []byte) string {
	if db == nil || len(ip) != 4 || len(db.data) < statIp2HeaderLen+statIp2VectorLen {
		return ""
	}
	// 向量索引：行=ip[0]、列=ip[1]，偏移 256 起每格 8 字节（startPtr/endPtr 小端 uint32）。
	idx := statIp2HeaderLen + (int(ip[0])*statIp2VectorCols+int(ip[1]))*statIp2VectorSize
	sPtr := binary.LittleEndian.Uint32(db.data[idx : idx+4])
	ePtr := binary.LittleEndian.Uint32(db.data[idx+4 : idx+8])
	if sPtr == 0 || ePtr == 0 || ePtr <= sPtr {
		return ""
	}
	count := uint64(ePtr-sPtr) / statIp2SegmentLen
	if count == 0 {
		return ""
	}
	target := binary.BigEndian.Uint32(ip)
	leOrdered := db.segmentsOrdered(sPtr, count, binary.LittleEndian)
	beOrdered := db.segmentsOrdered(sPtr, count, binary.BigEndian)
	switch {
	case leOrdered && !beOrdered:
		region, _ := db.searchV4Segments(target, sPtr, count, binary.LittleEndian)
		return region
	case beOrdered && !leOrdered:
		region, _ := db.searchV4Segments(target, sPtr, count, binary.BigEndian)
		return region
	default:
		if region, hit := db.searchV4Segments(target, sPtr, count, binary.LittleEndian); hit {
			return region
		}
		if beOrdered {
			region, _ := db.searchV4Segments(target, sPtr, count, binary.BigEndian)
			return region
		}
		return ""
	}
}

func (db *statIp2RegionDB) searchV4Segments(target uint32, sPtr uint32, count uint64, order binary.ByteOrder) (string, bool) {
	lo, hi := int64(0), int64(count)-1
	for lo <= hi {
		mid := (lo + hi) >> 1
		off := uint64(sPtr) + uint64(mid)*statIp2SegmentLen
		if off > uint64(^uint32(0)) {
			return "", false
		}
		seg, ok := db.segmentAt(uint32(off))
		if !ok {
			return "", false
		}
		startIP := order.Uint32(seg[0:4])
		endIP := order.Uint32(seg[4:8])
		switch {
		case target < startIP:
			hi = mid - 1
		case target > endIP:
			lo = mid + 1
		default:
			dataLen := int(binary.LittleEndian.Uint16(seg[8:10]))
			dataPtr := binary.LittleEndian.Uint32(seg[10:14])
			if dataLen == 0 {
				return "", true
			}
			if uint64(dataPtr)+uint64(dataLen) > uint64(len(db.data)) {
				return "", false
			}
			return string(db.data[dataPtr : dataPtr+uint32(dataLen)]), true
		}
	}
	return "", false
}

// ===== GeoLite2 City CSV（IPv4） =====

type statGeoRecord struct {
	country string
	region  string
	city    string
}

type statGeoBlock struct {
	start uint32
	end   uint32
	geoID uint32
}

type statGeoLite2DB struct {
	blocks    []statGeoBlock
	locations map[uint32]statGeoRecord
}

func statReadCSVHeader(r *csv.Reader) (map[string]int, error) {
	header, err := r.Read()
	if err != nil {
		return nil, err
	}
	cols := make(map[string]int, len(header))
	for i, name := range header {
		name = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))
		if name != "" {
			if _, exists := cols[name]; !exists {
				cols[name] = i
			}
		}
	}
	return cols, nil
}

func statCSVCol(cols map[string]int, name string) int {
	if i, ok := cols[name]; ok {
		return i
	}
	return -1
}

func statCSVField(record []string, idx int) string {
	if idx < 0 || idx >= len(record) {
		return ""
	}
	return strings.TrimSpace(record[idx])
}

func statCSVGeoID(raw string) (uint32, bool) {
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || v == 0 {
		return 0, false
	}
	return uint32(v), true
}

func statGeoLite2Load(dir string) (*statGeoLite2DB, error) {
	locations, err := statGeoLite2LoadLocations(filepath.Join(dir, statGeoLite2LocationsFile))
	if err != nil {
		return nil, err
	}
	blocks, err := statGeoLite2LoadBlocks(filepath.Join(dir, statGeoLite2BlocksFile), locations)
	if err != nil {
		return nil, err
	}
	return &statGeoLite2DB{blocks: blocks, locations: locations}, nil
}

func statGeoLite2LoadLocations(path string) (map[uint32]statGeoRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	cols, err := statReadCSVHeader(r)
	if err != nil {
		return nil, fmt.Errorf("locations 表头解析失败: %w", err)
	}
	idCol := statCSVCol(cols, "geoname_id")
	if idCol < 0 {
		return nil, fmt.Errorf("locations 缺少 geoname_id 列")
	}
	countryCol := statCSVCol(cols, "country_name")
	regionCol := statCSVCol(cols, "subdivision_1_name")
	cityCol := statCSVCol(cols, "city_name")

	locations := make(map[uint32]statGeoRecord, 1024)
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("locations 行解析失败: %w", err)
		}
		id, ok := statCSVGeoID(statCSVField(rec, idCol))
		if !ok {
			continue
		}
		locations[id] = statGeoRecord{
			country: statGeoSanitizeField(statCSVField(rec, countryCol)),
			region:  statGeoSanitizeField(statCSVField(rec, regionCol)),
			city:    statGeoSanitizeField(statCSVField(rec, cityCol)),
		}
	}
	return locations, nil
}

func statGeoLite2LoadBlocks(path string, locations map[uint32]statGeoRecord) ([]statGeoBlock, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	cols, err := statReadCSVHeader(r)
	if err != nil {
		return nil, fmt.Errorf("blocks 表头解析失败: %w", err)
	}
	netCol := statCSVCol(cols, "network")
	if netCol < 0 {
		return nil, fmt.Errorf("blocks 缺少 network 列")
	}
	geoCol := statCSVCol(cols, "geoname_id")
	regCol := statCSVCol(cols, "registered_country_geoname_id")
	if geoCol < 0 && regCol < 0 {
		return nil, fmt.Errorf("blocks 缺少 geoname_id 列")
	}

	blocks := make([]statGeoBlock, 0, 4096)
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("blocks 行解析失败: %w", err)
		}
		network := statCSVField(rec, netCol)
		if network == "" {
			continue
		}
		_, ipnet, err := net.ParseCIDR(network)
		if err != nil || ipnet == nil {
			continue
		}
		// 只接受真正的 IPv4 块（4 字节地址 + 4 字节掩码）。
		ip4 := ipnet.IP.To4()
		if len(ip4) != net.IPv4len || len(ipnet.Mask) != net.IPv4len {
			continue
		}
		geoID, ok := statCSVGeoID(statCSVField(rec, geoCol))
		if _, exists := locations[geoID]; !ok || !exists {
			// geoname_id 为空或位置表查不到时回退 registered_country_geoname_id。
			regID, hasReg := statCSVGeoID(statCSVField(rec, regCol))
			if _, exists := locations[regID]; hasReg && exists {
				geoID = regID
				ok = true
			} else {
				ok = false
			}
		}
		if !ok {
			continue
		}
		start := binary.BigEndian.Uint32(ip4)
		mask := binary.BigEndian.Uint32(ipnet.Mask)
		blocks = append(blocks, statGeoBlock{start: start, end: start | ^mask, geoID: geoID})
	}
	sort.Slice(blocks, func(i, j int) bool {
		if blocks[i].start != blocks[j].start {
			return blocks[i].start < blocks[j].start
		}
		return blocks[i].end < blocks[j].end
	})
	return blocks, nil
}

// LookupV4 按起始 IP 排序的区间表二分查找目标 IPv4 的 country/region/city。
func (db *statGeoLite2DB) LookupV4(ip []byte) (country, region, city string) {
	if db == nil || len(ip) != 4 || len(db.blocks) == 0 {
		return "", "", ""
	}
	target := binary.BigEndian.Uint32(ip)
	// 找到最后一个 start <= target 的区间。
	idx := sort.Search(len(db.blocks), func(i int) bool {
		return db.blocks[i].start > target
	}) - 1
	if idx < 0 {
		return "", "", ""
	}
	blk := db.blocks[idx]
	if target > blk.end {
		return "", "", ""
	}
	loc, ok := db.locations[blk.geoID]
	if !ok {
		return "", "", ""
	}
	return loc.country, loc.region, loc.city
}
