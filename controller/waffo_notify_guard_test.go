package controller

import (
	"os"
	"strings"
	"testing"
)

// 锁住 Waffo 回调的处理顺序与验签约束：
//  1. 必须用原始 body + X-SIGNATURE 校验 Waffo 公钥签名，验签通过前不得改任何数据；
//  2. 退款分支必须排在「已支付就直接返回」之前（退款单一定已支付，否则永远进不了退款收尾）；
//  3. 回调响应必须是 Waffo 约定的 {"message":"success"/"failed"}。
func TestNotifyWaffoGuards(t *testing.T) {
	src, err := os.ReadFile("apiNotify.go")
	if err != nil {
		t.Fatalf("读取 apiNotify.go 失败: %v", err)
	}
	text := string(src)
	start := strings.Index(text, "func NotifyWaffo(ctx iris.Context) {")
	if start < 0 {
		t.Fatal("断言空转：apiNotify.go 里找不到 NotifyWaffo")
	}
	body := text[start:]
	if end := strings.Index(body, "\nfunc "); end > 0 {
		body = body[:end]
	}

	if !strings.Contains(body, `ctx.GetHeader("X-SIGNATURE")`) {
		t.Fatal("必须从 X-SIGNATURE 请求头取 Waffo 签名")
	}
	if !strings.Contains(body, "ctx.GetBody()") || strings.Contains(body, "ReadJSON") {
		t.Fatal("必须用原始 body 验签，不能 ReadJSON 后重新序列化")
	}
	if !strings.Contains(body, "provider.VerifyWaffoSignature(body, signature, account.PayConfig.WebhookId)") {
		t.Fatal("必须用原始 body + 账号的 Waffo 公钥验签")
	}
	if !strings.Contains(body, `{"message":"`) || !strings.Contains(body, "respond(\"success\")") || !strings.Contains(body, `respond("failed")`) {
		t.Fatal("回调响应必须是 {\"message\":\"success\"} / {\"message\":\"failed\"}")
	}
	if !strings.Contains(body, "provider.WaffoEventRefund") || !strings.Contains(body, "provider.WaffoEventPayment") {
		t.Fatal("必须同时处理 PAYMENT_NOTIFICATION 与 REFUND_NOTIFICATION")
	}

	refundIdx := strings.Index(body, "case provider.WaffoEventRefund:")
	paymentIdx := strings.Index(body, "case provider.WaffoEventPayment:")
	paidIdx := strings.Index(body, "payment.PaidTime > 0")
	if refundIdx < 0 || paymentIdx < 0 || paidIdx < 0 {
		t.Fatalf("分支缺失：refund=%d payment=%d paid=%d", refundIdx, paymentIdx, paidIdx)
	}
	if refundIdx > paidIdx {
		t.Fatal("退款分支必须排在所有 payment.PaidTime > 0 短路之前")
	}

	verifyIdx := strings.Index(body, "provider.VerifyWaffoSignature(")
	markIdx := strings.Index(body, "MarkPaymentPaid(")
	refundProcessIdx := strings.Index(body, "HandleWaffoRefundNotify(")
	if verifyIdx < 0 || markIdx < 0 || refundProcessIdx < 0 {
		t.Fatal("缺少验签/记账/退款收尾调用")
	}
	if verifyIdx > markIdx || verifyIdx > refundProcessIdx {
		t.Fatal("验签必须排在 MarkPaymentPaid / HandleWaffoRefundNotify 之前")
	}
	if !strings.Contains(body, "provider.WaffoOrderIsPaid(result.OrderStatus)") {
		t.Fatal("只有 PAY_SUCCESS 才能进入记账分支")
	}
	if !strings.Contains(body, "amountFen != payment.Amount") {
		t.Fatal("必须校验回调金额与本地支付单一致")
	}
}
