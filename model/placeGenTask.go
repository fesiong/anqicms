package model

// PlaceGenTask 是「批量建站 / 批量删除」的任务记录。
//
// 为什么要落库：一次批量可能要建几百上千个分站，超过阈值就转异步执行，
// 这时 HTTP 请求早就返回了，前端只能靠轮询进度端点知道跑到哪了。
// 任务状态必须持久化 —— 进程重启后前端仍要能看到"这个任务跑到 300/800 了"。
type PlaceGenTask struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned;not null;primaryKey;autoIncrement"`
	CreatedTime int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime"`
	TaskId      string `json:"task_id" gorm:"column:task_id;type:varchar(64);not null;default:'';uniqueIndex:uk_place_gen_task_taskid"`
	SiteId      uint   `json:"site_id" gorm:"column:site_id;type:int(10) unsigned;not null;default:0"`
	// Action：generate=建站，delete=删站。
	Action string `json:"action" gorm:"column:action;type:varchar(20);not null;default:''"`
	// Status：pending=排队中，running=执行中，done=已完成，failed=异常中断。
	Status  string `json:"status" gorm:"column:status;type:varchar(20);not null;default:'pending'"`
	Total   int    `json:"total" gorm:"column:total;type:int(10) unsigned;not null;default:0"`
	Done    int    `json:"done" gorm:"column:done;type:int(10) unsigned;not null;default:0"`
	Created int    `json:"created" gorm:"column:created;type:int(10) unsigned;not null;default:0"`
	Skipped int    `json:"skipped" gorm:"column:skipped;type:int(10) unsigned;not null;default:0"`
	Failed  int    `json:"failed" gorm:"column:failed;type:int(10) unsigned;not null;default:0"`
	// Current 是当前正在处理的站点描述（区域 + 业务线），用于排查卡在哪一步。
	Current string `json:"current" gorm:"column:current;type:varchar(255);not null;default:''"`
	// Params / Result 是 JSON 文本：请求参数与最终结果快照。
	Params string `json:"params" gorm:"column:params;type:text;default:null"`
	Result string `json:"result" gorm:"column:result;type:text;default:null"`
	Error  string `json:"error" gorm:"column:error;type:varchar(500);not null;default:''"`
}

func (PlaceGenTask) TableName() string {
	return "place_gen_tasks"
}
