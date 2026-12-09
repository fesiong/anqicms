package provider

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 2026-12-08 现场（订单 202612060310310084）：
//   1. 退款模板用的是 orderRefund.*，SendRefundOrderEmail 却只塞了 order，
//      邮件里退款单号/金额/原因全是空的；
//   2. 申请退款 + 退款完成回调各发一封，5 秒内收到 2 封。
//
// 下面两条分别锁住「数据要传全」和「只发一次」。

func TestRefundOrderEmailRendersRefundRecord(t *testing.T) {
	site, captures := newMailTransportSite(t, nil)
	site.System = &config.SystemConfig{SiteName: "Test site", BaseUrl: "https://shop.example.invalid"}
	site.PluginSendmail.Templates = []config.EmailTemplate{{
		Key:     "refund_order",
		Open:    true,
		Subject: "Refund {{ orderRefund.OrderId }}",
		Content: "Refund {{ orderRefund.OrderId }} amount {{ orderRefund.Amount }}",
	}}

	user := &model.User{Email: "buyer@example.invalid", UserName: "buyer"}
	order := &model.Order{OrderId: "202612060310310084"}
	refund := &model.OrderRefund{OrderId: order.OrderId, Amount: 1234, Status: config.OrderRefundStatusDone}

	if err := site.SendRefundOrderEmail(user, order, refund); err != nil {
		t.Fatalf("发送退款邮件失败: %v", err)
	}

	capture := nextMailTransportCapture(t, captures)
	message, err := mail.ReadMessage(bytes.NewReader(capture.raw))
	if err != nil {
		t.Fatal(err)
	}
	parts := readMailTransportParts(t, textproto.MIMEHeader(message.Header), message.Body)
	if len(parts) == 0 {
		t.Fatal("邮件没有正文")
	}
	body := string(parts[0].body)
	if !strings.Contains(body, order.OrderId) || !strings.Contains(body, "1234") {
		t.Fatalf("退款邮件没有渲染 orderRefund 数据，正文: %s", body)
	}
}

// 申请退款时只推送事件，不能再发退款状态邮件；只有 SuccessRefundOrder
// （退款真正完成、条件更新抢到闸门的那一次）才允许发。
func TestRefundEmailOnlySentOnceWhenCompleted(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "order.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 order.go 失败: %v", err)
	}

	apply := findMethodDecl(file, "ApplyOrderRefund")
	if apply == nil {
		t.Fatal("找不到 ApplyOrderRefund")
	}
	if n := countSelectorCalls(apply.Body, "SendRefundOrderEmail"); n != 0 {
		t.Fatalf("ApplyOrderRefund 里出现了 %d 次 SendRefundOrderEmail：申请阶段不能发退款完成邮件", n)
	}

	settle := findMethodDecl(file, "SuccessRefundOrder")
	if settle == nil {
		t.Fatal("找不到 SuccessRefundOrder")
	}
	if n := countSelectorCalls(settle.Body, "SendRefundOrderEmail"); n != 1 {
		t.Fatalf("SuccessRefundOrder 里应恰好发送 1 次退款邮件，实际 %d 次", n)
	}

	// 反向对照：确认解析到的确实是这两个函数（否则上面的 0/1 可能是空转）。
	if n := countSelectorCalls(apply.Body, "CreateEvent"); n == 0 {
		t.Fatal("断言空转：ApplyOrderRefund 里连 CreateEvent 都没有")
	}
	if n := countSelectorCalls(settle.Body, "UpdateColumn"); n == 0 {
		t.Fatal("断言空转：SuccessRefundOrder 里连状态更新都没有")
	}
}

func countSelectorCalls(body *ast.BlockStmt, name string) int {
	count := 0
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if ok && sel.Sel.Name == name {
			count++
		}
		return true
	})
	return count
}
