package request

import (
	"encoding/json"

	"kandaoni.com/anqicms/model"
)

type OrderRequest struct {
	Id                int64                `json:"id"`
	OrderId           string               `json:"order_id"`
	PaymentId         string               `json:"payment_id"`
	UserId            uint                 `json:"user_id"`
	AddressId         uint                 `json:"address_id"`
	Remark            string               `json:"remark"`
	Type              string               `json:"type"`
	Status            int                  `json:"status"`
	RefundStatus      int                  `json:"refund_status"`
	OriginAmount      int64                `json:"origin_amount"`
	Amount            int64                `json:"amount"`
	PaidTime          int64                `json:"paid_time"`
	EndTime           int64                `json:"end_time"`
	DeliverTime       int64                `json:"deliver_time"`
	FinishedTime      int64                `json:"finished_time"`
	DiscountAmount    int64                `json:"discount_amount"` // 可能一个订单支持多个优惠
	ActivityId        int64                `json:"activity_id"`     // 活动ID
	CouponId          int64                `json:"coupon_id"`
	CouponCodeId      int64                `json:"coupon_code_id"`
	CouponCode        string               `json:"coupon_code"`
	ShareUserId       uint                 `json:"share_user_id"`       // 分享者
	ShareAmount       int64                `json:"share_amount"`        // 分销可得金额
	ShareParentAmount int64                `json:"share_parent_amount"` // 分销可得金额
	ShareSelfAmount   int64                `json:"share_self_amount"`   // 本级
	Address           *OrderAddressRequest `json:"address"`
	Details           []OrderDetail        `json:"details"`
	ServiceIds        []int64              `json:"service_ids"`

	// 接受单个，不需要detail
	GoodsId    int64 `json:"goods_id"`
	GoodsSkuId int64 `json:"goods_sku_id"`
	Quantity   int   `json:"quantity"`
	// QuantityProvided 与 OrderDetail 同义：区分「没传 quantity」和「传了 0」
	QuantityProvided bool `json:"-"`
	// 重置密码
	Password string `json:"password"`
	Code     string `json:"code"`
}

// UnmarshalJSON 记录顶层 quantity 是否出现（单商品下单入口用）。
func (r *OrderRequest) UnmarshalJSON(data []byte) error {
	type alias OrderRequest
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = OrderRequest(a)
	r.QuantityProvided = jsonHasKey(data, "quantity")
	return nil
}

// jsonHasKey 判断 JSON 对象里有没有出现某个键（值可以为 null/0）。
func jsonHasKey(data []byte, key string) bool {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return false
	}
	_, ok := probe[key]
	return ok
}

type OrderDeliveryRequest struct {
	OrderId        string `json:"order_id"`        // 订单号
	ExpressCompany string `json:"express_company"` // 快递公司
	TrackingNumber string `json:"tracking_number"` // 快递单号
}

type OrderFinishedRequest struct {
	OrderId string `json:"order_id"` // 订单号
}

type PaymentRequest struct {
	OrderId string `json:"order_id"` // 订单号
	UserId  uint   `json:"user_id"`  // 订购用户
	PayWay  string `json:"pay_way"`  // 支付方式，为空时为 offline：wechat=微信网页支付，weapp=微信小程序支付，alipay=支付宝支付，offline=线下支付，balance=余额支付，paypal=paypal
}

type PaymentAccountRequest struct {
	Id                 int64           `json:"id"`                   // 账户 ID
	PayWay             string          `json:"pay_way"`              // 支付方式：wechat=微信网页支付，weapp=微信小程序支付，alipay=支付宝支付，offline=线下支付，balance=余额支付，paypal=paypal，stripe=stripe，xunhupay=虎皮椒，nowpayment=NOWPayments（加密货币），waffo=Waffo（全球收单）
	AccountName        string          `json:"account_name"`         // 账户名称
	Status             uint            `json:"status"`               // 状态 (1启用, 0停用, 2风控暂停)
	HealthScore        int             `json:"health_score"`         // 健康度评分 (0-100)
	PayConfig          model.PayConfig `json:"pay_config"`           // 支付配置
	MinAmount          int64           `json:"min_amount"`           // 最小收款金额
	MaxAmount          int64           `json:"max_amount"`           // 最大收款金额
	DailyAmountLimit   int64           `json:"daily_amount_limit"`   // 单日收款上限
	DailyCountLimit    int64           `json:"daily_count_limit"`    // 单日收款次数上限
	MonthlyAmountLimit int64           `json:"monthly_amount_limit"` // 单月收款上限
	Weight             int64           `json:"weight"`               // 权重
	IsDefault          bool            `json:"is_default"`           // 是否为默认收款账户
}

type PaymentAccountDeleteRequest struct {
	Id int64 `json:"id"` // 账户 ID
}

type OrderDetail struct {
	Id          uint                       `json:"id"`
	OrderId     string                     `json:"order_id"`
	UserId      uint                       `json:"user_id"`
	GoodsId     int64                      `json:"goods_id"`
	GoodsSkuId  int64                      `json:"goods_sku_id"`
	Price       int64                      `json:"price"`
	OriginPrice int64                      `json:"origin_price"`
	Amount      int64                      `json:"amount"`
	RealAmount  int64                      `json:"real_amount"` // 实际支付的金额，用于退款的时候进行退款操作
	Quantity    int                        `json:"quantity"`
	Status      int                        `json:"status"`
	SkuValues   []model.ArchiveOptionValue `json:"sku_values"` // SKU 组合字段
	OrderExtra  map[string]interface{}     `json:"order_extra"`

	// QuantityProvided 记录请求体里是否**显式**出现过 quantity。
	// 解码后「没传」和「传 0」都是 0，只能在这里区分：没传可以默认买 1 件，
	// 显式传 0 必须当成非法数量拒绝（见 provider.NormalizeOrderQuantity）。
	QuantityProvided bool `json:"-"`
}

// UnmarshalJSON 在正常解码之外记录 quantity 是否出现。
func (d *OrderDetail) UnmarshalJSON(data []byte) error {
	type alias OrderDetail
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*d = OrderDetail(a)
	d.QuantityProvided = jsonHasKey(data, "quantity")
	return nil
}

type OrderRefundRequest struct {
	OrderId string `json:"order_id"` // 订单号
	Status  int    `json:"status"`   // 退款处理状态：0=待处理，1=已退款，-1=退款失败
}

type OrderAddressRequest struct {
	Id           uint   `json:"id"`
	UserId       uint   `json:"user_id"`
	Name         string `json:"name"`
	LastName     string `json:"last_name"`
	Phone        string `json:"phone"`
	Email        string `json:"email"`
	Subscribed   string `json:"subscribed"`
	Province     string `json:"province"`
	ProvinceCode string `json:"province_code"`
	City         string `json:"city"`
	Town         string `json:"town"`
	Country      string `json:"country"`
	CountryCode  string `json:"country_code"`
	AddressInfo  string `json:"address_info"`
	Company      string `json:"company"`
	Postcode     string `json:"postcode"`
	Status       int    `json:"status"`
}

type OrderExportRequest struct {
	Status    string `json:"status"`     // 订单状态：waiting,paid,delivery,finished,refunding,closed
	StartTime int64  `json:"start_time"` // 开始时间戳
	EndTime   int64  `json:"end_time"`   // 结束时间戳
}

type OrderReviewRequest struct {
	Id           int64    `json:"id"`             // 评价 ID，0 表示新建
	ArchiveId    int64    `json:"archive_id"`     // 被评价的商品（文档）ID
	ArchiveSkuId int64    `json:"archive_sku_id"` // 被评价的商品规格 ID，0 表示对商品整体评价
	OrderId      string   `json:"order_id"`       // 订单号；同一订单的同一商品重复提交只会成功一条
	UserId       uint     `json:"user_id"`        // 评价所属会员 ID；更新时必须与原评价一致，否则返回 Not Found
	UserName     string   `json:"user_name"`      // 评价人昵称
	Email        string   `json:"email"`          // 评价人邮箱
	Ip           string   `json:"ip"`             // 评价来源 IP
	Score        int      `json:"score"`          // 评分
	Content      string   `json:"content"`        // 评价内容
	Status       uint     `json:"status"`         // 状态：0 未处理（待审核），1 正常（已通过），-1 删除
	Images       []string `json:"images"`         // 评价图片 URL 列表
}

type CartRequest struct {
	Id          int64                      `json:"id"`
	UserId      int64                      `json:"user_id"`
	Token       string                     `json:"token"`
	UserName    string                     `json:"user_name"`
	ArchiveId   int64                      `json:"archive_id"`
	SkuId       int64                      `json:"sku_id"`
	SkuValues   []model.ArchiveOptionValue `json:"sku_values"` // SKU 组合字段
	Quantity    int                        `json:"quantity"`
	Force       bool                       `json:"force"` // 强制覆盖
	Title       string                     `json:"title"`
	SkuTitle    string                     `json:"sku_title"`
	Description string                     `json:"description"`
	Remark      string                     `json:"remark"`
	Thumb       string                     `json:"thumb"`
	Price       int64                      `json:"price"`
	OriginPrice int64                      `json:"origin_price"`
	Status      int                        `json:"status"`
	CreatedTime int64                      `json:"created_time"`
	UpdatedTime int64                      `json:"updated_time"`
	OrderExtra  map[string]interface{}     `json:"order_extra"`
}

type OrderServiceRequest struct {
	Id          int64                  `json:"id"`              // 服务项 ID，0 表示新建
	ServiceCode string                 `json:"service_code"`    // 服务编码（唯一标识，客户端取值时用它）
	ServiceName string                 `json:"service_name"`    // 服务名称（结算页展示）
	ServiceType string                 `json:"service_type"`    // 服务类型标记
	Description string                 `json:"description"`     // 服务说明
	Enabled     bool                   `json:"enabled"`         // 是否启用；false 时前台不可选
	Sort        uint                   `json:"sort"`            // 排序，越小越靠前
	Fee         int64                  `json:"fee"`             // 服务费（分）；fee_type=2 时是订单金额的百分比数值
	FeeType     int                    `json:"fee_type"`        // 计费方式：0 固定金额，2 订单金额比例
	MaxFee      int64                  `json:"max_fee"`         // 费用上限（分），0 表示不设上限
	Extra       map[string]interface{} `json:"extra,omitempty"` // 其它自定义配置（原样存库）
}
