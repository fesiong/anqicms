package config

import (
	"net/url"
	"strings"
)

// 广告转化归因与回传（P2）相关常量。
//
// 设计参照 doc/DEEP_RESEARCH_广告咨询转化归因.md §5.2 与 §8：
//   - 触点 conversion_touch、归因结果 conversion_attribution、回传账本 conversion_postback、
//     同意记录 conversion_consent 四张新表 + 既有 stat_event 合并承载转化事件；
//   - 平台回传 token 只在服务端保存，GET 设置接口以掩码回显（ConversionSecretMask），
//     POST 回传掩码/空值表示沿用真值；
//   - 所有回传异步排队（conversion_postback），采集/表单请求内绝不直连平台 API。
const (
	// ConversionSecretMask 是平台回传 token 的回显哨兵（与存储凭据一致）。
	ConversionSecretMask = "******"

	// 归因模型。
	ConversionModelLastClick  = "last_click"
	ConversionModelFirstClick = "first_click"

	// 内部转化事件名（与 stat_event.event_name / 导出/报表口径一致）。
	ConversionEventGenerateLead   = "generate_lead"
	ConversionEventQualifyLead    = "qualify_lead"
	ConversionEventDisqualifyLead = "disqualify_lead"
	ConversionEventOrderSubmit    = "order_submit"

	// 平台标识（conversion_touch.platform / conversion_postback.platform）。
	ConversionPlatformGoogle    = "google"    // Google Ads（Data Manager API events.ingest）
	ConversionPlatformMeta      = "meta"      // Meta Conversions API
	ConversionPlatformTikTok    = "tiktok"    // TikTok Events API
	ConversionPlatformMicrosoft = "microsoft" // Microsoft Ads Conversions API
	ConversionPlatformLinkedIn  = "linkedin"  // LinkedIn Conversions API
	ConversionPlatformBaidu     = "baidu"     // 百度推广转化回传（国内兼容层）
	ConversionPlatformOcean     = "ocean"     // 巨量引擎转化回传（国内兼容层）
	ConversionPlatformTencent   = "tencent"   // 腾讯广告转化回传（国内兼容层）

	// 回传账本状态机：hold（等待反垃圾/审核）→ pending → sending → success / dead / cancelled。
	// skipped 表示按同意门控或平台规则不派发（保留审计记录，worker 不处理）。
	ConversionPostbackHold      = "hold"
	ConversionPostbackPending   = "pending"
	ConversionPostbackSending   = "sending"
	ConversionPostbackSuccess   = "success"
	ConversionPostbackDead      = "dead"
	ConversionPostbackCancelled = "cancelled"
	ConversionPostbackSkipped   = "skipped"

	// 归因结果对外状态（conversion_attribution.reconciled_status）。
	ConversionStatusPending      = "pending"      // 待派发/等待审核
	ConversionStatusSent         = "sent"         // 全部平台回传成功（或无需回传）
	ConversionStatusFailed       = "failed"       // 存在死信
	ConversionStatusSkipped      = "skipped"      // 同意门控/平台未启用
	ConversionStatusCancelled    = "cancelled"    // 反垃圾拦截/撤回
	ConversionStatusDisqualified = "disqualified" // 人工标记无效
)

// ConversionPlatformNames 是受支持平台的规范顺序（写入/展示/遍历统一用这一份）。
var ConversionPlatformNames = []string{
	ConversionPlatformGoogle,
	ConversionPlatformMeta,
	ConversionPlatformTikTok,
	ConversionPlatformMicrosoft,
	ConversionPlatformLinkedIn,
	ConversionPlatformBaidu,
	ConversionPlatformOcean,
	ConversionPlatformTencent,
}

// IsConversionPlatform 判断平台名是否受支持。
func IsConversionPlatform(name string) bool {
	for _, item := range ConversionPlatformNames {
		if item == name {
			return true
		}
	}
	return false
}

// ConversionPlatformConfig 是单个广告平台的回传配置。
//
//   - Endpoint 留空使用适配器内置默认端点；自建代理/测试时可覆盖（必须 http/https）；
//   - AccountId 语义按平台：Meta Pixel ID / TikTok Pixel Code / Microsoft UET Tag ID /
//     LinkedIn Account ID / 百度 token 对应的账户（部分平台放 Extra）；
//   - Token 只存服务端、不回显真值（掩码哨兵）；
//   - Extra 放平台特有条带：如 google 的 conversion_action / data_set_id，
//     linkedin 的 conversion_rule_id，baidu 的 new_type，tencent 的 action_set_id，
//     ocean 的 advertiser_id，meta 的 test_event_code / send_hashed_contact 等。
type ConversionPlatformConfig struct {
	Enabled   bool              `json:"enabled"`
	Endpoint  string            `json:"endpoint"`
	AccountId string            `json:"account_id"`
	Token     string            `json:"token"`
	Extra     map[string]string `json:"extra,omitempty"`
}

// PluginConversionConfig 是站点级「广告转化归因与回传」配置（settings key = "conversion"）。
//
// 默认关闭（Open=false）：开启并配置平台后才记录触点、物化归因、派发回传。
// 开关与默认值在 Normalize 中统一兜底，旧站点首次读取即为安全默认。
type PluginConversionConfig struct {
	// Open 是转化归因总开关：关闭时不记录跨站触点、不物化归因、不派发回传。
	Open bool `json:"open"`
	// AttributionModel：last_click（默认，末次触点）/ first_click（首触）。
	AttributionModel string `json:"attribution_model"`
	// AttributionWindowDays 是触点回溯窗口（天），默认 30，范围 1-90。
	AttributionWindowDays int `json:"attribution_window_days"`
	// RequireAdConsent 默认 true：只有存在显式同意凭据（同意账本最新一条为
	// granted 且未撤回；仅站点开启 require_consent / require_cookie_consent 时
	// 客户端显式上报的 granted/denied 才入账）才派发平台回传；
	// 未授予同意的转化仅保留站内归因结果，回传记 skipped。
	RequireAdConsent bool `json:"require_ad_consent"`
	// PostbackEnabled 是平台回传总开关（关掉后归因结果仍物化，但不出队）。
	PostbackEnabled bool `json:"postback_enabled"`
	// PostbackBatchSize 是 worker 单站点每轮最多处理的回传条数，默认 20，范围 1-100。
	PostbackBatchSize int `json:"postback_batch_size"`
	// PostbackMaxAttempts 是单条回传最大尝试次数，超过进 dead（默认 8，范围 1-20）。
	PostbackMaxAttempts int `json:"postback_max_attempts"`
	// Currency 是回传金额币种（ISO 4217），默认站点 Currency 设置或 USD。
	Currency string `json:"currency"`
	// Platforms 以平台名为 key 保存各平台配置；未出现的平台按关闭处理。
	Platforms map[string]ConversionPlatformConfig `json:"platforms"`
}

// DefaultPluginConversionConfig 返回默认配置（关闭、末次点击、30 天窗口、要求同意）。
func DefaultPluginConversionConfig() *PluginConversionConfig {
	// bool 零值无法区分「未设置」和「显式关闭」：安全默认必须显式给 true，
	// 否则未授予广告同意的转化会被误派发到平台。
	cfg := &PluginConversionConfig{
		RequireAdConsent: true,
	}
	cfg.Normalize()
	return cfg
}

// Normalize 归一化配置并填充默认值（幂等）。
func (c *PluginConversionConfig) Normalize() {
	if c == nil {
		return
	}
	switch c.AttributionModel {
	case ConversionModelFirstClick, ConversionModelLastClick:
	default:
		c.AttributionModel = ConversionModelLastClick
	}
	if c.AttributionWindowDays <= 0 {
		c.AttributionWindowDays = 30
	} else if c.AttributionWindowDays > 90 {
		c.AttributionWindowDays = 90
	}
	if c.PostbackBatchSize <= 0 {
		c.PostbackBatchSize = 20
	} else if c.PostbackBatchSize > 100 {
		c.PostbackBatchSize = 100
	}
	if c.PostbackMaxAttempts <= 0 {
		c.PostbackMaxAttempts = 8
	} else if c.PostbackMaxAttempts > 20 {
		c.PostbackMaxAttempts = 20
	}
	c.Currency = strings.ToUpper(strings.TrimSpace(c.Currency))
	if len(c.Currency) > 8 {
		c.Currency = c.Currency[:8]
	}
	if c.Currency == "" {
		c.Currency = "USD"
	}
	if c.Platforms == nil {
		c.Platforms = map[string]ConversionPlatformConfig{}
	}
	normalized := make(map[string]ConversionPlatformConfig, len(ConversionPlatformNames))
	for _, name := range ConversionPlatformNames {
		p, ok := c.Platforms[name]
		if !ok {
			normalized[name] = ConversionPlatformConfig{}
			continue
		}
		p.Endpoint = strings.TrimSpace(p.Endpoint)
		if p.Endpoint != "" {
			if u, err := url.Parse(p.Endpoint); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				p.Endpoint = ""
			} else {
				p.Endpoint = strings.TrimRight(p.Endpoint, "/")
				if len(p.Endpoint) > 500 {
					p.Endpoint = p.Endpoint[:500]
				}
			}
		}
		p.AccountId = trimConversionField(p.AccountId, 255)
		p.Token = trimConversionField(p.Token, 4096)
		if len(p.Extra) > 0 {
			extra := make(map[string]string, len(p.Extra))
			for k, v := range p.Extra {
				k = strings.TrimSpace(strings.ToLower(k))
				if k == "" {
					continue
				}
				v = trimConversionField(v, 1024)
				if v == "" {
					continue
				}
				extra[k] = v
			}
			if len(extra) == 0 {
				p.Extra = nil
			} else {
				p.Extra = extra
			}
		} else {
			p.Extra = nil
		}
		normalized[name] = p
	}
	c.Platforms = normalized
}

func trimConversionField(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = s[:max]
	}
	return s
}

// MaskConversionSecrets 返回配置副本，把所有平台 token 以哨兵回显（空值保持空）。
// 不修改原对象，且复制 Platforms map，避免调用方拿副本改到共享配置。
func MaskConversionSecrets(cfg PluginConversionConfig) PluginConversionConfig {
	out := cfg
	out.Platforms = make(map[string]ConversionPlatformConfig, len(cfg.Platforms))
	for k, v := range cfg.Platforms {
		if v.Token != "" {
			v.Token = ConversionSecretMask
		}
		if len(v.Extra) > 0 {
			extra := make(map[string]string, len(v.Extra))
			for ek, ev := range v.Extra {
				extra[ek] = ev
			}
			v.Extra = extra
		}
		out.Platforms[k] = v
	}
	return out
}

// DeepCopy 返回配置的深拷贝（Platforms 与 Extra 独立分配）。
func (c *PluginConversionConfig) DeepCopy() *PluginConversionConfig {
	if c == nil {
		return DefaultPluginConversionConfig()
	}
	out := *c
	out.Platforms = make(map[string]ConversionPlatformConfig, len(c.Platforms))
	for k, v := range c.Platforms {
		if len(v.Extra) > 0 {
			extra := make(map[string]string, len(v.Extra))
			for ek, ev := range v.Extra {
				extra[ek] = ev
			}
			v.Extra = extra
		}
		out.Platforms[k] = v
	}
	return &out
}

// ApplyConversionSecretSentinels 用合并前的真值基底回填平台 token。
//
//   - target：合并后的配置（就地修正）；
//   - base：合并前的真值基底（必须是未掩码的那份，不能用合并结果当基底）；
//   - incoming：原始请求体解析结果（判断用户是否真的填了新 token）。
//
// 规则：incoming 平台 token 为哨兵或空串 → 沿用 base 真值；否则用新值。
// 空串沿用旧值意味着要清空 token 应关闭该平台开关（与存储凭据同一约定，避免掩码回传误清空）。
func ApplyConversionSecretSentinels(target, base, incoming *PluginConversionConfig) {
	if target == nil || base == nil || incoming == nil {
		return
	}
	if target.Platforms == nil {
		target.Platforms = map[string]ConversionPlatformConfig{}
	}
	for _, name := range ConversionPlatformNames {
		baseCfg := base.Platforms[name]
		inCfg, inOK := incoming.Platforms[name]
		targetCfg := target.Platforms[name]
		token := ""
		if inOK {
			token = strings.TrimSpace(inCfg.Token)
		}
		if token == "" || token == ConversionSecretMask {
			token = baseCfg.Token
		}
		if token == "" {
			token = targetCfg.Token
		}
		if token == ConversionSecretMask {
			// 基底本身也不该带哨兵；万一出现宁可不存哨兵，避免「保存成功但回传 401」。
			token = ""
		}
		targetCfg.Token = token
		target.Platforms[name] = targetCfg
	}
}
