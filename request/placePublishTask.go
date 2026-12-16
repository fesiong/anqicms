package request

// PlacePublishTaskRequest 是定量发布任务（R-810）的新增/修改请求。
// 指针字段语义与其它分站请求一致：nil=保持原值，非 nil=显式写入。
type PlacePublishTaskRequest struct {
	Id          uint    `json:"id"`
	Name        *string `json:"name"`
	BizId       *uint   `json:"biz_id"`
	PublishTime *string `json:"publish_time"` // HH:mm
	DailyCount  *uint   `json:"daily_count"`
	Status      *uint   `json:"status"` // 1启用 0暂停
}

// PlaceTitleAllocateRequest 是从标题池分配一个写作标题（R-802）的请求。
type PlaceTitleAllocateRequest struct {
	PlaceId uint   `json:"place_id"`
	BizId   uint   `json:"biz_id"` // 可选；0 表示使用分站自身 biz_id
	Title   string `json:"title"`
}
