package controller

import (
	"os"
	"strings"
	"testing"
)

// 2026-12-08 现场：PayPal 支付完回跳 /return/paypal/pay 显示中文
// 「订单支付成功」，右下角 Back 还会退回 PayPal 支付页。
//
// 回跳页必须是英文，并给出去会员订单页的入口，且不能再用 history.back()。
func TestPaypalReturnPageIsEnglishAndGoesToOrders(t *testing.T) {
	src, err := os.ReadFile("return.go")
	if err != nil {
		t.Fatalf("读取 return.go 失败: %v", err)
	}
	text := string(src)

	if !strings.Contains(text, `"Payment successful"`) {
		t.Fatal("支付成功文案必须是英文 Payment successful")
	}
	if !strings.Contains(text, `"/account/myorder"`) {
		t.Fatal("回跳页必须跳转到会员订单页 /account/myorder")
	}
	if strings.Contains(text, "javascript:history.back()") {
		t.Fatal("回跳页不能再用 history.back()：上一页是 PayPal 支付页")
	}
	if strings.Contains(text, "ctx.Tr(\"paymentSuccessful\")") {
		t.Fatal("成功文案不能走 ctx.Tr，站点语言为中文时会显示「订单支付成功」")
	}

	// 反向对照：确认读到的确实是 PayPal 回跳处理函数。
	if !strings.Contains(text, "func PaypalReturnResult(ctx iris.Context)") {
		t.Fatal("断言空转：return.go 里找不到 PaypalReturnResult")
	}
	if !strings.Contains(text, "TraceQuery(payment)") {
		t.Fatal("断言空转：PaypalReturnResult 必须回查支付状态")
	}
}
