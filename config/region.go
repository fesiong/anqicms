package config

import (
	"embed"
	"encoding/json"
	"sort"
)

//go:embed region/*.json
var regionFS embed.FS

// RegionSeedItem 是内置区域种子的一条记录（省市县）。
//
// id 直接用行政区划代码（6 位，110101=北京东城区），保证跨环境稳定；
// 用户自定义区域用 1000000 以上的 id，两者不会撞。
type RegionSeedItem struct {
	Id         int    `json:"id"`
	ParentId   int    `json:"parent_id"`
	Name       string `json:"name"`
	Code       string `json:"code"`
	Pinyin     string `json:"pinyin"`
	PinyinAbbr string `json:"pinyin_abbr"`
	Level      int    `json:"level"`
	IsCity     int    `json:"is_city"`
	MergerName string `json:"merger_name"`
	Sort       int    `json:"sort"`
	// 市级节点中心坐标（区县种子不带，运行时沿父链继承）。
	Latitude  float64 `json:"latitude,omitempty"`
	Longitude float64 `json:"longitude,omitempty"`
	Timezone  string  `json:"timezone,omitempty"`
}

// RegionSeed 是内置区域种子文件的内容。
type RegionSeed struct {
	CountryCode string           `json:"country_code"`
	Source      string           `json:"source"`
	Regions     []RegionSeedItem `json:"regions"`
}

// RegionSeeds 读取内置区域种子数据（按 id 升序返回）。
//
// 数据随代码走，不依赖任何外部服务：站点初始化时导入一次即可。
// 导入是幂等的（只补缺失 id），因此用户改过的行不会被覆盖。
func RegionSeeds() (*RegionSeed, error) {
	data, err := regionFS.ReadFile("region/cn.json")
	if err != nil {
		return nil, err
	}
	var seed RegionSeed
	if err := json.Unmarshal(data, &seed); err != nil {
		return nil, err
	}
	sort.Slice(seed.Regions, func(i, j int) bool {
		return seed.Regions[i].Id < seed.Regions[j].Id
	})
	return &seed, nil
}
