package config

type PluginRetailerConfig struct {
	AllowSelf      int64 `json:"allow_self"`      // 允许自购 0,1
	BecomeRetailer int64 `json:"become_retailer"` // 成为分销员方式， 0 审核，1 自动
}

type PluginOrderConfig struct {
	NoProcess        bool     `json:"no_process"`        // 是否没有交易流程，没有交易流程的订单，付款即完成订单
	AutoFinishDay    int      `json:"auto_finish_day"`   // 自动完成订单时间，天数
	AutoCloseMinute  int64    `json:"auto_close_minute"` // 自动关闭订单时间，分钟
	SellerPercent    int64    `json:"seller_percent"`    // 商家销售获得收益比例，百分数，0-100
	NoNeedLogin      bool     `json:"no_need_login"`     // 免登陆下单，免登陆下单会根据收货信息自动创建用户
	ExpressCompanies []string `json:"express_companies"` // 发货可选的快递公司，后台「订单设置」维护
	FinishIntegral   int64    `json:"finish_integral"`   // 订单完成奖励积分（非积分充值订单），0 表示不奖励
	IntegralPrice    int64    `json:"integral_price"`    // 积分充值单价，单位分/份
	IntegralQuantity int64    `json:"integral_quantity"` // 每份积分充值订单到账的积分数量
}

// DefaultExpressCompanies 是老站点没存过快递公司配置时的默认值。
// 海外站默认要有 USPS/UPS/FedEx/DHL，同时保留国内常用快递。
var DefaultExpressCompanies = []string{
	"USPS", "UPS", "FedEx", "DHL", "Royal Mail", "Canada Post", "Australia Post",
	"顺丰速运", "EMS", "京东物流", "申通快递", "圆通速递", "中通快递", "韵达快递", "极兔速递", "百世快递",
}
