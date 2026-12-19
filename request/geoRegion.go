package request

// GeoRegionRequest 是区域（省 / 市 / 区县）的新增与修改请求。
//
// 字段全部指针化：PATCH 语义 —— 不传=保持原值，传了才改。
// 这与 PlaceRequest 的既有约定一致（provider/material_place_zero_guard_test.go
// 锁住了"请求字段必须是指针"这条规矩）。
type GeoRegionRequest struct {
	Id         uint     `json:"id"`
	ParentId   uint     `json:"parent_id"`
	Name       *string  `json:"name"`
	Pinyin     *string  `json:"pinyin"`
	PinyinAbbr *string  `json:"pinyin_abbr"`
	Sort       *uint    `json:"sort"`
	Status     *uint    `json:"status"`
	Latitude   *float64 `json:"latitude"`
	Longitude  *float64 `json:"longitude"`
	Timezone   *string  `json:"timezone"`
}
