package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/paypal"
	"github.com/go-pay/xlog"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// PayPal 支付链路的三个坑（都只在真钱真通知的环境里才暴露）：
//
//	① 退款必须用 capture id：payment.terrace_id 存的是下单时的 order id，
//	   /v2/payments/captures/{capture_id}/refund 只认 capture id，
//	   传 order id 会得到 404 "The specified resource does not exist"；
//	② 回调验签必须用 PayPal 发来的**原始请求体**：PayPal 的签名是对
//	   transmissionId|transmissionTime|webhookId|crc32(rawBody) 做的，把 JSON 反序列化
//	   再序列化一次（字段顺序/空白/转义都会变）CRC 就对不上，验签永远失败；
//	③ 退款完成要幂等：后台退款和 PAYMENT.CAPTURE.REFUNDED 通知会同时到达，
//	   只有拿到「状态迁移」的那一次才允许写退款流水。

const (
	paypalProdBaseURL    = "https://api-m.paypal.com"
	paypalSandboxBaseURL = "https://api-m.sandbox.paypal.com"
	// PayPal-Request-Id 是 PayPal 的幂等键：同一笔退款重试必须复用同一个值，
	// 否则网络超时后的重试会被当成一笔新退款，重复出金。
	paypalRequestIdHeader = "PayPal-Request-Id"
	// ⚠️ 是 notifications 不是 notify-webhook：写成 /v1/notify-webhook/... 会得到
	// 404 Not Found（PayPal 没有这个路由），所有真实通知都会验签失败。
	paypalVerifyPath = "/v1/notifications/verify-webhook-signature"
)

func paypalBaseURL(isProd bool) string {
	if isProd {
		return paypalProdBaseURL
	}
	return paypalSandboxBaseURL
}

// paypalVerifySignatureURL 单独抽成变量，测试里替换成 httptest 地址。
var paypalVerifySignatureURL = func(isProd bool) string {
	return paypalBaseURL(isProd) + paypalVerifyPath
}

// paypalProxyURL 让测试把 SDK 指到本地 httptest 服务（生产为 nil，走官方域名）。
var paypalProxyURL func() (prod, sandbox string)

func newPaypalClient(account *model.PaymentAccount) (*paypal.Client, error) {
	if account == nil {
		return nil, errors.New("payment account is nil")
	}
	if account.PayConfig.AppId == "" || account.PayConfig.AppSecret == "" {
		return nil, errors.New("paypal client_id / client_secret 未配置")
	}
	// WithoutAutoRefreshToken：这里的 client 是一次性的，自动刷新会留下一个永不退出的 goroutine。
	opts := []paypal.Option{paypal.WithoutAutoRefreshToken()}
	if paypalProxyURL != nil {
		if prod, sandbox := paypalProxyURL(); prod != "" || sandbox != "" {
			opts = append(opts, paypal.WithProxyUrl(prod, sandbox))
		}
	}
	return paypal.NewClient(account.PayConfig.AppId, account.PayConfig.AppSecret,
		!account.PayConfig.Sandbox, opts...)
}

// ensurePaypalColumns 给老库补 capture_id / order_refunds.terrace_id。
//
// 不能只靠 AutoMigrateDB：它只在 last_run_version != config.Version 时执行（升级才跑），
// 而这两个字段在退款链路上是「缺了就报 Unknown column」的硬依赖，所以放 InitModelData 里
// 每次初始化都幂等补一次。
func (w *Website) ensurePaypalColumns() error {
	if w.DB == nil {
		return nil
	}
	if w.DB.Migrator().HasTable(&model.Payment{}) {
		if err := dialect.AddColumnIfMissingMySQL(w.DB, "payments", "capture_id", "varchar(64) NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if w.DB.Migrator().HasTable(&model.OrderRefund{}) {
		if err := dialect.AddColumnIfMissingMySQL(w.DB, "order_refunds", "terrace_id", "varchar(64) NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	return nil
}

// ── 回调验签 ────────────────────────────────────────────────────────────

// PaypalSignatureHeaders PayPal 回调的验签头（注意是单 n 的 Paypal，与网关头名一致）。
type PaypalSignatureHeaders struct {
	AuthAlgo         string
	CertUrl          string
	TransmissionId   string
	TransmissionSig  string
	TransmissionTime string
}

// Empty 判断验签头是否齐全。缺任何一个都不要发请求——PayPal 只会回一个含糊的 FAILURE。
func (h PaypalSignatureHeaders) Empty() bool {
	return h.AuthAlgo == "" || h.CertUrl == "" || h.TransmissionId == "" ||
		h.TransmissionSig == "" || h.TransmissionTime == ""
}

// BuildPaypalVerifyBody 拼 /v1/notifications/verify-webhook-signature 的请求体。
//
// webhook_event 必须是**原始字节**：PayPal 的签名里带着 crc32(原始通知正文)，
// 这里如果塞反序列化后的结构体/Map，JSON 会被重新编码（map 还会随机化字段顺序），
// CRC 立刻对不上，验签 100% 失败。所以整个 body 手拼，事件部分原样拷贝。
func BuildPaypalVerifyBody(h PaypalSignatureHeaders, webhookId string, rawEvent []byte) ([]byte, error) {
	if webhookId == "" {
		return nil, errors.New("webhook_id 为空：请在支付账号里填写当前环境（沙盒/正式）的 PayPal Webhook ID")
	}
	if len(rawEvent) == 0 {
		return nil, errors.New("原始通知正文为空，无法验签")
	}
	if !json.Valid(rawEvent) {
		return nil, errors.New("原始通知正文不是合法 JSON")
	}
	// 去掉前后空白，避免把 PayPal 的换行拼进 webhook_event 造成字节偏移。
	rawEvent = bytes.TrimSpace(rawEvent)

	var buf bytes.Buffer
	buf.WriteString(`{"auth_algo":`)
	buf.Write(mustJSONString(h.AuthAlgo))
	buf.WriteString(`,"cert_url":`)
	buf.Write(mustJSONString(h.CertUrl))
	buf.WriteString(`,"transmission_id":`)
	buf.Write(mustJSONString(h.TransmissionId))
	buf.WriteString(`,"transmission_sig":`)
	buf.Write(mustJSONString(h.TransmissionSig))
	buf.WriteString(`,"transmission_time":`)
	buf.Write(mustJSONString(h.TransmissionTime))
	buf.WriteString(`,"webhook_id":`)
	buf.Write(mustJSONString(webhookId))
	buf.WriteString(`,"webhook_event":`)
	buf.Write(rawEvent)
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

func mustJSONString(s string) []byte {
	b, err := json.Marshal(s)
	if err != nil {
		return []byte(`""`)
	}
	return b
}

type paypalVerifyResponse struct {
	VerificationStatus string `json:"verification_status"`
}

// callPaypalVerifySignature 直接发 HTTP，不用 SDK 的 BodyMap（见 BuildPaypalVerifyBody 的注释）。
func callPaypalVerifySignature(ctx context.Context, verifyURL, accessToken string, body []byte) (*paypalVerifyResponse, error) {
	if accessToken == "" {
		return nil, errors.New("paypal access token 为空")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, verifyURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("paypal verify signature http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out paypalVerifyResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("paypal verify signature 响应解析失败: %w, body: %s", err, string(raw))
	}
	return &out, nil
}

// VerifyPaypalWebhook 用原始正文 + 验签头 + 该环境的 webhook_id 验签。
func (w *Website) VerifyPaypalWebhook(account *model.PaymentAccount, headers PaypalSignatureHeaders, rawEvent []byte) error {
	if headers.Empty() {
		return errors.New("缺少 PayPal 验签头（PAYPAL-TRANSMISSION-*）")
	}
	if account == nil {
		return errors.New("payment account is nil")
	}
	webhookId := account.PayConfig.WebhookId
	body, err := BuildPaypalVerifyBody(headers, webhookId, rawEvent)
	if err != nil {
		return err
	}
	client, err := newPaypalClient(account)
	if err != nil {
		return err
	}
	res, err := callPaypalVerifySignature(context.Background(), paypalVerifySignatureURL(!account.PayConfig.Sandbox), client.AccessToken, body)
	if err != nil {
		return err
	}
	if res.VerificationStatus != "SUCCESS" {
		return fmt.Errorf("paypal webhook verify failed: status=%q (sandbox=%v, webhook_id=%s)",
			res.VerificationStatus, account.PayConfig.Sandbox, webhookId)
	}
	return nil
}

// paypalIssueIs 判断 PayPal 错误响应里是否含指定 issue（如 ORDER_ALREADY_CAPTURED）。
func paypalIssueIs(res *paypal.ErrorResponse, issue string) bool {
	if res == nil {
		return false
	}
	if res.Name == issue {
		return true
	}
	for _, d := range res.Details {
		if d.Issue == issue {
			return true
		}
	}
	return false
}

// finishPaypalApproved 处理「订单其实已经扣过款」的 APPROVED 通知。
//
// 走 TraceQuery 记账（内部是 MarkPaymentPaid 的 paid_time=0 闸门，重投只空转）。
// 查询失败**不能**回 500：PayPal 会因为 500 一直重投，而真正的记账还有
// PAYMENT.CAPTURE.COMPLETED 通知兜底，这里只记日志。
func (w *Website) finishPaypalApproved(payment *model.Payment) error {
	if payment == nil {
		return nil
	}
	payment.PayWay = config.PayWayPaypal
	if err := w.TraceQuery(payment); err != nil {
		logPaymentEvent(w.CachePath, payment.PaymentId, "CHECKOUT.ORDER.APPROVED",
			"订单已扣款但查询收尾失败（本次按成功应答，等待 CAPTURE.COMPLETED）: "+err.Error())
	}
	return nil
}

// ── 退款 ────────────────────────────────────────────────────────────────

// paypalRefundRequestId 同一笔退款（同一 order_refunds 行）重试复用同一个值。
func paypalRefundRequestId(refund *model.OrderRefund) string {
	if refund.RefundId != "" {
		return refund.RefundId
	}
	return fmt.Sprintf("anqicms-refund-%d", refund.Id)
}

// firstPaypalCaptureId 从订单详情里取 capture id：优先已完成的，其次第一个非空的。
func firstPaypalCaptureId(detail *paypal.OrderDetail) string {
	if detail == nil {
		return ""
	}
	var fallback string
	for _, pu := range detail.PurchaseUnits {
		if pu == nil || pu.Payments == nil {
			continue
		}
		for _, c := range pu.Payments.Captures {
			if c == nil || c.Id == "" {
				continue
			}
			if c.Status == "COMPLETED" || c.Status == "PARTIALLY_REFUNDED" {
				return c.Id
			}
			if fallback == "" {
				fallback = c.Id
			}
		}
	}
	return fallback
}

func (w *Website) savePaypalCaptureId(payment *model.Payment, captureId string) {
	if payment == nil {
		return
	}
	if captureId == "" || payment.CaptureId == captureId {
		return
	}
	payment.CaptureId = captureId
	if payment.Id > 0 && w.DB != nil {
		w.DB.Model(&model.Payment{}).Where("id = ?", payment.Id).UpdateColumn("capture_id", captureId)
	}
}

// ResolvePaypalCaptureId 拿到退款要用的 capture id：
// 先看库里存的，再回查订单详情（必要时先 capture 一次），最后落库。
func (w *Website) ResolvePaypalCaptureId(ctx context.Context, client *paypal.Client, payment *model.Payment) (string, error) {
	if payment == nil {
		return "", errors.New("payment is nil")
	}
	if payment.CaptureId != "" {
		return payment.CaptureId, nil
	}
	if payment.TerraceId == "" {
		return "", errors.New("支付单没有 terrace_id（PayPal order id），无法定位扣款")
	}
	ppRsp, err := client.OrderDetail(ctx, payment.TerraceId, make(gopay.BodyMap))
	if err != nil {
		return "", fmt.Errorf("查询 PayPal 订单失败（order_id=%s）：%w", payment.TerraceId, err)
	}
	if ppRsp.Code != paypal.Success || ppRsp.Response == nil {
		return "", fmt.Errorf("查询 PayPal 订单失败（order_id=%s）：%s", payment.TerraceId, ppRsp.Error)
	}
	detail := ppRsp.Response
	if detail.Status == "APPROVED" {
		// 用户已授权但还没扣款：先 capture，钱到账后才能退
		captureRsp, cErr := client.OrderCapture(ctx, payment.TerraceId, nil)
		if cErr != nil {
			return "", fmt.Errorf("capture PayPal 订单失败（order_id=%s）：%w", payment.TerraceId, cErr)
		}
		if captureRsp.Code == paypal.Success && captureRsp.Response != nil {
			detail = captureRsp.Response
		}
	}
	captureId := firstPaypalCaptureId(detail)
	if captureId == "" {
		return "", fmt.Errorf("PayPal 订单 %s 里没有 capture（status=%s），可能尚未扣款", payment.TerraceId, detail.Status)
	}
	w.savePaypalCaptureId(payment, captureId)
	return captureId, nil
}

// syncPaypalRefund 用退款单号回查状态。
// 返回 done=是否已完成，retry=是否应该重新发起退款。
func (w *Website) syncPaypalRefund(ctx context.Context, client *paypal.Client, refund *model.OrderRefund) (done bool, retry bool, err error) {
	ppRsp, err := client.PaymentRefundDetail(ctx, refund.TerraceId)
	if err != nil {
		return false, false, err
	}
	if ppRsp.Code == http.StatusNotFound {
		// 查不到这笔退款单：说明上次其实没建成，可以重新发起
		return false, true, nil
	}
	if ppRsp.Code != paypal.Success || ppRsp.Response == nil {
		// 401/500 这类不能当成「没建成」去重发退款，否则会重复出金
		return false, false, fmt.Errorf("查询 PayPal 退款单失败（refund_id=%s）：%s", refund.TerraceId, ppRsp.Error)
	}
	switch ppRsp.Response.Status {
	case "COMPLETED":
		return true, false, nil
	case "PENDING":
		return false, false, nil
	default: // CANCELLED / FAILED
		return false, true, nil
	}
}

// RefundPaypalPayment 用 capture id 向 PayPal 发起退款。
//
// 返回 completed=false 表示 PayPal 已受理但还在 PENDING，此时**不能**把本地退款标成已完成，
// 等 PAYMENT.CAPTURE.REFUNDED 通知或下次重试收尾。
func (w *Website) RefundPaypalPayment(ctx context.Context, payment *model.Payment, refund *model.OrderRefund) (completed bool, err error) {
	if payment == nil || refund == nil {
		return false, errors.New("payment or refund is nil")
	}
	if payment.PayWay != config.PayWayPaypal {
		return false, fmt.Errorf("payment %s 不是 PayPal 支付", payment.PaymentId)
	}
	if payment.PaidTime == 0 {
		return false, fmt.Errorf("支付单 %s 未支付，无法退款", payment.PaymentId)
	}
	if refund.Amount <= 0 || refund.Amount > payment.Amount {
		return false, fmt.Errorf("退款金额 %d 非法（支付金额 %d）", refund.Amount, payment.Amount)
	}
	account, err := w.GetPaymentAccountById(payment.PaymentAccountId)
	if err != nil {
		return false, err
	}
	client, err := newPaypalClient(account)
	if err != nil {
		return false, err
	}
	return w.refundPaypalWithClient(ctx, client, payment, refund)
}

// refundPaypalWithClient 退款主体（拆出来是为了让单测能直接喂一个指向假 PayPal 的 client）。
func (w *Website) refundPaypalWithClient(ctx context.Context, client *paypal.Client, payment *model.Payment, refund *model.OrderRefund) (completed bool, err error) {
	// 已经向 PayPal 发起过（有退款单号）：先查状态，别重复调退款接口
	if refund.TerraceId != "" {
		done, retry, sErr := w.syncPaypalRefund(ctx, client, refund)
		if sErr != nil {
			return false, sErr
		}
		if !retry {
			return done, nil
		}
	}

	captureId, err := w.ResolvePaypalCaptureId(ctx, client, payment)
	if err != nil {
		return false, err
	}

	bm := make(gopay.BodyMap)
	if refund.Amount < payment.Amount {
		// 部分退款必须显式带金额；全额退款不带 amount，由 PayPal 按 capture 金额退
		bm.SetBodyMap("amount", func(b gopay.BodyMap) {
			b.Set("currency_code", "USD").
				Set("value", fmt.Sprintf("%.2f", float64(refund.Amount)/100))
		})
	}
	if note := truncateRunes(strings.TrimSpace(strings.ReplaceAll(refund.Remark, "%", "")), 120); note != "" {
		bm.Set("note_to_payer", note)
	}

	client.SetRequestHeader(paypalRequestIdHeader, paypalRefundRequestId(refund))
	ppRsp, err := client.PaymentCaptureRefund(ctx, captureId, bm)
	if err != nil {
		return false, fmt.Errorf("PayPal 退款请求失败（capture_id=%s）：%w", captureId, err)
	}
	// ⚠️ 成功返回码是 paypal.Success(0)，不是 HTTP 200/201。SDK 在 2xx 时把 Code 设成 Success，
	// 非 2xx 才把 Code 覆盖成真实状态码，用 200/201 判断会永远走失败分支。
	if ppRsp == nil || ppRsp.Code != paypal.Success || ppRsp.Response == nil {
		msg := ""
		if ppRsp != nil {
			msg = ppRsp.Error
			if ppRsp.ErrorResponse != nil && ppRsp.ErrorResponse.Message != "" {
				msg = ppRsp.ErrorResponse.Message
			}
		}
		return false, fmt.Errorf("PayPal 退款失败（capture_id=%s）：%s", captureId, msg)
	}

	if refund.TerraceId != ppRsp.Response.Id && ppRsp.Response.Id != "" {
		// 不在这里直接写库：外层可能在事务里（持有退款单/订单行锁），由调用方统一持久化。
		refund.TerraceId = ppRsp.Response.Id
	}
	library.DebugLog(w.CachePath, "paypal_refund", ppRsp.Response.Id, ppRsp.Response.Status)

	if ppRsp.Response.Status == "PENDING" {
		// 让后台看到「PayPal 还在处理」，而不是一条莫名的待处理记录
		refund.Remark = truncateRunes("PayPal refund "+ppRsp.Response.Id+" pending", 255)
		return false, nil
	}
	return true, nil
}

// ensureOrderRefund 按作用域（detailId=0 整单 / >0 明细）取退款单，没有就补一张。
// 已有记录金额 <=0 时补金额，不覆盖已有部分金额。
func (w *Website) ensureOrderRefund(order *model.Order, detailId uint, amount int64) (*model.OrderRefund, error) {
	if order == nil {
		return nil, errors.New("order is nil")
	}
	tx := w.DB.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	refund, err := w.ensureOrderRefundTx(tx, order, detailId, amount)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	if err = tx.Commit().Error; err != nil {
		return nil, err
	}
	return refund, nil
}

// CompleteGatewayRefund 把「网关已退款」落到本地（PayPal / Stripe 的退款通知都走这里）。
//
// 匹配规则（fail closed）：
//   - 优先按 terrace_id 精确匹配本地退款单；
//   - 无 terrace_id 时按 order_id + amount + status IN (Waiting, Done) 匹配唯一记录；
//   - 匹配不到或不唯一时记录日志并返回错误，不得回落到「订单第一条退款单」。
func (w *Website) CompleteGatewayRefund(payment *model.Payment, amount int64, terraceRefundId string) error {
	if payment == nil {
		return errors.New("payment is nil")
	}
	order, err := w.GetOrderInfoByOrderId(payment.OrderId)
	if err != nil {
		return err
	}
	terraceRefundId = strings.TrimSpace(terraceRefundId)
	var refund *model.OrderRefund
	if terraceRefundId != "" {
		r, tErr := w.GetOrderRefundByTerraceId(terraceRefundId)
		if tErr == nil {
			refund = r
		} else if !errors.Is(tErr, gorm.ErrRecordNotFound) {
			return tErr
		}
	}
	if refund == nil {
		var list []*model.OrderRefund
		if err = w.DB.Where(dialect.Q(w.DB, "`order_id` = ? AND `amount` = ? AND `status` IN ?"),
			payment.OrderId, amount, []int{config.OrderRefundStatusWaiting, config.OrderRefundStatusDone}).
			Order("id asc").Limit(3).Find(&list).Error; err != nil {
			return err
		}
		switch len(list) {
		case 1:
			refund = list[0]
		case 0:
			// 本地没有申请单：商家在网关后台直接发起的退款（如 PayPal 面板）。
			// 补一张整单退款单再走结算闸门，避免通知被无限重投。
			createAmount := amount
			if createAmount <= 0 {
				createAmount = order.Amount
			}
			if createAmount <= 0 {
				log.Printf("refund notify: cannot create refund for order %s (terrace_id=%q amount=%d)", payment.OrderId, terraceRefundId, amount)
				return fmt.Errorf("refund not found for order %s", payment.OrderId)
			}
			refund = &model.OrderRefund{
				OrderId:   payment.OrderId,
				DetailId:  0,
				UserId:    order.UserId,
				Amount:    createAmount,
				Status:    config.OrderRefundStatusWaiting,
				TerraceId: terraceRefundId,
			}
			if err = w.DB.Create(refund).Error; err != nil {
				return err
			}
		default:
			log.Printf("refund notify: ambiguous refund match for order %s amount=%d count=%d", payment.OrderId, amount, len(list))
			return fmt.Errorf("cannot uniquely match refund for order %s amount=%d (found %d)", payment.OrderId, amount, len(list))
		}
	}
	if refund.OrderId != payment.OrderId {
		log.Printf("refund notify: refund %s belongs to order %s, payment order %s", refund.RefundId, refund.OrderId, payment.OrderId)
		return fmt.Errorf("refund %s does not belong to order %s", refund.RefundId, payment.OrderId)
	}
	if refund.Status == config.OrderRefundStatusDone {
		// 本地已记账：直接返回成功（不重复记账、不让 webhook 重试）
		return nil
	}
	if refund.Status == config.OrderRefundStatusFailed {
		// 网关改口说这笔退成了：以网关为准，恢复为待处理再由闸门推进
		refund.Status = config.OrderRefundStatusWaiting
		if refund.Id > 0 {
			if err = w.DB.Model(&model.OrderRefund{}).Where(dialect.Q(w.DB, "`id` = ?"), refund.Id).
				UpdateColumn("status", refund.Status).Error; err != nil {
				return err
			}
		}
	}
	return w.ApplyRefundGatewayState(refund, order, refundSettleDone, terraceRefundId, "网关退款通知")
}

// CompleteStripeRefund 处理 Stripe 单笔退款（charge.refunded 的 refunds.data 项）。
// 优先按 terrace_id (= refund.id) 精确匹配；已 Done 直接返回成功；匹配失败 fail closed。
func (w *Website) CompleteStripeRefund(payment *model.Payment, refundId string, amount int64) error {
	if payment == nil {
		return errors.New("payment is nil")
	}
	refundId = strings.TrimSpace(refundId)
	if refundId == "" {
		return errors.New("stripe refund id is empty")
	}
	if r, err := w.GetOrderRefundByTerraceId(refundId); err == nil {
		if r.OrderId != payment.OrderId {
			return fmt.Errorf("stripe refund %s belongs to order %s, payment order %s", refundId, r.OrderId, payment.OrderId)
		}
		if r.Status == config.OrderRefundStatusDone {
			return nil
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return w.CompleteGatewayRefund(payment, amount, refundId)
}

// handlePaypalCaptureRefunded 处理 PAYMENT.CAPTURE.REFUNDED。
//
// 这个事件的 resource 是 **refund 对象**（不是 capture）：id 是退款单 id（R-…），
// 所属 capture 在 links[rel=up] 里，金额是 amount.total（本次退款额）。
// 老实现按 capture 解析，既找不到支付单（refund id 与 order id / capture id 都不等），
// 金额也一律回落到本地退款单，通知永远 404 被无限重投。
func (w *Website) handlePaypalCaptureRefunded(payment *model.Payment, res *PaypalWebhookResource) error {
	if res == nil {
		return errors.New("paypal refund resource is nil")
	}
	amount := int64(0)
	// capture 形态才有 seller_receivable_breakdown.total_refunded_amount（累计已退额）；
	// 真实退款通知走下面的 amount.total（本次退款额，部分退款时两者不同）。
	if fen, ok := yuanToFen(res.SellerReceivableBreakdown.TotalRefundedAmount.Value); ok {
		amount = fen
	}
	if amount <= 0 {
		if fen, ok := yuanToFen(res.Amount.Total); ok {
			amount = fen
		}
	}
	// 退款单号只有 refund 对象才有；capture 形态（带 related_ids）不能把它当退款单号写库
	terraceRefundId := ""
	if res.SupplementaryData.RelatedIds.OrderId == "" {
		terraceRefundId = res.Id
	}
	return w.CompleteGatewayRefund(payment, amount, terraceRefundId)
}

// yuanToFen "50.00" -> 5000，解析失败返回 ok=false。
func yuanToFen(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	var f float64
	if _, err := fmt.Sscanf(v, "%f", &f); err != nil {
		return 0, false
	}
	// 用四舍五入而不是截断，避免 49.999999 这类浮点表示误差少一分钱
	return int64(f*100 + 0.5), true
}

// logPaymentEvent 统一记录回调处理结果，方便运营在 cache 日志里对账。
func logPaymentEvent(cachePath, eventId, eventType, msg string) {
	library.DebugLog(cachePath, "payment_event", eventId, eventType, msg)
	xlog.Infof("payment event %s(%s): %s", eventType, eventId, msg)
}
