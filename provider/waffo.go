package provider

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"kandaoni.com/anqicms/library/dialect"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// Waffo（waffo.com）全球收单：托管收银台 Checkout 模式。
//
// 协议要点（以官网 openapi.json 与 waffo-go v2 SDK 为准）：
//   - 所有接口 POST + application/json，请求头必须带 X-API-KEY / X-SIGNATURE / X-API-VERSION: 1.0.0；
//   - X-SIGNATURE 是对**实际发送的 JSON 原文**做 SHA256withRSA(PKCS#1 v1.5) 后的 base64，
//     商户私钥是 base64(PKCS#8 DER) 或未加密 PKCS#8 PEM；
//   - 响应体的 X-SIGNATURE 用 Waffo 公钥（base64 X.509 SPKI DER）验签，必须校验；
//   - 回调（Webhook）同样是 X-SIGNATURE + Waffo 公钥验签原始 body，成功回 `{"message":"success"}`、
//     失败回 `{"message":"failed"}`（HTTP 200），Waffo 据此重试最多 8 次；
//   - 订单状态只有 PAY_SUCCESS 表示钱到账；ORDER_CLOSE 是关单（失败/取消/超时）；
//   - 退款是异步的：REFUND_IN_PROGRESS 绝不能算已退款，终态是 ORDER_PARTIALLY_REFUNDED /
//     ORDER_FULLY_REFUNDED / ORDER_REFUND_FAILED，靠通知 + 退款查询（SyncPendingRefunds）收尾。
const (
	WaffoDefaultApiUrl = "https://api.waffo.com"
	WaffoSandboxApiUrl = "https://api-sandbox.waffo.com"
	WaffoApiVersion    = "1.0.0"
	WaffoApiPrefix     = "/api/v1"

	// 订单状态（Order Inquiry / PAYMENT_NOTIFICATION）
	WaffoOrderStatusPayInProgress         = "PAY_IN_PROGRESS"
	WaffoOrderStatusAuthorizationRequired = "AUTHORIZATION_REQUIRED"
	WaffoOrderStatusAuthedWaitingCapture  = "AUTHED_WAITING_CAPTURE"
	WaffoOrderStatusPaySuccess            = "PAY_SUCCESS"
	WaffoOrderStatusOrderClose            = "ORDER_CLOSE"

	// 退款状态（Refund Inquiry / REFUND_NOTIFICATION）
	WaffoRefundStatusInProgress        = "REFUND_IN_PROGRESS"
	WaffoRefundStatusPartiallyRefunded = "ORDER_PARTIALLY_REFUNDED"
	WaffoRefundStatusFullyRefunded     = "ORDER_FULLY_REFUNDED"
	WaffoRefundStatusFailed            = "ORDER_REFUND_FAILED"

	// Webhook 事件类型
	WaffoEventPayment = "PAYMENT_NOTIFICATION"
	WaffoEventRefund  = "REFUND_NOTIFICATION"

	waffoTimestampFormat = "2006-01-02T15:04:05.000Z"
)

// WaffoApiUrl 网关地址。账号里填了 api_url 优先（可指向沙盒/代理），否则按 sandbox 开关选。
func WaffoApiUrl(account *model.PaymentAccount) string {
	if account != nil {
		if apiUrl := strings.TrimSpace(account.PayConfig.ApiUrl); apiUrl != "" {
			return strings.TrimRight(apiUrl, "/")
		}
		if account.PayConfig.Sandbox {
			return WaffoSandboxApiUrl
		}
	}
	return WaffoDefaultApiUrl
}

// WaffoCurrency 订单计价币种（ISO 4217）。payment.Amount 只有数值没有币种，由账号显式声明，缺省 USD。
func WaffoCurrency(account *model.PaymentAccount) string {
	if account != nil {
		if c := strings.ToUpper(strings.TrimSpace(account.PayConfig.PriceCurrency)); c != "" {
			return c
		}
	}
	return "USD"
}

// WaffoAmountString 把分转成网关要求的两位小数字符串（19.99 元 -> "19.99"），不走浮点避免精度误差。
func WaffoAmountString(fen int64) string {
	if fen < 0 {
		return "-" + WaffoAmountString(-fen)
	}
	return fmt.Sprintf("%d.%02d", fen/100, fen%100)
}

// WaffoAmountFen 把网关返回的金额字符串（如 "19.90"）换算成分，与 payment.Amount 对齐。
// 只接受非负十进制、最多两位小数：多位数直接报错，避免悄悄四舍五入造成对账差错。
func WaffoAmountFen(amount string) (int64, error) {
	s := strings.TrimSpace(amount)
	if s == "" {
		return 0, errors.New("waffo amount is empty")
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("waffo amount %q is negative", amount)
	}
	if strings.Count(s, ".") > 1 {
		return 0, fmt.Errorf("waffo amount %q is not a number", amount)
	}
	intPart, fracPart := s, ""
	if idx := strings.IndexByte(s, '.'); idx >= 0 {
		intPart, fracPart = s[:idx], s[idx+1:]
		if fracPart == "" {
			return 0, fmt.Errorf("waffo amount %q is not a number", amount)
		}
	}
	if intPart == "" {
		return 0, fmt.Errorf("waffo amount %q is not a number", amount)
	}
	for _, r := range intPart {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("waffo amount %q is not a number", amount)
		}
	}
	if len(fracPart) > 2 {
		return 0, fmt.Errorf("waffo amount %q has more than 2 decimal places", amount)
	}
	for _, r := range fracPart {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("waffo amount %q is not a number", amount)
		}
	}
	whole, err := strconv.ParseInt(intPart, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("waffo amount %q is out of range", amount)
	}
	fracPart += strings.Repeat("0", 2-len(fracPart))
	cents, err := strconv.ParseInt(fracPart, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("waffo amount %q is not a number", amount)
	}
	if whole > (int64(^uint64(0)>>1)-cents)/100 {
		return 0, fmt.Errorf("waffo amount %q is out of range", amount)
	}
	return whole*100 + cents, nil
}

func waffoNow() string {
	return time.Now().UTC().Format(waffoTimestampFormat)
}

// decodeWaffoKeyString 兼容 PEM 与 base64 DER（去掉换行/空白）两种写法。
func decodeWaffoKeyString(raw string) (*pem.Block, []byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil, errors.New("key is empty")
	}
	if strings.HasPrefix(s, "-----BEGIN ") {
		block, _ := pem.Decode([]byte(s))
		if block == nil {
			return nil, nil, errors.New("invalid PEM key")
		}
		return block, block.Bytes, nil
	}
	compact := strings.Join(strings.Fields(s), "")
	keyBytes, err := base64.StdEncoding.DecodeString(compact)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid base64 key: %v", err)
	}
	return nil, keyBytes, nil
}

// parseWaffoPrivateKey 解析商户私钥：base64 PKCS#8 DER 或未加密 PKCS#8 PEM（兼容 PKCS#1）。
func parseWaffoPrivateKey(raw string) (*rsa.PrivateKey, error) {
	block, keyBytes, err := decodeWaffoKeyString(raw)
	if err != nil {
		return nil, fmt.Errorf("waffo private key invalid: %v", err)
	}
	if block != nil && block.Type == "RSA PRIVATE KEY" {
		key, pErr := x509.ParsePKCS1PrivateKey(keyBytes)
		if pErr != nil {
			return nil, fmt.Errorf("waffo private key invalid: %v", pErr)
		}
		return key, nil
	}
	if key, pErr := x509.ParsePKCS8PrivateKey(keyBytes); pErr == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("waffo private key is not an RSA key")
		}
		return rsaKey, nil
	}
	if key, pErr := x509.ParsePKCS1PrivateKey(keyBytes); pErr == nil {
		return key, nil
	} else {
		return nil, fmt.Errorf("waffo private key invalid: %v", pErr)
	}
}

func parseWaffoPublicKey(raw string) (*rsa.PublicKey, error) {
	block, keyBytes, err := decodeWaffoKeyString(raw)
	if err != nil {
		return nil, fmt.Errorf("waffo public key invalid: %v", err)
	}
	if block != nil && block.Type == "RSA PUBLIC KEY" {
		key, pErr := x509.ParsePKCS1PublicKey(keyBytes)
		if pErr != nil {
			return nil, fmt.Errorf("waffo public key invalid: %v", pErr)
		}
		return key, nil
	}
	pub, pErr := x509.ParsePKIXPublicKey(keyBytes)
	if pErr != nil {
		// 也兼容 PEM 中装的是 PKCS#1 公钥的情况
		if key, kErr := x509.ParsePKCS1PublicKey(keyBytes); kErr == nil {
			return key, nil
		}
		return nil, fmt.Errorf("waffo public key invalid: %v", pErr)
	}
	rsaKey, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("waffo public key is not an RSA key")
	}
	return rsaKey, nil
}

// WaffoSign 对原始报文做 SHA256withRSA(PKCS#1 v1.5) 签名并返回 base64。
// 必须对**实际发送**的字节签名：先序列化一次、签名、发送同一份字节，不能发送时重新 marshal。
func WaffoSign(data []byte, privateKey string) (string, error) {
	if len(data) == 0 {
		return "", errors.New("waffo sign data is empty")
	}
	key, err := parseWaffoPrivateKey(privateKey)
	if err != nil {
		return "", err
	}
	hashed := sha256.Sum256(data)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hashed[:])
	if err != nil {
		return "", fmt.Errorf("waffo sign failed: %v", err)
	}
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyWaffoSignature 用 Waffo 公钥校验响应/回调用原始 body 的 X-SIGNATURE。
// 验签前不得对 body 做反序列化再序列化，必须使用收到的原始字节。
func VerifyWaffoSignature(data []byte, signature, publicKey string) error {
	if strings.TrimSpace(publicKey) == "" {
		return errors.New("waffo public key is empty")
	}
	signature = strings.TrimSpace(signature)
	if signature == "" {
		return errors.New("waffo signature is empty")
	}
	key, err := parseWaffoPublicKey(publicKey)
	if err != nil {
		return err
	}
	sigBytes, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(signature), ""))
	if err != nil {
		return fmt.Errorf("waffo signature is not valid base64: %v", err)
	}
	hashed := sha256.Sum256(data)
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, hashed[:], sigBytes); err != nil {
		return errors.New("waffo signature mismatch")
	}
	return nil
}

// waffoHeaders 生成带签名的请求头，返回请求头与商户号（merchantId 需要放在请求体里）。
func waffoHeaders(account *model.PaymentAccount, body []byte) (map[string]string, string, error) {
	if account == nil {
		return nil, "", errors.New("payment account is nil")
	}
	apiKey := strings.TrimSpace(account.PayConfig.AppId)
	if apiKey == "" {
		return nil, "", errors.New("waffo api key is empty")
	}
	privateKey := strings.TrimSpace(account.PayConfig.AppSecret)
	if privateKey == "" {
		return nil, "", errors.New("waffo private key is empty")
	}
	merchantId := strings.TrimSpace(account.PayConfig.Account)
	if merchantId == "" {
		return nil, "", errors.New("waffo merchant id is empty")
	}
	signature, err := WaffoSign(body, privateKey)
	if err != nil {
		return nil, "", err
	}
	return map[string]string{
		"X-API-KEY":     apiKey,
		"X-SIGNATURE":   signature,
		"X-API-VERSION": WaffoApiVersion,
	}, merchantId, nil
}

// waffoPostJSON 与 paymentPostJSON 类似，但需要拿响应头 X-SIGNATURE 做响应验签。
func waffoPostJSON(apiUrl string, body []byte, header map[string]string) ([]byte, int, http.Header, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiUrl, bytes.NewReader(body))
	if err != nil {
		return nil, 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, resp.Header, err
	}
	return raw, resp.StatusCode, resp.Header, nil
}

type waffoEnvelope struct {
	Code string          `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// waffoPost 调用 Waffo API：签名请求、校验 HTTP 状态、校验响应签名、检查业务 code=="0"。
func (w *Website) waffoPost(account *model.PaymentAccount, path string, payload interface{}) (json.RawMessage, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	headers, _, err := waffoHeaders(account, body)
	if err != nil {
		return nil, err
	}
	raw, status, respHeader, err := waffoPostJSON(WaffoApiUrl(account)+WaffoApiPrefix+path, body, headers)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("waffo http status %d: %s", status, truncateRunes(string(raw), 500))
	}
	if signature := strings.TrimSpace(respHeader.Get("X-SIGNATURE")); signature != "" {
		publicKey := ""
		if account != nil {
			publicKey = account.PayConfig.WebhookId
		}
		if err := VerifyWaffoSignature(raw, signature, publicKey); err != nil {
			return nil, fmt.Errorf("waffo response signature verify failed: %v", err)
		}
	}
	var envelope waffoEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("waffo response decode failed: %v, body: %s", err, truncateRunes(string(raw), 500))
	}
	if envelope.Code != "0" {
		return nil, fmt.Errorf("waffo api error code %s: %s", envelope.Code, envelope.Msg)
	}
	return envelope.Data, nil
}

type waffoMerchantInfo struct {
	MerchantId string `json:"merchantId"`
}

type waffoUserInfo struct {
	UserId       string `json:"userId"`
	UserEmail    string `json:"userEmail"`
	UserTerminal string `json:"userTerminal,omitempty"`
}

type waffoPaymentInfo struct {
	ProductName string `json:"productName"`
}

type waffoCreateOrderRequest struct {
	PaymentRequestId   string            `json:"paymentRequestId"`
	MerchantOrderId    string            `json:"merchantOrderId"`
	OrderCurrency      string            `json:"orderCurrency"`
	OrderAmount        string            `json:"orderAmount"`
	OrderDescription   string            `json:"orderDescription"`
	OrderRequestedAt   string            `json:"orderRequestedAt"`
	NotifyUrl          string            `json:"notifyUrl"`
	SuccessRedirectUrl string            `json:"successRedirectUrl,omitempty"`
	FailedRedirectUrl  string            `json:"failedRedirectUrl,omitempty"`
	CancelRedirectUrl  string            `json:"cancelRedirectUrl,omitempty"`
	MerchantInfo       waffoMerchantInfo `json:"merchantInfo"`
	UserInfo           waffoUserInfo     `json:"userInfo"`
	PaymentInfo        waffoPaymentInfo  `json:"paymentInfo"`
}

// WaffoOrderAction 是 create 响应里 orderAction 字符串解析后的结构。
type WaffoOrderAction struct {
	ActionType  string          `json:"actionType"`
	WebUrl      string          `json:"webUrl"`
	DeeplinkUrl string          `json:"deeplinkUrl"`
	ActionData  json.RawMessage `json:"actionData,omitempty"`
}

// RedirectURL 按 actionType 选跳转地址：DEEPLINK 用 deeplinkUrl，否则用 webUrl。
func (a *WaffoOrderAction) RedirectURL() string {
	if a == nil {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(a.ActionType), "DEEPLINK") {
		if u := strings.TrimSpace(a.DeeplinkUrl); u != "" {
			return u
		}
		return strings.TrimSpace(a.WebUrl)
	}
	if u := strings.TrimSpace(a.WebUrl); u != "" {
		return u
	}
	return strings.TrimSpace(a.DeeplinkUrl)
}

// ParseWaffoOrderAction 解析 orderAction。官方定义是「JSON 字符串」（内层再序列化一次），
// 这里同时兼容直接给对象以及被多包一层的字符串，避免网关形态差异导致取不到收银台地址。
func ParseWaffoOrderAction(orderAction string) (*WaffoOrderAction, error) {
	s := strings.TrimSpace(orderAction)
	if s == "" {
		return nil, errors.New("waffo orderAction is empty")
	}
	var action WaffoOrderAction
	if err := json.Unmarshal([]byte(s), &action); err != nil {
		var inner string
		if strErr := json.Unmarshal([]byte(s), &inner); strErr != nil {
			return nil, fmt.Errorf("waffo orderAction decode failed: %v", err)
		}
		inner = strings.TrimSpace(inner)
		if inner == "" {
			return nil, errors.New("waffo orderAction is empty")
		}
		if err := json.Unmarshal([]byte(inner), &action); err != nil {
			return nil, fmt.Errorf("waffo orderAction decode failed: %v", err)
		}
	}
	if action.RedirectURL() == "" {
		return nil, errors.New("waffo orderAction has no redirect url")
	}
	return &action, nil
}

// WaffoOrderCreated 是 /api/v1/order/create 的 data。
type WaffoOrderCreated struct {
	PaymentRequestId string `json:"paymentRequestId"`
	MerchantOrderId  string `json:"merchantOrderId"`
	AcquiringOrderId string `json:"acquiringOrderId"`
	OrderStatus      string `json:"orderStatus"`
	OrderAction      string `json:"orderAction"`
}

// CheckoutURL 取托管收银台跳转地址。
func (o *WaffoOrderCreated) CheckoutURL() (string, error) {
	if o == nil {
		return "", errors.New("waffo order is nil")
	}
	action, err := ParseWaffoOrderAction(o.OrderAction)
	if err != nil {
		return "", err
	}
	return action.RedirectURL(), nil
}

func (w *Website) waffoUserEmail(userId uint) string {
	if w != nil && w.DB != nil && userId > 0 {
		var email string
		if err := w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`id` = ?"), userId).Pluck("email", &email).Error; err == nil {
			if e := strings.TrimSpace(email); e != "" && len(e) <= 64 {
				return e
			}
		}
	}
	// 官方允许未收集邮箱时传 userId@examples.com 形式的唯一兜底地址，禁止共用占位值
	return fmt.Sprintf("%d@examples.com", userId)
}

// CreateWaffoOrder 创建托管收银台订单，返回 orderAction 与 acquiringOrderId。
// paymentRequestId 固定用 payment.PaymentId（长度 <= 32），回调/查单都靠它映射回本地支付单；
// 网关的 acquiringOrderId 落到 payment.TerraceId，退款接口只认它。
func (w *Website) CreateWaffoOrder(payment *model.Payment, account *model.PaymentAccount, notifyUrl, successUrl, cancelUrl string) (*WaffoOrderCreated, error) {
	if payment == nil {
		return nil, errors.New("payment is nil")
	}
	if account == nil {
		return nil, errors.New("payment account is nil")
	}
	if strings.TrimSpace(payment.PaymentId) == "" {
		return nil, errors.New("waffo payment id is empty")
	}
	if payment.Amount <= 0 {
		return nil, errors.New("waffo order amount must be positive")
	}
	merchantId := strings.TrimSpace(account.PayConfig.Account)
	if merchantId == "" {
		return nil, errors.New("waffo merchant id is empty")
	}
	if strings.TrimSpace(notifyUrl) == "" {
		return nil, errors.New("waffo notify url is empty")
	}
	payload := waffoCreateOrderRequest{
		PaymentRequestId:   payment.PaymentId,
		MerchantOrderId:    payment.OrderId,
		OrderCurrency:      WaffoCurrency(account),
		OrderAmount:        WaffoAmountString(payment.Amount),
		OrderDescription:   paymentOrderTitle(payment.Remark, 128),
		OrderRequestedAt:   waffoNow(),
		NotifyUrl:          notifyUrl,
		SuccessRedirectUrl: successUrl,
		FailedRedirectUrl:  cancelUrl,
		CancelRedirectUrl:  cancelUrl,
		MerchantInfo:       waffoMerchantInfo{MerchantId: merchantId},
		UserInfo: waffoUserInfo{
			UserId:       strconv.FormatUint(uint64(payment.UserId), 10),
			UserEmail:    w.waffoUserEmail(payment.UserId),
			UserTerminal: "WEB",
		},
		PaymentInfo: waffoPaymentInfo{ProductName: "ONE_TIME_PAYMENT"},
	}
	data, err := w.waffoPost(account, "/order/create", payload)
	if err != nil {
		return nil, err
	}
	var created WaffoOrderCreated
	if err := json.Unmarshal(data, &created); err != nil {
		return nil, fmt.Errorf("waffo order create decode failed: %v", err)
	}
	if strings.TrimSpace(created.AcquiringOrderId) == "" {
		return nil, fmt.Errorf("waffo returned no acquiringOrderId: %s", string(data))
	}
	if created.AcquiringOrderId != "" {
		if w.DB != nil {
			if err := w.DB.Model(payment).UpdateColumn("terrace_id", created.AcquiringOrderId).Error; err != nil {
				return nil, fmt.Errorf("waffo save acquiringOrderId failed: %v", err)
			}
		}
		payment.TerraceId = created.AcquiringOrderId
	}
	return &created, nil
}

// WaffoOrderInquiry 是 /api/v1/order/inquiry 的 data（也作为 PAYMENT_NOTIFICATION 的 result）。
type WaffoOrderInquiry struct {
	PaymentRequestId  string        `json:"paymentRequestId"`
	MerchantOrderId   string        `json:"merchantOrderId"`
	AcquiringOrderId  string        `json:"acquiringOrderId"`
	OrderStatus       string        `json:"orderStatus"`
	OrderAction       string        `json:"orderAction"`
	OrderCurrency     string        `json:"orderCurrency"`
	OrderAmount       string        `json:"orderAmount"`
	FinalDealAmount   string        `json:"finalDealAmount"`
	OrderDescription  string        `json:"orderDescription"`
	OrderFailedReason payFlexString `json:"orderFailedReason"`
}

// WaffoOrderIsPaid 判断订单状态是否表示钱已到账：只认 PAY_SUCCESS。
// AUTHED_WAITING_CAPTURE 只是已授权待请款，ORDER_CLOSE 是关单，都不能算支付成功。
func WaffoOrderIsPaid(status string) bool {
	return status == WaffoOrderStatusPaySuccess
}

// InquiryWaffoOrder 用 paymentRequestId 查单，用于回调丢失/主动轮询补单。
func (w *Website) InquiryWaffoOrder(account *model.PaymentAccount, paymentRequestId string) (*WaffoOrderInquiry, error) {
	if strings.TrimSpace(paymentRequestId) == "" {
		return nil, errors.New("waffo paymentRequestId is empty")
	}
	data, err := w.waffoPost(account, "/order/inquiry", map[string]string{
		"paymentRequestId": strings.TrimSpace(paymentRequestId),
	})
	if err != nil {
		return nil, err
	}
	var inquiry WaffoOrderInquiry
	if err := json.Unmarshal(data, &inquiry); err != nil {
		return nil, fmt.Errorf("waffo order inquiry decode failed: %v", err)
	}
	return &inquiry, nil
}

// WaffoRefundResult 是 /api/v1/order/refund、/api/v1/refund/inquiry 的 data，
// 同时也是 REFUND_NOTIFICATION 的 result。
type WaffoRefundResult struct {
	RefundRequestId        string `json:"refundRequestId"`
	MerchantRefundOrderId  string `json:"merchantRefundOrderId"`
	AcquiringOrderId       string `json:"acquiringOrderId"`
	AcquiringRefundOrderId string `json:"acquiringRefundOrderId"`
	OrigPaymentRequestId   string `json:"origPaymentRequestId"`
	RefundAmount           string `json:"refundAmount"`
	RefundStatus           string `json:"refundStatus"`
	RemainingRefundAmount  string `json:"remainingRefundAmount"`
	RefundSource           string `json:"refundSource"`
	RefundReason           string `json:"refundReason"`
}

// waffoRefundSettleState 把网关退款状态映射到本地三态。
// REFUND_IN_PROGRESS 只是受理，必须保持 pending；两个 REFUNDED 才是完成（部分退对单笔退款单也是完成）。
func waffoRefundSettleState(status string) refundSettleState {
	switch strings.TrimSpace(status) {
	case WaffoRefundStatusFullyRefunded, WaffoRefundStatusPartiallyRefunded:
		return refundSettleDone
	case WaffoRefundStatusFailed:
		return refundSettleFailed
	default:
		return refundSettlePending
	}
}

func waffoRefundRemark(state refundSettleState) string {
	switch state {
	case refundSettleDone:
		return "Waffo 退款成功"
	case refundSettleFailed:
		return "Waffo 退款失败，请到 Waffo 商户后台核实"
	default:
		return "Waffo 已受理退款（REFUND_IN_PROGRESS），等待最终结果"
	}
}

type waffoCreateRefundRequest struct {
	RefundRequestId       string `json:"refundRequestId"`
	AcquiringOrderId      string `json:"acquiringOrderId"`
	MerchantRefundOrderId string `json:"merchantRefundOrderId,omitempty"`
	MerchantId            string `json:"merchantId"`
	RequestedAt           string `json:"requestedAt"`
	RefundAmount          string `json:"refundAmount"`
	RefundReason          string `json:"refundReason"`
	RefundNotifyUrl       string `json:"refundNotifyUrl,omitempty"`
}

// RefundWaffoPayment 发起 Waffo 退款。
//
//   - refundRequestId 用本地 refund.RefundId：官方把它作为幂等键，超时重试不会退两笔；
//   - acquiringOrderId 必须用下单返回的网关订单号（payment.TerraceId），不是 paymentRequestId；
//   - 已拿到 acquiringRefundOrderId 时先查退款单状态，避免重复发起；
//   - 返回三态，由 SetOrderRefund 统一走 ApplyRefundGatewayState 收尾。
func (w *Website) RefundWaffoPayment(account *model.PaymentAccount, payment *model.Payment, refund *model.OrderRefund, notifyUrl string) (refundSettleState, error) {
	if payment == nil || refund == nil {
		return refundSettlePending, errors.New("payment or refund is nil")
	}
	if account == nil {
		return refundSettlePending, errors.New("payment account is nil")
	}
	if payment.PayWay != config.PayWayWaffo {
		return refundSettlePending, fmt.Errorf("payment %s is not a waffo payment", payment.PaymentId)
	}
	if payment.PaidTime == 0 {
		return refundSettlePending, fmt.Errorf("payment %s is unpaid, cannot refund", payment.PaymentId)
	}
	if strings.TrimSpace(payment.TerraceId) == "" {
		return refundSettlePending, fmt.Errorf("payment %s is missing waffo acquiringOrderId", payment.PaymentId)
	}
	if refund.Amount <= 0 || refund.Amount > payment.Amount {
		return refundSettlePending, fmt.Errorf("refund amount %d invalid (paid %d)", refund.Amount, payment.Amount)
	}
	if strings.TrimSpace(refund.RefundId) == "" {
		return refundSettlePending, errors.New("refund id is empty")
	}
	merchantId := strings.TrimSpace(account.PayConfig.Account)
	if merchantId == "" {
		return refundSettlePending, errors.New("waffo merchant id is empty")
	}
	if refund.TerraceId != "" {
		if info, err := w.InquiryWaffoRefund(account, refund.RefundId); err == nil {
			return waffoRefundSettleState(info.RefundStatus), nil
		}
	}
	reason := paymentOrderTitle(refund.Remark, 256)
	payload := waffoCreateRefundRequest{
		RefundRequestId:       refund.RefundId,
		AcquiringOrderId:      strings.TrimSpace(payment.TerraceId),
		MerchantRefundOrderId: refund.RefundId,
		MerchantId:            merchantId,
		RequestedAt:           waffoNow(),
		RefundAmount:          WaffoAmountString(refund.Amount),
		RefundReason:          reason,
		RefundNotifyUrl:       notifyUrl,
	}
	data, err := w.waffoPost(account, "/order/refund", payload)
	if err != nil {
		return refundSettlePending, err
	}
	var result WaffoRefundResult
	if err := json.Unmarshal(data, &result); err != nil {
		return refundSettlePending, fmt.Errorf("waffo refund decode failed: %v", err)
	}
	if result.AcquiringRefundOrderId != "" {
		refund.TerraceId = result.AcquiringRefundOrderId
	}
	if strings.TrimSpace(result.RefundStatus) == "" {
		return refundSettlePending, errors.New("waffo refund returned no refundStatus")
	}
	return waffoRefundSettleState(result.RefundStatus), nil
}

// InquiryWaffoRefund 用 refundRequestId（本地 refund.RefundId）查询退款状态。
func (w *Website) InquiryWaffoRefund(account *model.PaymentAccount, refundRequestId string) (*WaffoRefundResult, error) {
	if strings.TrimSpace(refundRequestId) == "" {
		return nil, errors.New("waffo refundRequestId is empty")
	}
	data, err := w.waffoPost(account, "/refund/inquiry", map[string]string{
		"refundRequestId": strings.TrimSpace(refundRequestId),
	})
	if err != nil {
		return nil, err
	}
	var result WaffoRefundResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("waffo refund inquiry decode failed: %v", err)
	}
	return &result, nil
}

// WaffoWebhook 是 Waffo 回调的顶层结构：{"eventType":"...","result":{...}}。
type WaffoWebhook struct {
	EventType string          `json:"eventType"`
	Result    json.RawMessage `json:"result"`
}

// ParseWaffoWebhook 解析回调 body（不验签，验签必须用原始 body 另做）。
func ParseWaffoWebhook(body []byte) (*WaffoWebhook, error) {
	if len(body) == 0 {
		return nil, errors.New("waffo webhook body is empty")
	}
	var event WaffoWebhook
	if err := json.Unmarshal(body, &event); err != nil {
		return nil, fmt.Errorf("waffo webhook decode failed: %v", err)
	}
	if strings.TrimSpace(event.EventType) == "" {
		return nil, errors.New("waffo webhook eventType is empty")
	}
	return &event, nil
}

// PaymentResult 解析 PAYMENT_NOTIFICATION 的 result（结构与订单查询 data 一致）。
func (e *WaffoWebhook) PaymentResult() (*WaffoOrderInquiry, error) {
	if e == nil {
		return nil, errors.New("waffo webhook is nil")
	}
	if len(e.Result) == 0 {
		return nil, errors.New("waffo payment result is empty")
	}
	var result WaffoOrderInquiry
	if err := json.Unmarshal(e.Result, &result); err != nil {
		return nil, fmt.Errorf("waffo payment result decode failed: %v", err)
	}
	if strings.TrimSpace(result.PaymentRequestId) == "" {
		return nil, errors.New("waffo payment result paymentRequestId is empty")
	}
	return &result, nil
}

// RefundResult 解析 REFUND_NOTIFICATION 的 result（结构与退款查询 data 一致）。
func (e *WaffoWebhook) RefundResult() (*WaffoRefundResult, error) {
	if e == nil {
		return nil, errors.New("waffo webhook is nil")
	}
	if len(e.Result) == 0 {
		return nil, errors.New("waffo refund result is empty")
	}
	var result WaffoRefundResult
	if err := json.Unmarshal(e.Result, &result); err != nil {
		return nil, fmt.Errorf("waffo refund result decode failed: %v", err)
	}
	if strings.TrimSpace(result.RefundRequestId) == "" {
		return nil, errors.New("waffo refund result refundRequestId is empty")
	}
	return &result, nil
}

// HandleWaffoRefundNotify 处理已验签的 REFUND_NOTIFICATION：按 refundRequestId 找到本地退款单，
// 统一走 ApplyRefundGatewayState 收敛状态，绝不自行写「已退款」。
func (w *Website) HandleWaffoRefundNotify(refundId, refundStatus, acquiringRefundOrderId string) error {
	if strings.TrimSpace(refundId) == "" {
		return errors.New("waffo refund notify: refundRequestId is empty")
	}
	refund, err := w.GetOrderRefundByRefundId(refundId)
	if err != nil {
		return err
	}
	order, err := w.GetOrderInfoByOrderId(refund.OrderId)
	if err != nil {
		return err
	}
	state := waffoRefundSettleState(refundStatus)
	terrace := strings.TrimSpace(acquiringRefundOrderId)
	if terrace == "" {
		terrace = refund.TerraceId
	}
	return w.ApplyRefundGatewayState(refund, order, state, terrace, waffoRefundRemark(state))
}

// syncWaffoRefundState 供 SyncPendingRefunds 定时回查「已受理未出结果」的 Waffo 退款。
func (w *Website) syncWaffoRefundState(ctx context.Context, payment *model.Payment, refund *model.OrderRefund) refundSettleState {
	if refund == nil {
		return refundSettlePending
	}
	account, err := w.GetPaymentAccountById(payment.PaymentAccountId)
	if err != nil {
		w.debugRefund("refund_sync", "waffo account not found", refund.RefundId, err)
		return refundSettlePending
	}
	result, err := w.InquiryWaffoRefund(account, refund.RefundId)
	if err != nil {
		w.debugRefund("refund_sync", "waffo refund inquiry failed", refund.RefundId, err)
		return refundSettlePending
	}
	if result.AcquiringRefundOrderId != "" && refund.TerraceId == "" {
		refund.TerraceId = result.AcquiringRefundOrderId
	}
	return waffoRefundSettleState(result.RefundStatus)
}
