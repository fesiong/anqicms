package request

// AftersalesApplyRequest 买家发起退货/换货申请。
type AftersalesApplyRequest struct {
	OrderId  string   `json:"order_id"`  // 订单号
	DetailId uint     `json:"detail_id"` // 订单明细 ID，0 表示整单
	Type     string   `json:"type"`      // return=退货，exchange=换货
	Reason   string   `json:"reason"`    // 文字说明，必填
	Media    []string `json:"media"`     // 图/视频地址，至少一个
}

// AftersalesShipRequest 买家填写寄回快递公司与单号。
type AftersalesShipRequest struct {
	Id             uint   `json:"id"` // 售后单 ID
	ExpressCompany string `json:"express_company"`
	TrackingNumber string `json:"tracking_number"`
}

// AftersalesAuditRequest 后台审核（同意后写入退货地址快照）。
type AftersalesAuditRequest struct {
	Id     uint   `json:"id"`
	Status int    `json:"status"` // 1=同意，-1=驳回
	Remark string `json:"remark"`
}

// AftersalesReceiveRequest 后台确认收货。
type AftersalesReceiveRequest struct {
	Id uint `json:"id"`
}

// AftersalesCancelRequest 买家撤销自己的售后申请（仅待审核/已同意待寄回可撤销）。
type AftersalesCancelRequest struct {
	Id uint `json:"id"` // 售后单 ID
}
