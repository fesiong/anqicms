package config

// DefaultPlacePublishBannedWords 返回内容工厂定量发布质检的默认禁用词表（R-820）。
//
// 词表放在 config 而不是 provider 里硬编码：站点可在分站设置
// （PluginPlaceConfig.PublishBannedWords）覆盖它，默认值只是首次加载/缺键时的种子。
// 返回新切片，避免调用方修改影响其它站点。
func DefaultPlacePublishBannedWords() []string {
	return []string{"最", "第一", "国家级", "100%"}
}
