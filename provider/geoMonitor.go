package provider

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/geomonitor"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
	"log/slog"
)

// GeoMonitorSettingKey 是 GEO 可见度监测配置在 settings 表中的键。
// 独立于 PluginGeoConfig（key="geo"）：实体配置是官网侧事实源，监测配置是运营侧口径。
const GeoMonitorSettingKey = "geo_monitor"

// geoPlatformKeyPattern 校验平台 key：小写字母 / 数字 / 下划线 / 连字符，1-32 字符。
var geoPlatformKeyPattern = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// LoadGeoMonitorSetting 从 settings 表值加载监测配置。解析失败 / 空值回落默认配置。
func (w *Website) LoadGeoMonitorSetting(value string) {
	w.GeoMonitor = config.DefaultGeoMonitorConfig()
	if strings.TrimSpace(value) == "" {
		return
	}
	cfg := &config.GeoMonitorConfig{}
	if err := json.Unmarshal([]byte(value), cfg); err != nil {
		// 解析失败保留默认配置：消费点按默认口径运行，不会输出半截配置。
		w.GeoMonitor = config.DefaultGeoMonitorConfig()
		return
	}
	// 回填默认值，兼容旧库缺字段。
	if len(cfg.Platforms) == 0 {
		cfg.Platforms = config.DefaultGeoMonitorPlatforms()
	}
	if cfg.DefaultLocale == "" {
		cfg.DefaultLocale = "zh-CN"
	}
	if cfg.MinSampleN <= 0 {
		cfg.MinSampleN = 3
	}
	if cfg.BrandNames == nil {
		cfg.BrandNames = []string{}
	}
	if cfg.CompetitorNames == nil {
		cfg.CompetitorNames = []string{}
	}
	if cfg.OwnedDomains == nil {
		cfg.OwnedDomains = []string{}
	}
	w.GeoMonitor = cfg
}

// GetGeoMonitorSetting 返回当前监测配置的深拷贝。
// 调用方（表单回显 / 分析建议）可能往结构里补全字段，直接给指针会改掉站点运行时共享配置。
func (w *Website) GetGeoMonitorSetting() *config.GeoMonitorConfig {
	if w == nil || w.GeoMonitor == nil {
		return config.DefaultGeoMonitorConfig()
	}
	cp := *w.GeoMonitor
	cp.BrandNames = append([]string(nil), w.GeoMonitor.BrandNames...)
	cp.CompetitorNames = append([]string(nil), w.GeoMonitor.CompetitorNames...)
	cp.OwnedDomains = append([]string(nil), w.GeoMonitor.OwnedDomains...)
	cp.Platforms = append([]config.GeoMonitorPlatform(nil), w.GeoMonitor.Platforms...)
	return &cp
}

// GetGeoMonitorSettingView 返回配置本体 + 运行期只读的 effective_* 字段与筛选元信息。
func (w *Website) GetGeoMonitorSettingView() *response.GeoMonitorSetting {
	cfg := w.GetGeoMonitorSetting()
	view := &response.GeoMonitorSetting{
		GeoMonitorConfig:      *cfg,
		EffectiveBrandNames:   w.EffectiveGeoBrandNames(cfg),
		EffectiveOwnedDomains: w.EffectiveGeoOwnedDomains(cfg),
		Timezone:              DefaultTimezone,
		Now:                   time.Now().Unix(),
		Places:                []response.GeoFilterOption{},
		Businesses:            []response.GeoFilterOption{},
		Locales:               []string{},
	}
	if w.System != nil && strings.TrimSpace(w.System.Timezone) != "" && !strings.EqualFold(strings.TrimSpace(w.System.Timezone), "Local") {
		view.Timezone = strings.TrimSpace(w.System.Timezone)
	}
	if w.DB == nil {
		view.Locales = []string{cfg.DefaultLocale}
		return view
	}
	var places []*model.Place
	if err := w.DB.Model(&model.Place{}).Where(dialect.Q(w.DB, "`status` = ?"), 1).Order(dialect.Q(w.DB, "`id` asc")).Limit(500).Find(&places).Error; err == nil {
		for _, p := range places {
			label := strings.TrimSpace(p.Title)
			if label == "" {
				label = fmt.Sprintf("#%d", p.Id)
			}
			view.Places = append(view.Places, response.GeoFilterOption{Id: p.Id, Label: label})
		}
	}
	for _, biz := range w.GetGeoBusinesses(1) {
		label := strings.TrimSpace(biz.Name)
		if label == "" {
			label = biz.PinyinCode
		}
		view.Businesses = append(view.Businesses, response.GeoFilterOption{Id: biz.Id, Label: label})
	}
	seenLocale := map[string]bool{}
	addLocale := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seenLocale[s] {
			return
		}
		seenLocale[s] = true
		view.Locales = append(view.Locales, s)
	}
	addLocale(cfg.DefaultLocale)
	for _, table := range []string{"geo_questions", "geo_answer_samples"} {
		if !w.DB.Migrator().HasTable(table) {
			continue
		}
		var locales []string
		if err := w.DB.Table(table).Where(dialect.Q(w.DB, "`locale` <> ?"), "").Distinct().Pluck("locale", &locales).Error; err == nil {
			for _, loc := range locales {
				addLocale(loc)
			}
		}
	}
	sort.Strings(view.Locales)
	return view
}

// SaveGeoMonitorSetting 保存监测配置（固定部分更新语义：只覆盖请求体里出现的键）。
//
// 校验：min_sample_n 1-100；platforms.key 正则且唯一；已被样本引用的 key 不可物理删除；
// owned_domains 归一化去重并拒绝非法 host；default_locale 1-16 字符。
// 配置保存与 geo_citations.is_own 重算在同一事务内完成，重算失败整体回滚。
func (w *Website) SaveGeoMonitorSetting(req *request.GeoMonitorSettingSave, fields map[string]json.RawMessage) (*response.GeoMonitorSetting, error) {
	base := w.GetGeoMonitorSetting()
	if err := library.MergeJSONPayload(fields, base); err != nil {
		return nil, err
	}

	if base.MinSampleN < 1 || base.MinSampleN > 100 {
		return nil, fmt.Errorf("min_sample_n: 必须在 1-100 之间")
	}
	if l := len([]rune(base.DefaultLocale)); l < 1 || l > 16 {
		return nil, fmt.Errorf("default_locale: 长度必须在 1-16 之间")
	}

	// platforms：key 正则 + 配置内唯一。
	seenKey := map[string]struct{}{}
	for i := range base.Platforms {
		p := &base.Platforms[i]
		p.Key = strings.TrimSpace(p.Key)
		if !geoPlatformKeyPattern.MatchString(p.Key) {
			return nil, fmt.Errorf("platforms.key: %q 不符合 ^[a-z0-9_-]{1,32}$", p.Key)
		}
		if _, ok := seenKey[p.Key]; ok {
			return nil, fmt.Errorf("platforms.key: %q 重复", p.Key)
		}
		seenKey[p.Key] = struct{}{}
	}

	// 已被样本引用的 key 只能停用（enabled=false），不可物理删除。
	var referenced []string
	if err := w.DB.Model(&model.GeoAnswerSample{}).
		Where("platform <> ''").
		Distinct("platform").
		Pluck("platform", &referenced).Error; err != nil {
		return nil, err
	}
	for _, key := range referenced {
		if _, ok := seenKey[key]; !ok {
			return nil, fmt.Errorf("platforms.key: %q 已被样本引用，不可删除（可停用）", key)
		}
	}

	// owned_domains：归一化去重，非法 host 直接拒绝。
	owned := make([]string, 0, len(base.OwnedDomains))
	ownedSeen := map[string]struct{}{}
	for _, raw := range base.OwnedDomains {
		norm, err := geomonitor.NormalizeHost(raw)
		if err != nil {
			return nil, fmt.Errorf("owned_domains: %q 非法：%v", raw, err)
		}
		if _, ok := ownedSeen[norm]; ok {
			continue
		}
		ownedSeen[norm] = struct{}{}
		owned = append(owned, norm)
	}
	base.OwnedDomains = owned

	ownedSet := geomonitor.BuildOwnedDomainSet(w.geoBaseUrl(), owned, w.geoPlaceHosts())
	ownedHosts := make([]string, 0, len(ownedSet))
	for h := range ownedSet {
		ownedHosts = append(ownedHosts, h)
	}

	// 同一事务：upsert 设置行 + 集合 UPDATE 重算全部 geo_citations.is_own（不逐行 Go 循环）。
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		buf, err := json.Marshal(base)
		if err != nil {
			return err
		}
		setting := model.Setting{Key: GeoMonitorSettingKey, Value: string(buf)}
		if err := tx.Save(&setting).Error; err != nil {
			return err
		}

		if len(ownedHosts) == 0 {
			if err := tx.Model(&model.GeoCitation{}).
				Where("is_own = ?", 1).
				Update("is_own", 0).Error; err != nil {
				slog.Error("GEO 监测配置保存：清空 geo_citations.is_own 失败", "site_id", w.Id, "error", err)
				return err
			}
			return nil
		}
		// 集合 UPDATE：host 入库时已归一化，精确匹配，不做包含 / 后缀通配。
		// GORM 对无条件 Update 有安全闸门，补一个恒真条件覆盖全表。
		if err := tx.Model(&model.GeoCitation{}).
			Where("1 = 1").
			Update("is_own", gorm.Expr("CASE WHEN domain IN (?) THEN 1 ELSE 0 END", ownedHosts)).
			Error; err != nil {
			slog.Error("GEO 监测配置保存：重算 geo_citations.is_own 失败", "site_id", w.Id, "error", err)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 同步进程内站点副本：请求里的 currentSite 可能是副本，规范实例与当前对象都要读到新值。
	savedCopy := cloneGeoMonitorConfig(base)
	w.GeoMonitor = savedCopy
	if canonical := GetWebsite(w.Id); canonical != nil {
		canonical.GeoMonitor = savedCopy
	}

	return w.GetGeoMonitorSettingView(), nil
}

// EffectiveGeoBrandNames 合并配置品牌别名与 GEO 实体名 / 工商全称，去空保序去重。
// cfg 为 nil 时使用当前配置。
func (w *Website) EffectiveGeoBrandNames(cfg *config.GeoMonitorConfig) []string {
	if cfg == nil {
		cfg = w.GetGeoMonitorSetting()
	}
	out := make([]string, 0, len(cfg.BrandNames)+2)
	seen := map[string]struct{}{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, n := range cfg.BrandNames {
		add(n)
	}
	if e := w.GeoEntity(); e != nil {
		add(e.Name)
		add(e.LegalName)
	}
	return out
}

// EffectiveGeoOwnedDomains 合并站点 System.BaseUrl 主机与配置自有域名，归一化去重；无效项忽略。
// cfg 为 nil 时使用当前配置。
func (w *Website) EffectiveGeoOwnedDomains(cfg *config.GeoMonitorConfig) []string {
	if cfg == nil {
		cfg = w.GetGeoMonitorSetting()
	}
	out := make([]string, 0, len(cfg.OwnedDomains)+1)
	seen := map[string]struct{}{}
	add := func(raw string) {
		norm, err := geomonitor.NormalizeHost(raw)
		if err != nil || norm == "" {
			return
		}
		if _, ok := seen[norm]; ok {
			return
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	add(w.geoBaseUrl())
	for _, d := range cfg.OwnedDomains {
		add(d)
	}
	return out
}

// GeoOwnedHostSet 返回当前（或指定）配置下的自有 host 集合：站点域名 + owned_domains + 分站子域名 host。
// cfg 为 nil 时用当前配置。集合内为归一化后的 host，精确匹配，不做包含 / 后缀通配。
func (w *Website) GeoOwnedHostSet(cfg *config.GeoMonitorConfig) map[string]struct{} {
	if cfg == nil {
		cfg = w.GetGeoMonitorSetting()
	}
	return geomonitor.BuildOwnedDomainSet(w.geoBaseUrl(), cfg.OwnedDomains, w.geoPlaceHosts())
}

// geoBaseUrl 取站点 System.BaseUrl，System 未初始化时返回空串。
func (w *Website) geoBaseUrl() string {
	if w.System == nil {
		return ""
	}
	return w.System.BaseUrl
}

// geoPlaceHosts 收集当前站点有效分站在子域名模式下的 host。
// 仅在 PluginPlace.UrlType == PlaceUrlTypeSubdomain 时计入；目录模式分站不进自有集合。
func (w *Website) geoPlaceHosts() []string {
	if w.PluginPlace == nil || w.PluginPlace.UrlType != config.PlaceUrlTypeSubdomain {
		return nil
	}
	places := w.GetCachePlaces()
	hosts := make([]string, 0, len(places))
	for _, p := range places {
		if p == nil {
			continue
		}
		if h := w.placeSubdomainHost(p); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// cloneGeoMonitorConfig 深拷贝监测配置（含切片）。
func cloneGeoMonitorConfig(cfg *config.GeoMonitorConfig) *config.GeoMonitorConfig {
	cp := *cfg
	cp.BrandNames = append([]string(nil), cfg.BrandNames...)
	cp.CompetitorNames = append([]string(nil), cfg.CompetitorNames...)
	cp.OwnedDomains = append([]string(nil), cfg.OwnedDomains...)
	cp.Platforms = append([]config.GeoMonitorPlatform(nil), cfg.Platforms...)
	return &cp
}
