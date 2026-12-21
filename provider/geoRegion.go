package provider

import (
	"errors"
	"log"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// geoRegionIndex 是区域库的内存索引（站点级）。
//
// 为什么要索引：GetRegionPath（取父链）在生成 TDK、拼 llms.txt 时会被高频调用，
// 每次递归查库在 3000+ 条的表上会把分站页面的渲染拖垮。
// 索引挂站点缓存（w.Cache），不是进程级单例 —— 多站点各改各的，互不串。
type geoRegionIndex struct {
	byId     map[uint]*model.GeoRegion
	byParent map[uint][]uint
	// pinyinSuffixCount 统计「拼音路径后缀」出现的次数。
	//
	// 用途：分站子域名用区域拼音，但全国有 297 处同拼音（朝阳区在北京、长春、
	// 辽宁都有）。因此 token 必须取「唯一的最短后缀」：
	// 思明区 → siming（全国唯一）；朝阳区 → beijing-zhaoyang（zhaoyang 不唯一）。
	// 不做这一步，两个城市的朝阳区会抢同一个子域名。
	pinyinSuffixCount map[string]int
	// suffixMembers 记录「后缀仍然不唯一」的那些候选里都有哪些区域。
	//
	// 少数区域整条拼音路径都一样（云安区/郁南县、临夏市/临夏县、和田市/和田县、
	// 伊宁市/伊宁县），再往上加前缀也区分不开，只能靠行政区划代码消歧。
	// 只存 count>1 的候选，其余不入索引 —— 避免给 3000+ 条区域各存一份切片。
	suffixMembers map[string][]uint
}

// regionNameSuffixes 是行政后缀，用于算 URL 用短拼音。
// 「思明区」→ 思明 → siming；「厦门市」→ 厦门 → xiamen。
var regionNameSuffixes = []string{"特别行政区", "自治区", "省", "市", "区", "县", "旗", "盟", "州"}

// regionPinyin 计算区域的短拼音与首字母。
func regionPinyin(name string) (string, string) {
	base := strings.TrimSpace(name)
	for _, suffix := range regionNameSuffixes {
		if strings.HasSuffix(base, suffix) && len([]rune(base)) > len([]rune(suffix)) {
			base = strings.TrimSuffix(base, suffix)
			break
		}
	}
	full := strings.ReplaceAll(library.GetPinyin(base, false), "-", "")
	abbr := library.GetPinyin(base, true)
	return full, abbr
}

// ensureGeoRegionTables 幂等补建区域库与业务线两张表。
//
// AutoMigrateDB 只在版本变化时跑，跑过当前版本的站点不会再迁移，
// 所以新表必须在站点初始化时无条件补一次（与 ensureGeoAuditTable 同理）。
func (w *Website) ensureGeoRegionTables() error {
	if w.DB == nil {
		return nil
	}
	for _, m := range []interface{}{&model.GeoRegion{}, &model.GeoBusiness{}} {
		if w.DB.Migrator().HasTable(m) {
			continue
		}
		if err := w.DB.Set("gorm:table_options", dialect.Of(w.DB).TableOptions()).AutoMigrate(m); err != nil {
			log.Println("创建区域库表失败：", err)
			return err
		}
	}
	// 已有站点不会随版本升级重新 AutoMigrate，坐标列必须无条件幂等补齐。
	return w.ensureGeoRegionColumns()
}

// ensureGeoRegionColumns 幂等补齐区域库的坐标/时区列（老库缺列会让保存与查询报 1054）。
//
// 与 ensurePlaceColumns 同一套做法：只执行上方写死的完整 DDL 字面量，不做字符串拼接。
func (w *Website) ensureGeoRegionColumns() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.GeoRegion{}) {
		return nil
	}
	if dialect.Of(w.DB).Kind() == dialect.Postgres {
		return w.ensureGeoRegionColumnsPostgres()
	}
	columns := []struct {
		name string
		ddl  string
	}{
		{"latitude", dialect.Q(w.DB, "ALTER TABLE `geo_regions` ADD COLUMN `latitude` decimal(10,6) not null default 0")},
		{"longitude", dialect.Q(w.DB, "ALTER TABLE `geo_regions` ADD COLUMN `longitude` decimal(10,6) not null default 0")},
		{"timezone", dialect.Q(w.DB, "ALTER TABLE `geo_regions` ADD COLUMN `timezone` varchar(100) not null default ''")},
	}
	for _, col := range columns {
		if w.DB.Migrator().HasColumn(&model.GeoRegion{}, col.name) {
			continue
		}
		if err := w.DB.Exec(col.ddl).Error; err != nil {
			log.Printf("补建 geo_regions.%s 列失败：%v", col.name, err)
			return err
		}
		log.Printf("geo_regions.%s 列已补齐", col.name)
	}
	return nil
}

// ensureGeoRegionColumnsPostgres 是 ensureGeoRegionColumns 的 PostgreSQL 分支，
// 列定义仍以 MySQL 写法给出，由 dialect.AddColumnIfMissingMySQL 负责类型翻译。
func (w *Website) ensureGeoRegionColumnsPostgres() error {
	d := dialect.Of(w.DB)
	for _, col := range []struct {
		name string
		def  string
	}{
		{"latitude", "decimal(10,6) not null default 0"},
		{"longitude", "decimal(10,6) not null default 0"},
		{"timezone", "varchar(100) not null default ''"},
	} {
		exists, err := d.ColumnExists(w.DB, "geo_regions", col.name)
		if err != nil {
			log.Printf("补建 geo_regions.%s 列失败：%v", col.name, err)
			return err
		}
		if exists {
			continue
		}
		if err := dialect.AddColumnIfMissingMySQL(w.DB, "geo_regions", col.name, col.def); err != nil {
			log.Printf("补建 geo_regions.%s 列失败：%v", col.name, err)
			return err
		}
		log.Printf("geo_regions.%s 列已补齐", col.name)
	}
	return nil
}

// ImportRegionSeeds 导入内置区域种子。
//
// 幂等：只补缺失的 id，绝不覆盖已存在的行 —— 用户在后台改过的区域名、
// 停用过的区域，都必须原样保留。重复调用只会多一次存在性查询。
func (w *Website) ImportRegionSeeds() (int, error) {
	if w.DB == nil {
		return 0, errors.New("db not ready")
	}
	seed, err := config.RegionSeeds()
	if err != nil {
		return 0, err
	}

	var existingIds []uint
	if err := w.DB.Model(&model.GeoRegion{}).Pluck("id", &existingIds).Error; err != nil {
		return 0, err
	}
	exists := make(map[uint]bool, len(existingIds))
	for _, id := range existingIds {
		exists[id] = true
	}

	rows := make([]model.GeoRegion, 0, len(seed.Regions))
	for _, item := range seed.Regions {
		id := uint(item.Id)
		if exists[id] {
			continue
		}
		full, abbr := regionPinyin(item.Name)
		// 种子自带拼音（用多音字正确的字典离线生成），优先用它；
		// 种子没带时才用内置拼音库兜底（多音字默认读音可能不对）。
		if item.Pinyin != "" {
			full = item.Pinyin
		}
		if item.PinyinAbbr != "" {
			abbr = item.PinyinAbbr
		}
		rows = append(rows, model.GeoRegion{
			Id:          id,
			ParentId:    uint(item.ParentId),
			Name:        item.Name,
			Code:        item.Code,
			Pinyin:      full,
			PinyinAbbr:  abbr,
			Level:       uint(item.Level),
			IsCity:      uint(item.IsCity),
			MergerName:  item.MergerName,
			CountryCode: seed.CountryCode,
			Latitude:    item.Latitude,
			Longitude:   item.Longitude,
			Timezone:    item.Timezone,
			Sort:        uint(item.Sort),
			Status:      1,
		})
	}
	if len(rows) == 0 {
		return 0, nil
	}
	// OnConflict DoNothing：并发启动（多实例）时以先到者为准，不报冲突。
	if err := w.DB.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&rows, 500).Error; err != nil {
		return 0, err
	}
	log.Printf("区域种子导入：新增 %d 条（来源：%s）", len(rows), seed.Source)
	w.DeleteCacheRegions()
	return len(rows), nil
}

// BackfillRegionSeedCoordinates 给老站已导入的区域行补市级坐标。
//
// 只补「经纬度都为 0」的行，绝不覆盖用户已经手工填过的坐标；
// 种子坐标缺失（区县）或该行不在种子里（自定义区域）时不动。
// 幂等：每次启动最多一条探测查询，没有待补行时不发任何 UPDATE。
func (w *Website) BackfillRegionSeedCoordinates() (int, error) {
	if w.DB == nil {
		return 0, errors.New("db not ready")
	}
	seed, err := config.RegionSeeds()
	if err != nil {
		return 0, err
	}
	byId := make(map[uint]config.RegionSeedItem, len(seed.Regions))
	for _, item := range seed.Regions {
		if item.Latitude == 0 && item.Longitude == 0 {
			continue
		}
		byId[uint(item.Id)] = item
	}
	if len(byId) == 0 {
		return 0, nil
	}
	var ids []uint
	if err := w.DB.Model(&model.GeoRegion{}).
		Where(dialect.Of(w.DB).QuoteIdent("latitude")+" = 0 AND "+dialect.Of(w.DB).QuoteIdent("longitude")+" = 0").
		Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	updated := 0
	for _, id := range ids {
		item, ok := byId[id]
		if !ok {
			continue
		}
		res := w.DB.Model(&model.GeoRegion{}).
			Where(dialect.Of(w.DB).QuoteIdent("id")+" = ? AND "+dialect.Of(w.DB).QuoteIdent("latitude")+" = 0 AND "+dialect.Of(w.DB).QuoteIdent("longitude")+" = 0", id).
			Updates(map[string]interface{}{
				"latitude":  item.Latitude,
				"longitude": item.Longitude,
			})
		if res.Error != nil {
			return updated, res.Error
		}
		if res.RowsAffected > 0 {
			updated++
		}
	}
	if updated > 0 {
		w.DeleteCacheRegions()
		log.Printf("区域坐标回填：按种子补齐 %d 条（仅补空坐标，不覆盖已有值）", updated)
	}
	return updated, nil
}

// geoRegionCacheKey 是区域行列表的缓存键。
//
// 缓存内容必须是可 JSON 往返的结构（[]*model.GeoRegion，字段全部导出）：
// geoRegionIndex 里的 map 与小写字段在 FileCache（JSON 序列化）下会整体丢失，
// 曾经导致 file 缓存站点每次调用都回源全表扫描。
const geoRegionCacheKey = "geo_regions_rows"

// DeleteCacheRegions 清掉区域索引缓存（写操作后必须调用）。
func (w *Website) DeleteCacheRegions() {
	if w == nil || w.Cache == nil {
		return
	}
	w.Cache.Delete(geoRegionCacheKey)
}

// regionIndex 返回区域索引，缺失或过期时重建。
func (w *Website) regionIndex() *geoRegionIndex {
	if w.DB == nil {
		return nil
	}
	if w.Cache != nil {
		var cached []*model.GeoRegion
		if err := w.Cache.Get(geoRegionCacheKey, &cached); err == nil && len(cached) > 0 {
			return buildGeoRegionIndex(cached)
		}
	}
	var regions []*model.GeoRegion
	if err := w.DB.Model(&model.GeoRegion{}).Order(dialect.Of(w.DB).QuoteIdent("id") + " asc").Find(&regions).Error; err != nil {
		log.Println("加载区域库失败：", err)
		return nil
	}
	index := buildGeoRegionIndex(regions)
	// 300 秒过期：后台改了区域名，最多 5 分钟后自愈；
	// 写端点会主动 DeleteCacheRegions，正常情况下立即生效。
	if w.Cache != nil {
		_ = w.Cache.Set(geoRegionCacheKey, regions, 300)
	}
	return index
}

// buildGeoRegionIndex 构建区域内存索引（纯函数，便于单测直接喂种子数据）。
//
// 除了父子关系表，还统计「拼音路径后缀」的出现次数 ——
// 分站子域名要用全局唯一的区域拼音 token，统计口径必须与 UniqueRegionToken 一致。
func buildGeoRegionIndex(regions []*model.GeoRegion) *geoRegionIndex {
	index := &geoRegionIndex{
		byId:              make(map[uint]*model.GeoRegion, len(regions)),
		byParent:          make(map[uint][]uint),
		pinyinSuffixCount: make(map[string]int),
		suffixMembers:     make(map[string][]uint),
	}
	for _, r := range regions {
		index.byId[r.Id] = r
		index.byParent[r.ParentId] = append(index.byParent[r.ParentId], r.Id)
	}
	// 统计拼音路径后缀的出现次数（用于挑唯一的最短后缀）
	for _, r := range regions {
		segs := index.pinyinPath(r)
		for i := 0; i < len(segs); i++ {
			index.pinyinSuffixCount[strings.Join(segs[i:], "-")]++
		}
	}
	// 只为「仍然不唯一」的候选记录成员（用于代码消歧）
	for _, r := range regions {
		segs := index.pinyinPath(r)
		for i := 0; i < len(segs); i++ {
			cand := strings.Join(segs[i:], "-")
			if index.pinyinSuffixCount[cand] > 1 {
				index.suffixMembers[cand] = append(index.suffixMembers[cand], r.Id)
			}
		}
	}
	return index
}

// GetRegionById 按 id 取区域（含已停用的行，调用方自行判断 Status）。
func (w *Website) GetRegionById(id uint) *model.GeoRegion {
	if id == 0 {
		return nil
	}
	index := w.regionIndex()
	if index == nil {
		return nil
	}
	return index.byId[id]
}

// GetRegionChildren 取直接下级（只返回启用的，按 sort、id 排序）。
func (w *Website) GetRegionChildren(parentId uint) []*model.GeoRegion {
	return w.ListRegionChildren(parentId, 1)
}

// ListRegionChildren 取直接下级，status=0 时不过滤（含停用行）。
//
// 管理端区域库需要展示并重新启用已停用的行，因此单独给一个可指定状态的入口；
// 前台/建站流程仍走 GetRegionChildren（只认启用项）。
func (w *Website) ListRegionChildren(parentId uint, status uint) []*model.GeoRegion {
	index := w.regionIndex()
	if index == nil {
		return nil
	}
	ids := index.byParent[parentId]
	regions := make([]*model.GeoRegion, 0, len(ids))
	for _, id := range ids {
		r := index.byId[id]
		if r == nil {
			continue
		}
		if status > 0 && r.Status != status {
			continue
		}
		regions = append(regions, r)
	}
	sort.SliceStable(regions, func(i, j int) bool {
		if regions[i].Sort != regions[j].Sort {
			return regions[i].Sort < regions[j].Sort
		}
		return regions[i].Id < regions[j].Id
	})
	return regions
}

// GetRegionPath 返回从根到自身的父链（省 → 市 → 区县）。
//
// 只走内存索引，不递归查库；父链成环时截断并记 ERROR（脏数据不至于死循环）。
func (w *Website) GetRegionPath(id uint) []*model.GeoRegion {
	index := w.regionIndex()
	if index == nil {
		return nil
	}
	var path []*model.GeoRegion
	visited := make(map[uint]bool)
	current := id
	for depth := 0; depth < 8 && current != 0; depth++ {
		if visited[current] {
			log.Printf("区域库父链成环，已截断（起始 id=%d）", id)
			break
		}
		visited[current] = true
		r := index.byId[current]
		if r == nil {
			break
		}
		path = append(path, r)
		current = r.ParentId
	}
	// 反转成「根 → 自身」
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path
}

// RegionCoordinates 返回分站可继承的经纬度与时区。
//
// 叶子优先、沿父链向上取最近的非空值：区县不单独存坐标时自动落到所属城市，
// 直辖市节点（is_city=1）的坐标也按同一规则被下属区县继承。
// 经纬度必须成对非零才算有效（0,0 视为未设置）；找不到时返回零值。
func (w *Website) RegionCoordinates(regionId uint) (latitude float64, longitude float64, timezone string) {
	path := w.GetRegionPath(regionId)
	for i := len(path) - 1; i >= 0; i-- {
		r := path[i]
		if latitude == 0 && longitude == 0 && r.Latitude != 0 && r.Longitude != 0 {
			latitude, longitude = r.Latitude, r.Longitude
		}
		if timezone == "" && r.Timezone != "" {
			timezone = r.Timezone
		}
		if latitude != 0 && longitude != 0 && timezone != "" {
			break
		}
	}
	return latitude, longitude, timezone
}

// HasEnabledChildren 判断区域下是否还有启用的下级。
func (w *Website) HasEnabledChildren(id uint) bool {
	return len(w.GetRegionChildren(id)) > 0
}

// pinyinPath 返回区域从根到自身的拼音片段（索引内部用）。
func (index *geoRegionIndex) pinyinPath(region *model.GeoRegion) []string {
	var segs []string
	current := region
	for depth := 0; depth < 8 && current != nil; depth++ {
		if current.Pinyin != "" {
			segs = append([]string{current.Pinyin}, segs...)
		}
		if current.ParentId == 0 {
			break
		}
		current = index.byId[current.ParentId]
	}
	return segs
}

// UniqueRegionToken 返回该区域在全局唯一的最短拼音后缀。
func (w *Website) UniqueRegionToken(region *model.GeoRegion) string {
	if region == nil {
		return ""
	}
	index := w.regionIndex()
	if index == nil {
		return region.Pinyin
	}
	return uniqueRegionToken(index, region)
}

// uniqueRegionToken 是 UniqueRegionToken 的纯函数实现（给定索引即可算）。
//
// 背景：全国有 297 处同拼音区域（朝阳区在北京、长春、辽宁…），
// 直接用短拼音生成子域名会撞车。规则：从短到长取第一个「全局唯一」的后缀：
//
//	思明区 → siming（全国唯一）
//	朝阳区 → beijing-zhaoyang（zhaoyang 有 5 处，再带上父级就唯一了）
//
// 极少数区域整条拼音路径都一样（云安区/郁南县、临夏市/临夏县、
// 和田市/和田县、伊宁市/伊宁县），再往上加前缀也区分不开，
// 这时用行政区划代码的区分性后缀收尾：yunfu-yunan-03 / yunfu-yunan-22。
func uniqueRegionToken(index *geoRegionIndex, region *model.GeoRegion) string {
	if region == nil {
		return ""
	}
	segs := index.pinyinPath(region)
	if len(segs) == 0 {
		if region.Pinyin != "" {
			return region.Pinyin
		}
		return ""
	}
	for i := len(segs) - 1; i >= 0; i-- {
		cand := strings.Join(segs[i:], "-")
		if index.pinyinSuffixCount[cand] <= 1 {
			return cand
		}
	}
	// 整条路径都不唯一：靠行政区划代码消歧
	full := strings.Join(segs, "-")
	members := index.suffixMembers[full]
	if len(members) <= 1 {
		return full
	}
	return full + "-" + regionCodeDiscriminator(index, region, members)
}

// regionCodeDiscriminator 用行政区划代码的尾部片段把同拼音区域区分开。
//
// 取「能区分开这一组的最短代码后缀」，且至少 2 位（1 位太容易撞）；
// 极端情况（省级 140000 与 610000）会退到完整 6 位代码。
func regionCodeDiscriminator(index *geoRegionIndex, region *model.GeoRegion, members []uint) string {
	codes := make([]string, 0, len(members))
	for _, id := range members {
		if r := index.byId[id]; r != nil {
			codes = append(codes, r.Code)
		}
	}
	if len(codes) == 0 {
		return ""
	}
	k := 1
	for ; k <= 6; k++ {
		seen := make(map[string]bool, len(codes))
		dup := false
		for _, code := range codes {
			if len(code) < k {
				dup = true
				break
			}
			tail := code[len(code)-k:]
			if seen[tail] {
				dup = true
				break
			}
			seen[tail] = true
		}
		if !dup {
			break
		}
	}
	if k < 2 {
		k = 2
	}
	if len(region.Code) < k {
		return region.Code
	}
	return region.Code[len(region.Code)-k:]
}

// SaveGeoRegion 保存区域（新建或更新），返回保存后的行。
//
// 种子行只允许改名称/拼音/排序/状态/坐标/时区：行政区划代码与父子关系是系统骨架，
// 允许后台改会直接破坏父链；坐标与时区是运营可校准数据，允许修改。
func (w *Website) SaveGeoRegion(req *request.GeoRegionRequest) (*model.GeoRegion, error) {
	if req == nil {
		return nil, errors.New("empty request")
	}
	region := &model.GeoRegion{}
	if req.Id > 0 {
		found := w.GetRegionById(req.Id)
		if found == nil {
			return nil, errors.New("区域不存在")
		}
		// 值拷贝后再改：索引里的对象可能被缓存持有，校验失败时不能留下半改状态。
		snapshot := *found
		region = &snapshot
	} else {
		// 自定义区域 id 从 1000000 起，按现有最大值递增，避免多次新建撞主键
		var maxId struct {
			MaxId uint
		}
		if err := w.DB.Model(&model.GeoRegion{}).
			Where(dialect.Of(w.DB).QuoteIdent("id")+" >= ?", 1000000).
			Select("COALESCE(MAX(" + dialect.Of(w.DB).QuoteIdent("id") + "), 999999) AS max_id").
			Scan(&maxId).Error; err != nil {
			return nil, err
		}
		region.Id = maxId.MaxId + 1
		if region.Id < 1000000 {
			region.Id = 1000000
		}
	}

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, errors.New("区域名称不能为空")
		}
		region.Name = name
	}
	if req.Pinyin != nil {
		region.Pinyin = strings.ToLower(strings.TrimSpace(*req.Pinyin))
	}
	if req.PinyinAbbr != nil {
		region.PinyinAbbr = strings.ToLower(strings.TrimSpace(*req.PinyinAbbr))
	}
	if req.Sort != nil {
		region.Sort = *req.Sort
	}
	if req.Status != nil {
		region.Status = *req.Status
	}
	if req.Latitude != nil {
		lat := *req.Latitude
		if math.IsNaN(lat) || math.IsInf(lat, 0) || lat < -90 || lat > 90 {
			return nil, errors.New("纬度必须在 -90 到 90 之间")
		}
		region.Latitude = lat
	}
	if req.Longitude != nil {
		lng := *req.Longitude
		if math.IsNaN(lng) || math.IsInf(lng, 0) || lng < -180 || lng > 180 {
			return nil, errors.New("经度必须在 -180 到 180 之间")
		}
		region.Longitude = lng
	}
	if req.Timezone != nil {
		tz := strings.TrimSpace(*req.Timezone)
		if len(tz) > 100 {
			return nil, errors.New("时区名称不能超过 100 个字符")
		}
		if tz != "" {
			if _, err := time.LoadLocation(tz); err != nil {
				return nil, errors.New("时区格式不正确，请使用 IANA 时区名（如 Asia/Shanghai）")
			}
		}
		region.Timezone = tz
	}
	if region.Pinyin == "" {
		full, abbr := regionPinyin(region.Name)
		region.Pinyin = full
		if region.PinyinAbbr == "" {
			region.PinyinAbbr = abbr
		}
	}

	if req.Id > 0 {
		if err := w.DB.Model(&model.GeoRegion{}).Where(dialect.Of(w.DB).QuoteIdent("id")+" = ?", region.Id).
			Updates(map[string]interface{}{
				"name":        region.Name,
				"pinyin":      region.Pinyin,
				"pinyin_abbr": region.PinyinAbbr,
				"sort":        region.Sort,
				"status":      region.Status,
				"latitude":    region.Latitude,
				"longitude":   region.Longitude,
				"timezone":    region.Timezone,
			}).Error; err != nil {
			return nil, err
		}
	} else {
		// 自定义区域：id 自增段 + 层级由父级推导
		region.ParentId = req.ParentId
		region.Level = w.regionLevelOf(region.ParentId)
		region.CountryCode = "CN"
		region.Status = 1
		if req.Status != nil {
			region.Status = *req.Status
		}
		if err := w.DB.Create(region).Error; err != nil {
			return nil, err
		}
	}
	w.DeleteCacheRegions()
	return region, nil
}

// regionLevelOf 按父级推导层级（父是市 → 本级是区县；父是省 → 本级是市）。
func (w *Website) regionLevelOf(parentId uint) uint {
	if parentId == 0 {
		return 1
	}
	parent := w.GetRegionById(parentId)
	if parent == nil {
		return 1
	}
	if parent.Level >= 3 {
		return 3
	}
	return parent.Level + 1
}

// SearchRegions 按名称模糊搜索区域（可按层级与状态过滤）。
//
// 走内存索引，不查库：区域库有 3000+ 条，搜索框每敲一个字母都查库会很卡。
func (w *Website) SearchRegions(keyword string, level uint, status uint) []*model.GeoRegion {
	index := w.regionIndex()
	if index == nil {
		return nil
	}
	keyword = strings.TrimSpace(keyword)
	ids := make([]uint, 0, len(index.byId))
	for id := range index.byId {
		ids = append(ids, id)
	}
	// map 迭代顺序不确定 → 先排序再筛，保证返回顺序稳定。
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	result := make([]*model.GeoRegion, 0, 16)
	for _, id := range ids {
		r := index.byId[id]
		if r == nil {
			continue
		}
		if keyword != "" && !strings.Contains(r.Name, keyword) {
			continue
		}
		if level > 0 && r.Level != level {
			continue
		}
		if status > 0 && r.Status != status {
			continue
		}
		result = append(result, r)
	}
	return result
}

// DeleteGeoRegion 删除区域，返回被占用的分站数量。
//
// 有启用子级时拒绝删除：删掉父区域会让子区域的父链断掉，
// 而父链是分站 TDK（{province}/{city}）与 llms.txt 实体块的取数依据。
func (w *Website) DeleteGeoRegion(id uint) (int64, error) {
	if id == 0 || w.DB == nil {
		return 0, errors.New("区域不存在")
	}
	if w.GetRegionById(id) == nil {
		return 0, errors.New("区域不存在")
	}
	if children := w.CountRegionChildren(id); children > 0 {
		return 0, errors.New("该区域下还有 " + strconv.FormatInt(children, 10) + " 个启用子级，请先删除子级")
	}
	var used int64
	w.DB.Model(&model.Place{}).Where(dialect.Of(w.DB).QuoteIdent("region_id")+" = ?", id).Count(&used)
	if used > 0 {
		return used, errors.New("该区域下还有分站，请先删除分站")
	}
	if err := w.DB.Where(dialect.Of(w.DB).QuoteIdent("id")+" = ?", id).Delete(&model.GeoRegion{}).Error; err != nil {
		return 0, err
	}
	w.DeleteCacheRegions()
	return 0, nil
}

// CountRegionChildren 统计区域的启用子级数量（删除前的影响面）。
func (w *Website) CountRegionChildren(id uint) int64 {
	if w.DB == nil {
		return 0
	}
	var count int64
	w.DB.Model(&model.GeoRegion{}).Where(dialect.Of(w.DB).QuoteIdent("parent_id")+" = ? AND "+dialect.Of(w.DB).QuoteIdent("status")+" = 1", id).Count(&count)
	return count
}

// ensurePlaceColumns 幂等补建 places 的站群字段。
//
// AutoMigrateDB 只在版本变化时跑（见 provider/dao.go），跑过当前版本的站点
// 不会再迁移；而 places 是热点表，缺列会让每一次分站保存直接报 1054。
// 因此这里无条件补一次（已存在则跳过）。
func (w *Website) ensurePlaceColumns() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.Place{}) {
		return nil
	}
	if dialect.Of(w.DB).Kind() == dialect.Postgres {
		return w.ensurePlaceColumnsPostgres()
	}
	columns := []struct {
		name string
		ddl  string
	}{
		{"biz_id", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `biz_id` int(10) unsigned not null default 0")},
		{"region_id", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `region_id` int(10) unsigned not null default 0")},
		{"level", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `level` tinyint(1) unsigned not null default 0")},
		{"theme", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `theme` varchar(100) not null default ''")},
		{"siblings_json", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `siblings_json` text default null")},
		{"content_version", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `content_version` bigint(20) not null default 0")},
		{"published_at", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `published_at` bigint(20) not null default 0")},
		{"expire_at", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `expire_at` bigint(20) not null default 0")},
		{"frozen_at", dialect.Q(w.DB, "ALTER TABLE `places` ADD COLUMN `frozen_at` bigint(20) not null default 0")},
	}
	for _, col := range columns {
		if w.DB.Migrator().HasColumn(&model.Place{}, col.name) {
			continue
		}
		// 只执行上方写死的完整 DDL 字面量，不做字符串拼接。
		if err := w.DB.Exec(col.ddl).Error; err != nil {
			log.Printf("添加 places.%s 列失败：%v", col.name, err)
			return err
		}
		log.Printf("places.%s 列已补齐", col.name)
	}
	// 索引单独补（HasIndex 在部分驱动上不可靠，用 information_schema 判断）
	for _, idx := range []struct {
		name string
		ddl  string
	}{
		{"idx_place_biz_id", dialect.Q(w.DB, "ALTER TABLE `places` ADD INDEX `idx_place_biz_id` (`biz_id`)")},
		{"idx_place_region_id", dialect.Q(w.DB, "ALTER TABLE `places` ADD INDEX `idx_place_region_id` (`region_id`)")},
		{"idx_place_biz_sort", dialect.Q(w.DB, "ALTER TABLE `places` ADD INDEX `idx_place_biz_sort` (`biz_id`, `sort`, `id`)")},
		{"idx_place_region_sort", dialect.Q(w.DB, "ALTER TABLE `places` ADD INDEX `idx_place_region_sort` (`region_id`, `sort`, `id`)")},
		{"idx_place_parent_biz_sort", dialect.Q(w.DB, "ALTER TABLE `places` ADD INDEX `idx_place_parent_biz_sort` (`parent_id`, `biz_id`, `sort`, `id`)")},
		{"idx_place_status_pub_sort", dialect.Q(w.DB, "ALTER TABLE `places` ADD INDEX `idx_place_status_pub_sort` (`status`, `published_at`, `sort`, `id`)")},
	} {
		var count int64
		if err := w.DB.Raw(
			"SELECT COUNT(*) FROM information_schema.STATISTICS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'places' AND INDEX_NAME = ?", idx.name).
			Row().Scan(&count); err != nil {
			continue
		}
		if count > 0 {
			continue
		}
		// 同上：DDL 为写死的完整字面量。
		_ = w.DB.Exec(idx.ddl).Error
	}
	return nil
}

// ensurePlaceColumnsPostgres 是 ensurePlaceColumns 的 PostgreSQL 分支：
// 列定义沿用 MySQL 写法交给方言翻译，索引走 dialect.AddIndexIfMissing。
func (w *Website) ensurePlaceColumnsPostgres() error {
	d := dialect.Of(w.DB)
	for _, col := range []struct {
		name string
		def  string
	}{
		{"biz_id", "int(10) unsigned not null default 0"},
		{"region_id", "int(10) unsigned not null default 0"},
		{"level", "tinyint(1) unsigned not null default 0"},
		{"theme", "varchar(100) not null default ''"},
		{"siblings_json", "text default null"},
		{"content_version", "bigint(20) not null default 0"},
		{"published_at", "bigint(20) not null default 0"},
		{"expire_at", "bigint(20) not null default 0"},
		{"frozen_at", "bigint(20) not null default 0"},
	} {
		exists, err := d.ColumnExists(w.DB, "places", col.name)
		if err != nil {
			log.Printf("添加 places.%s 列失败：%v", col.name, err)
			return err
		}
		if exists {
			continue
		}
		if err := dialect.AddColumnIfMissingMySQL(w.DB, "places", col.name, col.def); err != nil {
			log.Printf("添加 places.%s 列失败：%v", col.name, err)
			return err
		}
		log.Printf("places.%s 列已补齐", col.name)
	}
	for _, idx := range []struct {
		name string
		cols []string
	}{
		{"idx_place_biz_id", []string{"biz_id"}},
		{"idx_place_region_id", []string{"region_id"}},
		{"idx_place_biz_sort", []string{"biz_id", "sort", "id"}},
		{"idx_place_region_sort", []string{"region_id", "sort", "id"}},
		{"idx_place_parent_biz_sort", []string{"parent_id", "biz_id", "sort", "id"}},
		{"idx_place_status_pub_sort", []string{"status", "published_at", "sort", "id"}},
	} {
		_ = dialect.AddIndexIfMissing(w.DB, "places", idx.name, false, idx.cols...)
	}
	return nil
}

// GetGeoRegionByCode 按行政区划代码取区域。
func (w *Website) GetGeoRegionByCode(code string) *model.GeoRegion {
	if code == "" || w.DB == nil {
		return nil
	}
	var region model.GeoRegion
	if err := w.DB.Where(dialect.Of(w.DB).QuoteIdent("code")+" = ?", code).First(&region).Error; err != nil {
		return nil
	}
	return &region
}

// placeThemePattern 校验分站模板档位：只允许小写字母、数字与连字符。
// 档位会拼进模板路径（place/theme/{theme}.html），必须限定字符集。
var placeThemePattern = regexp.MustCompile(`^[a-z0-9-]{1,50}$`)

// placeLevelOfRegion 由区域层级推导分站层级：
// 区域是「市」→ 分站层级 1；区域是「区县」→ 分站层级 2；
// 区域是「省」或直辖市 → 分站层级 1（省级本身不建站）。
func (w *Website) placeLevelOfRegion(regionId uint) uint {
	region := w.GetRegionById(regionId)
	if region == nil {
		return 0
	}
	switch region.Level {
	case 2:
		return 1
	case 3:
		return 2
	default:
		return 1
	}
}

// findParentPlaceId 找出同一业务线下、覆盖该区域的上级分站。
//
// 区县分站的父级应该是「同市」的市级分站，找不到就挂 0（独立站）。
//
// ⚠️ 这里**不按 status 过滤**：层级关系是结构关系，不是发布状态。
// 批量建站默认先建成草稿（status=0），若按启用状态找上级，
// 区县分站永远找不到同批刚建的市级分站（挂 0 变成独立站）。
// 同理，手工把市级分站停用后，其下区县仍应留在该市下面。
func (w *Website) findParentPlaceId(bizId uint, regionId uint) uint {
	// bizId=0 是「未绑定业务线的批次分站」，同样允许挂到同区域的市级分站下。
	if regionId == 0 || w.DB == nil {
		return 0
	}
	path := w.GetRegionPath(regionId)
	if len(path) < 2 {
		return 0
	}
	// 父链的倒数第二个（区县 → 市；直辖市区县 → 市本身）
	parentRegion := path[len(path)-2]
	q := w.DB.Model(&model.Place{}).
		Where(dialect.Of(w.DB).QuoteIdent("biz_id")+" = ? AND "+dialect.Of(w.DB).QuoteIdent("region_id")+" = ?", bizId, parentRegion.Id)
	if bizId == 0 {
		// 无业务线时只认批次层级分站（level>0），不把手工分站误当父级。
		q = q.Where(dialect.Of(w.DB).QuoteIdent("level") + " > 0")
	}
	var parent model.Place
	err := q.Order(dialect.Of(w.DB).QuoteIdent("id") + " asc").First(&parent).Error
	if err != nil {
		return 0
	}
	return parent.Id
}
