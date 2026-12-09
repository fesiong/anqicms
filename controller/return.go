package controller

import (
	"html"
	"strings"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/provider"
)

func PaypalReturnResult(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	terraceId := strings.TrimSpace(ctx.URLParam("token"))
	if terraceId == "" {
		showPaypalReturnPage(ctx, "Payment parameter error")
		return
	}

	payment, err := currentSite.GetPaymentInfoByTerraceId(terraceId)
	if err != nil {
		showPaypalReturnPage(ctx, "Payment parameter error")
		return
	}

	if payment.PaidTime > 0 {
		// 已经支付过了
		showPaypalReturnPage(ctx, "Payment successful")
		return
	}

	// query order detail first
	err = currentSite.TraceQuery(payment)
	if payment.PaidTime > 0 {
		// 支付成功
		showPaypalReturnPage(ctx, "Payment successful")
	} else {
		showPaypalReturnPage(ctx, "Payment was not completed. Please contact support if you have been charged.")
	}
}

func PaypalCancelResult(ctx iris.Context) {
	ShowMessage(ctx, ctx.Tr("paymentCanceled"), nil)
}

// showPaypalReturnPage 渲染 PayPal 回跳结果页。
//
// 这里不能用 ShowMessage：它固定带一个 history.back() 的返回按钮，
// 而 PayPal 回跳的上一页是 PayPal 自己的支付页，点返回会回到 PayPal。
// 页面文案固定英文（PayPal 买家多为英文用户），并自动跳到会员订单页。
func showPaypalReturnPage(ctx iris.Context, message string) {
	currentSite := provider.CurrentSite(ctx)
	baseUrl := currentSite.System.BaseUrl
	if currentSite.System.FrontUrl != "" {
		baseUrl = currentSite.System.FrontUrl
	}
	ordersUrl := strings.TrimRight(baseUrl, "/") + "/account/myorder"

	escapedUrl := html.EscapeString(ordersUrl)
	escapedMessage := html.EscapeString(message)
	ctx.Header("Content-Type", "text/html; charset=utf-8")
	ctx.WriteString(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta http-equiv="refresh" content="3;url=` + escapedUrl + `"><title>Payment Result</title><style>body{background:#f4f5f7;margin:0;padding:20px;font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Arial,sans-serif;color:#333}.box{margin:50px auto 0;padding:24px;border:1px solid #eee;background:#fff;max-width:640px}.actions{margin-top:30px;text-align:right}a{display:inline-block;border:1px solid #777;color:#777;padding:8px 16px;text-decoration:none}</style></head><body><div class="box"><div>` + escapedMessage + `</div><div class="actions"><a href="` + escapedUrl + `">View My Orders</a></div></div></body></html>`)
}
