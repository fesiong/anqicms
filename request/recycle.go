package request

// RecycleRequest 是订单/客户回收站端点的统一请求体。
type RecycleRequest struct {
	Id  uint   `json:"id"`  // 单个 ID（兼容旧的逐一删除调用）
	Ids []uint `json:"ids"` // 批量 ID 列表
}
