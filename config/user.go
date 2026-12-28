package config

type PluginUserConfig struct {
	Fields             []*CustomField `json:"fields"`               // 用户扩展字段列表。
	DefaultGroupId     uint           `json:"default_group_id"`     // 默认用户组 ID。
	DefaultStatus      string         `json:"default_status"`       // 默认正常，pending=待审核，blocked=禁止
	RequireEmailVerify bool           `json:"require_email_verify"` // 未验证邮箱禁止登录/下单（默认关闭）
	EmailUniqueLogin   bool           `json:"email_unique_login"`   // 允许用户名重复，邮箱作为唯一登录标识并强制邮箱登录（默认关闭）
	RegisterIntegral   int64          `json:"register_integral"`    // 新用户注册赠送积分数量，0 表示不赠送
	IntegralMax        int64          `json:"integral_max"`         // 用户积分余额上限，0 表示不限制（仅限制非充值来源的正数增加）
	IntegralExpireDays int64          `json:"integral_expire_days"` // 积分有效期天数，0 表示永不过期（自最近一次获得积分起算）

	// 注册协议（G#6）：协议只绑定单页（categories.type=3）。
	RegisterAgreementOpen    bool   `json:"register_agreement_open"`    // 注册时是否必须勾选同意协议（默认关闭）
	RegisterAgreementPageId  uint   `json:"register_agreement_page_id"` // 协议绑定的单页 ID（categories.id，type=3）
	RegisterAgreementVersion string `json:"register_agreement_version"` // 协议版本号（手填；留空时回退 page:{id}:{updated_time}）
}

func (p *PluginUserConfig) GetDefaultStatus() int {
	switch p.DefaultStatus {
	case "pending":
		return 0
	case "blocked":
		return -1
	default:
		return 1
	}
}

type PluginGoogleAuthConfig struct {
	RedirectUrl  string `json:"redirect_url"`   // 登录成功后跳转的URL
	ClientId     string `json:"client_id"`      // 谷歌应用
	ClientSecret string `json:"client_secret"`  // 谷歌应用密钥
	PlacesApiKey string `json:"places_api_key"` // Google Places 地址补全 API Key（商城收货地址）
}
