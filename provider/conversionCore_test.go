package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

func TestConversionConfigDefaultsAndSecretSentinels(t *testing.T) {
	cfg := config.DefaultPluginConversionConfig()
	if cfg.Open || !cfg.RequireAdConsent || cfg.PostbackEnabled ||
		cfg.AttributionModel != config.ConversionModelLastClick ||
		cfg.AttributionWindowDays != 30 || cfg.PostbackBatchSize != 20 ||
		cfg.PostbackMaxAttempts != 8 || cfg.Currency != "USD" {
		t.Fatalf("默认配置不符合安全默认：%+v", cfg)
	}
	cfg.Platforms[config.ConversionPlatformMeta] = config.ConversionPlatformConfig{
		Enabled: true, AccountId: "123", Token: "real-secret-token",
	}
	masked := config.MaskConversionSecrets(*cfg)
	if masked.Platforms[config.ConversionPlatformMeta].Token != config.ConversionSecretMask {
		t.Fatal("GET 回显未掩码")
	}
	if cfg.Platforms[config.ConversionPlatformMeta].Token != "real-secret-token" {
		t.Fatal("MaskConversionSecrets 修改了原配置")
	}
	base := cfg.DeepCopy()
	incoming := cfg.DeepCopy()
	incoming.Platforms[config.ConversionPlatformMeta] = config.ConversionPlatformConfig{Token: config.ConversionSecretMask}
	target := cfg.DeepCopy()
	maskedPC := target.Platforms[config.ConversionPlatformMeta]
	maskedPC.Token = config.ConversionSecretMask
	target.Platforms[config.ConversionPlatformMeta] = maskedPC
	config.ApplyConversionSecretSentinels(target, base, incoming)
	if got := target.Platforms[config.ConversionPlatformMeta].Token; got != "real-secret-token" {
		t.Fatalf("哨兵未用合并前真值回填，得到 %q", got)
	}
	incoming.Platforms[config.ConversionPlatformMeta] = config.ConversionPlatformConfig{Token: "new-token"}
	target.Platforms[config.ConversionPlatformMeta] = config.ConversionPlatformConfig{Token: "new-token"}
	config.ApplyConversionSecretSentinels(target, base, incoming)
	if got := target.Platforms[config.ConversionPlatformMeta].Token; got != "new-token" {
		t.Fatalf("新 token 未生效，得到 %q", got)
	}
}

func TestBuildConversionTouchAndFormFields(t *testing.T) {
	now := time.Unix(1766844000, 0)
	plain := &model.StatEvent{EventName: StatEventPageView, Url: "https://example.com/", EventAt: now.Unix()}
	if got := buildConversionTouch(plain, now); got != nil {
		t.Fatalf("普通 pageview 不应产生触点：%+v", got)
	}
	ev := &model.StatEvent{
		EventName:    StatEventPageView,
		Url:          "https://example.com/?gclid=E.A.I.123",
		VisitorHash:  "vhash",
		SessionId:    "ses1",
		ClickId:      "gclid-value",
		Platform:     "google",
		UtmSource:    "google",
		UtmCampaign:  "spring",
		ConsentState: "granted",
		EventAt:      now.Unix(),
		DayKey:       20261227,
	}
	touch := buildConversionTouch(ev, now)
	if touch == nil || touch.TouchKey == "" || touch.ClickKey == "" || touch.Platform != "google" {
		t.Fatalf("带 click ID 的 pageview 未生成触点：%+v", touch)
	}
	if touch2 := buildConversionTouch(ev, now); touch2.TouchKey != touch.TouchKey {
		t.Fatal("同一触点 TouchKey 应确定")
	}
	form := conversionFormFields(map[string]string{
		"_aq_click_id":  "form-click",
		"click_id":      "fallback-click",
		"utm_source":    "google",
		"_aq_consent":   "granted",
		"consent_state": "granted",
		"ignored":       "x",
	})
	if form["click_id"] != "form-click" || form["utm_source"] != "google" || len(form) != 2 {
		t.Fatalf("隐藏字段提取异常：%+v", form)
	}
	if _, ok := form["consent_state"]; ok {
		t.Fatal("表单隐藏字段不得自报广告同意")
	}
	res := statIdentityResolved{ClickId: "server-click"}
	applyConversionFormFields(&res, form)
	if res.ClickId != "server-click" || res.UtmSource != "google" || res.UtmJson == "" {
		t.Fatalf("隐藏字段不应覆盖服务端已解析的 click_id，且应补 UTM：%+v", res)
	}
	if got := conversionEventID(config.ConversionEventGenerateLead, 42, 0); got != "conv-generate_lead-lead-42" {
		t.Fatalf("确定性事件 id 异常：%q", got)
	}
	if len(conversionEventID(config.ConversionEventOrderSubmit, 0, 999999999)) > 64 {
		t.Fatal("事件 id 超过列宽")
	}
}

func TestSummarizeConversionPostbackStatus(t *testing.T) {
	cfg := config.DefaultPluginConversionConfig()
	cfg.PostbackEnabled = true
	rows := []model.ConversionPostback{
		{Status: config.ConversionPostbackSuccess},
		{Status: config.ConversionPostbackPending},
	}
	if got := summarizeConversionPostbackStatus(rows, cfg); got != config.ConversionStatusPending {
		t.Fatalf("有待发时应为 pending，得到 %s", got)
	}
	rows[1].Status = config.ConversionPostbackDead
	if got := summarizeConversionPostbackStatus(rows, cfg); got != config.ConversionStatusFailed {
		t.Fatalf("有死信时应为 failed，得到 %s", got)
	}
	rows[1].Status = config.ConversionPostbackSuccess
	if got := summarizeConversionPostbackStatus(rows, cfg); got != config.ConversionStatusSent {
		t.Fatalf("全成功应为 sent，得到 %s", got)
	}
	cfg.PostbackEnabled = false
	if got := summarizeConversionPostbackStatus(rows, cfg); got != config.ConversionStatusSkipped {
		t.Fatalf("回传关闭应为 skipped，得到 %s", got)
	}
}

func TestConversionAdapterRequests(t *testing.T) {
	p := conversionPostbackPayload{
		EventID:           "conv-generate_lead-lead-7",
		EventName:         config.ConversionEventGenerateLead,
		EventTime:         1766844000,
		EventTimeLocal:    "2026-12-27 10:00:00+00:00",
		EventSourceURL:    "https://example.com/?fbclid=abc",
		ClickID:           strings.Repeat("T", 1000),
		Currency:          "USD",
		ConsentState:      "granted",
		AdUserData:        "GRANTED",
		AdPersonalization: "GRANTED",
		LeadID:            7,
		EmailHash:         sha256Hex("user@gmail.com"),
		PhoneHash:         sha256Hex("+14155552671"),
		LandingURL:        "https://example.com/?bd_vid=xyz",
	}
	longClick := p.ClickID
	cases := []struct {
		platform string
		cfg      config.ConversionPlatformConfig
		check    func(t *testing.T, req conversionAdapterRequest)
	}{
		{
			platform: config.ConversionPlatformGoogle,
			cfg: config.ConversionPlatformConfig{Enabled: true, AccountId: "cust-1", Token: "g-tok",
				Extra: map[string]string{"conversion_action": "act-1", "event_group_id": "grp-1"}},
			check: func(t *testing.T, req conversionAdapterRequest) {
				if !strings.Contains(req.Endpoint, "/events:ingest") || req.Headers["Authorization"] != "Bearer g-tok" {
					t.Fatalf("Google 端点或鉴权头错误：%s %+v", req.Endpoint, req.Headers)
				}
				var body map[string]interface{}
				_ = json.Unmarshal(req.Body, &body)
				ev := body["events"].([]interface{})[0].(map[string]interface{})
				if ev["consent"].(map[string]interface{})["adUserData"] != "GRANTED" {
					t.Fatal("Google 缺少 Consent Mode v2 adUserData")
				}
				if ev["userData"].(map[string]interface{})["gclid"] != longClick {
					t.Fatal("Google gclid 不应被截断")
				}
			},
		},
		{
			platform: config.ConversionPlatformMeta,
			cfg:      config.ConversionPlatformConfig{Enabled: true, AccountId: "pixel-1", Token: "m-tok", Extra: map[string]string{"ldu": "1"}},
			check: func(t *testing.T, req conversionAdapterRequest) {
				if !strings.Contains(req.Endpoint, "access_token=m-tok") {
					t.Fatal("Meta access_token 缺失")
				}
				var body map[string]interface{}
				_ = json.Unmarshal(req.Body, &body)
				ev := body["data"].([]interface{})[0].(map[string]interface{})
				if ev["event_id"] != p.EventID || ev["event_name"] != "Lead" {
					t.Fatalf("Meta event_id/name 错误：%+v", ev)
				}
				if ev["data_processing_options"].([]interface{})[0] != "LDU" {
					t.Fatal("Meta LDU 未生效")
				}
			},
		},
		{
			platform: config.ConversionPlatformTikTok,
			cfg:      config.ConversionPlatformConfig{Enabled: true, AccountId: "tt-pixel", Token: "tt-tok"},
			check: func(t *testing.T, req conversionAdapterRequest) {
				if req.Headers["Access-Token"] != "tt-tok" {
					t.Fatal("TikTok Access-Token 缺失")
				}
				var body map[string]interface{}
				_ = json.Unmarshal(req.Body, &body)
				ev := body["data"].([]interface{})[0].(map[string]interface{})
				if ev["user"].(map[string]interface{})["ttclid"] != longClick {
					t.Fatal("TikTok ttclid 被截断或缺失")
				}
			},
		},
		{
			platform: config.ConversionPlatformMicrosoft,
			cfg:      config.ConversionPlatformConfig{Enabled: true, AccountId: "uet-1", Token: "ms-tok"},
			check: func(t *testing.T, req conversionAdapterRequest) {
				if req.Headers["Authorization"] != "Bearer ms-tok" || !strings.Contains(req.Endpoint, "uet-1") {
					t.Fatalf("Microsoft UET 端点/鉴权错误：%s", req.Endpoint)
				}
			},
		},
		{
			platform: config.ConversionPlatformLinkedIn,
			cfg:      config.ConversionPlatformConfig{Enabled: true, AccountId: "acct", Token: "li-tok", Extra: map[string]string{"conversion_rule_id": "rule-1"}},
			check: func(t *testing.T, req conversionAdapterRequest) {
				if req.Headers["Authorization"] != "Bearer li-tok" || req.Headers["LinkedIn-Version"] == "" {
					t.Fatal("LinkedIn 鉴权/版本头缺失")
				}
				var body map[string]interface{}
				_ = json.Unmarshal(req.Body, &body)
				if len(body["userIds"].([]interface{})) != 2 {
					t.Fatal("LinkedIn 多 userIds 未构造")
				}
			},
		},
		{
			platform: config.ConversionPlatformBaidu,
			cfg:      config.ConversionPlatformConfig{Enabled: true, Token: "bd-tok"},
			check: func(t *testing.T, req conversionAdapterRequest) {
				var body map[string]interface{}
				_ = json.Unmarshal(req.Body, &body)
				if body["logidUrl"] != p.LandingURL || !strings.Contains(req.Endpoint, "token=bd-tok") {
					t.Fatalf("百度 logidUrl/token 异常：%s %+v", req.Endpoint, body)
				}
			},
		},
		{
			platform: config.ConversionPlatformOcean,
			cfg:      config.ConversionPlatformConfig{Enabled: true, Token: "oc-tok"},
			check: func(t *testing.T, req conversionAdapterRequest) {
				if req.Headers["Access-Token"] != "oc-tok" {
					t.Fatal("巨量 Access-Token 缺失")
				}
			},
		},
		{
			platform: config.ConversionPlatformTencent,
			cfg:      config.ConversionPlatformConfig{Enabled: true, AccountId: "10001", Token: "tx-tok"},
			check: func(t *testing.T, req conversionAdapterRequest) {
				var body map[string]interface{}
				_ = json.Unmarshal(req.Body, &body)
				actions := body["actions"].([]interface{})
				url := actions[0].(map[string]interface{})["action_param"].(map[string]interface{})["url"]
				if url != p.LandingURL {
					t.Fatal("腾讯 actions[].url 未保留落地页")
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.platform, func(t *testing.T) {
			req, err := buildConversionAdapterRequest(tc.platform, tc.cfg, p)
			if err != nil {
				t.Fatalf("构造 %s 请求失败：%v", tc.platform, err)
			}
			tc.check(t, req)
		})
	}
	// google 缺少必需配置时必须明确报错，不能静默发空请求。
	if _, err := buildConversionAdapterRequest(config.ConversionPlatformGoogle,
		config.ConversionPlatformConfig{Enabled: true, Token: "x"}, p); err == nil {
		t.Fatal("Google 缺少 conversion_action 时应报错")
	}
	// 海外平台不做通用负向回传。
	if _, err := buildConversionAdapterRequest(config.ConversionPlatformMeta,
		config.ConversionPlatformConfig{Enabled: true, AccountId: "1", Token: "t"}, p); err != nil {
		t.Fatalf("Meta 正常事件不应报错：%v", err)
	}
}

func TestConversionNormalizationAndBackoff(t *testing.T) {
	if got := normalizeConversionEmail("  User.Name+promo@Gmail.com "); got != "username@gmail.com" {
		t.Fatalf("gmail 规范化失败：%q", got)
	}
	if got := normalizeConversionPhone("0086 13800138000"); got != "" {
		t.Fatalf("带空格号码应拒绝而非猜测：%q", got)
	}
	if got := normalizeConversionPhone("+14155552671"); got != "+14155552671" {
		t.Fatalf("E.164 号码规范化失败：%q", got)
	}
	if a, p := conversionConsentValues(""); a != "DENIED" || p != "DENIED" {
		t.Fatal("空同意必须 DENIED")
	}
	if a, p := conversionConsentValues("granted"); a != "GRANTED" || p != "GRANTED" {
		t.Fatal("显式 granted 必须 GRANTED")
	}
	b1 := conversionBackoffSeconds(1)
	b2 := conversionBackoffSeconds(5)
	if b1 < conversionBackoffBaseSec || b2 <= b1 || b2 > conversionBackoffMaxSec+conversionBackoffMaxSec/4 {
		t.Fatalf("退避区间异常：%d / %d", b1, b2)
	}
}

func TestSendConversionAdapterRequestRetrySemantics(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/bad":
			w.WriteHeader(http.StatusBadRequest)
		case "/busy":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		}
	}))
	defer srv.Close()
	for _, tc := range []struct {
		path      string
		wantErr   bool
		retryable bool
	}{
		{"/ok", false, false},
		{"/bad", true, false},
		{"/busy", true, true},
		{"/redirect", true, false},
	} {
		code, _, err, retryable := sendConversionAdapterRequest(config.ConversionPlatformGoogle, conversionAdapterRequest{
			Endpoint: srv.URL + tc.path, Body: []byte(`{}`),
		})
		if (err != nil) != tc.wantErr || retryable != tc.retryable {
			t.Errorf("%s: code=%d err=%v retryable=%v，期望 err=%v retryable=%v",
				tc.path, code, err, retryable, tc.wantErr, tc.retryable)
		}
	}
}

func TestConversionNoopWithoutDB(t *testing.T) {
	site := &Website{}
	site.RecordConversionTouch(&model.StatEvent{EventName: StatEventPageView, ClickId: "x"})
	site.RecordConversionConsent("v", "s", "granted", "", "", false, time.Now())
	site.SyncConversionLead(&model.Guestbook{Id: 1}, 0, time.Now())
	site.SyncConversionOrder(&model.Order{Id: 1}, 0, time.Now())
	site.ReleaseConversionLead(1, true)
	_ = site.RetryConversionPostback(1)
	site.processConversionPostbacks()
	if err := site.MarkConversionLead(&model.Guestbook{Id: 1}, "qualified", "", 0, time.Now()); err == nil {
		t.Fatal("无 DB 时 MarkConversionLead 应返回错误")
	}
	_ = fmt.Sprintf("%v", site.GetConversionSummary(0, 0))
}

func TestConversionSecretRedactionAndURLSanitizing(t *testing.T) {
	urls := []string{
		"https://graph.facebook.com/v21.0/123/events?access_token=SECRET123&foo=bar",
		"https://bat.bing.com/bat/event/tag?access_token=TOKEN-X",
		`{"error":{"message":"Bearer abcdef123456 invalid"}}`,
	}
	for _, raw := range urls {
		got := redactConversionSecrets(raw)
		if strings.Contains(got, "SECRET123") || strings.Contains(got, "TOKEN-X") || strings.Contains(got, "abcdef123456") {
			t.Fatalf("回传凭据未脱敏：%s", got)
		}
	}
	clean := stripSensitiveQueryParams("https://example.com/landing?gclid=abc123&fbclid=def&utm_source=google&token=secret")
	if strings.Contains(clean, "gclid") || strings.Contains(clean, "fbclid") || strings.Contains(clean, "secret") ||
		!strings.Contains(clean, "utm_source=google") {
		t.Fatalf("回传 URL 脱参异常：%s", clean)
	}
	if err := conversionPlatformResponseError(config.ConversionPlatformTikTok, `{"code":40100,"message":"invalid access token"}`); err == nil {
		t.Fatal("TikTok 2xx 业务错误码未识别")
	}
	if err := conversionPlatformResponseError(config.ConversionPlatformGoogle, `{"errors":[{"code":400}]}`); err == nil {
		t.Fatal("Google 部分失败信封未识别")
	}
	if err := conversionPlatformResponseError(config.ConversionPlatformMeta, `{"events_received":1}`); err != nil {
		t.Fatalf("Meta 正常响应被误判：%v", err)
	}
}

// 转化总开关关闭时 RecordConversionConsent 必须直接返回、不触达数据库
// （反向对照：去掉 cfg.Open 判断会在 nil Dialector 上 panic）。
func TestRecordConversionConsentRequiresOpen(t *testing.T) {
	site := &Website{DB: &gorm.DB{}}
	site.PluginConversion = &config.PluginConversionConfig{Open: false}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("转化关闭时不应触达数据库：%v", r)
		}
	}()
	site.RecordConversionConsent("hash", "sess", "granted", "", "", false, time.Now())
}
