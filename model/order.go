package model

import (
	"fmt"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
)

type Order struct {
	Id                uint    `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime       int64   `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime       int64   `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	OrderId           string  `json:"order_id" gorm:"column:order_id;type:varchar(36) not null;unique"`
	PaymentId         string  `json:"payment_id" gorm:"column:payment_id;type:varchar(36) not null;index"`
	UserId            uint    `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index"`
	AddressId         uint    `json:"address_id" gorm:"column:address_id;type:int(10) unsigned not null;default:0"`
	Remark            string  `json:"remark" gorm:"column:remark;type:varchar(250) not null;default:''"`
	Type              string  `json:"type" gorm:"column:type;type:varchar(20) not null;default:'goods'"` // 订单类型，支持 goods|vip|communication|integral，默认goods
	Status            int     `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0"`
	RefundStatus      int     `json:"refund_status" gorm:"column:refund_status;type:tinyint(1) not null;default:0"`
	OriginAmount      int64   `json:"origin_amount" gorm:"column:origin_amount;type:bigint(20) not null;default:0;comment:订单商品总价"`
	Amount            int64   `json:"amount" gorm:"column:amount;type:bigint(20) not null;default:0;comment:订单计算运费、优惠后的总价"`
	PaidTime          int64   `json:"paid_time" gorm:"column:paid_time;type:bigint(20) not null;default:0;comment:支付时间"`
	EndTime           int64   `json:"end_time" gorm:"column:end_time;type:bigint(20) not null;default:0;comment:在确认支付之前，为订单关闭时间，在支付完成后，为自动确认收货时间"`
	DeliverTime       int64   `json:"deliver_time" gorm:"column:deliver_time;type:bigint(20) not null;default:0;comment:发货时间"`
	FinishedTime      int64   `json:"finished_time" gorm:"column:finished_time;type:bigint(20) not null;default:0;comment:订单完成时间"`
	ActivityId        int64   `json:"activity_id" gorm:"column:activity_id;type:bigint(20) not null;default:0"`                      // 活动ID
	HasReview         int     `json:"has_review" gorm:"column:has_review;type:tinyint(1) not null;default:0"`                        // 是否已评价
	DiscountAmount    int64   `json:"discount_amount" gorm:"column:discount_amount;type:bigint(20) not null;default:0;comment:优惠金额"` // 可能一个订单支持多个优惠，优惠汇总
	UserDiscount      int64   `json:"user_discount" gorm:"column:user_discount;type:bigint(20) not null;default:0;comment:用户优惠金额"`   // 用户优惠金额,可能是用户组，也可能是分享优惠
	CouponDiscount    int64   `json:"coupon_discount" gorm:"column:coupon_discount;type:bigint(20) not null;default:0;comment:优惠券优惠金额"`
	CouponCodeId      string  `json:"coupon_code_id" gorm:"column:coupon_code_id;type:varchar(36) not null;default:''"`
	IntegralAmount    int64   `json:"integral_amount" gorm:"column:integral_amount;type:bigint(20) not null;default:0;comment:到账积分"` // 积分充值订单实际发放的积分数量
	ShippingFee       int64   `json:"shipping_fee" gorm:"column:shipping_fee;type:bigint(20) not null;default:0;comment:运费"`
	ShippingDiscount  int64   `json:"shipping_discount" gorm:"column:shipping_discount;type:bigint(20) not null;default:0;comment:运费优惠金额"`
	ShippingQuantity  int     `json:"shipping_quantity" gorm:"column:shipping_quantity;type:int(10) unsigned not null;default:0;comment:结算时总数量"`
	ShippingVolume    float64 `json:"shipping_volume" gorm:"column:shipping_volume;type:decimal(12,6) not null;default:0.000000;comment:结算时总体积(m³)"`
	ShippingWeight    float64 `json:"shipping_weight" gorm:"column:shipping_weight;type:decimal(12,6) not null;default:0.000000;comment:结算时总重量(kg)"`
	ServiceFee        int64   `json:"service_fee" gorm:"column:service_fee;type:bigint(20) not null;default:0;comment:附加服务费用"` // 合并附加服务费用
	SellerId          uint    `json:"seller_id" gorm:"column:seller_id;type:int(10) unsigned not null;default:0;index"`        // 卖家
	SellerAmount      int64   `json:"seller_amount" gorm:"column:seller_amount;type:bigint(20) not null;default:0;comment:卖家可得金额"`
	ShareUserId       uint    `json:"share_user_id" gorm:"column:share_user_id;type:int(10) unsigned not null;default:0;index"`                // 分享者
	ShareParentUserId uint    `json:"share_parent_user_id" gorm:"column:share_parent_user_id;type:int(10) unsigned not null;default:0;index"`  // 分享者的上级
	ShareAmount       int64   `json:"share_amount" gorm:"column:share_amount;type:bigint(20) not null;default:0;comment:分销可得金额"`               // 分销可得金额
	ShareParentAmount int64   `json:"share_parent_amount" gorm:"column:share_parent_amount;type:bigint(20) not null;default:0;comment:奖励金，上级"` // 分销可得金额
	ExpressCompany    string  `json:"express_company" gorm:"column:express_company;type:varchar(100) not null;default:''"`                     // 快递公司
	TrackingNumber    string  `json:"tracking_number" gorm:"column:tracking_number;type:varchar(100) not null;default:''"`                     // 快递单号
	InvoicePath       string  `json:"invoice_path" gorm:"column:invoice_path;type:varchar(100) not null;default:''"`                           //
	// RecycledAt 为回收站软删时间，0 表示未删除。不用 gorm.DeletedAt，
	// 也不叫 deleted_at（迁移清领会删掉所有模型的 deleted_at 列）：
	// 它会给所有查询自动加条件，导致登录/注册查重看不到软删账号，无法「禁重注册」。
	RecycledAt int64 `json:"recycled_at" gorm:"column:recycled_at;type:bigint(20) not null;default:0;index:idx_recycled_at"`

	// 访问归因（P1 §5.3）：下单成功后由服务端按请求 Cookie/_aq 标识关联的最近事件解析写入。
	VisitorHash  string `json:"visitor_hash" gorm:"column:visitor_hash;type:char(64) not null;default:''"`
	SessionId    string `json:"session_id" gorm:"column:session_id;type:varchar(64) not null;default:''"`
	ClickId      string `json:"click_id" gorm:"column:click_id;type:varchar(1024) not null;default:''"`
	LandingUrl   string `json:"landing_url" gorm:"column:landing_url;type:varchar(1000) not null;default:''"`
	UtmJson      string `json:"utm_json" gorm:"column:utm_json;type:text"`
	ConsentState string `json:"consent_state" gorm:"column:consent_state;type:varchar(16) not null;default:''"`

	OrderAddress  *OrderAddress        `json:"order_address,omitempty" gorm:"-"`
	User          *User                `json:"user" gorm:"-"`
	ShareUser     *User                `json:"share_user,omitempty" gorm:"-"`
	ParentUser    *User                `json:"parent_user,omitempty" gorm:"-"`
	IsUpdated     int                  `json:"is_updated" gorm:"-"`
	Details       []*OrderDetail       `json:"details" gorm:"-"`
	Services      []*OrderServiceAddon `json:"services" gorm:"-"`
	CustomFormUrl string               `json:"custom_form_url" gorm:"-"` // 需要填写表单的时候，返回这个字段
}

func (o *Order) AfterCreate(tx *gorm.DB) (err error) {
	if o.OrderId == "" {
		tmp := fmt.Sprintf("%04d", o.Id)
		o.OrderId = time.Now().Format("20060102150405") + tmp[len(tmp)-4:]
		err = tx.Model(o).UpdateColumn("order_id", o.OrderId).Error
		if err != nil {
			return err
		}
	}
	return
}

type OrderDetail struct {
	Id            uint                 `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime   int64                `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime   int64                `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	OrderId       string               `json:"order_id" gorm:"column:order_id;type:varchar(36) not null;default:'';index"`
	UserId        uint                 `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index"`
	GoodsId       int64                `json:"goods_id" gorm:"column:goods_id;type:bigint(20) not null;index"`
	GoodsSkuId    int64                `json:"goods_sku_id" gorm:"column:goods_sku_id;type:bigint(20) not null;default:0;index"`
	Price         int64                `json:"price" gorm:"column:price;type:bigint(20) not null;default:0"`
	OriginPrice   int64                `json:"origin_price" gorm:"column:origin_price;type:bigint(20) not null;default:0"`
	Amount        int64                `json:"amount" gorm:"column:amount;type:bigint(20) not null;default:0"` // 实际支付的金额，用于退款的时候进行退款操作
	OriginAmount  int64                `json:"origin_amount" gorm:"column:origin_amount;type:bigint(20) not null;default:0"`
	Quantity      int                  `json:"quantity" gorm:"column:quantity;type:int(10) not null;default:0"`
	Weight        float64              `json:"weight" gorm:"column:weight;type:decimal(12,6) not null;default:0.000000;comment:商品重量(kg)"`
	Volume        float64              `json:"volume" gorm:"column:volume;type:decimal(12,6) not null;default:0.000000;comment:商品总体积(m³)"`
	Status        int                  `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0"`
	OrderExtra    ExtraData            `json:"order_extra,omitempty" gorm:"column:order_extra;type:longtext default null"` // 订单自定义字段
	SkuValues     ArchiveOptionValues  `json:"sku_values" gorm:"column:sku_values;type:text default null"`                 // SKU 组合字段
	Goods         *Archive             `json:"goods" gorm:"-"`
	GoodsSku      *ArchiveSku          `json:"goods_sku" gorm:"-"`
	Group         *UserGroup           `json:"group" gorm:"-"`
	Communication *CommunicationOrder  `json:"communication_order,omitempty" gorm:"-"`
	OrderFields   []config.CustomField `json:"order_fields" gorm:"-"`
}

type OrderOptionStock struct {
	Id            uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	OrderId       string `json:"order_id" gorm:"column:order_id;type:varchar(36) not null;default:'';index"`
	OrderDetailId uint   `json:"order_detail_id" gorm:"column:order_detail_id;type:int(10) unsigned not null;default:0;index"`
	OptionValueId int64  `json:"option_value_id" gorm:"column:option_value_id;type:int(10) unsigned not null;default:0;index"`
	Quantity      int    `json:"quantity" gorm:"column:quantity;type:int(10) not null;default:0"`
}

type OrderAddress struct {
	Id           uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime  int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime  int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	UserId       uint   `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index"`
	Name         string `json:"name" gorm:"column:name;type:varchar(64) not null;default:''"`
	LastName     string `json:"last_name" gorm:"column:last_name;type:varchar(64) not null;default:''"`
	Phone        string `json:"phone" gorm:"column:phone;type:varchar(20) not null;default:'';index"`
	Email        string `json:"email" gorm:"column:email;type:varchar(100) not null;default:''"`
	Province     string `json:"province" gorm:"column:province;type:varchar(100) not null;default:''"`
	ProvinceCode string `json:"province_code" gorm:"column:province_code;type:varchar(100) not null;default:''"`
	City         string `json:"city" gorm:"column:city;type:varchar(100) not null;default:''"`
	Town         string `json:"town" gorm:"column:town;type:varchar(100) not null;default:''"`
	Country      string `json:"country" gorm:"column:country;type:varchar(100) not null;default:''"`
	CountryCode  string `json:"country_code" gorm:"column:country_code;type:varchar(100) not null;default:''"`
	AddressInfo  string `json:"address_info" gorm:"column:address_info;type:varchar(255) not null;default:''"`
	Company      string `json:"company" gorm:"column:company;type:varchar(250) not null;default:''"`
	Postcode     string `json:"postcode" gorm:"column:postcode;type:varchar(36) not null;default:''"`
	Status       int    `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0"`
}

// OrderRefund 退款记录
type OrderRefund struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	RefundId    string `json:"refund_id" gorm:"column:refund_id;type:varchar(36) not null;unique"`
	OrderId     string `json:"order_id" gorm:"column:order_id;type:varchar(36) not null"`
	DetailId    uint   `json:"detail_id" gorm:"column:detail_id;type:int(10) not null;default:0"`
	UserId      uint   `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index"`
	Amount      int64  `json:"amount" gorm:"column:amount;type:bigint(20) not null;default:0;index;comment:'退款金额'"`
	RefundTime  int64  `json:"refund_time" gorm:"column:refund_time;type:bigint(20) not null;default:0;comment:支付时间"` //该子订单支付时间
	Status      int    `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0"`
	ErrorTimes  int    `json:"error_times" gorm:"column:error_times;type:int(10) not null;default:0"` // 执行错误次数
	LastTime    int64  `json:"last_time" gorm:"column:last_time;type:bigint(20) not null;default:0"`  // 上次执行时间
	Remark      string `json:"remark" gorm:"column:remark;type:varchar(255) default null"`            //备注
	// TerraceId 网关侧的退款单号（PayPal 的 /v2/payments/refunds/{refund_id}）。
	// PayPal 退款可能是 PENDING，只有拿到这个 id 才能回查「最终退了没有」；
	// 留空表示还没向网关发起，或网关没有返回退款单号。
	TerraceId string `json:"terrace_id" gorm:"column:terrace_id;type:varchar(64) not null;default:''"`
}

func (o *OrderRefund) AfterCreate(tx *gorm.DB) (err error) {
	if o.RefundId == "" {
		tmp := fmt.Sprintf("%04d", o.Id)
		o.RefundId = time.Now().Format("20060102150405") + tmp[len(tmp)-4:]
		err = tx.Model(o).UpdateColumn("refund_id", o.RefundId).Error
		if err != nil {
			return err
		}
	}
	return
}

type Payment struct {
	Id               uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime      int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime      int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	PaymentId        string `json:"payment_id" gorm:"column:payment_id;type:varchar(36) not null;unique"`
	TerraceId        string `json:"terrace_id" gorm:"column:terrace_id;type:varchar(64) not null;index"` //交易id，服务商返回
	UserId           uint   `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index"`
	OrderId          string `json:"order_id" gorm:"column:order_id;type:varchar(36) not null;index"` //订单id
	Amount           int64  `json:"amount" gorm:"column:amount;type:bigint(20) not null;default:0;comment:'支付总价'"`
	Status           int    `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0"`                      //支付状态
	PaymentAccountId int64  `json:"payment_account_id" gorm:"column:payment_account_id;type:int(10) not null;default:0"` // 支付账号id
	PayWay           string `json:"pay_way" gorm:"column:pay_way;type:varchar(32) not null;default:'';index"`            // 支付方式
	PaidTime         int64  `json:"paid_time" gorm:"column:paid_time;type:bigint(20) not null;default:0;comment:支付时间"`   //该订单支付时间
	Remark           string `json:"remark" gorm:"column:remark;type:varchar(255) default null"`                          //备注
	BuyerId          string `json:"buyer_id" gorm:"column:buyer_id;type:varchar(64) not null;default:''"`                //用户标识
	BuyerInfo        string `json:"buyer_info" gorm:"column:buyer_info;type:varchar(255) not null;default:''"`           //买家信息，PayPal有返回
	// CaptureId 网关侧的「扣款凭证」id。PayPal 的 terrace_id 存的是下单时的 order id，
	// 而退款接口 /v2/payments/captures/{capture_id}/refund 只认 capture id——
	// 拿 order id 去退会得到 "The specified resource does not exist"。
	CaptureId string `json:"capture_id" gorm:"column:capture_id;type:varchar(64) not null;default:''"`
}

func (p *Payment) AfterCreate(tx *gorm.DB) (err error) {
	if p.PaymentId == "" {
		tmp := fmt.Sprintf("%04d", p.Id)
		p.PaymentId = time.Now().Format("20060102150405") + tmp[len(tmp)-4:]
		err = tx.Model(p).UpdateColumn("payment_id", p.PaymentId).Error
		if err != nil {
			return err
		}
	}
	return
}
