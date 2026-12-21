package provider

import (
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// preservePluginOrderConfig 备份并恢复订单插件配置，避免污染共享站点对象。
func preservePluginOrderConfig(t *testing.T, w *Website) {
	t.Helper()
	orig := *w.PluginOrder
	t.Cleanup(func() { *w.PluginOrder = orig })
}

// TestIntegralRechargeOrderFlow 覆盖 P1-7 积分充值订单主链路：
// 下单金额/到账积分数落库 → 支付成功自动完成并发放积分（幂等、不叠加完成奖励）→
// 退款按到账积分数（不是金额分）扣回 → 重复退款不重复扣回。
func TestIntegralRechargeOrderFlow(t *testing.T) {
	w := notifyTestSite(t)
	preservePluginOrderConfig(t, w)
	w.PluginOrder.IntegralPrice = 300 // 3.00 元/份（分）
	w.PluginOrder.IntegralQuantity = 50
	w.PluginOrder.FinishIntegral = 7

	buyer := newQuantityTestBuyer(t, w)
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`user_id` = ?", buyer.Id).Delete(&model.IntegralLog{}).Error
		_ = w.DB.Unscoped().Where("`user_id` = ?", buyer.Id).Delete(&model.Finance{}).Error
	})
	cleanupTestOrders(t, w, buyer.Id)

	order, err := w.CreateOrder(buyer.Id, &request.OrderRequest{
		Type:             config.OrderTypeIntegral,
		Quantity:         2,
		QuantityProvided: true,
	})
	if err != nil {
		t.Fatalf("创建积分充值订单失败：%v", err)
	}
	cleanupNotifyBusinessKeys(t, w,
		NotifyEventOrderCreated+":"+order.OrderId,
		NotifyEventOrderPaid+":"+order.OrderId,
	)
	if order.Type != config.OrderTypeIntegral {
		t.Errorf("订单类型应为 integral，实际 %q", order.Type)
	}
	if order.Amount != 600 || order.OriginAmount != 600 {
		t.Errorf("2 份 × 300 分应为 600 分，实际 amount=%d origin=%d", order.Amount, order.OriginAmount)
	}
	if order.IntegralAmount != 100 {
		t.Errorf("2 份 × 50 积分应为 100，实际 %d", order.IntegralAmount)
	}
	if order.Remark != w.Tr("IntegralRecharge") {
		t.Errorf("订单备注应为积分充值文案，实际 %q", order.Remark)
	}
	if order.Status != config.OrderStatusWaiting {
		t.Errorf("新订单状态应为待支付，实际 %d", order.Status)
	}
	var details []*model.OrderDetail
	if err := w.DB.Where("`order_id` = ?", order.OrderId).Find(&details).Error; err != nil {
		t.Fatalf("读取订单明细失败：%v", err)
	}
	if len(details) != 1 {
		t.Fatalf("积分充值订单应有 1 条明细，实际 %d", len(details))
	}
	if details[0].Price != 300 || details[0].Quantity != 2 || details[0].Amount != 600 || details[0].OriginAmount != 600 || details[0].GoodsId != 0 {
		t.Errorf("积分充值明细字段不对：%+v", details[0])
	}
	if got := readUserIntegral(t, w, buyer.Id); got != 0 {
		t.Fatalf("未支付不应发放积分，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", buyer.Id); got != 0 {
		t.Fatalf("未支付不应写积分流水，实际 %d 条", got)
	}

	// 取消未支付订单：不发放积分，也不回补任何商品库存。
	cancelOrder, err := w.CreateOrder(buyer.Id, &request.OrderRequest{Type: config.OrderTypeIntegral})
	if err != nil {
		t.Fatalf("创建待取消积分订单失败：%v", err)
	}
	cleanupNotifyBusinessKeys(t, w, NotifyEventOrderCreated+":"+cancelOrder.OrderId)
	if err := w.SetOrderCanceled(cancelOrder); err != nil {
		t.Fatalf("取消未支付积分订单失败：%v", err)
	}
	if got := readUserIntegral(t, w, buyer.Id); got != 0 {
		t.Errorf("取消未支付积分订单不应发放积分，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", buyer.Id); got != 0 {
		t.Errorf("取消未支付积分订单不应写流水，实际 %d 条", got)
	}

	// 支付成功：自动完成订单并发放积分。
	payment := &model.Payment{
		PaymentId: testPaymentId("ip"),
		OrderId:   order.OrderId,
		UserId:    buyer.Id,
		Amount:    order.Amount,
	}
	if err := w.SuccessPaidOrder(order, payment); err != nil {
		t.Fatalf("支付成功处理失败：%v", err)
	}
	loaded, err := w.GetOrderInfoByOrderId(order.OrderId)
	if err != nil {
		t.Fatalf("读取支付后订单失败：%v", err)
	}
	if loaded.Status != config.OrderStatusCompleted {
		t.Fatalf("积分充值订单支付后应自动完成，实际 status=%d", loaded.Status)
	}
	if loaded.PaidTime == 0 || loaded.FinishedTime == 0 {
		t.Errorf("支付时间/完成时间应已写入：%+v", loaded)
	}
	if loaded.IntegralAmount != 100 {
		t.Errorf("订单到账积分应保持 100，实际 %d", loaded.IntegralAmount)
	}
	if got := readUserIntegral(t, w, buyer.Id); got != 100 {
		t.Fatalf("支付后应到账 100 积分，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ? AND `order_id` = ?", buyer.Id, config.IntegralLogTypeCharge, order.OrderId); got != 1 {
		t.Fatalf("支付成功应写入 1 条充值流水，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", buyer.Id, config.IntegralLogTypeOrderReward); got != 0 {
		t.Fatalf("积分充值订单不应叠加订单完成奖励，实际 %d 条", got)
	}
	var chargeLog model.IntegralLog
	if err := w.DB.Where("`user_id` = ? AND `type` = ?", buyer.Id, config.IntegralLogTypeCharge).Take(&chargeLog).Error; err != nil {
		t.Fatalf("读取充值流水失败：%v", err)
	}
	if chargeLog.Integral != 100 || chargeLog.AfterIntegral != 100 || chargeLog.Remark == "" {
		t.Errorf("充值流水字段不对：%+v", chargeLog)
	}

	// 重复支付回调（订单已完成）与陈旧副本重入完成：不能重复发放积分。
	dupOrder := *loaded
	if err := w.SuccessPaidOrder(&dupOrder, payment); err != nil {
		t.Fatalf("重复支付回调应幂等成功：%v", err)
	}
	stale := *loaded
	stale.Status = config.OrderStatusPaid
	if err := w.SetOrderFinished(&stale); err != nil {
		t.Fatalf("重复完成应幂等成功：%v", err)
	}
	if got := readUserIntegral(t, w, buyer.Id); got != 100 {
		t.Fatalf("重复回调/完成后积分应保持 100，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", buyer.Id, config.IntegralLogTypeCharge); got != 1 {
		t.Fatalf("重复回调/完成后充值流水应仍为 1 条，实际 %d", got)
	}

	// 退款：应扣回到账积分 100（而不是订单金额分 600），订单变已退款。
	refund := &model.OrderRefund{
		OrderId: order.OrderId,
		UserId:  buyer.Id,
		Amount:  order.Amount,
		Status:  config.OrderRefundStatusWaiting,
	}
	if err := w.DB.Create(refund).Error; err != nil {
		t.Fatalf("造退款单失败：%v", err)
	}
	refundOrder := *loaded
	if err := w.SuccessRefundOrder(refund, &refundOrder); err != nil {
		t.Fatalf("积分充值订单退款失败：%v", err)
	}
	if got := readUserIntegral(t, w, buyer.Id); got != 0 {
		t.Fatalf("退款应按到账积分数 100 扣回（余额归 0），实际剩余 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ? AND `order_id` = ?", buyer.Id, config.IntegralLogTypeRefund, order.OrderId); got != 1 {
		t.Fatalf("退款应写入 1 条退款扣回流水，实际 %d", got)
	}
	var refundLog model.IntegralLog
	if err := w.DB.Where("`user_id` = ? AND `type` = ?", buyer.Id, config.IntegralLogTypeRefund).Take(&refundLog).Error; err != nil {
		t.Fatalf("读取退款扣回流水失败：%v", err)
	}
	if refundLog.Integral != -100 || refundLog.AfterIntegral != 0 {
		t.Errorf("退款扣回流水应为 -100 / 0，实际 %+v", refundLog)
	}
	var savedOrder model.Order
	if err := w.DB.Where("`id` = ?", loaded.Id).Take(&savedOrder).Error; err != nil {
		t.Fatalf("读取退款后订单失败：%v", err)
	}
	if savedOrder.Status != config.OrderStatusRefunded {
		t.Fatalf("退款后订单应为已退款，实际 %d", savedOrder.Status)
	}

	// 重复退款（并发落败/通知重投）：不重复扣回。
	dupRefund := &model.OrderRefund{Id: refund.Id, OrderId: order.OrderId, UserId: buyer.Id, Amount: order.Amount}
	if err := w.SuccessRefundOrder(dupRefund, &refundOrder); err != nil {
		t.Fatalf("重复退款应幂等成功：%v", err)
	}
	if got := readUserIntegral(t, w, buyer.Id); got != 0 {
		t.Fatalf("重复退款后积分应保持 0，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", buyer.Id, config.IntegralLogTypeRefund); got != 1 {
		t.Fatalf("重复退款后扣回流水应仍为 1 条，实际 %d", got)
	}
}

// TestIntegralRechargeRefundRejectsInsufficientIntegral 覆盖退款扣回不得扣成负数：
// 用户积分不足时拒绝退款并回滚订单状态/退款单/流水；补足积分后可正常退款。
func TestIntegralRechargeRefundRejectsInsufficientIntegral(t *testing.T) {
	w := notifyTestSite(t)
	user := newQuantityTestBuyer(t, w)
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`user_id` = ?", user.Id).Delete(&model.IntegralLog{}).Error
	})
	orderId := testOrderId("ir")
	order := &model.Order{
		OrderId:        orderId,
		UserId:         user.Id,
		Type:           config.OrderTypeIntegral,
		Amount:         300,
		IntegralAmount: 100,
		Status:         config.OrderStatusCompleted,
		PaidTime:       time.Now().Unix(),
	}
	if err := w.DB.Create(order).Error; err != nil {
		t.Fatalf("造积分充值订单失败：%v", err)
	}
	refund := &model.OrderRefund{
		OrderId: orderId,
		UserId:  user.Id,
		Amount:  order.Amount,
		Status:  config.OrderRefundStatusWaiting,
	}
	if err := w.DB.Create(refund).Error; err != nil {
		t.Fatalf("造退款单失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`order_id` = ?", orderId).Delete(&model.OrderRefund{}).Error
		_ = w.DB.Unscoped().Where("`order_id` = ?", orderId).Delete(&model.Order{}).Error
		_ = w.DB.Unscoped().Where("`order_id` = ?", orderId).Delete(&model.Finance{}).Error
	})

	// 后台退款入口在发起网关退款前先拦截。
	if err := w.SetOrderRefund(order, 1); err == nil {
		t.Fatal("积分不足时 SetOrderRefund 应拒绝退款")
	}
	// 收尾入口同样拒绝，且订单状态要回滚（不能先标已退款再失败）。
	loaded, err := w.GetOrderInfoByOrderId(orderId)
	if err != nil {
		t.Fatalf("读取订单失败：%v", err)
	}
	if err := w.SuccessRefundOrder(refund, loaded); err == nil {
		t.Fatal("积分不足时 SuccessRefundOrder 应拒绝退款")
	}
	if got := readUserIntegral(t, w, user.Id); got != 0 {
		t.Fatalf("积分不足时不得扣成负数，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != 0 {
		t.Fatalf("积分不足时不应写流水，实际 %d 条", got)
	}
	var after model.Order
	if err := w.DB.Where("`id` = ?", order.Id).Take(&after).Error; err != nil {
		t.Fatalf("读取回滚后订单失败：%v", err)
	}
	if after.Status != config.OrderStatusCompleted {
		t.Fatalf("积分不足退款失败后订单状态应回滚为已完成，实际 %d", after.Status)
	}
	var afterRefund model.OrderRefund
	if err := w.DB.Where("`id` = ?", refund.Id).Take(&afterRefund).Error; err != nil {
		t.Fatalf("读取回滚后退款单失败：%v", err)
	}
	if afterRefund.Status != config.OrderRefundStatusWaiting {
		t.Fatalf("积分不足退款失败后退款单应保持待处理，实际 %d", afterRefund.Status)
	}

	// 用户已消费部分积分（余额 40 < 100）：依然拒绝并回滚。
	if _, err := w.ChangeUserIntegral(user.Id, 40, config.IntegralLogTypeSystem, "", "种子积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	loaded, err = w.GetOrderInfoByOrderId(orderId)
	if err != nil {
		t.Fatalf("重新读取订单失败：%v", err)
	}
	if err := w.SuccessRefundOrder(refund, loaded); err == nil {
		t.Fatal("积分余额不足扣回时 SuccessRefundOrder 应拒绝退款")
	}
	if got := readUserIntegral(t, w, user.Id); got != 40 {
		t.Fatalf("退款被拒后积分应保持 40，实际 %d", got)
	}
	if err := w.DB.Where("`id` = ?", order.Id).Take(&after).Error; err != nil {
		t.Fatalf("读取订单失败：%v", err)
	}
	if after.Status != config.OrderStatusCompleted {
		t.Fatalf("二次退款失败后订单状态应仍为已完成，实际 %d", after.Status)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeRefund); got != 0 {
		t.Fatalf("退款被拒不应写退款扣回流水，实际 %d 条", got)
	}

	// 补足积分后可以正常退款。
	if _, err := w.ChangeUserIntegral(user.Id, 60, config.IntegralLogTypeSystem, "", "补足积分"); err != nil {
		t.Fatalf("补足积分失败：%v", err)
	}
	loaded, err = w.GetOrderInfoByOrderId(orderId)
	if err != nil {
		t.Fatalf("补足后读取订单失败：%v", err)
	}
	if err := w.SuccessRefundOrder(refund, loaded); err != nil {
		t.Fatalf("补足积分后退款应成功：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 0 {
		t.Fatalf("退款成功后积分应扣回到 0，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeRefund); got != 1 {
		t.Fatalf("退款成功应写入 1 条扣回流水，实际 %d", got)
	}
}

// TestIntegralRechargeOrderValidation 覆盖积分充值下单的参数与配置闸门：
// 必须登录、配置开启、不支持优惠券、数量非法拒绝、缺省数量按 1 份、多行明细合并份数。
func TestIntegralRechargeOrderValidation(t *testing.T) {
	w := notifyTestSite(t)
	preservePluginOrderConfig(t, w)
	w.PluginOrder.IntegralPrice = 300
	w.PluginOrder.IntegralQuantity = 50
	w.PluginOrder.NoNeedLogin = true // 即使允许免登录下单，积分充值仍要求登录

	buyer := newQuantityTestBuyer(t, w)
	cleanupTestOrders(t, w, buyer.Id)
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`user_id` = ?", buyer.Id).Delete(&model.IntegralLog{}).Error
	})

	if _, err := w.CreateOrder(0, &request.OrderRequest{Type: config.OrderTypeIntegral}); err == nil || err.Error() != w.Tr("IntegralRechargeRequiresLogin") {
		t.Fatalf("未登录充值积分应被拒绝，实际 %v", err)
	}
	w.PluginOrder.IntegralPrice = 0
	if _, err := w.CreateOrder(buyer.Id, &request.OrderRequest{Type: config.OrderTypeIntegral}); err == nil || err.Error() != w.Tr("IntegralRechargeNotAvailable") {
		t.Fatalf("未配置单价时应拒绝，实际 %v", err)
	}
	w.PluginOrder.IntegralPrice = 300
	w.PluginOrder.IntegralQuantity = 0
	if _, err := w.CreateOrder(buyer.Id, &request.OrderRequest{Type: config.OrderTypeIntegral}); err == nil || err.Error() != w.Tr("IntegralRechargeNotAvailable") {
		t.Fatalf("未配置每份积分时应拒绝，实际 %v", err)
	}
	w.PluginOrder.IntegralQuantity = 50

	if _, err := w.CreateOrder(buyer.Id, &request.OrderRequest{Type: config.OrderTypeIntegral, CouponCode: "ANY"}); err == nil || err.Error() != w.Tr("CouponCannotBeUsed") {
		t.Fatalf("积分充值不应支持优惠券，实际 %v", err)
	}
	if _, err := w.CreateOrder(buyer.Id, &request.OrderRequest{Type: config.OrderTypeIntegral, Quantity: 0, QuantityProvided: true}); err == nil {
		t.Fatal("显式 quantity=0 应被拒绝")
	}

	// 缺省数量：按 1 份计算。
	order, err := w.CreateOrder(buyer.Id, &request.OrderRequest{Type: config.OrderTypeIntegral})
	if err != nil {
		t.Fatalf("缺省数量下单失败：%v", err)
	}
	cleanupNotifyBusinessKeys(t, w, NotifyEventOrderCreated+":"+order.OrderId)
	if order.Amount != 300 || order.IntegralAmount != 50 {
		t.Errorf("缺省 1 份应为 300 分 / 50 积分，实际 amount=%d integral=%d", order.Amount, order.IntegralAmount)
	}

	// 多行明细：按总份数合并成一条虚拟明细。
	multi, err := w.CreateOrder(buyer.Id, &request.OrderRequest{
		Type: config.OrderTypeIntegral,
		Details: []request.OrderDetail{
			{Quantity: 1, QuantityProvided: true},
			{Quantity: 2, QuantityProvided: true},
		},
	})
	if err != nil {
		t.Fatalf("多行明细下单失败：%v", err)
	}
	cleanupNotifyBusinessKeys(t, w, NotifyEventOrderCreated+":"+multi.OrderId)
	if multi.Amount != 900 || multi.IntegralAmount != 150 {
		t.Errorf("1+2 份应为 900 分 / 150 积分，实际 amount=%d integral=%d", multi.Amount, multi.IntegralAmount)
	}
	var detailCount int64
	w.DB.Model(&model.OrderDetail{}).Where("`order_id` = ?", multi.OrderId).Count(&detailCount)
	if detailCount != 1 {
		t.Errorf("多行明细应合并为 1 条订单明细，实际 %d 条", detailCount)
	}
}

// TestEnsureOrderIntegralAmountColumnIdempotent 锁定 orders.integral_amount 的幂等补列。
func TestEnsureOrderIntegralAmountColumnIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)
	for i := 0; i < 2; i++ {
		if err := w.ensureOrderIntegralAmountColumn(); err != nil {
			t.Fatalf("第 %d 次 ensureOrderIntegralAmountColumn 失败：%v", i+1, err)
		}
	}
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'orders' AND COLUMN_NAME = 'integral_amount'").
		Row().Scan(&count); err != nil {
		t.Fatalf("查询 orders.integral_amount 列失败：%v", err)
	}
	if count != 1 {
		t.Fatalf("orders.integral_amount 列应存在，实际 count=%d", count)
	}
}
