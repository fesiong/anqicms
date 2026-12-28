package request

import (
	"kandaoni.com/anqicms/model"
)

// UserRequest 用户保存请求。
//
// 字段用指针表达「未传」与「显式传了零值」的区别，理由与 request.Archive 相同：
// Go 的零值让 `status=0`（待审核）与 `status=-1`（禁用）无法与「没这个字段」区分，
// 而 SaveUser 又靠「零值=没传」判断要不要写库，结果就是这两个状态永远写不进去。
//
// 语义约定：
//   - 指针为 nil      → 未传，保持库里的原值（PATCH 语义）
//   - 指针非 nil      → 显式写入，含 0 / false / 空串（可用于清空或置零）
//   - UpdateAll=true  → 未传的指针按零值处理（表单全量覆盖语义）
//
// 例外（保留值类型，破坏这些语义就是 bug）：
//   - Id / UpdateAll / Partial：控制位，不是业务字段。
//   - UserName：新建时必填（空名会让「按用户名登录」串号），空串只有「没传」一种解释。
//   - Password：空串的语义是「不改密码」，绝不能解释成「把密码清空」。
//   - Extra：map，nil 已能表达「未传」。
type UserRequest struct {
	Id             uint    `json:"id"`               // 用户 ID
	UserName       string  `json:"user_name"`        // 用户名
	RealName       *string `json:"real_name"`        // 真实姓名
	FirstName      *string `json:"first_name"`       // First Name
	LastName       *string `json:"last_name"`        // Last Name
	Birthday       *int64  `json:"birthday"`         // 生日（时间戳）
	AvatarURL      *string `json:"avatar_url"`       // 用户头像地址
	Introduce      *string `json:"introduce"`        // 用户简介
	JobTitle       *string `json:"job_title"`        // 用户职务（仅后台可写；结构化数据 author.jobTitle 用）
	Credentials    *string `json:"credentials"`      // 资质，每行一条（仅后台可写；结构化数据 author.hasCredential 用）
	SocialProfiles *string `json:"social_profiles"`  // 社交账号，每行一个 URL（仅后台可写；结构化数据 author.sameAs 用）
	Remark         *string `json:"remark"`           // 后台备注（仅后台可写，用于管理员核对用户；前台不展示）
	Phone          *string `json:"phone"`            // 手机号
	PhoneCountry   *string `json:"phone_country"`    // 手机区号，未传不改（否则编辑资料会静默重置成 86）
	Email          *string `json:"email"`            // 邮箱
	GroupId        *uint   `json:"group_id"`         // 用户组 ID
	Status         *int    `json:"status"`           // 用户状态：0=待审核，1=正常，-1=禁用
	Balance        *int64  `json:"balance" ast:"-"`  // 余额不在这里写，走 PluginUserChangeBalance，保留字段仅为兼容旧请求体
	Integral       *int64  `json:"integral" ast:"-"` // 积分不在这里写，走 PluginUserChangeIntegral，保留字段仅为兼容旧请求体
	IsRetailer     *int    `json:"is_retailer"`      // 是否是分销员
	ParentId       *uint   `json:"parent_id"`        // 上级用户 ID
	Password       string  `json:"password"`         // 用户密码，需更新密码时传递
	InviteCode     *string `json:"invite_code"`      // 邀请码
	ExpireTime     *int64  `json:"expire_time"`      // 用户组过期时间（一般用于VIP过期）
	UpdateAll      bool    `json:"update_all" ast:"-"`
	// Partial 走 PATCH 语义：只覆盖显式传入的字段，未传的一律保持原值。
	// 与 UpdateAll 互为反向开关，且优先——控制器用 req.UpdateAll = !req.Partial 归一。
	Partial bool `json:"partial" ast:"-"`

	Extra map[string]interface{} `json:"extra"` // 用户的扩展字段内容
}

type UserDeleteRequest struct {
	Id uint `json:"id"` // 用户 ID
}

type RetailerRequest struct {
	Id       uint   `json:"id"`        // 用户 ID
	RealName string `json:"real_name"` // 真实姓名
}

type RetailerApplyRequest struct {
	Id         uint `json:"id"`          // 用户 ID
	IsRetailer int  `json:"is_retailer"` // 是否成为分销员：0=否，1=是
}

type UserPasswordRequest struct {
	OldPassword string `json:"old_password"`
	Password    string `json:"password"`

	Email string `json:"email"`
	Token string `json:"token"`
	Code  string `json:"code"`
}

// UserGroupRequest 用户组保存请求。
//
// 指针语义同 UserRequest：Status 的 0 是合法业务值（停用），Level 的 0 也是（最低等级），
// 用值类型就永远写不进去——SaveUserGroupInfo 原本甚至硬编码 Status: 1，
// 等于用户组一旦创建就无法停用。
//
// PublishCategoryIds（可投稿栏目）同样必须是指针，而且是最容易被改坏的一个：
//
//	nil     —— 不改动现有授权
//	空数组  —— 清空授权，该用户组从此不能在前台投稿
//	非空    —— 全量替换（前端表单提交走这条）
//
// 改成值类型会把「没传」和「传了空」混成一件事，于是所有没带这个字段的调用
// （AI / 老前端 / 第三方集成）都会在保存用户组时顺手抹掉管理员配好的授权。
type UserGroupRequest struct {
	Id                 uint                    `json:"id"`                   // 用户组 ID
	Title              *string                 `json:"title"`                // 用户组名称
	Description        *string                 `json:"description"`          // 用户组介绍
	Level              *int                    `json:"level"`                // group level：0,1,2,3...
	Price              *int64                  `json:"price"`                // 用户组售价，单位：分，用于VIP
	Status             *int                    `json:"status"`               // 用户组状态：0=停用，1=启用
	Setting            *model.UserGroupSetting `json:"setting"`              //用户组配置
	PublishCategoryIds *[]uint                 `json:"publish_category_ids"` // 可投稿栏目 ID 列表（空数组=清空授权）
	UpdateAll          bool                    `json:"update_all" ast:"-"`   // 全量覆盖：未传字段按零值写入
	Partial            bool                    `json:"partial" ast:"-"`      // PATCH：只写显式传入的字段
}

type UserGroupDeleteRequest struct {
	Id uint `json:"id"` // 用户组 ID
}

// UserEmailCodeRequest 发送改绑邮箱验证码请求（POST /api/user/email/code）。
type UserEmailCodeRequest struct {
	Email string `json:"email"` // 新邮箱地址
}

// UserEmailConfirmRequest 确认改绑邮箱请求（POST /api/user/email/confirm）。
type UserEmailConfirmRequest struct {
	Email string `json:"email"` // 新邮箱地址
	Code  string `json:"code"`  // 新邮箱收到的验证码
}

type ApiRegisterRequest struct {
	InviteId      uint   `json:"invite_id"` // 邀请用户ID
	UserName      string `json:"user_name"`
	FirstName     string `json:"first_name"`
	LastName      string `json:"last_name"`
	Password      string `json:"password"`
	RealName      string `json:"real_name"`
	AvatarURL     string `json:"avatar_url"`
	Birthday      int64  `json:"birthday"`
	Introduce     string `json:"introduce"`
	Email         string `json:"email"`
	Phone         string `json:"phone"`
	PhoneCountry  string `json:"phone_country"`
	CaptchaId     string `json:"captcha_id"`
	Captcha       string `json:"captcha"`
	Code          string `json:"code"`  // 本期真正承载短信验证码（register 场景，规格 §7.1）
	State         string `json:"state"` // 注册状态
	ResetPassword bool   `json:"reset_password"`
	AgreeTerms    bool   `json:"agree_terms"` // 是否同意注册协议（开启协议开关时必填 true）

	Extra map[string]interface{} `json:"extra"`

	// PhoneNormalized 是内部标记，绝不由前台 JSON 绑定（R85，tag 必须忽略 JSON）。
	// LoginViaSms 在 sms.NormalizePhone 成功后置 true；RegisterUser 仅在此为 true
	// 时跳过历史 VerifyCellphoneFormat 老正则——该老正则只服务邮箱/密码注册路径，
	// 会误拒国际本地号，而规格 §6.2 六道闸门已由 sms.NormalizePhone 严格校验。
	PhoneNormalized bool `json:"-"`
	// AgreedTermsAt / AgreedTermsVersion 为内部字段（json:"-"）：由 ApiRegister 在协议校验通过后写入，
	// 其它入口（短信登录自动注册等）不写同意记录。
	AgreedTermsAt      int64  `json:"-"`
	AgreedTermsVersion string `json:"-"`
	// PhoneVerified 是内部标记（json:"-"）：仅当注册请求的手机号已通过短信验证码校验
	// （短信登录自动注册，或开启短信渠道的注册接口验码成功后）才由服务端置 true。
	PhoneVerified bool `json:"-"`
}

type ApiLoginRequest struct {
	InviteId      uint   `json:"invite_id"` // 邀请用户ID
	Code          string `json:"code"`      // 本期真正承载短信验证码（sms 平台登录，规格 §7.1）
	AnonymousCode string `json:"anonymousCode"`
	Platform      string `json:"platform"`
	Avatar        string `json:"avatar"`
	NickName      string `json:"nick_name"`
	Gender        uint   `json:"gender"`
	Province      string `json:"province"`
	City          string `json:"city"`
	County        string `json:"county"`
	EncryptedData string `json:"encryptedData"`
	Iv            string `json:"iv"`
	Signature     string `json:"signature"`
	RawData       string `json:"rawData"`
	PhoneCountry  string `json:"phone_country"`

	Remember  bool   `json:"remember"` // keep login state
	UserName  string `json:"user_name"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	Password  string `json:"password"`
	CaptchaId string `json:"captcha_id"`
	Captcha   string `json:"captcha"`
}

type ApiUserBalanceRequest struct {
	UserId uint   `json:"user_id"` // 用户 ID
	Amount int64  `json:"amount"`  // 金额，单位：分
	Remark string `json:"remark"`  // 理由备注
}

// ApiUserIntegralRequest 后台调整用户积分的请求。
type ApiUserIntegralRequest struct {
	UserId uint   `json:"user_id"` // 用户 ID
	Amount int64  `json:"amount"`  // 积分变动值，正数增加，负数扣减
	Remark string `json:"remark"`  // 调整原因
}

// ApiUserIntegralFreezeRequest 后台冻结/解冻用户积分的请求。
type ApiUserIntegralFreezeRequest struct {
	UserId uint   `json:"user_id"` // 用户 ID
	Amount int64  `json:"amount"`  // 冻结积分变动值：正数冻结、负数解冻，不能为 0
	Remark string `json:"remark"`  // 冻结/解冻原因，必填
}

// IntegralLogExportRequest 后台导出用户积分流水的请求。
//
// 筛选语义与 GET /plugin/user/integral/logs 保持一致：
// created_time 为闭区间，0/空值表示不限制。
type IntegralLogExportRequest struct {
	UserId    uint   `json:"user_id"`    // 用户 ID 筛选，0 表示不筛选
	Type      int    `json:"type"`       // 流水类型筛选，0 表示不筛选
	OrderId   string `json:"order_id"`   // 关联订单号精确筛选，空表示不筛选
	StartTime int64  `json:"start_time"` // created_time 下界（含），Unix 秒，0 表示不限
	EndTime   int64  `json:"end_time"`   // created_time 上界（含），Unix 秒，0 表示不限
}
