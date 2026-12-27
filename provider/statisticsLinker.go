package provider

import (
	"html"
	"strconv"
	"strings"
	"time"

	"kandaoni.com/anqicms/config"
)

// ============================================================================
// P3 跨域名跟踪（linker + cookie Domain 作用域）
//
// 形态（对齐 GA `_gl` / Matomo linker）：
//   - 出站：点击到 LinkerDomains 命中的链接时追加 `_aq_link=v1.<visitorId>.<exp>.<sig>`；
//   - 入站：页面加载解析 `_aq_link`，校验通过后接管 visitorId（写 _aq_id cookie）。
//
// 安全边界：token 签名用**派生 key** `statHMAC(site_secret, "linker-key")` 的前 16 位，
// 不是 site_secret 本身；泄漏该 key 只能伪造 linker 身份（污染统计），不能反推
// site_secret、伪造 ip_hash / 回传签名。visitorId 本身即假名标识，威胁模型与 GA 一致。
// ============================================================================

const (
	// StatLinkerParamName 是跨域链接携带的查询参数名。
	StatLinkerParamName = "_aq_link"
	// statLinkerVersion 是 token 版本前缀。
	statLinkerVersion = "v1"
	// statLinkerTTL 是 token 有效期（5 分钟，够跳转即可，降低重放窗口）。
	statLinkerTTL = 5 * time.Minute
)

// StatLinkerPublicKey 从站点密钥派生公开签名 key（烘焙进页面属性，非密钥本身）。
func StatLinkerPublicKey(secret string) string {
	if secret == "" {
		return ""
	}
	mac := statHMAC(secret, "linker-key")
	if len(mac) > 16 {
		return mac[:16]
	}
	return mac
}

// statLinkerHash 是 djb2 哈希（与 tracker JS 内实现一致），返回 8 位 hex。
func statLinkerHash(key, payload string) string {
	h := uint32(5381)
	s := key + "|" + payload
	for i := 0; i < len(s); i++ {
		h = ((h << 5) + h + uint32(s[i])) & 0xffffffff
	}
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 8)
	for i := 7; i >= 0; i-- {
		out[i] = hexdigits[h&0xf]
		h >>= 4
	}
	return string(out)
}

// BuildStatLinkerToken 生成跨域 linker token（纯函数）。
// 格式：v1.<visitorId>.<expUnixMs>.<sig8>。
func BuildStatLinkerToken(publicKey, visitorId string, now time.Time) string {
	visitorId = statTruncateRunes(strings.TrimSpace(visitorId), 64)
	if publicKey == "" || visitorId == "" {
		return ""
	}
	exp := now.Add(statLinkerTTL).UnixMilli()
	payload := visitorId + "." + strconv.FormatInt(exp, 10)
	sig := statLinkerHash(publicKey, payload)
	return statLinkerVersion + "." + payload + "." + sig
}

// ParseStatLinkerToken 校验并解析 linker token（纯函数）。
// 校验失败返回空串；成功返回 visitorId。
func ParseStatLinkerToken(publicKey, token string, now time.Time) string {
	token = strings.TrimSpace(token)
	if publicKey == "" || token == "" {
		return ""
	}
	parts := strings.Split(token, ".")
	// v1.<visitorId>.<exp>.<sig>
	if len(parts) != 4 || parts[0] != statLinkerVersion {
		return ""
	}
	visitorId := statTruncateRunes(parts[1], 64)
	if visitorId == "" {
		return ""
	}
	exp, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return ""
	}
	if now.UnixMilli() > exp {
		return ""
	}
	payload := visitorId + "." + parts[2]
	if statLinkerHash(publicKey, payload) != parts[3] {
		return ""
	}
	return visitorId
}

// StatLinkerDomains 返回启用跨域链接装饰的域名列表（已归一化）。
func (w *Website) StatLinkerDomains() []string {
	cfg := w.GetStatisticSetting()
	if cfg == nil {
		return nil
	}
	return cfg.LinkerDomains
}

// StatCookieDomain 返回 _aq_* cookie 的 Domain 作用域（空 = host-only）。
func (w *Website) StatCookieDomain() string {
	cfg := w.GetStatisticSetting()
	if cfg == nil {
		return ""
	}
	return cfg.CookieDomain
}

// StatLinkerAttrValue 返回烘焙进 tracker script 的公开签名 key（空 = 未启用）。
func (w *Website) StatLinkerAttrValue() string {
	cfg := w.GetStatisticSetting()
	if cfg == nil || len(cfg.LinkerDomains) == 0 {
		return ""
	}
	return StatLinkerPublicKey(w.EnsureStatisticSecret())
}

// buildStatLinkerAttrs 组装 tracker script 的跨域属性（供 view/django.go 使用）。
// 返回空串表示未启用跨域；已启用时返回 ' data-linker-...="..."' 拼接串。
// 属性值一律 html.EscapeString（与 BuildStatBannerAttrs 同一防线），
// 防止配置值闭合属性引号形成页面 XSS；cookie Domain 另做字符集校验
// （config.StatValidCookieDomain，与保存侧 Normalize 同一规则）。
func BuildStatLinkerAttrs(w *Website) string {
	if w == nil {
		return ""
	}
	cfg := w.GetStatisticSetting()
	if cfg == nil {
		return ""
	}
	var b strings.Builder
	if len(cfg.LinkerDomains) > 0 {
		b.WriteString(" data-linker-domains=\"")
		b.WriteString(html.EscapeString(strings.Join(cfg.LinkerDomains, ",")))
		b.WriteString("\"")
		if key := w.StatLinkerAttrValue(); key != "" {
			b.WriteString(" data-linker-key=\"")
			b.WriteString(html.EscapeString(key))
			b.WriteString("\"")
		}
	}
	if cfg.CookieDomain != "" && config.StatValidCookieDomain(cfg.CookieDomain) {
		b.WriteString(" data-cookie-domain=\"")
		b.WriteString(html.EscapeString(cfg.CookieDomain))
		b.WriteString("\"")
	}
	return b.String()
}

// StatBannerAttrs 组装横幅管理属性（P3 完整横幅管理）。
// 只在 ConsentBanner 开启时下发按钮/标题/政策链接等可配字段。
func BuildStatBannerAttrs(cfg *config.PluginStatisticConfig) string {
	if cfg == nil || !cfg.ConsentBanner {
		return ""
	}
	var b strings.Builder
	if cfg.ConsentBannerTitle != "" {
		b.WriteString(" data-consent-banner-title=\"")
		b.WriteString(html.EscapeString(cfg.ConsentBannerTitle))
		b.WriteString("\"")
	}
	if cfg.ConsentBannerAcceptText != "" {
		b.WriteString(" data-consent-banner-accept=\"")
		b.WriteString(html.EscapeString(cfg.ConsentBannerAcceptText))
		b.WriteString("\"")
	}
	if cfg.ConsentBannerDenyText != "" {
		b.WriteString(" data-consent-banner-deny=\"")
		b.WriteString(html.EscapeString(cfg.ConsentBannerDenyText))
		b.WriteString("\"")
	}
	if cfg.ConsentBannerPolicyUrl != "" && config.StatValidPolicyURL(cfg.ConsentBannerPolicyUrl) {
		b.WriteString(" data-consent-banner-policy-url=\"")
		b.WriteString(html.EscapeString(cfg.ConsentBannerPolicyUrl))
		b.WriteString("\"")
	}
	if cfg.ConsentBannerPolicyText != "" {
		b.WriteString(" data-consent-banner-policy-text=\"")
		b.WriteString(html.EscapeString(cfg.ConsentBannerPolicyText))
		b.WriteString("\"")
	}
	if cfg.ConsentBannerPosition == config.StatisticConsentBannerPositionTop {
		b.WriteString(" data-consent-banner-position=\"top\"")
	}
	return b.String()
}
