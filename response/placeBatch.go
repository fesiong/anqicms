package response

// PlaceBatchItem 是批量建站清单里的一条（一个「区域 × 业务线」组合）。
//
// url_token 是最终落库的分站地址；host 是子域名模式下该分站的主机名
// （目录模式下与主站同域）。
type PlaceBatchItem struct {
	RegionId   uint   `json:"region_id"`
	RegionName string `json:"region_name"`
	BizId      uint   `json:"biz_id"`
	BizName    string `json:"biz_name"`
	UrlToken   string `json:"url_token"`
	Host       string `json:"host"`
	// Level 是分站层级：1=市级，2=区县级。
	Level uint `json:"level"`
	// ParentHint 是上级分站 id；0 表示没有上级分站（独立站）。
	ParentHint uint `json:"parent_hint"`
	// PlaceId 是建站后的分站 id；预览（DryRun）时为 0。
	PlaceId uint `json:"place_id,omitempty"`
	// Frozen 表示分站被冻结；删除这类分站要二次确认（R-323）。
	Frozen bool `json:"frozen"`
	// Published 表示分站已发布（PublishedAt>0）。
	Published bool `json:"published"`
}

// PlaceBatchFail 是批量执行中失败的一条（失败不中断整批，R-315）。
type PlaceBatchFail struct {
	RegionId uint   `json:"region_id"`
	BizId    uint   `json:"biz_id"`
	Error    string `json:"error"`
}

// PlaceBatchResult 是批量建站 / 删除的结果。
//
// 三个计数分开是有意的：created（新建）、skipped（已存在，幂等跳过）、
// failed（出错）。把它们混成一个"处理了 N 条"会让人看不出到底建没建。
type PlaceBatchResult struct {
	// TaskId 非空表示任务转异步执行了，前端要拿它去轮询进度端点。
	TaskId     string            `json:"task_id,omitempty"`
	WillCreate int               `json:"will_create"`
	Items      []*PlaceBatchItem `json:"items"`
	Created    uint              `json:"created"`
	// Deleted 是批量删除时真正删掉的条数（删除场景不用 created）。
	Deleted  uint              `json:"deleted"`
	Skipped  uint              `json:"skipped"`
	Failed   []*PlaceBatchFail `json:"failed"`
	Warnings []string          `json:"warnings"`
}
