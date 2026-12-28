package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// 广告转化平台回传适配器与异步 worker（P2，研究文档 §8 P2）。
//
// 所有平台 token 仅从服务端配置读取；表单/采集请求内绝不直连平台 API。
// 请求体只保存规范化 SHA-256 后的联系方式哈希，不保存原始 PII。
// 重试复用同一 event_id，保证平台侧幂等；HTTP 4xx（除 408/429）不重试直接进 dead。

const (
	conversionHTTPTimeout     = 8 * time.Second
	conversionMaxResponseBody = 1000
	conversionStaleSendingAge = 5 * 60
	conversionBackoffBaseSec  = 30
	conversionBackoffMaxSec   = 3600
)

var conversionPostbackHTTPClient = &http.Client{
	Timeout: conversionHTTPTimeout,
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		// 禁止跟随重定向，避免配置被篡改后把带 token 的请求转发到内网/第三方。
		return http.ErrUseLastResponse
	},
}

var (
	conversionEmailRe = regexp.MustCompile(`^[a-z0-9._%+\-]+@[a-z0-9.\-]+\.[a-z]{2,}$`)
	conversionPhoneRe = regexp.MustCompile(`^\+?[0-9]{7,15}$`)

	// 回传账本可能被后台 GET 原样返回，任何平台 token 都不得以明文落库。
	conversionTokenQueryRe = regexp.MustCompile(`(?i)([?&](?:access_token|token|api_key|apikey|key|secret|auth|password)=)([^&#\s]+)`)
	conversionBearerRe     = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._~+/=-]{6,}`)
	conversionTokenJSONRe  = regexp.MustCompile(`(?i)("(?:access_token|token|api_key|secret)"\s*:\s*")[^"]+(")`)
)

// redactConversionSecrets 抹掉 URL 查询串、Bearer 头与 JSON 里的平台凭据。
func redactConversionSecrets(s string) string {
	s = conversionTokenQueryRe.ReplaceAllString(s, "${1}***")
	s = conversionBearerRe.ReplaceAllString(s, "${1}***")
	s = conversionTokenJSONRe.ReplaceAllString(s, "${1}***${2}")
	return s
}

// conversionSensitiveQueryKeys 是回传载荷 URL 中必须剥离的 click ID 与凭据参数。
// click ID 单独存 click_id 列，原始落地页进入 conversion_touch，报表 URL 去参。
var conversionSensitiveQueryKeys = map[string]bool{
	"gclid": true, "gbraid": true, "wbraid": true, "fbclid": true,
	"ttclid": true, "msclkid": true, "li_fat_id": true, "yclid": true,
	"bd_vid": true, "qz_gdt": true, "gdt_vid": true, "clickid": true,
	"access_token": true, "token": true, "key": true, "api_key": true,
	"secret": true, "auth": true, "password": true, "code": true, "state": true,
}

// stripSensitiveQueryParams 剥离 URL 中的 click ID 与敏感参数，保留 UTM 等归因维度。
func stripSensitiveQueryParams(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return statTruncateRunes(raw, 1000)
	}
	if u.RawQuery != "" {
		values := u.Query()
		changed := false
		for k := range values {
			if conversionSensitiveQueryKeys[strings.ToLower(k)] {
				values.Del(k)
				changed = true
			}
		}
		if changed {
			u.RawQuery = values.Encode()
		}
	}
	return statTruncateRunes(u.String(), 1000)
}

// conversionPostbackPayload 是适配器的统一输入（已脱敏，不含原始 IP/邮箱/电话）。
type conversionPostbackPayload struct {
	EventID           string
	EventName         string
	EventTime         int64
	EventTimeLocal    string
	EventSourceURL    string
	ClickID           string
	Platform          string
	ValueCents        int64
	Currency          string
	ConsentState      string
	AdUserData        string
	AdPersonalization string
	VisitorHash       string
	SessionID         string
	LeadID            uint
	OrderID           uint
	UserID            uint
	EmailHash         string
	PhoneHash         string
	InvalidReason     string
	LandingURL        string
}

// conversionAdapterRequest 是单个平台适配器的出参。
type conversionAdapterRequest struct {
	Endpoint string
	Body     []byte
	Headers  map[string]string
}

// sha256Hex 返回小写十六进制 SHA-256。
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// normalizeConversionEmail 按广告平台规范：小写、去首尾空格、gmail 去点及 + 后缀。
func normalizeConversionEmail(raw string) string {
	email := strings.ToLower(strings.TrimSpace(raw))
	if !conversionEmailRe.MatchString(email) {
		return ""
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok {
		return ""
	}
	if i := strings.IndexByte(local, '+'); i >= 0 {
		local = local[:i]
	}
	if domain == "gmail.com" || domain == "googlemail.com" {
		local = strings.ReplaceAll(local, ".", "")
		domain = "gmail.com"
	}
	if local == "" {
		return ""
	}
	return local + "@" + domain
}

// normalizeConversionPhone 归一化到 E.164（仅数字与可选 +），供哈希后回传。
func normalizeConversionPhone(raw string) string {
	phone := strings.TrimSpace(raw)
	if strings.HasPrefix(phone, "00") {
		phone = "+" + phone[2:]
	}
	if !conversionPhoneRe.MatchString(phone) {
		return ""
	}
	return phone
}

// conversionConsentValues 返回 Consent Mode v2 的 ad_user_data / ad_personalization。
// 只有显式 granted 才为 GRANTED；其余一律 DENIED。
func conversionConsentValues(state string) (string, string) {
	if strings.EqualFold(strings.TrimSpace(state), "granted") {
		return "GRANTED", "GRANTED"
	}
	return "DENIED", "DENIED"
}

// buildConversionPostbackPayload 由归因结果 + 回传账本 + 留言联系方式构造统一载荷。
// 留言联系方式只取哈希，绝不落 request_json 或日志。
func (w *Website) buildConversionPostbackPayload(attr *model.ConversionAttribution, row *model.ConversionPostback, cfg *config.PluginConversionConfig) conversionPostbackPayload {
	p := conversionPostbackPayload{
		EventID:        row.EventId,
		EventName:      attr.ConversionName,
		EventTime:      attr.EventAt,
		EventSourceURL: stripSensitiveQueryParams(attr.LandingUrl),
		ClickID:        attr.ClickId,
		Platform:       row.Platform,
		ValueCents:     attr.EventValueCents,
		Currency:       attr.Currency,
		ConsentState:   attr.ConsentState,
		VisitorHash:    attr.VisitorHash,
		SessionID:      attr.SessionId,
		LeadID:         attr.LeadId,
		OrderID:        attr.OrderId,
		UserID:         attr.UserId,
		InvalidReason:  "",
		LandingURL:     stripSensitiveQueryParams(attr.LandingUrl),
	}
	if cfg != nil && p.Currency == "" {
		p.Currency = cfg.Currency
	}
	if p.EventTime <= 0 {
		p.EventTime = time.Now().Unix()
	}
	p.EventTimeLocal = time.Unix(p.EventTime, 0).UTC().Format("2006-01-02 15:04:05+00:00")
	p.AdUserData, p.AdPersonalization = conversionConsentValues(p.ConsentState)
	if attr.ConversionName == config.ConversionEventDisqualifyLead && w.DB != nil {
		var gb model.Guestbook
		if err := w.DB.Select("invalid_reason").Where(dialect.Q(w.DB, "`id` = ?"), attr.LeadId).Take(&gb).Error; err == nil {
			p.InvalidReason = gb.InvalidReason
		}
	}
	if attr.LeadId > 0 && w.DB != nil {
		var gb model.Guestbook
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), attr.LeadId).Take(&gb).Error; err == nil {
			contacts := []string{gb.Contact}
			for _, v := range gb.ExtraData {
				if s, ok := v.(string); ok {
					contacts = append(contacts, s)
				}
			}
			for _, c := range contacts {
				if p.EmailHash == "" {
					if e := normalizeConversionEmail(c); e != "" {
						p.EmailHash = sha256Hex(e)
					}
				}
				if p.PhoneHash == "" {
					if ph := normalizeConversionPhone(c); ph != "" {
						p.PhoneHash = sha256Hex(ph)
					}
				}
			}
		}
	}
	return p
}

// conversionEventAmount 把分转为平台需要的十进制金额字符串。
func conversionEventAmount(valueCents int64) string {
	if valueCents <= 0 {
		return "0"
	}
	return strconv.FormatFloat(float64(valueCents)/100, 'f', 2, 64)
}

// buildConversionAdapterRequest 按平台构造 HTTP 请求（默认端点可用站点配置覆盖）。
func buildConversionAdapterRequest(platform string, pc config.ConversionPlatformConfig, p conversionPostbackPayload) (conversionAdapterRequest, error) {
	endpoint := pc.Endpoint
	headers := map[string]string{"Content-Type": "application/json"}
	var body interface{}
	switch platform {
	case config.ConversionPlatformGoogle:
		// Google Data Manager API events.ingest（2026-06-15 起离线/增强型潜客转化唯一入口）。
		customer := strings.TrimSpace(pc.AccountId)
		if customer == "" {
			customer = pc.Extra["customer_id"]
		}
		action := pc.Extra["conversion_action"]
		eventGroup := pc.Extra["event_group_id"]
		if customer == "" || action == "" || eventGroup == "" {
			return conversionAdapterRequest{}, errors.New("google 需要 account_id/customer_id、extra.conversion_action 与 extra.event_group_id")
		}
		if endpoint == "" {
			endpoint = "https://data-manager.googleapis.com/v1alpha/customers/" + url.PathEscape(customer) +
				"/eventGroups/" + url.PathEscape(eventGroup) + "/events:ingest"
		}
		headers["Authorization"] = "Bearer " + pc.Token
		dest := action
		if !strings.HasPrefix(dest, "customers/") {
			dest = "customers/" + customer + "/conversionActions/" + action
		}
		userData := map[string]interface{}{}
		if p.EmailHash != "" {
			userData["hashedEmail"] = []string{p.EmailHash}
		}
		if p.PhoneHash != "" {
			userData["hashedPhoneNumber"] = []string{p.PhoneHash}
		}
		if p.ClickID != "" {
			userData["gclid"] = p.ClickID
		}
		conv := map[string]interface{}{
			"conversionAction":   dest,
			"conversionDateTime": p.EventTimeLocal,
			"conversionValue":    conversionEventAmount(p.ValueCents),
			"currencyCode":       p.Currency,
		}
		if p.OrderID > 0 {
			conv["orderId"] = "order-" + strconv.FormatUint(uint64(p.OrderID), 10)
		} else if p.LeadID > 0 {
			conv["orderId"] = "lead-" + strconv.FormatUint(uint64(p.LeadID), 10)
		}
		body = map[string]interface{}{
			"destinations": []string{dest},
			"events": []map[string]interface{}{{
				"eventId":     p.EventID,
				"eventTime":   p.EventTime,
				"conversion":  conv,
				"eventSource": "WEBSITE",
				"consent": map[string]string{
					"adUserData":        p.AdUserData,
					"adPersonalization": p.AdPersonalization,
				},
				"userData": userData,
			}},
		}

	case config.ConversionPlatformMeta:
		// Meta Conversions API：event_id 与 Pixel 去重，LDU 仅用于加州等适用法域。
		pixel := strings.TrimSpace(pc.AccountId)
		if pixel == "" {
			return conversionAdapterRequest{}, errors.New("meta 需要 account_id（Pixel ID）")
		}
		if endpoint == "" {
			endpoint = "https://graph.facebook.com/v21.0/" + url.PathEscape(pixel) + "/events"
		}
		sep := "?"
		if strings.Contains(endpoint, "?") {
			sep = "&"
		}
		endpoint += sep + "access_token=" + url.QueryEscape(pc.Token)
		eventName := map[string]string{
			config.ConversionEventGenerateLead:   "Lead",
			config.ConversionEventQualifyLead:    "QualifiedLead",
			config.ConversionEventDisqualifyLead: "Lead",
			config.ConversionEventOrderSubmit:    "Purchase",
		}[p.EventName]
		if eventName == "" {
			eventName = "Lead"
		}
		userData := map[string]interface{}{}
		if p.EmailHash != "" {
			userData["em"] = []string{p.EmailHash}
		}
		if p.PhoneHash != "" {
			userData["ph"] = []string{p.PhoneHash}
		}
		if p.ClickID != "" {
			userData["fbc"] = "fb.1." + strconv.FormatInt(p.EventTime, 10) + "." + p.ClickID
		}
		if v := pc.Extra["fbp"]; v != "" {
			userData["fbp"] = v
		}
		event := map[string]interface{}{
			"event_name":       eventName,
			"event_time":       p.EventTime,
			"event_id":         p.EventID,
			"action_source":    "website",
			"event_source_url": p.EventSourceURL,
			"user_data":        userData,
		}
		if p.ValueCents > 0 {
			event["custom_data"] = map[string]interface{}{
				"value":    conversionEventAmount(p.ValueCents),
				"currency": p.Currency,
			}
		}
		if pc.Extra["ldu"] == "1" || pc.Extra["ldu"] == "true" {
			event["data_processing_options"] = []string{"LDU"}
			event["data_processing_options_country"] = 1
			event["data_processing_options_state"] = 1000
		}
		if p.ConsentState != "granted" {
			event["opt_out"] = true
		}
		body = map[string]interface{}{"data": []interface{}{event}}
		if tc := pc.Extra["test_event_code"]; tc != "" {
			body.(map[string]interface{})["test_event_code"] = tc
		}

	case config.ConversionPlatformTikTok:
		// TikTok Events API：user.ttclid 不截断（最长 1000，库列宽 1024）。
		pixel := strings.TrimSpace(pc.AccountId)
		if pixel == "" {
			return conversionAdapterRequest{}, errors.New("tiktok 需要 account_id（Pixel Code）")
		}
		if endpoint == "" {
			endpoint = "https://business-api.tiktok.com/open_api/v1.3/event/track/"
		}
		headers["Access-Token"] = pc.Token
		eventName := map[string]string{
			config.ConversionEventGenerateLead:   "GenerateLead",
			config.ConversionEventQualifyLead:    "QualifiedLead",
			config.ConversionEventDisqualifyLead: "GenerateLead",
			config.ConversionEventOrderSubmit:    "CompletePayment",
		}[p.EventName]
		if eventName == "" {
			eventName = "GenerateLead"
		}
		user := map[string]interface{}{}
		if p.ClickID != "" {
			user["ttclid"] = p.ClickID
		}
		if p.EmailHash != "" {
			user["email_hash"] = []string{p.EmailHash}
		}
		if p.PhoneHash != "" {
			user["phone_hash"] = []string{p.PhoneHash}
		}
		if p.ExternalID() != "" {
			user["external_id"] = []string{p.ExternalID()}
		}
		payload := map[string]interface{}{
			"event":            eventName,
			"event_id":         p.EventID,
			"event_time":       p.EventTime,
			"event_source_url": p.EventSourceURL,
			"action_source":    "website",
			"user":             user,
		}
		if p.ValueCents > 0 {
			payload["properties"] = map[string]interface{}{
				"value":    conversionEventAmount(p.ValueCents),
				"currency": p.Currency,
			}
		}
		body = map[string]interface{}{
			"event_source_id": pixel,
			"data":            []interface{}{payload},
		}

	case config.ConversionPlatformMicrosoft:
		// Microsoft Ads Conversions API：UET tagId + 稳定 eventId + msclkid 去重。
		tag := strings.TrimSpace(pc.AccountId)
		if tag == "" {
			return conversionAdapterRequest{}, errors.New("microsoft 需要 account_id（UET Tag ID）")
		}
		if endpoint == "" {
			endpoint = "https://bat.bing.com/bat/event/" + url.PathEscape(tag)
		}
		headers["Authorization"] = "Bearer " + pc.Token
		body = map[string]interface{}{
			"eventId":        p.EventID,
			"eventName":      p.EventName,
			"eventTime":      p.EventTime,
			"eventSourceUrl": p.EventSourceURL,
			"msclkid":        p.ClickID,
			"currency":       p.Currency,
			"value":          conversionEventAmount(p.ValueCents),
		}

	case config.ConversionPlatformLinkedIn:
		// LinkedIn Conversions API：规范化邮箱哈希 + 稳定 eventId；速率限制 600 req/min。
		rule := pc.Extra["conversion_rule_id"]
		if rule == "" {
			rule = pc.AccountId
		}
		if rule == "" {
			return conversionAdapterRequest{}, errors.New("linkedin 需要 account_id 或 extra.conversion_rule_id")
		}
		if endpoint == "" {
			endpoint = "https://api.linkedin.com/rest/conversionEvents"
		}
		headers["Authorization"] = "Bearer " + pc.Token
		headers["LinkedIn-Version"] = "202601"
		headers["X-Restli-Protocol-Version"] = "2.0.0"
		userIds := make([]map[string]string, 0, 2)
		if p.EmailHash != "" {
			userIds = append(userIds, map[string]string{"idType": "SHA256_EMAIL", "idValue": p.EmailHash})
		}
		if p.PhoneHash != "" {
			userIds = append(userIds, map[string]string{"idType": "SHA256_PHONE", "idValue": p.PhoneHash})
		}
		body = map[string]interface{}{
			"conversion":           "urn:lla:llaPartnerConversion:" + rule,
			"conversionHappenedAt": p.EventTime * 1000,
			"eventId":              p.EventID,
			"userIds":              userIds,
		}

	case config.ConversionPlatformBaidu, config.ConversionPlatformOcean, config.ConversionPlatformTencent:
		body = buildDomesticConversionPayload(platform, pc, p, &endpoint, headers)

	default:
		return conversionAdapterRequest{}, fmt.Errorf("不支持的回传平台：%s", platform)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return conversionAdapterRequest{}, err
	}
	return conversionAdapterRequest{Endpoint: endpoint, Body: raw, Headers: headers}, nil
}

// ExternalID 返回用于平台匹配的站点级假名 ID（会话/访客哈希，不含原始标识）。
func (p conversionPostbackPayload) ExternalID() string {
	if p.VisitorHash != "" {
		return p.VisitorHash
	}
	if p.SessionID != "" {
		return sha256Hex(p.SessionID)
	}
	return ""
}

// buildDomesticConversionPayload 构造国内市场兼容层（百度/巨量/腾讯）的回传载荷。
// 保留 landing_url（百度 logidUrl、腾讯 actions[].url）与去重键。
func buildDomesticConversionPayload(platform string, pc config.ConversionPlatformConfig, p conversionPostbackPayload, endpoint *string, headers map[string]string) interface{} {
	negative := p.EventName == config.ConversionEventDisqualifyLead
	switch platform {
	case config.ConversionPlatformBaidu:
		host := "https://api.baidu.com/json/feed/v1/addConvertData"
		if negative {
			host = "https://api.baidu.com/json/feed/v1/uploadInvalidConvertData"
		}
		if *endpoint == "" {
			*endpoint = host
		}
		sep := "?"
		if strings.Contains(*endpoint, "?") {
			sep = "&"
		}
		*endpoint += sep + "token=" + url.QueryEscape(pc.Token)
		convertType := pc.Extra["convert_type"]
		if convertType == "" {
			convertType = "CDP_CONVERT"
		}
		if negative {
			return map[string]interface{}{
				"logidUrl":      p.LandingURL,
				"newType":       convertType,
				"invalidReason": p.InvalidReason,
				"outerActionId": p.EventID,
			}
		}
		return map[string]interface{}{
			"logidUrl":      p.LandingURL,
			"newType":       convertType,
			"convertTime":   p.EventTime,
			"outerActionId": p.EventID,
		}

	case config.ConversionPlatformOcean:
		if *endpoint == "" {
			*endpoint = "https://ad.oceanengine.com/open_api/v2/conversion/event/"
		}
		headers["Access-Token"] = pc.Token
		eventType := pc.Extra["event_type"]
		if eventType == "" {
			eventType = "CONVERT"
		}
		if negative {
			eventType = "INVALID_CLUE"
		}
		ev := map[string]interface{}{
			"event_type": eventType,
			"event_time": p.EventTime,
			"uuid":       p.EventID,
			"log_id":     p.ClickID,
			"event_tag":  1,
		}
		if negative {
			ev["event_tag"] = 2
			ev["invalid_reason"] = p.InvalidReason
		}
		return map[string]interface{}{"events": []interface{}{ev}}

	case config.ConversionPlatformTencent:
		host := "https://api.e.qq.com/v3.0/conversions/add"
		if negative {
			host = "https://api.e.qq.com/v3.0/negative_feedback/leads_ineffect_add"
		}
		if *endpoint == "" {
			*endpoint = host
		}
		sep := "?"
		if strings.Contains(*endpoint, "?") {
			sep = "&"
		}
		*endpoint += sep + "access_token=" + url.QueryEscape(pc.Token)
		actionType := pc.Extra["action_type"]
		if actionType == "" {
			actionType = "LEAD"
		}
		if negative {
			return map[string]interface{}{
				"account_id":      pc.AccountId,
				"outer_event_id":  p.EventID,
				"ineffect_reason": p.InvalidReason,
			}
		}
		return map[string]interface{}{
			"account_id": pc.AccountId,
			"actions": []map[string]interface{}{{
				"action_type":     actionType,
				"action_time":     p.EventTime,
				"outer_action_id": p.EventID,
				"action_param": map[string]interface{}{
					"url": p.LandingURL,
				},
			}},
		}
	}
	return map[string]interface{}{}
}

// conversionPlatformResponseError 解析平台 2xx 响应体里的业务错误信封
// （TikTok code!=0 / Meta error / Google errors / 国内 code、error_code!=0）。
func conversionPlatformResponseError(platform, body string) error {
	body = strings.TrimSpace(body)
	if body == "" || !strings.HasPrefix(body, "{") {
		return nil
	}
	var env map[string]interface{}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		return nil
	}
	if e, ok := env["error"]; ok && e != nil {
		if s, isStr := e.(string); !isStr || strings.TrimSpace(s) != "" {
			return fmt.Errorf("平台业务错误：%s", statTruncateRunes(redactConversionSecrets(fmt.Sprintf("%v", e)), 200))
		}
	}
	if errs, ok := env["errors"].([]interface{}); ok && len(errs) > 0 {
		return fmt.Errorf("平台返回部分失败：%s", statTruncateRunes(redactConversionSecrets(fmt.Sprintf("%v", errs[0])), 200))
	}
	for _, key := range []string{"code", "error_code"} {
		v, ok := env[key]
		if !ok || v == nil {
			continue
		}
		switch code := v.(type) {
		case float64:
			if code != 0 {
				return fmt.Errorf("平台业务码 %s=%d", key, int64(code))
			}
		case string:
			if code != "" && code != "0" {
				return fmt.Errorf("平台业务码 %s=%s", key, statTruncateRunes(code, 64))
			}
		}
	}
	return nil
}

// sendConversionAdapterRequest 执行一次平台 HTTP 调用，返回状态码、响应摘要与是否可重试。
// 返回的 error 与 body 均已脱敏，可直接入账本。
func sendConversionAdapterRequest(platform string, req conversionAdapterRequest) (statusCode int, body string, err error, retryable bool) {
	httpReq, err := http.NewRequest(http.MethodPost, req.Endpoint, bytes.NewReader(req.Body))
	if err != nil {
		return 0, "", errors.New(redactConversionSecrets(err.Error())), false
	}
	for k, v := range req.Headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := conversionPostbackHTTPClient.Do(httpReq)
	if err != nil {
		return 0, "", errors.New(redactConversionSecrets(err.Error())), true
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, conversionMaxResponseBody))
	body = strings.TrimSpace(string(raw))
	if len(body) > 500 {
		body = body[:500]
	}
	body = redactConversionSecrets(body)
	code := resp.StatusCode
	if code >= 200 && code < 300 {
		if bizErr := conversionPlatformResponseError(platform, body); bizErr != nil {
			return code, body, bizErr, true
		}
		return code, body, nil, false
	}
	// 仅 408/429/5xx 退避重试；400/401/403/404/422 属配置或载荷错误，不自动重试。
	retryable = code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= 500
	return code, body, fmt.Errorf("平台返回 HTTP %d", code), retryable
}

// conversionBackoffSeconds 计算指数退避秒数（带抖动）。
func conversionBackoffSeconds(attempt int) int64 {
	if attempt < 1 {
		attempt = 1
	}
	sec := conversionBackoffBaseSec * math.Pow(2, float64(attempt-1))
	if sec > conversionBackoffMaxSec {
		sec = conversionBackoffMaxSec
	}
	jitter := rand.Int63n(int64(sec/4) + 1)
	return int64(sec) + jitter
}

// ProcessConversionPostbacks 是全局入口（供 crond 每 30 秒调用）。
func ProcessConversionPostbacks() {
	for _, w := range GetWebsites() {
		if w == nil || !w.Initialed || w.DB == nil {
			continue
		}
		w.processConversionPostbacks()
	}
}

// processConversionPostbacks 扫描单站点到期回传并执行（批量、退避、死信）。
func (w *Website) processConversionPostbacks() {
	cfg := w.GetConversionSetting()
	if cfg == nil || !cfg.Open || !cfg.PostbackEnabled {
		return
	}
	if !w.DB.Migrator().HasTable(&model.ConversionPostback{}) ||
		!w.DB.Migrator().HasTable(&model.ConversionAttribution{}) {
		return
	}
	now := time.Now().Unix()
	// 恢复超过 5 分钟未确认的 sending 行（进程崩溃/重启后的兜底）。
	if err := w.DB.Model(&model.ConversionPostback{}).
		Where(dialect.Q(w.DB, "`status` = ? AND `updated_time` < ?"),
			config.ConversionPostbackSending, now-conversionStaleSendingAge).
		UpdateColumns(map[string]interface{}{
			"status":        config.ConversionPostbackPending,
			"next_retry_at": now,
			"updated_time":  now,
		}).Error; err != nil {
		log.Printf("站点 %d 复位超时 sending 转化回传失败：%v", w.Id, err)
	}
	// hold 等待反垃圾结果的兜底：超过 24 小时仍未放行的按垃圾取消，避免永久挂起，
	// 也避免超时后 fail-open 把未审核的线索误报到广告平台。
	var staleHoldEvents []string
	if err := w.DB.Model(&model.ConversionPostback{}).
		Where(dialect.Q(w.DB, "`status` = ? AND `updated_time` < ?"),
			config.ConversionPostbackHold, now-24*3600).
		Distinct().Pluck("event_id", &staleHoldEvents).Error; err != nil {
		log.Printf("站点 %d 查询超时 hold 转化回传失败：%v", w.Id, err)
		return
	} else if len(staleHoldEvents) > 0 {
		if err := w.DB.Model(&model.ConversionPostback{}).
			Where(dialect.Q(w.DB, "`status` = ? AND `updated_time` < ?"),
				config.ConversionPostbackHold, now-24*3600).
			UpdateColumns(map[string]interface{}{
				"status":       config.ConversionPostbackCancelled,
				"last_error":   "antispam_timeout",
				"updated_time": now,
			}).Error; err != nil {
			log.Printf("站点 %d 取消超时 hold 转化回传失败：%v", w.Id, err)
		} else {
			for _, eid := range staleHoldEvents {
				w.refreshConversionAttributionByEvent(eid, cfg)
			}
		}
	}

	var rows []model.ConversionPostback
	if err := w.DB.Model(&model.ConversionPostback{}).
		Where(dialect.Q(w.DB, "`status` = ? AND `next_retry_at` <= ?"), config.ConversionPostbackPending, now).
		Order(dialect.Q(w.DB, "`id` asc")).Limit(cfg.PostbackBatchSize).Find(&rows).Error; err != nil {
		log.Printf("站点 %d 扫描转化回传队列失败：%v", w.Id, err)
		return
	}
	touched := map[string]bool{}
	for _, row := range rows {
		// 条件认领，保证多实例/并发 worker 不重复发送同一行。
		res := w.DB.Model(&model.ConversionPostback{}).
			Where(dialect.Q(w.DB, "`id` = ? AND `status` = ?"), row.Id, config.ConversionPostbackPending).
			UpdateColumns(map[string]interface{}{
				"status":        config.ConversionPostbackSending,
				"attempt_count": row.AttemptCount + 1,
				"updated_time":  now,
			})
		if res.Error != nil || res.RowsAffected != 1 {
			continue
		}
		attempt := row.AttemptCount + 1
		touched[row.EventId] = true
		updates := map[string]interface{}{"updated_time": time.Now().Unix()}
		var attr model.ConversionAttribution
		pc := cfg.Platforms[row.Platform]
		switch {
		case !pc.Enabled:
			updates["status"] = config.ConversionPostbackCancelled
			updates["last_error"] = "platform_disabled"
		case w.DB.Where(dialect.Q(w.DB, "`event_id` = ?"), row.EventId).Take(&attr).Error != nil:
			updates["status"] = config.ConversionPostbackDead
			updates["last_error"] = "attribution_missing"
		case cfg.RequireAdConsent && !w.conversionAdConsentGranted(&attr):
			updates["status"] = config.ConversionPostbackSkipped
			updates["last_error"] = "consent_not_granted"
		default:
			payload := w.buildConversionPostbackPayload(&attr, &row, cfg)
			adapterReq, err := buildConversionAdapterRequest(row.Platform, pc, payload)
			if err != nil {
				updates["status"] = config.ConversionPostbackDead
				updates["last_error"] = statTruncateRunes(redactConversionSecrets(err.Error()), 500)
			} else {
				reqJSON, _ := json.Marshal(payload)
				updates["endpoint"] = statTruncateRunes(redactConversionSecrets(adapterReq.Endpoint), 500)
				updates["request_json"] = string(reqJSON)
				statusCode, respBody, sendErr, retryable := sendConversionAdapterRequest(row.Platform, adapterReq)
				updates["response_code"] = strconv.Itoa(statusCode)
				updates["response_body"] = respBody
				switch {
				case sendErr == nil:
					updates["status"] = config.ConversionPostbackSuccess
					updates["last_error"] = ""
				case retryable && attempt < cfg.PostbackMaxAttempts:
					updates["status"] = config.ConversionPostbackPending
					updates["next_retry_at"] = time.Now().Unix() + conversionBackoffSeconds(attempt)
					updates["last_error"] = statTruncateRunes(sendErr.Error(), 500)
				default:
					updates["status"] = config.ConversionPostbackDead
					updates["last_error"] = statTruncateRunes(sendErr.Error(), 500)
				}
			}
		}
		if err := w.DB.Model(&model.ConversionPostback{}).
			Where(dialect.Q(w.DB, "`id` = ?"), row.Id).UpdateColumns(updates).Error; err != nil {
			log.Printf("站点 %d 更新转化回传状态失败（id=%d）：%v", w.Id, row.Id, err)
		}
	}
	for eventID := range touched {
		w.refreshConversionAttributionByEvent(eventID, cfg)
	}
}

// RetryConversionPostback 手动重试一条失败/跳过的回传；复用原 event_id 保证幂等。
func (w *Website) RetryConversionPostback(id uint) error {
	if w == nil || w.DB == nil || id == 0 {
		return errors.New("回传记录不存在")
	}
	cfg := w.GetConversionSetting()
	if cfg == nil || !cfg.Open || !cfg.PostbackEnabled {
		return errors.New("转化回传未开启")
	}
	var row model.ConversionPostback
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).Take(&row).Error; err != nil {
		return errors.New("回传记录不存在")
	}
	if row.Status != config.ConversionPostbackDead && row.Status != config.ConversionPostbackSkipped {
		return errors.New("仅失败或跳过的回传可重试")
	}
	if !cfg.Platforms[row.Platform].Enabled {
		return errors.New("对应平台未启用")
	}
	now := time.Now().Unix()
	if err := w.DB.Model(&model.ConversionPostback{}).
		Where(dialect.Q(w.DB, "`id` = ? AND `status` IN ?"), id,
			[]string{config.ConversionPostbackDead, config.ConversionPostbackSkipped}).
		UpdateColumns(map[string]interface{}{
			"status":        config.ConversionPostbackPending,
			"attempt_count": 0,
			"next_retry_at": now,
			"last_error":    "",
			"updated_time":  now,
		}).Error; err != nil {
		return err
	}
	w.refreshConversionAttributionByEvent(row.EventId, cfg)
	return nil
}

// GetConversionConsentList 分页查询同意记录账本（P3 页面亦复用）。
func (w *Website) GetConversionConsentList(state string, current, pageSize int) ([]model.ConversionConsent, int64) {
	rows := make([]model.ConversionConsent, 0)
	if w == nil || w.DB == nil || !w.DB.Migrator().HasTable(&model.ConversionConsent{}) {
		return rows, 0
	}
	if current <= 0 {
		current = 1
	}
	if pageSize <= 0 {
		pageSize = conversionReportDefaultPageSize
	}
	if pageSize > conversionReportMaxPageSize {
		pageSize = conversionReportMaxPageSize
	}
	query := w.DB.Model(&model.ConversionConsent{})
	if state = strings.ToLower(strings.TrimSpace(state)); state != "" {
		query = query.Where(dialect.Q(w.DB, "`consent_state` = ?"), state)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return rows, 0
	}
	if err := query.Order(dialect.Q(w.DB, "`id` desc")).Limit(pageSize).Offset((current - 1) * pageSize).
		Find(&rows).Error; err != nil {
		return make([]model.ConversionConsent, 0), 0
	}
	return rows, total
}
