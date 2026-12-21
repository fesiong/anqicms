package provider

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 固定向量由 OpenSSL 独立生成（与 Go 实现无关）：
//
//	openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048
//	openssl pkey -in priv.pem -outform DER | base64        # 商户私钥（PKCS#8 DER）
//	openssl pkey -in priv.pem -pubout -outform DER | base64# Waffo 公钥（X.509 SPKI DER）
//	openssl dgst -sha256 -sign priv.pem -out sig.bin msg.txt
//
// Waffo 规则：对原始报文做 SHA256withRSA(PKCS#1 v1.5)，签名 base64。
const (
	waffoVecMessage = `{"paymentRequestId":"202612211200000001","orderAmount":"19.90"}`
	waffoVecPriv    = "MIIEvAIBADANBgkqhkiG9w0BAQEFAASCBKYwggSiAgEAAoIBAQCRgm1rVZj6cdNVDj7RraBcj0VAylVPutwLU01M6V+WKnVug7viMGYU6kfWqI2WAjq9ANFtMXDMcTNnTVeIQRSZmB0B/Vv7BFIl/Xy7r+XglVo5T771mbMe3kDBVIuV65nBp7LAMNFAKSlz4pIdFjsDnrUhYqgB1aklHj9TNKx48XA+XeXDiMUvUcljy6KBP6tB4uEeZvgOLS+wCqguYlUyAnnsQij5GElI9/c81wugx5mcQJZYTmXGp2/XQUbT+RqqFsRWdCyTjZXbk0HTQocsDwumcmBquFE4NfzcJll/CEEuSgkZdIim1plc6e+99uuYyUs1LYsOd6/Sq4m9aV9PAgMBAAECggEAFuhXLI4xwr/Xuuy+tAjnFZtSlkQkUSSETt4i7chRzZTKnwbrNc1TzNgjTiaD/8lDEQ1Hay7c6LqrkohJDwDb6uBZNL571BVWj3eMQwoKoSQyK5Kj6At1+RaZUDZssUIBl0y85efpkXXJel6BjUW6LbQ3JNXgyEUoV1kfNAy3WGTBb1OEB1nTwYtB4bz78GQYuSL8J40OIiU2uie9Ve2GDbcP4rhvE9UkNx2FGwwkpGZd63HSkImksEAVYMIM608orgZefERiWX82NOrQGFJNAF3yKLtk79inps8QdTceM3iQ6KmuNd2OhwOeuPW5jYVQ8mUrtUveaoqiwy/199yVgQKBgQDHSgHeVnhRAtd7b7Mi3imOfnLx0l3l6i0Xq+9SbbPEm0U/ASzGujBhcwdn+j+vd9Ytv5I1H0Cp9LDcZJ6ydvnFNziEn+/LhS+uuTaOqcnC/8kpaE2K8uLmR0owxGsYGZBDpCtWNzWK5gPV/oZfEVHPvA/EinsJr4hMFJlr2e0TgQKBgQC66qJjPAn2d0Ls7Op3sBZLrXLORWSZOcoOVIL2oYJDV60TLK3Y8NQtwAl9iuNLBqotc5ub7pl1QcKg4AitaiiI5GuHhCBx7m6VguGRpld/XVDM7LV48yXomnt9lHXoSyLmXySYRYNZ/ajADeZAMJypPKiAlq8wCePU/WLQinuazwKBgHKUal6a+LIbICkoH6Z8dQgoS44dlT8LVMG3aPHLgQAZBccjtcrMYeSlbiyqBNOt4saKzlUckuEkfks4zsVtAk4RYb1e90/cU33xnxyHIimrRs032t14qFwdwNopFCnXCMrbKM95Dp+9f5cZr8gY/SCiz64AsJzw/zw+27bWpSgBAoGAfWQ8TfAQCuyU1BZXcLWLL3eLRf9dbkFLYHOna8aLeZvOusdFVPyyioKCm1raAhHVhipBIMle3z+fToccqyFFUhhSXpXvoh6+xsQHiMsbdZDnTKIbV6leK/2+jE9VDeGh5wO6rAAuDufRFg39AeDap9nOfH0Zx1NLKS5W5OmR5BcCgYBq3VQBE9Lk/unqFWTL2QmLyY7rYc7ssyrKzvcskiAOYZmBJ9ioa/X4gkU+R/OyLyKDVpjNWDzXHbOUXSOa0hsFa051LqfdD2UJgSoNuaoYZK4mOxiO+WlNr2BPmkYkgkEnJvpjJE4Wpb1TkDrgCurC2kIh6/u0XgwVP0luHv0w4w=="
	waffoVecPub     = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAkYJta1WY+nHTVQ4+0a2gXI9FQMpVT7rcC1NNTOlflip1boO74jBmFOpH1qiNlgI6vQDRbTFwzHEzZ01XiEEUmZgdAf1b+wRSJf18u6/l4JVaOU++9ZmzHt5AwVSLleuZwaeywDDRQCkpc+KSHRY7A561IWKoAdWpJR4/UzSsePFwPl3lw4jFL1HJY8uigT+rQeLhHmb4Di0vsAqoLmJVMgJ57EIo+RhJSPf3PNcLoMeZnECWWE5lxqdv10FG0/kaqhbEVnQsk42V25NB00KHLA8LpnJgarhRODX83CZZfwhBLkoJGXSIptaZXOnvvfbrmMlLNS2LDnev0quJvWlfTwIDAQAB"
	waffoVecSig     = "Btkr6e0iC4VlsvP9gvaeEjF1smkoKFjdTwk3l80bt+pSguA/4hdvYwVXl3v/VDMerujQLVV8DVF6XJL9lfaAwhlg13/E6woENuVWy8cnmgvjtiv5oKOJ1T6alKf1Pxai3fCVYnl4Dm/zDwf5HWue4mDgEHncSxgYqBnZDjp7+mrWoONM+oo/s+Tri9tBkpmfgAEKEbvUaqgiOXI9lpTsrR1D15vcEKbLgH350gu35+EnJxRVRjUU3vuN8lbXGmj3dC1ZN2l0pbVpFL63OJ2PcVp739aOYHDGVcSAphc72UE+VbKu1P7wEiNvRu/tZK2FDqBGv+Q4KWeK9FfKiU3dGg=="
)

func TestWaffoSignMatchesOpenSSLVector(t *testing.T) {
	got, err := WaffoSign([]byte(waffoVecMessage), waffoVecPriv)
	if err != nil {
		t.Fatalf("WaffoSign failed: %v", err)
	}
	if got != waffoVecSig {
		t.Fatalf("签名与 OpenSSL 向量不一致\n got %s\nwant %s", got, waffoVecSig)
	}

	// PEM 形态的 PKCS#8 私钥必须等价
	der, _ := base64.StdEncoding.DecodeString(waffoVecPriv)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	pemGot, err := WaffoSign([]byte(waffoVecMessage), pemKey)
	if err != nil {
		t.Fatalf("PEM 私钥签名失败: %v", err)
	}
	if pemGot != waffoVecSig {
		t.Fatalf("PEM 私钥与 Base64 DER 结果应一致，got %s", pemGot)
	}

	// 验签通过
	if err := VerifyWaffoSignature([]byte(waffoVecMessage), waffoVecSig, waffoVecPub); err != nil {
		t.Fatalf("正确签名应通过，got %v", err)
	}
	pubDER, _ := base64.StdEncoding.DecodeString(waffoVecPub)
	pemPub := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}))
	if err := VerifyWaffoSignature([]byte(waffoVecMessage), waffoVecSig, pemPub); err != nil {
		t.Fatalf("PEM 公钥验签应通过，got %v", err)
	}

	// 反向对照：篡改 body、篡改签名、换错公钥、缺参都必须报错
	tampered := `{"paymentRequestId":"202612211200000001","orderAmount":"1.90"}`
	if err := VerifyWaffoSignature([]byte(tampered), waffoVecSig, waffoVecPub); err == nil || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("篡改报文必须验签失败，got %v", err)
	}
	if err := VerifyWaffoSignature([]byte(waffoVecMessage), "AAAA"+waffoVecSig[4:], waffoVecPub); err == nil {
		t.Fatal("篡改签名必须验签失败")
	}
	if err := VerifyWaffoSignature([]byte(waffoVecMessage), "", waffoVecPub); err == nil || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("缺签名必须明确报错，got %v", err)
	}
	if err := VerifyWaffoSignature([]byte(waffoVecMessage), waffoVecSig, ""); err == nil || !strings.Contains(err.Error(), "public key") {
		t.Fatalf("缺公钥必须明确报错，got %v", err)
	}
	if _, err := WaffoSign([]byte(waffoVecMessage), ""); err == nil || !strings.Contains(err.Error(), "private key") {
		t.Fatalf("缺私钥必须明确报错，got %v", err)
	}
}

func TestWaffoAmountConversions(t *testing.T) {
	valid := map[string]int64{
		"0.01":    1,
		"0.10":    10,
		"1.00":    100,
		"19.9":    1990,
		"19.90":   1990,
		"100":     10000,
		" 12.34 ": 1234,
	}
	for in, want := range valid {
		got, err := WaffoAmountFen(in)
		if err != nil || got != want {
			t.Fatalf("WaffoAmountFen(%q)=%d,%v; want %d", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "-1.00", "abc", "1.234", "1.2.3", "1.2x", "$10", "10."} {
		if _, err := WaffoAmountFen(bad); err == nil {
			t.Fatalf("非法金额 %q 应报错", bad)
		}
	}
	for fen, want := range map[int64]string{0: "0.00", 5: "0.05", 100: "1.00", 1999: "19.99", 123456: "1234.56"} {
		if got := WaffoAmountString(fen); got != want {
			t.Fatalf("WaffoAmountString(%d)=%s want %s", fen, got, want)
		}
	}
}

func TestWaffoStatuses(t *testing.T) {
	if !WaffoOrderIsPaid(WaffoOrderStatusPaySuccess) {
		t.Fatal("PAY_SUCCESS 应判定已支付")
	}
	for _, s := range []string{
		WaffoOrderStatusPayInProgress,
		WaffoOrderStatusAuthorizationRequired,
		WaffoOrderStatusAuthedWaitingCapture,
		WaffoOrderStatusOrderClose,
		"", "pay_success",
	} {
		if WaffoOrderIsPaid(s) {
			t.Fatalf("%q 不能判定为已支付", s)
		}
	}
	if waffoRefundSettleState(WaffoRefundStatusInProgress) != refundSettlePending {
		t.Fatal("REFUND_IN_PROGRESS 必须是 pending，不能算已退款")
	}
	if waffoRefundSettleState(WaffoRefundStatusFullyRefunded) != refundSettleDone ||
		waffoRefundSettleState(WaffoRefundStatusPartiallyRefunded) != refundSettleDone {
		t.Fatal("ORDER_FULLY_REFUNDED / ORDER_PARTIALLY_REFUNDED 应算退款完成")
	}
	if waffoRefundSettleState(WaffoRefundStatusFailed) != refundSettleFailed {
		t.Fatal("ORDER_REFUND_FAILED 应算退款失败")
	}
	if waffoRefundSettleState("SOMETHING_NEW") != refundSettlePending {
		t.Fatal("未知退款状态必须保守地当作 pending")
	}
}

func TestWaffoOrderActionParsing(t *testing.T) {
	web := &WaffoOrderCreated{OrderAction: `{"actionType":"WEB","webUrl":"https://cashier.waffo.com/web"}`}
	if u, err := web.CheckoutURL(); err != nil || u != "https://cashier.waffo.com/web" {
		t.Fatalf("WEB action 取 webUrl，got %q, %v", u, err)
	}
	deeplink := &WaffoOrderCreated{OrderAction: `{"actionType":"DEEPLINK","webUrl":"https://x/web","deeplinkUrl":"airpay://pay?x=1"}`}
	if u, err := deeplink.CheckoutURL(); err != nil || u != "airpay://pay?x=1" {
		t.Fatalf("DEEPLINK action 取 deeplinkUrl，got %q, %v", u, err)
	}
	// 被多包一层的 JSON 字符串也兼容
	doubled := jsonString(t, `{"actionType":"WEB","webUrl":"https://cashier.waffo.com/double"}`)
	if u, err := (&WaffoOrderCreated{OrderAction: doubled}).CheckoutURL(); err != nil || u != "https://cashier.waffo.com/double" {
		t.Fatalf("双重编码 orderAction 应能解析，got %q, %v", u, err)
	}
	for _, bad := range []string{"", "{}", `{"actionType":"WEB"}`, "not-json", `"not-json"`} {
		if _, err := ParseWaffoOrderAction(bad); err == nil {
			t.Fatalf("非法 orderAction %q 应报错", bad)
		}
	}
}

func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestWaffoApiUrlAndCurrency(t *testing.T) {
	if got := WaffoApiUrl(nil); got != WaffoDefaultApiUrl {
		t.Fatalf("默认网关应为 %s, got %s", WaffoDefaultApiUrl, got)
	}
	if got := WaffoApiUrl(&model.PaymentAccount{PayConfig: model.PayConfig{Sandbox: true}}); got != WaffoSandboxApiUrl {
		t.Fatalf("沙盒网关应为 %s, got %s", WaffoSandboxApiUrl, got)
	}
	if got := WaffoApiUrl(&model.PaymentAccount{PayConfig: model.PayConfig{ApiUrl: "https://proxy.example.com/", Sandbox: true}}); got != "https://proxy.example.com" {
		t.Fatalf("自定义网关应优先并去尾斜杠，got %s", got)
	}
	if got := WaffoCurrency(&model.PaymentAccount{}); got != "USD" {
		t.Fatalf("缺省币种应为 USD, got %s", got)
	}
	if got := WaffoCurrency(&model.PaymentAccount{PayConfig: model.PayConfig{PriceCurrency: " hkd "}}); got != "HKD" {
		t.Fatalf("币种应大写入库，got %s", got)
	}
}

// 测试用 RSA 密钥对生成（与生产代码路径无关，仅用于 httptest 联调）。
type waffoTestKeys struct {
	privB64 string
	pubB64  string
}

func genWaffoTestKeys(t *testing.T) waffoTestKeys {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return waffoTestKeys{
		privB64: base64.StdEncoding.EncodeToString(privDER),
		pubB64:  base64.StdEncoding.EncodeToString(pubDER),
	}
}

func TestWaffoCreateOrderProtocol(t *testing.T) {
	merchant := genWaffoTestKeys(t)
	waffo := genWaffoTestKeys(t)

	mode := "ok"
	var seen map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/order/create" {
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || r.Header.Get("X-API-KEY") != "api-key-1" ||
			r.Header.Get("X-API-VERSION") != WaffoApiVersion {
			t.Errorf("请求方法/头不符合规范: %s %v", r.Method, r.Header)
		}
		if err := VerifyWaffoSignature(body, r.Header.Get("X-SIGNATURE"), merchant.pubB64); err != nil {
			t.Errorf("请求签名校验失败: %v", err)
		}
		seen = map[string]interface{}{}
		_ = json.Unmarshal(body, &seen)

		var data interface{}
		code := "0"
		switch mode {
		case "ok":
			data = map[string]interface{}{
				"paymentRequestId": "202612211200000001",
				"merchantOrderId":  "ORD-1",
				"acquiringOrderId": "ACQ-1",
				"orderStatus":      "PAY_IN_PROGRESS",
				"orderAction":      `{"actionType":"WEB","webUrl":"https://cashier.waffo.com/checkout/ACQ-1"}`,
			}
		case "biz-error":
			code = "A0003"
		case "no-acquiring":
			data = map[string]interface{}{"paymentRequestId": "202612211200000001", "orderAction": `{"actionType":"WEB","webUrl":"https://x"}`}
		}
		respBody, _ := json.Marshal(map[string]interface{}{"code": code, "msg": "msg", "data": data})
		signKey := waffo.privB64
		if mode == "bad-sig" {
			signKey = merchant.privB64
		}
		sig, _ := WaffoSign(respBody, signKey)
		if mode != "missing-sig" {
			w.Header().Set("X-SIGNATURE", sig)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(respBody)
	}))
	defer server.Close()

	account := &model.PaymentAccount{PayConfig: model.PayConfig{
		AppId:         "api-key-1",
		AppSecret:     merchant.privB64,
		Account:       "M-100",
		WebhookId:     waffo.pubB64,
		PriceCurrency: "hkd",
		ApiUrl:        server.URL,
	}}
	payment := &model.Payment{PaymentId: "202612211200000001", OrderId: "ORD-1", UserId: 7, Remark: "Test Order 100%", Amount: 1990}

	created, err := (&Website{}).CreateWaffoOrder(payment, account, "https://shop.test/notify/waffo/pay", "https://shop.test/success", "https://shop.test/cancel")
	if err != nil {
		t.Fatalf("CreateWaffoOrder failed: %v", err)
	}
	if url, err := created.CheckoutURL(); err != nil || url != "https://cashier.waffo.com/checkout/ACQ-1" {
		t.Fatalf("checkout url wrong: %q %v", url, err)
	}
	if payment.TerraceId != "ACQ-1" {
		t.Fatalf("acquiringOrderId 应落到 payment.TerraceId，got %q", payment.TerraceId)
	}

	// 请求字段必须齐全且符合 Waffo 要求
	if seen["paymentRequestId"] != "202612211200000001" || seen["merchantOrderId"] != "ORD-1" ||
		seen["orderCurrency"] != "HKD" || seen["orderAmount"] != "19.90" ||
		seen["notifyUrl"] != "https://shop.test/notify/waffo/pay" || seen["orderDescription"] != "Test Order 100" ||
		seen["orderRequestedAt"] == "" || seen["paymentInfo"].(map[string]interface{})["productName"] != "ONE_TIME_PAYMENT" {
		t.Fatalf("下单字段不符合预期: %s", mustJSON(seen))
	}
	if seen["merchantInfo"].(map[string]interface{})["merchantId"] != "M-100" {
		t.Fatalf("merchantInfo.merchantId 丢失: %s", mustJSON(seen))
	}
	ui := seen["userInfo"].(map[string]interface{})
	if ui["userId"] != "7" || ui["userEmail"] != "7@examples.com" || ui["userTerminal"] != "WEB" {
		t.Fatalf("userInfo 不符合预期: %s", mustJSON(ui))
	}

	// 反向对照：响应签名错误/缺失/业务错误/缺 acquiringOrderId 都必须失败
	for _, m := range []string{"bad-sig", "missing-sig", "biz-error", "no-acquiring"} {
		mode = m
		p := &model.Payment{PaymentId: "202612211200000001", OrderId: "ORD-1", Amount: 1990}
		if _, err := (&Website{}).CreateWaffoOrder(p, account, "https://shop.test/notify/waffo/pay", "https://x", "https://y"); err == nil {
			t.Fatalf("mode=%s 应失败", m)
		}
		if p.TerraceId != "" {
			t.Fatalf("mode=%s 失败时不能写入 terrace_id", m)
		}
	}

	// 账户配置缺失必须提前报错，不能发出无密钥请求
	for name, acc := range map[string]*model.PaymentAccount{
		"nil":         nil,
		"no api key":  {PayConfig: model.PayConfig{AppSecret: merchant.privB64, Account: "M-100"}},
		"no priv key": {PayConfig: model.PayConfig{AppId: "k", Account: "M-100"}},
		"no merchant": {PayConfig: model.PayConfig{AppId: "k", AppSecret: merchant.privB64}},
	} {
		if _, err := (&Website{}).CreateWaffoOrder(payment, acc, "https://n", "https://s", "https://c"); err == nil {
			t.Fatalf("%s 应报配置错误", name)
		}
	}
}

func mustJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestWaffoRefundProtocol(t *testing.T) {
	merchant := genWaffoTestKeys(t)
	waffo := genWaffoTestKeys(t)

	var refundCalls, inquiryCalls int
	var seen map[string]interface{}
	refundStatus := WaffoRefundStatusInProgress
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := VerifyWaffoSignature(body, r.Header.Get("X-SIGNATURE"), merchant.pubB64); err != nil {
			t.Errorf("请求签名失败: %v", err)
		}
		var data interface{}
		switch r.URL.Path {
		case "/api/v1/order/refund":
			refundCalls++
			seen = map[string]interface{}{}
			_ = json.Unmarshal(body, &seen)
			data = map[string]interface{}{
				"refundRequestId":        seen["refundRequestId"],
				"acquiringOrderId":       "ACQ-1",
				"acquiringRefundOrderId": "AR-1",
				"refundAmount":           "19.90",
				"refundStatus":           refundStatus,
			}
		case "/api/v1/refund/inquiry":
			inquiryCalls++
			data = map[string]interface{}{
				"refundRequestId":        "R-1",
				"acquiringRefundOrderId": "AR-1",
				"refundStatus":           refundStatus,
			}
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		respBody, _ := json.Marshal(map[string]interface{}{"code": "0", "msg": "ok", "data": data})
		sig, _ := WaffoSign(respBody, waffo.privB64)
		w.Header().Set("X-SIGNATURE", sig)
		_, _ = w.Write(respBody)
	}))
	defer server.Close()

	account := &model.PaymentAccount{PayConfig: model.PayConfig{
		AppId: "api-key-1", AppSecret: merchant.privB64, Account: "M-100", WebhookId: waffo.pubB64, ApiUrl: server.URL,
	}}
	payment := &model.Payment{PaymentId: "P-1", PayWay: config.PayWayWaffo, PaidTime: 123, TerraceId: "ACQ-1", Amount: 1990}
	refund := &model.OrderRefund{RefundId: "R-1", Amount: 1990, Remark: "user refund"}

	// 未支付的支付单不能退款
	unpaid := *payment
	unpaid.PaidTime = 0
	if _, err := (&Website{}).RefundWaffoPayment(account, &unpaid, refund, "https://shop.test/notify/waffo/pay"); err == nil {
		t.Fatal("未支付支付单退款应报错")
	}
	// 非 Waffo 渠道不能走该通道
	other := *payment
	other.PayWay = config.PayWayNowpayment
	if _, err := (&Website{}).RefundWaffoPayment(account, &other, refund, ""); err == nil {
		t.Fatal("非 Waffo 支付单应报错")
	}
	// 金额非法
	badAmount := &model.OrderRefund{RefundId: "R-2", Amount: 2000}
	if _, err := (&Website{}).RefundWaffoPayment(account, payment, badAmount, ""); err == nil {
		t.Fatal("退款金额超过实付应报错")
	}

	state, err := (&Website{}).RefundWaffoPayment(account, payment, refund, "https://shop.test/notify/waffo/pay")
	if err != nil {
		t.Fatalf("退款请求失败: %v", err)
	}
	if state != refundSettlePending {
		t.Fatalf("REFUND_IN_PROGRESS 应返回 pending，got %v", state)
	}
	if refund.TerraceId != "AR-1" {
		t.Fatalf("acquiringRefundOrderId 应落到 refund.TerraceId，got %q", refund.TerraceId)
	}
	if refundCalls != 1 {
		t.Fatalf("应调用一次退款接口，got %d", refundCalls)
	}
	if seen["refundRequestId"] != "R-1" || seen["acquiringOrderId"] != "ACQ-1" || seen["merchantId"] != "M-100" ||
		seen["refundAmount"] != "19.90" || seen["refundReason"] != "user refund" ||
		seen["refundNotifyUrl"] != "https://shop.test/notify/waffo/pay" || seen["requestedAt"] == "" {
		t.Fatalf("退款请求字段不符合预期: %s", mustJSON(seen))
	}

	// 已有退款单号时先查后不重发；结果随查询状态收敛
	refundStatus = WaffoRefundStatusFullyRefunded
	state, err = (&Website{}).RefundWaffoPayment(account, payment, refund, "https://shop.test/notify/waffo/pay")
	if err != nil || state != refundSettleDone {
		t.Fatalf("已退款的退款单应查询到 done，got %v, %v", state, err)
	}
	if refundCalls != 1 || inquiryCalls != 1 {
		t.Fatalf("已有 terraceId 时不应重复发起退款: refund=%d inquiry=%d", refundCalls, inquiryCalls)
	}

	// 退款失败/未知状态不会被误判为完成
	refundStatus = WaffoRefundStatusFailed
	if got := waffoRefundSettleState(refundStatus); got != refundSettleFailed {
		t.Fatalf("ORDER_REFUND_FAILED 应为 failed，got %v", got)
	}
}

func TestParseWaffoWebhook(t *testing.T) {
	paymentBody := []byte(`{"eventType":"PAYMENT_NOTIFICATION","result":{"paymentRequestId":"P-1","merchantOrderId":"O-1","acquiringOrderId":"A-1","orderStatus":"PAY_SUCCESS","orderCurrency":"USD","orderAmount":"19.90","finalDealAmount":"19.90"}}`)
	event, err := ParseWaffoWebhook(paymentBody)
	if err != nil {
		t.Fatalf("解析支付回调失败: %v", err)
	}
	if event.EventType != WaffoEventPayment {
		t.Fatalf("eventType 错误: %s", event.EventType)
	}
	pay, err := event.PaymentResult()
	if err != nil {
		t.Fatalf("解析 payment result 失败: %v", err)
	}
	if pay.PaymentRequestId != "P-1" || pay.AcquiringOrderId != "A-1" || pay.OrderStatus != WaffoOrderStatusPaySuccess ||
		pay.OrderAmount != "19.90" || pay.OrderCurrency != "USD" {
		t.Fatalf("payment result 字段不符: %+v", pay)
	}
	// 验签使用原始 body
	const priv = waffoVecPriv
	sig, _ := WaffoSign(paymentBody, priv)
	if err := VerifyWaffoSignature(paymentBody, sig, waffoVecPub); err != nil {
		t.Fatalf("原始 body 验签失败: %v", err)
	}
	if err := VerifyWaffoSignature([]byte(strings.Replace(string(paymentBody), `"19.90"`, `"0.01"`, 1)), sig, waffoVecPub); err == nil {
		t.Fatal("篡改回调金额后验签必须失败")
	}

	refundBody := []byte(`{"eventType":"REFUND_NOTIFICATION","result":{"refundRequestId":"R-1","acquiringOrderId":"A-1","acquiringRefundOrderId":"AR-1","origPaymentRequestId":"P-1","refundAmount":"19.90","refundStatus":"ORDER_FULLY_REFUNDED"}}`)
	rev, err := ParseWaffoWebhook(refundBody)
	if err != nil {
		t.Fatalf("解析退款回调失败: %v", err)
	}
	ref, err := rev.RefundResult()
	if err != nil {
		t.Fatalf("解析 refund result 失败: %v", err)
	}
	if ref.RefundRequestId != "R-1" || ref.RefundStatus != WaffoRefundStatusFullyRefunded || ref.AcquiringRefundOrderId != "AR-1" {
		t.Fatalf("refund result 字段不符: %+v", ref)
	}

	for _, bad := range []string{"", "{}", `{"eventType":"PAYMENT_NOTIFICATION"}`, `{"result":{}}`, "not-json"} {
		if ev, err := ParseWaffoWebhook([]byte(bad)); err == nil && ev != nil {
			if _, pErr := ev.PaymentResult(); pErr == nil {
				t.Fatalf("非法回调 %q 应报错", bad)
			}
		}
	}
}
