package request

// GeoBusinessRequest 是业务线（业务关键词 + TDK 模板）的新增与修改请求。
// 字段全部指针化：nil = 保持原值，传了才改（与 PlaceRequest 同约定）。
type GeoBusinessRequest struct {
	Id          uint    `json:"id"`
	Name        *string `json:"name"`
	PinyinCode  *string `json:"pinyin_code"`
	Keyword     *string `json:"keyword"`
	TitleTpl    *string `json:"title_tpl"`
	KeywordsTpl *string `json:"keywords_tpl"`
	DescTpl     *string `json:"desc_tpl"`
	Status      *uint   `json:"status"`
}
