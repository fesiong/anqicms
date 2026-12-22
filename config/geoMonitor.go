package config

// GeoMonitorPlatform 是 GEO 可见度监测可选的 AI 平台配置项。
//
// Enabled=false 表示停用：保留历史样本与看板统计，但新建样本 / CSV 导入
// 不得使用停用平台；已被样本使用的 key 只能停用，不能从配置里物理删除。
type GeoMonitorPlatform struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
}

// GeoMonitorConfig 是 GEO 可见度监测配置（settings 表 key = "geo_monitor"）。
//
// 独立于 PluginGeoConfig（settings key = "geo"）：实体配置是官网侧事实源，
// 监测配置是运营侧的别名 / 竞品 / 平台口径，两者修改频率与保存语义不同。
type GeoMonitorConfig struct {
	Open            bool                 `json:"open"`
	BrandNames      []string             `json:"brand_names"`
	CompetitorNames []string             `json:"competitor_names"`
	OwnedDomains    []string             `json:"owned_domains"`
	Platforms       []GeoMonitorPlatform `json:"platforms"`
	DefaultLocale   string               `json:"default_locale"`
	DefaultRegion   string               `json:"default_region"`
	MinSampleN      int                  `json:"min_sample_n"`
}

// DefaultGeoMonitorPlatforms 返回默认种子平台列表（每次返回新切片，避免调用方修改共享值）。
func DefaultGeoMonitorPlatforms() []GeoMonitorPlatform {
	return []GeoMonitorPlatform{
		{Key: "doubao", Label: "豆包", Enabled: true},
		{Key: "deepseek", Label: "DeepSeek", Enabled: true},
		{Key: "yuanbao", Label: "元宝", Enabled: true},
		{Key: "kimi", Label: "Kimi", Enabled: true},
		{Key: "chatgpt", Label: "ChatGPT", Enabled: true},
		{Key: "perplexity", Label: "Perplexity", Enabled: true},
		{Key: "google_aio", Label: "Google AI Overviews", Enabled: true},
		{Key: "other", Label: "其他", Enabled: true},
	}
}

// DefaultGeoMonitorConfig 返回默认监测配置。
func DefaultGeoMonitorConfig() *GeoMonitorConfig {
	return &GeoMonitorConfig{
		Open:            false,
		BrandNames:      []string{},
		CompetitorNames: []string{},
		OwnedDomains:    []string{},
		Platforms:       DefaultGeoMonitorPlatforms(),
		DefaultLocale:   "zh-CN",
		DefaultRegion:   "",
		MinSampleN:      3,
	}
}
