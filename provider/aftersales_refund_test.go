package provider

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

type refundTestEnv struct {
	w     *Website
	buyer *model.User
}

func refundTestId(prefix string) string {
	return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano()%1e12)
}

func newRefundTestEnv(t *testing.T) *refundTestEnv {
	t.Helper()
	db := newAiArticlePlanTestDB(t)
	if err := db.AutoMigrate(
		&model.User{}, &model.Order{}, &model.OrderDetail{}, &model.OrderRefund{},
		&model.OrderAftersales{}, &model.Commission{}, &model.Finance{}, &model.Payment{},
		&model.Archive{}, &model.ArchiveProduct{}, &model.ArchiveSku{}, &model.ArchiveOptionValue{}, &model.OrderOptionStock{}, &model.OrderAddress{}, &model.Category{}, &model.IntegralLog{},
	); err != nil {
		t.Fatalf("auto migrate: %v", err)
	}
	w := &Website{
		Id:             1,
		DB:             db,
		Cache:          library.InitTransientCache(),
		System:         &config.SystemConfig{SiteName: "test", BaseUrl: "https://shop.test"},
		Content:        &config.ContentConfig{},
		Contact:        &config.ContactConfig{ReturnAddress: "  Warehouse 1  "},
		PluginSendmail: &config.PluginSendmail{},
		PluginStorage:  &config.PluginStorageConfig{},
		PluginOrder:    &config.PluginOrderConfig{},
		PluginUser:     &config.PluginUserConfig{},
		MultiLanguage:  &config.PluginMultiLangConfig{},
		PluginRewrite:  &config.PluginRewriteConfig{},
	}
	buyer := &model.User{UserName: "buyer", Email: ""}
	if err := db.Create(buyer).Error; err != nil {
		t.Fatalf("create buyer: %v", err)
	}
	return &refundTestEnv{w: w, buyer: buyer}
}

func (e *refundTestEnv) seedOrder(t *testing.T, amount int64, detailAmounts []int64, status int) (*model.Order, []*model.OrderDetail, *model.Payment) {
	t.Helper()
	orderId := refundTestId("ord")
	paymentId := refundTestId("pay")
	payment := &model.Payment{
		PaymentId: paymentId,
		OrderId:   orderId,
		UserId:    e.buyer.Id,
		Amount:    amount,
		Status:    1,
		PayWay:    config.PayWayOffline,
		PaidTime:  time.Now().Unix(),
	}
	if err := e.w.DB.Create(payment).Error; err != nil {
		t.Fatalf("create payment: %v", err)
	}
	order := &model.Order{
		OrderId:   orderId,
		PaymentId: paymentId,
		UserId:    e.buyer.Id,
		Amount:    amount,
		Status:    status,
		PaidTime:  time.Now().Unix(),
	}
	if err := e.w.DB.Create(order).Error; err != nil {
		t.Fatalf("create order: %v", err)
	}
	details := make([]*model.OrderDetail, 0, len(detailAmounts))
	for i, amt := range detailAmounts {
		arch := &model.Archive{Title: fmt.Sprintf("goods-%d-%d", time.Now().UnixNano(), i), Stock: 10}
		if err := e.w.DB.Create(arch).Error; err != nil {
			t.Fatalf("create archive: %v", err)
		}
		detail := &model.OrderDetail{
			OrderId:  orderId,
			UserId:   e.buyer.Id,
			GoodsId:  arch.Id,
			Price:    amt,
			Amount:   amt,
			Quantity: 1,
			Status:   0,
		}
		if err := e.w.DB.Create(detail).Error; err != nil {
			t.Fatalf("create detail: %v", err)
		}
		details = append(details, detail)
	}
	return order, details, payment
}

func (e *refundTestEnv) applyReturn(t *testing.T, orderId string, detailId uint) *model.OrderAftersales {
	t.Helper()
	item, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId:  orderId,
		DetailId: detailId,
		Type:     config.OrderAftersalesTypeReturn,
		Reason:   "broken",
		Media:    []string{"https://cdn.example.com/a.jpg"},
	})
	if err != nil {
		t.Fatalf("apply aftersales: %v", err)
	}
	return item
}

func (e *refundTestEnv) auditApprove(t *testing.T, id uint) *model.OrderAftersales {
	t.Helper()
	item, err := e.w.AuditAftersales(id, config.OrderAftersalesStatusApproved, "ok")
	if err != nil {
		t.Fatalf("audit approve: %v", err)
	}
	return item
}

func (e *refundTestEnv) ship(t *testing.T, id uint) *model.OrderAftersales {
	t.Helper()
	item, err := e.w.ShipAftersales(id, e.buyer.Id, &request.AftersalesShipRequest{Id: id, ExpressCompany: "SF", TrackingNumber: "SF123"})
	if err != nil {
		t.Fatalf("ship: %v", err)
	}
	return item
}

func financeCount(t *testing.T, w *Website, orderId string, action int) int64 {
	t.Helper()
	var n int64
	if err := w.DB.Model(&model.Finance{}).Where("`order_id` = ? AND `action` = ?", orderId, action).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func financeSum(t *testing.T, w *Website, orderId string, action int) int64 {
	t.Helper()
	var row struct{ Total int64 }
	if err := w.DB.Model(&model.Finance{}).Where("`order_id` = ? AND `action` = ?", orderId, action).
		Select("COALESCE(SUM(`amount`), 0) as total").Take(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row.Total
}

// S-04：待审核合并、跨明细拒绝、并发去重与撤销。
func TestS04ApplyMergeConcurrentCancel(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 1000, []int64{200, 800}, config.OrderStatusDelivering)
	d1, d2 := details[0], details[1]

	first := e.applyReturn(t, order.OrderId, d1.Id)
	if first.Status != config.OrderAftersalesStatusWaiting || first.DetailId != d1.Id {
		t.Fatalf("unexpected first: %+v", first)
	}
	// 同明细待审核重复提交：合并覆盖同一条记录
	merged, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId: order.OrderId, DetailId: d1.Id, Type: config.OrderAftersalesTypeExchange,
		Reason: "  changed reason  ", Media: []string{"https://cdn.example.com/new.mp4"},
	})
	if err != nil {
		t.Fatalf("merge apply failed: %v", err)
	}
	if merged.Id != first.Id || merged.Status != config.OrderAftersalesStatusWaiting {
		t.Fatalf("merge should keep same id/status: first=%d merged=%+v", first.Id, merged)
	}
	if merged.Type != config.OrderAftersalesTypeExchange || merged.Reason != "changed reason" || merged.Media != `["https://cdn.example.com/new.mp4"]` {
		t.Fatalf("merge should overwrite fields: %+v", merged)
	}
	var count int64
	e.w.DB.Model(&model.OrderAftersales{}).Where("`order_id` = ?", order.OrderId).Count(&count)
	if count != 1 {
		t.Fatalf("merge must not create new row, count=%d", count)
	}
	// 不同明细：拒绝且不改写原单
	if _, err = e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId: order.OrderId, DetailId: d2.Id, Type: config.OrderAftersalesTypeReturn,
		Reason: "other detail", Media: []string{"/uploads/a.png"},
	}); err == nil {
		t.Fatal("different detail should be rejected while another aftersales is active")
	}
	var still model.OrderAftersales
	e.w.DB.Where("`id` = ?", first.Id).Take(&still)
	if still.DetailId != d1.Id || still.Reason != "changed reason" {
		t.Fatalf("rejected apply must not mutate existing: %+v", still)
	}
	// 已同意/已寄回：再次申请拒绝
	e.auditApprove(t, first.Id)
	if _, err = e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId: order.OrderId, DetailId: d1.Id, Type: config.OrderAftersalesTypeReturn,
		Reason: "again", Media: []string{"/uploads/a.png"},
	}); err == nil {
		t.Fatal("approved aftersales should block new apply")
	}
	e.ship(t, first.Id)
	if _, err = e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId: order.OrderId, DetailId: d1.Id, Type: config.OrderAftersalesTypeReturn,
		Reason: "again", Media: []string{"/uploads/a.png"},
	}); err == nil {
		t.Fatal("shipped aftersales should block new apply")
	}

	// 并发申请：订单行锁保证只落 1 条
	order2, details2, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	aftersalesApplyReadHook = func(orderId string) {
		if orderId != order2.OrderId {
			return
		}
		arrived <- struct{}{}
		<-release
	}
	defer func() { aftersalesApplyReadHook = nil }()
	var wg sync.WaitGroup
	ids := make([]uint, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			item, applyErr := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
				OrderId: order2.OrderId, DetailId: details2[0].Id, Type: config.OrderAftersalesTypeReturn,
				Reason: fmt.Sprintf("concurrent-%d", idx), Media: []string{"/uploads/a.png"},
			})
			errs[idx] = applyErr
			if item != nil {
				ids[idx] = item.Id
			}
		}(i)
	}
	select {
	case <-arrived:
	case <-time.After(time.Second):
		t.Fatal("no goroutine reached apply hook")
	}
	time.Sleep(150 * time.Millisecond)
	close(release)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("concurrent applies should both succeed (one create + one merge): %v / %v", errs[0], errs[1])
	}
	if ids[0] == 0 || ids[0] != ids[1] {
		t.Fatalf("concurrent applies should resolve to one record: %v", ids)
	}
	var n2 int64
	e.w.DB.Model(&model.OrderAftersales{}).Where("`order_id` = ?", order2.OrderId).Count(&n2)
	if n2 != 1 {
		t.Fatalf("concurrent apply created %d rows", n2)
	}

	// 撤销：本人待审核/已同意可撤销，其余状态/他人拒绝
	other := &model.User{UserName: "other"}
	if err := e.w.DB.Create(other).Error; err != nil {
		t.Fatal(err)
	}
	if _, err = e.w.CancelAftersales(first.Id, other.Id); err == nil {
		t.Fatal("other user must not cancel")
	}
	if _, err = e.w.AuditAftersales(first.Id, config.OrderAftersalesStatusRejected, "no"); err == nil {
		t.Fatal("reject after shipped should fail")
	}
	// 先把 first 置为驳回，再申请 d2 才能成功
	if err = e.w.DB.Model(&model.OrderAftersales{}).Where("`id` = ?", first.Id).UpdateColumn("status", config.OrderAftersalesStatusRejected).Error; err != nil {
		t.Fatal(err)
	}
	item3 := e.applyReturn(t, order.OrderId, d2.Id)
	if _, err = e.w.CancelAftersales(item3.Id, e.buyer.Id); err != nil {
		t.Fatalf("cancel waiting failed: %v", err)
	}
	reloaded, _ := e.w.GetAftersalesById(item3.Id)
	if reloaded.Status != config.OrderAftersalesStatusCanceled {
		t.Fatalf("cancel status=%d", reloaded.Status)
	}
	if _, err = e.w.CancelAftersales(item3.Id, e.buyer.Id); err == nil {
		t.Fatal("cancel again should fail")
	}
	// 撤销后可重新申请同明细，新建记录
	again := e.applyReturn(t, order.OrderId, d2.Id)
	if again.Id == item3.Id {
		t.Fatal("reapply after cancel must create a new record")
	}
	// 已同意待寄回可撤销
	item5 := e.applyReturn(t, order.OrderId, d2.Id) // 合并到 again
	e.auditApprove(t, item5.Id)
	if _, err = e.w.CancelAftersales(item5.Id, e.buyer.Id); err != nil {
		t.Fatalf("cancel approved failed: %v", err)
	}
	// 已寄回不可撤销
	item6 := e.applyReturn(t, order.OrderId, d2.Id)
	e.auditApprove(t, item6.Id)
	e.ship(t, item6.Id)
	if _, err = e.w.CancelAftersales(item6.Id, e.buyer.Id); err == nil {
		t.Fatal("shipped aftersales must not be cancelable")
	}

	// 并发审核同意 vs 撤销：条件更新只有一方成功
	order3, details3, _ := e.seedOrder(t, 300, []int64{300}, config.OrderStatusDelivering)
	item7 := e.applyReturn(t, order3.OrderId, details3[0].Id)
	started := make(chan struct{}, 2)
	release2 := make(chan struct{})
	aftersalesAuditBeforeUpdateHook = func(id uint) {
		if id != item7.Id {
			return
		}
		started <- struct{}{}
		<-release2
	}
	aftersalesCancelBeforeUpdateHook = func(id uint) {
		if id != item7.Id {
			return
		}
		started <- struct{}{}
		<-release2
	}
	defer func() {
		aftersalesAuditBeforeUpdateHook = nil
		aftersalesCancelBeforeUpdateHook = nil
	}()
	var auditErr, cancelErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, auditErr = e.w.AuditAftersales(item7.Id, config.OrderAftersalesStatusApproved, "ok")
	}()
	go func() {
		defer wg.Done()
		_, cancelErr = e.w.CancelAftersales(item7.Id, e.buyer.Id)
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
		}
	}
	close(release2)
	wg.Wait()
	if (auditErr == nil) == (cancelErr == nil) {
		t.Fatalf("exactly one of audit/cancel must win: auditErr=%v cancelErr=%v", auditErr, cancelErr)
	}
	final, _ := e.w.GetAftersalesById(item7.Id)
	if auditErr == nil && final.Status != config.OrderAftersalesStatusApproved {
		t.Fatalf("audit won but final status=%d", final.Status)
	}
	if cancelErr == nil && final.Status != config.OrderAftersalesStatusCanceled {
		t.Fatalf("cancel won but final status=%d", final.Status)
	}
}

// S-03/S-06/S-07 全链路：明细级退款金额、明细库存恢复、订单状态收敛、每明细一次成功售后。
func TestS03DetailScopedRefundAndStock(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 1000, []int64{200, 800}, config.OrderStatusDelivering)
	d1, d2 := details[0], details[1]

	// 明细 1：申请 -> 同意 -> 寄回 -> 确认收货
	a1 := e.applyReturn(t, order.OrderId, d1.Id)
	e.auditApprove(t, a1.Id)
	e.ship(t, a1.Id)
	done1, err := e.w.ReceiveAftersales(a1.Id)
	if err != nil {
		t.Fatalf("receive 1: %v", err)
	}
	if done1.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("aftersales1 status=%d", done1.Status)
	}
	refund1, err := e.w.GetOrderRefundByScope(order.OrderId, d1.Id)
	if err != nil {
		t.Fatalf("scope refund1: %v", err)
	}
	if refund1.Amount != 200 || refund1.DetailId != d1.Id || refund1.Status != config.OrderRefundStatusDone {
		t.Fatalf("refund1 unexpected: %+v", refund1)
	}
	savedOrder, _ := e.w.GetOrderInfoByOrderId(order.OrderId)
	if savedOrder.Status != config.OrderStatusDelivering || savedOrder.RefundStatus != 0 {
		t.Fatalf("partial detail refund must not mark order refunded: status=%d refund_status=%d", savedOrder.Status, savedOrder.RefundStatus)
	}
	var arch1, arch2 model.Archive
	e.w.DB.Where("`id` = ?", d1.GoodsId).Take(&arch1)
	e.w.DB.Where("`id` = ?", d2.GoodsId).Take(&arch2)
	if arch1.Stock != 11 || arch2.Stock != 10 {
		t.Fatalf("stock restore must be detail-scoped: arch1=%d arch2=%d", arch1.Stock, arch2.Stock)
	}
	if financeCount(t, e.w, order.OrderId, config.FinanceActionRefund) != 1 || financeSum(t, e.w, order.OrderId, config.FinanceActionRefund) != 200 {
		t.Fatalf("finance after first refund wrong: count=%d sum=%d", financeCount(t, e.w, order.OrderId, config.FinanceActionRefund), financeSum(t, e.w, order.OrderId, config.FinanceActionRefund))
	}
	// 重复确认收货：已是 Done 时幂等返回，不重复结算
	again, err := e.w.ReceiveAftersales(a1.Id)
	if err != nil || again.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("receive again should be idempotent: item=%+v err=%v", again, err)
	}
	if financeCount(t, e.w, order.OrderId, config.FinanceActionRefund) != 1 {
		t.Fatal("idempotent receive must not create extra finance")
	}
	// 重复通知（SuccessRefundOrder 再调）：闸门挡住，不重复记账/退库存
	if err = e.w.SuccessRefundOrder(refund1, savedOrder); err != nil {
		t.Fatalf("duplicate SuccessRefundOrder should be idempotent: %v", err)
	}
	if financeCount(t, e.w, order.OrderId, config.FinanceActionRefund) != 1 {
		t.Fatal("duplicate notify recorded extra finance")
	}
	e.w.DB.Where("`id` = ?", d1.GoodsId).Take(&arch1)
	if arch1.Stock != 11 {
		t.Fatalf("duplicate notify restored stock again: %d", arch1.Stock)
	}
	// 已成功退款明细再次申请：拒绝
	if _, err = e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId: order.OrderId, DetailId: d1.Id, Type: config.OrderAftersalesTypeReturn,
		Reason: "again", Media: []string{"/uploads/a.png"},
	}); err == nil {
		t.Fatal("detail already refunded must reject re-apply")
	}
	// 明细 2 仍可正常申请并退完
	a2 := e.applyReturn(t, order.OrderId, d2.Id)
	e.auditApprove(t, a2.Id)
	e.ship(t, a2.Id)
	done2, err := e.w.ReceiveAftersales(a2.Id)
	if err != nil || done2.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("receive 2 failed: %v item=%+v", err, done2)
	}
	refund2, err := e.w.GetOrderRefundByScope(order.OrderId, d2.Id)
	if err != nil {
		t.Fatalf("scope refund2: %v", err)
	}
	if refund2.Amount != 800 || refund2.DetailId != d2.Id || refund2.Status != config.OrderRefundStatusDone {
		t.Fatalf("refund2 unexpected: %+v", refund2)
	}
	savedOrder, _ = e.w.GetOrderInfoByOrderId(order.OrderId)
	if savedOrder.Status != config.OrderStatusRefunded || savedOrder.RefundStatus != config.OrderStatusRefunded {
		t.Fatalf("all details refunded must mark order refunded: status=%d refund_status=%d", savedOrder.Status, savedOrder.RefundStatus)
	}
	e.w.DB.Where("`id` = ?", d2.GoodsId).Take(&arch2)
	if arch2.Stock != 11 {
		t.Fatalf("detail2 stock should restore once: %d", arch2.Stock)
	}
	if financeCount(t, e.w, order.OrderId, config.FinanceActionRefund) != 2 || financeSum(t, e.w, order.OrderId, config.FinanceActionRefund) != 1000 {
		t.Fatalf("finance after second refund wrong: count=%d sum=%d", financeCount(t, e.w, order.OrderId, config.FinanceActionRefund), financeSum(t, e.w, order.OrderId, config.FinanceActionRefund))
	}
}

// S-03：整单退款按剩余可退金额、累计不超实付、剩余为 0 拒绝；非法明细拒绝。
func TestS03WholeOrderRemainingAmount(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 1000, []int64{200, 800}, config.OrderStatusDelivering)
	d1, d2 := details[0], details[1]

	// 先退明细 200
	a1 := e.applyReturn(t, order.OrderId, d1.Id)
	e.auditApprove(t, a1.Id)
	e.ship(t, a1.Id)
	if _, err := e.w.ReceiveAftersales(a1.Id); err != nil {
		t.Fatalf("receive detail: %v", err)
	}
	// 后台整单退款：只退剩余 800
	reloaded, _ := e.w.GetOrderInfoByOrderId(order.OrderId)
	if err := e.w.SetOrderRefund(reloaded, 1); err != nil {
		t.Fatalf("whole remaining refund: %v", err)
	}
	whole, err := e.w.GetOrderRefundByScope(order.OrderId, 0)
	if err != nil {
		t.Fatalf("whole refund: %v", err)
	}
	if whole.Amount != 800 || whole.Status != config.OrderRefundStatusDone {
		t.Fatalf("whole refund amount/status wrong: %+v", whole)
	}
	saved, _ := e.w.GetOrderInfoByOrderId(order.OrderId)
	if saved.Status != config.OrderStatusRefunded || saved.RefundStatus != config.OrderStatusRefunded {
		t.Fatalf("whole refund should mark order refunded: %d %d", saved.Status, saved.RefundStatus)
	}
	if financeSum(t, e.w, order.OrderId, config.FinanceActionRefund) != 1000 {
		t.Fatalf("total refund finance=%d", financeSum(t, e.w, order.OrderId, config.FinanceActionRefund))
	}
	// 库存：明细 1 由明细退款恢复，明细 2 由整单退款恢复，各一次
	var arch1, arch2 model.Archive
	e.w.DB.Where("`id` = ?", d1.GoodsId).Take(&arch1)
	e.w.DB.Where("`id` = ?", d2.GoodsId).Take(&arch2)
	if arch1.Stock != 11 || arch2.Stock != 11 {
		t.Fatalf("stock restored wrong: %d %d", arch1.Stock, arch2.Stock)
	}
	// 再点整单退款：剩余 0 拒绝且无新流水
	reloaded, _ = e.w.GetOrderInfoByOrderId(order.OrderId)
	if err = e.w.SetOrderRefund(reloaded, 1); err == nil {
		t.Fatal("fully refunded order must reject another refund")
	}
	if financeCount(t, e.w, order.OrderId, config.FinanceActionRefund) != 2 {
		t.Fatalf("extra finance created: %d", financeCount(t, e.w, order.OrderId, config.FinanceActionRefund))
	}
	// 非法明细（不属于订单 / 金额 0）
	order2, details2, _ := e.seedOrder(t, 300, []int64{0}, config.OrderStatusDelivering)
	// 直接走内部明细作用域：金额 0 的明细被拒
	tx := e.w.DB.Begin()
	if _, err = e.w.prepareScopedRefundTx(tx, order2, 1, details2[0].Id, true); err == nil {
		tx.Rollback()
		t.Fatal("zero-amount detail must be rejected")
	}
	tx.Rollback()
	// 另一个订单的明细 ID 用于作用域校验：必须被拒
	tx = e.w.DB.Begin()
	if _, err = e.w.prepareScopedRefundTx(tx, order2, 1, 99999999, true); err == nil {
		tx.Rollback()
		t.Fatal("foreign detail must be rejected")
	}
	tx.Rollback()
	// 支付金额校验：订单金额大于实付时拒绝超额
	order3, _, payment3 := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	if err = e.w.DB.Model(&model.Payment{}).Where("`id` = ?", payment3.Id).UpdateColumn("amount", 400).Error; err != nil {
		t.Fatal(err)
	}
	if err = e.w.SetOrderRefund(order3, 1); err == nil {
		t.Fatal("refund amount exceeding paid must be rejected")
	}
	if financeCount(t, e.w, order3.OrderId, config.FinanceActionRefund) != 0 {
		t.Fatal("exceed paid must not create finance")
	}
}

// S-03：佣金按退款比例回退（含向下取整、最终补差、三条佣金、Paid 跳过、余额扣减与流水）。
func TestS03CommissionRefundProportional(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 1000, []int64{300, 600}, config.OrderStatusCompleted)
	d1, d2 := details[0], details[1]

	users := make([]*model.User, 4)
	amounts := []int64{100, 50, 40, 30}
	for i := range users {
		users[i] = &model.User{UserName: fmt.Sprintf("promoter-%d-%d", i, time.Now().UnixNano()), Balance: 1000}
		if err := e.w.DB.Create(users[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	commissions := make([]*model.Commission, 4)
	for i := range commissions {
		status := config.CommissionStatusWait
		if i == 3 {
			status = config.CommissionStatusPaid
		}
		commissions[i] = &model.Commission{
			UserId: users[i].Id, OrderId: order.OrderId, OrderAmount: order.Amount,
			Amount: amounts[i], Status: status,
		}
		if err := e.w.DB.Create(commissions[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 第一笔明细退款 300
	a1 := e.applyReturn(t, order.OrderId, d1.Id)
	e.auditApprove(t, a1.Id)
	e.ship(t, a1.Id)
	if _, err := e.w.ReceiveAftersales(a1.Id); err != nil {
		t.Fatalf("receive d1: %v", err)
	}
	wantAfterFirst := []int64{30, 15, 12, 0} // floor(amount*300/1000)
	for i := 0; i < 3; i++ {
		var c model.Commission
		e.w.DB.Where("`id` = ?", commissions[i].Id).Take(&c)
		if c.RefundedAmount != wantAfterFirst[i] || c.Status != config.CommissionStatusWait {
			t.Fatalf("commission %d after first refund: %+v want refunded=%d", i, c, wantAfterFirst[i])
		}
		var u model.User
		e.w.DB.Where("`id` = ?", users[i].Id).Take(&u)
		if u.Balance != 1000-wantAfterFirst[i] {
			t.Fatalf("user %d balance after first refund=%d", i, u.Balance)
		}
	}
	var paid model.Commission
	e.w.DB.Where("`id` = ?", commissions[3].Id).Take(&paid)
	var paidUser model.User
	e.w.DB.Where("`id` = ?", users[3].Id).Take(&paidUser)
	if paid.RefundedAmount != 0 || paid.Status != config.CommissionStatusPaid || paidUser.Balance != 1000 {
		t.Fatalf("paid commission must be untouched: %+v userBalance=%d", paid, paidUser.Balance)
	}
	// 第二笔明细退款 600 -> 所有明细退完，佣金全额回退并取消
	a2 := e.applyReturn(t, order.OrderId, d2.Id)
	e.auditApprove(t, a2.Id)
	e.ship(t, a2.Id)
	if _, err := e.w.ReceiveAftersales(a2.Id); err != nil {
		t.Fatalf("receive d2: %v", err)
	}
	for i := 0; i < 3; i++ {
		var c model.Commission
		e.w.DB.Where("`id` = ?", commissions[i].Id).Take(&c)
		if c.RefundedAmount != amounts[i] || c.Status != config.CommissionStatusCancel {
			t.Fatalf("commission %d after full refund: %+v want refunded=%d cancel", i, c, amounts[i])
		}
		var u model.User
		e.w.DB.Where("`id` = ?", users[i].Id).Take(&u)
		if u.Balance != 1000-amounts[i] {
			t.Fatalf("user %d balance after full refund=%d", i, u.Balance)
		}
	}
	// 每条佣金各自一条退款流水 + 买家流水：2 次退款 => 2*(1 buyer + 3 commissions)=8
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 8 {
		t.Fatalf("finance count=%d want 8", n)
	}
	// 重复通知不再扣减
	saved, _ := e.w.GetOrderInfoByOrderId(order.OrderId)
	refund2, _ := e.w.GetOrderRefundByScope(order.OrderId, d2.Id)
	if err := e.w.SuccessRefundOrder(refund2, saved); err != nil {
		t.Fatalf("duplicate settle: %v", err)
	}
	var u0 model.User
	e.w.DB.Where("`id` = ?", users[0].Id).Take(&u0)
	if u0.Balance != 900 || financeCount(t, e.w, order.OrderId, config.FinanceActionRefund) != 8 {
		t.Fatalf("duplicate settle must not deduct again: balance=%d", u0.Balance)
	}
}

// S-03：网关通知按作用域精确匹配（微信 out_refund_no / 支付宝 out_biz_no / Stripe 单笔 refund id / 虎皮椒 fail closed）。
func TestS03GatewayNotifyScopedMatching(t *testing.T) {
	e := newRefundTestEnv(t)
	// 微信：两笔同额 200 明细退款，通知分别精确落到各自退款单
	order, details, payment := e.seedOrder(t, 400, []int64{200, 200}, config.OrderStatusDelivering)
	r1 := &model.OrderRefund{OrderId: order.OrderId, DetailId: details[0].Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusWaiting}
	r2 := &model.OrderRefund{OrderId: order.OrderId, DetailId: details[1].Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusWaiting}
	if err := e.w.DB.Create(r1).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.DB.Create(r2).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.HandleWechatRefundNotify(payment.PaymentId, r1.RefundId, "SUCCESS", "wx-ref-1", "2026-01-02 03:04:05"); err != nil {
		t.Fatalf("wechat notify: %v", err)
	}
	var gotR1, gotR2 model.OrderRefund
	e.w.DB.Where("`id` = ?", r1.Id).Take(&gotR1)
	e.w.DB.Where("`id` = ?", r2.Id).Take(&gotR2)
	if gotR1.Status != config.OrderRefundStatusDone || gotR1.TerraceId != "wx-ref-1" || gotR2.Status != config.OrderRefundStatusWaiting {
		t.Fatalf("wechat notify matched wrong refund: r1=%+v r2=%+v", gotR1, gotR2)
	}
	if financeCount(t, e.w, order.OrderId, config.FinanceActionRefund) != 1 {
		t.Fatal("wechat notify finance wrong")
	}
	// 重复通知不重复记账
	if err := e.w.HandleWechatRefundNotify(payment.PaymentId, r1.RefundId, "SUCCESS", "wx-ref-1", "2026-01-02 03:04:05"); err != nil {
		t.Fatalf("duplicate wechat notify should be idempotent: %v", err)
	}
	if financeCount(t, e.w, order.OrderId, config.FinanceActionRefund) != 1 {
		t.Fatal("duplicate wechat notify recorded extra finance")
	}
	// 不存在的退款单号：fail closed
	if err := e.w.HandleWechatRefundNotify(payment.PaymentId, "no-such-refund", "SUCCESS", "wx-ref-x", ""); err == nil {
		t.Fatal("unknown out_refund_no must fail closed")
	}

	// 支付宝：按 out_biz_no 精确匹配第二笔，而不是订单第一条
	orderA, detailsA, paymentA := e.seedOrder(t, 400, []int64{200, 200}, config.OrderStatusDelivering)
	ra1 := &model.OrderRefund{OrderId: orderA.OrderId, DetailId: detailsA[0].Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusWaiting}
	ra2 := &model.OrderRefund{OrderId: orderA.OrderId, DetailId: detailsA[1].Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusWaiting}
	e.w.DB.Create(ra1)
	e.w.DB.Create(ra2)
	if err := e.w.HandleAlipayRefundNotify(paymentA.PaymentId, "REFUND_SUCCESS", ra2.RefundId, "2026-01-02 03:04:05"); err != nil {
		t.Fatalf("alipay notify: %v", err)
	}
	e.w.DB.Where("`id` = ?", ra1.Id).Take(&ra1)
	e.w.DB.Where("`id` = ?", ra2.Id).Take(&ra2)
	if ra1.Status != config.OrderRefundStatusWaiting || ra2.Status != config.OrderRefundStatusDone {
		t.Fatalf("alipay notify matched wrong refund: ra1=%+v ra2=%+v", ra1, ra2)
	}
	if err := e.w.HandleAlipayRefundNotify(paymentA.PaymentId, "REFUND_SUCCESS", "", ""); err == nil {
		t.Fatal("empty out_biz_no must fail closed")
	}

	// 虎皮椒：同额两笔 Waiting -> 多条 fail closed；只剩一条时可匹配
	orderX, detailsX, paymentX := e.seedOrder(t, 400, []int64{200, 200}, config.OrderStatusDelivering)
	rx1 := &model.OrderRefund{OrderId: orderX.OrderId, DetailId: detailsX[0].Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusWaiting}
	rx2 := &model.OrderRefund{OrderId: orderX.OrderId, DetailId: detailsX[1].Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusWaiting}
	e.w.DB.Create(rx1)
	e.w.DB.Create(rx2)
	if err := e.w.HandleXunhupayRefundNotify(paymentX.PaymentId, XunhupayStatusRefunded); err == nil {
		t.Fatal("multiple waiting refunds must fail closed")
	}
	e.w.DB.Where("`id` = ?", rx1.Id).Take(&rx1)
	if rx1.Status != config.OrderRefundStatusWaiting {
		t.Fatal("fail closed must not change refund")
	}
	if err := e.w.DB.Model(&model.OrderRefund{}).Where("`id` = ?", rx2.Id).UpdateColumn("status", config.OrderRefundStatusFailed).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.HandleXunhupayRefundNotify(paymentX.PaymentId, XunhupayStatusRefunded); err != nil {
		t.Fatalf("single waiting refund notify: %v", err)
	}
	e.w.DB.Where("`id` = ?", rx1.Id).Take(&rx1)
	if rx1.Status != config.OrderRefundStatusDone {
		t.Fatalf("single waiting refund should settle: %+v", rx1)
	}

	// Stripe：两笔同额 Waiting，无 terrace 精确匹配时 fail closed；有 terrace 精确匹配后只结算对应一笔且重复调用幂等
	orderS, detailsS, paymentS := e.seedOrder(t, 400, []int64{200, 200}, config.OrderStatusDelivering)
	rs1 := &model.OrderRefund{OrderId: orderS.OrderId, DetailId: detailsS[0].Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusWaiting}
	rs2 := &model.OrderRefund{OrderId: orderS.OrderId, DetailId: detailsS[1].Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusWaiting}
	e.w.DB.Create(rs1)
	e.w.DB.Create(rs2)
	if err := e.w.CompleteStripeRefund(paymentS, "re_unknown", 200); err == nil {
		t.Fatal("ambiguous stripe refund match must fail closed")
	}
	if financeCount(t, e.w, orderS.OrderId, config.FinanceActionRefund) != 0 {
		t.Fatal("ambiguous match must not create finance")
	}
	if err := e.w.DB.Model(&model.OrderRefund{}).Where("`id` = ?", rs1.Id).UpdateColumn("terrace_id", "re_1").Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.CompleteStripeRefund(paymentS, "re_1", 200); err != nil {
		t.Fatalf("stripe exact match: %v", err)
	}
	e.w.DB.Where("`id` = ?", rs1.Id).Take(&rs1)
	e.w.DB.Where("`id` = ?", rs2.Id).Take(&rs2)
	if rs1.Status != config.OrderRefundStatusDone || rs2.Status != config.OrderRefundStatusWaiting {
		t.Fatalf("stripe exact match settled wrong refund: %+v %+v", rs1, rs2)
	}
	// 本地已 Done 直接返回成功，不重复记账
	if err := e.w.CompleteStripeRefund(paymentS, "re_1", 200); err != nil {
		t.Fatalf("stripe duplicate notify should succeed: %v", err)
	}
	if financeCount(t, e.w, orderS.OrderId, config.FinanceActionRefund) != 1 {
		t.Fatal("stripe duplicate notify recorded extra finance")
	}
}

// S-03：ensureOrderRefund 按作用域取建、不覆盖已有部分金额；GetOrderRefundByScope 取最新。
func TestS03EnsureScopeDoesNotOverwriteAmount(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 1000, []int64{200, 800}, config.OrderStatusDelivering)
	r1, err := e.w.ensureOrderRefund(order, details[0].Id, 200)
	if err != nil || r1.Amount != 200 || r1.DetailId != details[0].Id {
		t.Fatalf("ensure detail refund failed: %+v err=%v", r1, err)
	}
	r1b, err := e.w.ensureOrderRefund(order, details[0].Id, 800)
	if err != nil {
		t.Fatal(err)
	}
	if r1b.Id != r1.Id || r1b.Amount != 200 {
		t.Fatalf("ensure must not overwrite positive amount: %+v", r1b)
	}
	r0, err := e.w.ensureOrderRefund(order, 0, 1000)
	if err != nil || r0.Amount != 1000 || r0.DetailId != 0 || r0.Id == r1.Id {
		t.Fatalf("ensure whole refund failed: %+v err=%v", r0, err)
	}
	// scope 查询互不串
	gotDetail, err := e.w.GetOrderRefundByScope(order.OrderId, details[0].Id)
	if err != nil || gotDetail.Id != r1.Id {
		t.Fatalf("GetOrderRefundByScope detail: %+v err=%v", gotDetail, err)
	}
	gotWhole, err := e.w.GetOrderRefundByScope(order.OrderId, 0)
	if err != nil || gotWhole.Id != r0.Id {
		t.Fatalf("GetOrderRefundByScope whole: %+v err=%v", gotWhole, err)
	}
}

// S-05：退款与售后互斥。
func TestS05MutexRules(t *testing.T) {
	e := newRefundTestEnv(t)
	// 整单退款状态阻塞所有明细申请
	order, details, _ := e.seedOrder(t, 1000, []int64{200, 800}, config.OrderStatusDelivering)
	d1 := details[0]
	if err := e.w.DB.Model(&model.Order{}).Where("`id` = ?", order.Id).Updates(map[string]interface{}{"status": config.OrderStatusRefunded, "refund_status": config.OrderStatusRefunded}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{OrderId: order.OrderId, DetailId: d1.Id, Type: config.OrderAftersalesTypeReturn, Reason: "x", Media: []string{"/a.png"}}); err == nil {
		t.Fatal("refunded order must reject detail aftersales apply")
	}
	// 整单退款中（refund_status=8）同样阻塞
	e.w.DB.Model(&model.Order{}).Where("`id` = ?", order.Id).Updates(map[string]interface{}{"status": config.OrderStatusDelivering, "refund_status": config.OrderStatusRefunding})
	if _, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{OrderId: order.OrderId, DetailId: d1.Id, Type: config.OrderAftersalesTypeReturn, Reason: "x", Media: []string{"/a.png"}}); err == nil {
		t.Fatal("refunding order must reject detail aftersales apply")
	}
	// 整单退款记录 Waiting 也阻塞
	e.w.DB.Model(&model.Order{}).Where("`id` = ?", order.Id).UpdateColumn("refund_status", 0)
	whole := &model.OrderRefund{OrderId: order.OrderId, DetailId: 0, UserId: e.buyer.Id, Amount: 1000, Status: config.OrderRefundStatusWaiting}
	e.w.DB.Create(whole)
	if _, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{OrderId: order.OrderId, DetailId: d1.Id, Type: config.OrderAftersalesTypeReturn, Reason: "x", Media: []string{"/a.png"}}); err == nil {
		t.Fatal("whole refund record must reject detail aftersales apply")
	}
	// 整单退款失败后不再阻塞
	e.w.DB.Model(&model.OrderRefund{}).Where("`id` = ?", whole.Id).UpdateColumn("status", config.OrderRefundStatusFailed)

	// 明细 A 成功退款只阻塞 A，不阻塞 B
	order2, details2, _ := e.seedOrder(t, 1000, []int64{200, 800}, config.OrderStatusDelivering)
	aDetail, bDetail := details2[0], details2[1]
	ra := &model.OrderRefund{OrderId: order2.OrderId, DetailId: aDetail.Id, UserId: e.buyer.Id, Amount: 200, Status: config.OrderRefundStatusDone}
	e.w.DB.Create(ra)
	if _, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{OrderId: order2.OrderId, DetailId: aDetail.Id, Type: config.OrderAftersalesTypeReturn, Reason: "x", Media: []string{"/a.png"}}); err == nil {
		t.Fatal("detail A already refunded must reject")
	}
	itemB := e.applyReturn(t, order2.OrderId, bDetail.Id)
	// 进行中售后单订单级互斥：A 明细（无成功退款的新订单）申请时被 B 的在途售后阻塞
	order3, details3, _ := e.seedOrder(t, 500, []int64{200, 300}, config.OrderStatusDelivering)
	itemA3 := e.applyReturn(t, order3.OrderId, details3[0].Id)
	if _, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{OrderId: order3.OrderId, DetailId: details3[1].Id, Type: config.OrderAftersalesTypeReturn, Reason: "x", Media: []string{"/a.png"}}); err == nil {
		t.Fatal("active aftersales on detail A must block detail B")
	}
	// 撤销后 B 可申请
	if _, err := e.w.CancelAftersales(itemA3.Id, e.buyer.Id); err != nil {
		t.Fatalf("cancel A: %v", err)
	}
	itemB3 := e.applyReturn(t, order3.OrderId, details3[1].Id)
	// 驳回 B 后 A 可再申请
	if _, err := e.w.AuditAftersales(itemB3.Id, config.OrderAftersalesStatusRejected, "no"); err != nil {
		t.Fatalf("reject B: %v", err)
	}
	e.applyReturn(t, order3.OrderId, details3[0].Id)
	_ = itemB

	// Audit 同意：存在整单/明细退款流时拒绝；驳回不受限
	order4, details4, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item4 := e.applyReturn(t, order4.OrderId, details4[0].Id)
	// 整单退款进行中
	whole4 := &model.OrderRefund{OrderId: order4.OrderId, DetailId: 0, UserId: e.buyer.Id, Amount: 500, Status: config.OrderRefundStatusWaiting}
	e.w.DB.Create(whole4)
	if _, err := e.w.AuditAftersales(item4.Id, config.OrderAftersalesStatusApproved, "ok"); err == nil {
		t.Fatal("audit approve must fail while whole refund in flow")
	}
	gotItem, _ := e.w.GetAftersalesById(item4.Id)
	if gotItem.Status != config.OrderAftersalesStatusWaiting || gotItem.ReturnAddress != "" {
		t.Fatalf("rejected audit must keep waiting/no address: %+v", gotItem)
	}
	// 整单退款记录失败后：驳回仍可成功
	e.w.DB.Model(&model.OrderRefund{}).Where("`id` = ?", whole4.Id).UpdateColumn("status", config.OrderRefundStatusFailed)
	if _, err := e.w.AuditAftersales(item4.Id, config.OrderAftersalesStatusRejected, "no"); err != nil {
		t.Fatalf("reject must not be blocked by refund flow: %v", err)
	}

	// Ship：明细退款记录出现后拒绝
	order5, details5, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item5 := e.applyReturn(t, order5.OrderId, details5[0].Id)
	e.auditApprove(t, item5.Id)
	refund5 := &model.OrderRefund{OrderId: order5.OrderId, DetailId: details5[0].Id, UserId: e.buyer.Id, Amount: 500, Status: config.OrderRefundStatusWaiting}
	e.w.DB.Create(refund5)
	if _, err := e.w.ShipAftersales(item5.Id, e.buyer.Id, &request.AftersalesShipRequest{Id: item5.Id, ExpressCompany: "SF", TrackingNumber: "SF1"}); err == nil {
		t.Fatal("ship must fail while detail refund in flow")
	}
	// 清掉明细退款流后可寄回
	e.w.DB.Model(&model.OrderRefund{}).Where("`id` = ?", refund5.Id).UpdateColumn("status", config.OrderRefundStatusFailed)
	e.ship(t, item5.Id)

	// Receive：明细已有 Done 退款（历史中间态：退款 Done 但售后单仍已寄回）→ 自愈为 Done，不重复记账
	order6, details6, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item6 := e.applyReturn(t, order6.OrderId, details6[0].Id)
	e.auditApprove(t, item6.Id)
	e.ship(t, item6.Id)
	done6 := &model.OrderRefund{OrderId: order6.OrderId, DetailId: details6[0].Id, UserId: e.buyer.Id, Amount: 500, Status: config.OrderRefundStatusDone}
	e.w.DB.Create(done6)
	if _, err := e.w.ReceiveAftersales(item6.Id); err != nil {
		t.Fatalf("receive should self-heal historical done-refund/shipped state: %v", err)
	}
	got6, _ := e.w.GetAftersalesById(item6.Id)
	if got6.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("self-healed receive must mark aftersales Done: %d", got6.Status)
	}
	if financeCount(t, e.w, order6.OrderId, config.FinanceActionRefund) != 0 {
		t.Fatal("self-healed receive must not create finance")
	}

	// SetOrderRefund（后台整单退款）被进行中售后阻塞；驳回后可退
	order7, details7, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item7 := e.applyReturn(t, order7.OrderId, details7[0].Id)
	if err := e.w.SetOrderRefund(order7, 1); err == nil {
		t.Fatal("admin whole refund must be blocked by active aftersales")
	}
	var n int64
	e.w.DB.Model(&model.OrderRefund{}).Where("`order_id` = ?", order7.OrderId).Count(&n)
	if n != 0 {
		t.Fatalf("blocked refund created %d refund records", n)
	}
	if _, err := e.w.AuditAftersales(item7.Id, config.OrderAftersalesStatusRejected, "no"); err != nil {
		t.Fatal(err)
	}
	order7Reloaded, _ := e.w.GetOrderInfoByOrderId(order7.OrderId)
	if err := e.w.SetOrderRefund(order7Reloaded, 1); err != nil {
		t.Fatalf("refund after reject: %v", err)
	}

	// ApplyOrderRefund 被进行中售后阻塞；驳回后可申请且幂等
	order8, details8, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item8 := e.applyReturn(t, order8.OrderId, details8[0].Id)
	if err := e.w.ApplyOrderRefund(order8); err == nil {
		t.Fatal("user refund apply must be blocked by active aftersales")
	}
	if _, err := e.w.AuditAftersales(item8.Id, config.OrderAftersalesStatusRejected, "no"); err != nil {
		t.Fatal(err)
	}
	if err := e.w.ApplyOrderRefund(order8); err != nil {
		t.Fatalf("user refund apply after reject: %v", err)
	}
	if err := e.w.ApplyOrderRefund(order8); err != nil {
		t.Fatalf("user refund apply twice should be idempotent: %v", err)
	}
	e.w.DB.Model(&model.OrderRefund{}).Where("`order_id` = ?", order8.OrderId).Count(&n)
	if n != 1 {
		t.Fatalf("idempotent apply created %d records", n)
	}
}

// S-05：helper 查询失败必须 fail closed（返回错误而不是 false）。
func TestS05HelpersFailClosed(t *testing.T) {
	e := newRefundTestEnv(t)
	sqlDB, err := e.w.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	_ = sqlDB.Close()
	if _, err := e.w.detailRefundInFlow("x", 1, 0); err == nil {
		t.Fatal("detailRefundInFlow must return error on DB failure")
	}
	if _, err := e.w.orderWholeRefundInFlow("x"); err == nil {
		t.Fatal("orderWholeRefundInFlow must return error on DB failure")
	}
	if _, err := e.w.orderHasActiveAftersales("x"); err == nil {
		t.Fatal("orderHasActiveAftersales must return error on DB failure")
	}
}

// S-06：media 严格校验（合法/非法混合整单拒绝；落库为 trim 后 JSON）。
func TestS06AftersalesMediaValidation(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	invalid := [][]string{
		{""},
		{"   "},
		{"hello"},
		{"javascript:alert(1)"},
		{"data:image/png;base64,abc"},
		{"ftp://x/a.jpg"},
		{"file:///etc/passwd"},
		{"//evil.com/a.jpg"},
		{"/uploads/../x"},
		{"https://ok/a.jpg", " "},
		{"https://ok/" + string(make([]byte, 501))},
		{"https://ok/a.jpg", "https://ok/b.jpg", "https://ok/c.jpg", "https://ok/d.jpg", "https://ok/e.jpg", "https://ok/f.jpg", "https://ok/g.jpg", "https://ok/h.jpg", "https://ok/i.jpg", "https://ok/j.jpg"},
	}
	for i, media := range invalid {
		if _, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
			OrderId: order.OrderId, DetailId: details[0].Id, Type: config.OrderAftersalesTypeReturn, Reason: "x", Media: media,
		}); err == nil {
			t.Fatalf("invalid media case %d should be rejected: %#v", i, media)
		}
	}
	var n int64
	e.w.DB.Model(&model.OrderAftersales{}).Where("`order_id` = ?", order.OrderId).Count(&n)
	if n != 0 {
		t.Fatalf("invalid media created %d aftersales", n)
	}
	item, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId: order.OrderId, DetailId: details[0].Id, Type: config.OrderAftersalesTypeReturn, Reason: "x",
		Media: []string{" https://cdn.example.com/a.jpg ", "/uploads/2026/a.png", "https://cdn.example.com/a.jpg"},
	})
	if err != nil {
		t.Fatalf("valid media rejected: %v", err)
	}
	if item.Media != `["https://cdn.example.com/a.jpg","/uploads/2026/a.png"]` {
		t.Fatalf("media not normalized JSON: %s", item.Media)
	}
}

// S-07：退货地址为空禁止批准/寄回。
func TestS07ReturnAddressRequired(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId: order.OrderId, DetailId: details[0].Id, Type: config.OrderAftersalesTypeReturn, Reason: "x", Media: []string{"/uploads/a.png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.w.Contact = nil
	if _, err = e.w.AuditAftersales(item.Id, config.OrderAftersalesStatusApproved, "ok"); err == nil {
		t.Fatal("nil contact must reject approve")
	}
	e.w.Contact = &config.ContactConfig{ReturnAddress: "   "}
	if _, err = e.w.AuditAftersales(item.Id, config.OrderAftersalesStatusApproved, "ok"); err == nil {
		t.Fatal("blank return address must reject approve")
	}
	got, _ := e.w.GetAftersalesById(item.Id)
	if got.Status != config.OrderAftersalesStatusWaiting || got.ReturnAddress != "" {
		t.Fatalf("rejected approve altered item: %+v", got)
	}
	// 驳回不受地址限制
	if _, err = e.w.AuditAftersales(item.Id, config.OrderAftersalesStatusRejected, "no"); err != nil {
		t.Fatalf("reject must not require address: %v", err)
	}
	// 合法地址（带空白）快照为 trim 后值
	item2, err := e.w.ApplyAftersales(e.buyer.Id, &request.AftersalesApplyRequest{
		OrderId: order.OrderId, DetailId: details[0].Id, Type: config.OrderAftersalesTypeReturn, Reason: "x", Media: []string{"/uploads/a.png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.w.Contact = &config.ContactConfig{ReturnAddress: "  Warehouse 1  "}
	approved, err := e.w.AuditAftersales(item2.Id, config.OrderAftersalesStatusApproved, "ok")
	if err != nil {
		t.Fatalf("approve with address: %v", err)
	}
	if approved.ReturnAddress != "Warehouse 1" {
		t.Fatalf("snapshot address not trimmed: %q", approved.ReturnAddress)
	}
	// 历史空地址的已同意售后单：寄回被拒且状态不变
	if err = e.w.DB.Model(&model.OrderAftersales{}).Where("`id` = ?", item2.Id).UpdateColumn("return_address", "").Error; err != nil {
		t.Fatal(err)
	}
	if _, err = e.w.ShipAftersales(item2.Id, e.buyer.Id, &request.AftersalesShipRequest{Id: item2.Id, ExpressCompany: "SF", TrackingNumber: "SF1"}); err == nil {
		t.Fatal("empty return address must reject ship")
	}
	got, _ = e.w.GetAftersalesById(item2.Id)
	if got.Status != config.OrderAftersalesStatusApproved {
		t.Fatalf("rejected ship changed status: %d", got.Status)
	}
}

// P1#1：异步退款（pending -> 通知）结算后，已寄回的退货售后单必须自动推进为 Done，
// 不能再停在 status=2 卡住订单活跃售后判断与后续明细操作。
func TestS03AsyncNotifyAdvancesReturnAftersales(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, payment := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item := e.applyReturn(t, order.OrderId, details[0].Id)
	e.auditApprove(t, item.Id)
	e.ship(t, item.Id)

	// 模拟网关异步受理：退款单已提交为 Waiting（RefundId 已生成），售后单保持已寄回(2)
	refund := &model.OrderRefund{
		OrderId: order.OrderId, DetailId: details[0].Id, UserId: e.buyer.Id,
		Amount: 500, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refund).Error; err != nil {
		t.Fatal(err)
	}
	// 前置：活跃售后为真，说明确实处于会阻塞的状态
	if active, err := e.w.orderHasActiveAftersales(order.OrderId); err != nil || !active {
		t.Fatalf("precondition: active aftersales=%v err=%v", active, err)
	}

	// 通知到达：退款完成 -> 订单/退款单/售后单一起收敛
	if err := e.w.HandleWechatRefundNotify(payment.PaymentId, refund.RefundId, "SUCCESS", "wx-ref-async", "2026-01-02 03:04:05"); err != nil {
		t.Fatalf("wechat notify settle failed: %v", err)
	}
	gotItem, _ := e.w.GetAftersalesById(item.Id)
	if gotItem.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("shipped return aftersales must advance to Done after async settle, status=%d", gotItem.Status)
	}
	gotRefund, _ := e.w.GetOrderRefundByScope(order.OrderId, details[0].Id)
	if gotRefund.Status != config.OrderRefundStatusDone || gotRefund.TerraceId != "wx-ref-async" {
		t.Fatalf("refund not settled correctly: %+v", gotRefund)
	}
	if active, err := e.w.orderHasActiveAftersales(order.OrderId); err != nil || active {
		t.Fatalf("no active aftersales should remain: active=%v err=%v", active, err)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("finance after async settle=%d want 1", n)
	}
	// 重复通知幂等：不重复记账、不改坏状态
	if err := e.w.HandleWechatRefundNotify(payment.PaymentId, refund.RefundId, "SUCCESS", "wx-ref-async", "2026-01-02 03:04:05"); err != nil {
		t.Fatalf("duplicate notify should be idempotent: %v", err)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("duplicate async notify recorded extra finance: %d", n)
	}
	// 再调确认收货：不再被 detailHasDoneRefundTx 拒绝（已是 Done 幂等成功）
	done, err := e.w.ReceiveAftersales(item.Id)
	if err != nil || done.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("receive after async settle should not be rejected: item=%+v err=%v", done, err)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("receive after async settle recorded extra finance: %d", n)
	}
	// 其它明细/整单申请不再被这条已完成的售后单阻塞
	if err := e.w.SuccessRefundOrder(gotRefund, nil); err != nil {
		t.Fatalf("settled refund duplicate SuccessRefundOrder: %v", err)
	}
}

// P1#2：网关出金与本地结算解耦。出金后结算失败（如积分被并发消费）不能回滚掉退款单/
// RefundId/terrace_id；重试必须复用同一退款单（同一 RefundId）而不是新建。
func TestS03GatewayResultSurvivesSettlementFailure(t *testing.T) {
	e := newRefundTestEnv(t)
	order, _, payment := e.seedOrder(t, 300, []int64{300}, config.OrderStatusCompleted)
	// 改成积分充值订单：结算会扣回积分（ChangeUserIntegralTx 条件更新失败即注入的结算失败点）
	if err := e.w.DB.Model(&model.Order{}).Where("`id` = ?", order.Id).
		Updates(map[string]interface{}{"type": config.OrderTypeIntegral, "integral_amount": 100}).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.DB.Model(&model.User{}).Where("`id` = ?", e.buyer.Id).
		UpdateColumn("integral", 100).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.DB.Model(&model.Payment{}).Where("`id` = ?", payment.Id).
		UpdateColumn("pay_way", config.PayWayOffline).Error; err != nil {
		t.Fatal(err)
	}
	loaded, err := e.w.GetOrderInfoByOrderId(order.OrderId)
	if err != nil {
		t.Fatal(err)
	}
	// 模拟「网关已出金后，用户把积分消费掉」：结算时 ChangeUserIntegralTx 余额不足而失败
	refundAfterGatewayHook = func(orderId string) {
		if orderId != order.OrderId {
			return
		}
		_ = e.w.DB.Model(&model.User{}).Where("`id` = ?", e.buyer.Id).UpdateColumn("integral", 0).Error
	}
	defer func() { refundAfterGatewayHook = nil }()

	if err := e.w.SetOrderRefund(loaded, 1); err == nil {
		t.Fatal("settlement failure (integral insufficient) should return error")
	}
	// 关键：结算失败只回滚结算事务；阶段一提交的退款单（含 RefundId）必须还在
	firstRefund, err := e.w.GetOrderRefundByScope(order.OrderId, 0)
	if err != nil {
		t.Fatalf("refund record must survive settlement failure: %v", err)
	}
	if firstRefund.RefundId == "" {
		t.Fatal("refund RefundId must be persisted before gateway call")
	}
	if firstRefund.Status == config.OrderRefundStatusDone {
		t.Fatalf("failed settlement must not mark refund Done: %+v", firstRefund)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 0 {
		t.Fatalf("failed settlement created %d finance records", n)
	}
	var refundRowCount int64
	e.w.DB.Model(&model.OrderRefund{}).Where("`order_id` = ?", order.OrderId).Count(&refundRowCount)
	if refundRowCount != 1 {
		t.Fatalf("expected exactly 1 refund record, got %d", refundRowCount)
	}
	afterFailed, _ := e.w.GetOrderInfoByOrderId(order.OrderId)
	if afterFailed.Status == config.OrderStatusRefunded {
		t.Fatal("failed settlement must not mark order refunded")
	}

	// 恢复积分、去掉注入：重试必须复用同一退款单（同一 RefundId），不得新建换号
	refundAfterGatewayHook = nil
	if err := e.w.DB.Model(&model.User{}).Where("`id` = ?", e.buyer.Id).UpdateColumn("integral", 100).Error; err != nil {
		t.Fatal(err)
	}
	loaded, _ = e.w.GetOrderInfoByOrderId(order.OrderId)
	if err := e.w.SetOrderRefund(loaded, 1); err != nil {
		t.Fatalf("retry refund after restoring integral failed: %v", err)
	}
	secondRefund, err := e.w.GetOrderRefundByScope(order.OrderId, 0)
	if err != nil {
		t.Fatal(err)
	}
	if secondRefund.Id != firstRefund.Id || secondRefund.RefundId != firstRefund.RefundId {
		t.Fatalf("retry must reuse same refund record/RefundId: first=%+v second=%+v", firstRefund, secondRefund)
	}
	if secondRefund.Status != config.OrderRefundStatusDone {
		t.Fatalf("retried refund should be Done: %+v", secondRefund)
	}
	e.w.DB.Model(&model.OrderRefund{}).Where("`order_id` = ?", order.OrderId).Count(&refundRowCount)
	if refundRowCount != 1 {
		t.Fatalf("retry created extra refund record: %d", refundRowCount)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("successful retry finance=%d want 1", n)
	}
}

// P1#2 补丁：网关函数会就地改写内存 refund.TerraceId/Remark，持久化时不能因
// 「内存值已等于入参」而跳过写库（否则 Paypal/Stripe 同步退款 terrace_id 永远为空）。
func TestS03GatewayResultPersistsTerraceIdEvenIfInMemorySet(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	refund := &model.OrderRefund{
		OrderId: order.OrderId, DetailId: details[0].Id, UserId: e.buyer.Id,
		Amount: 500, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refund).Error; err != nil {
		t.Fatal(err)
	}
	// 模拟网关函数已就地写好 TerraceId/Remark
	refund.TerraceId = "wx-terrace-1"
	refund.Remark = "已受理"
	if err := e.w.applyRefundGatewayResult(refund, refundSettlePending, "wx-terrace-1", "已受理"); err != nil {
		t.Fatalf("applyRefundGatewayResult: %v", err)
	}
	var saved model.OrderRefund
	if err := e.w.DB.Where("`id` = ?", refund.Id).Take(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.TerraceId != "wx-terrace-1" || saved.Remark != "已受理" {
		t.Fatalf("terrace_id/remark not persisted: %+v", saved)
	}
	if saved.Status != config.OrderRefundStatusWaiting {
		t.Fatalf("pending must keep Waiting, got %d", saved.Status)
	}
}

// P2：虎皮椒退款通知在已结算（Done）后重放/迟到（CD 重推、RD/UD 迟到）必须幂等返回 nil，
// 不能因为只查 Waiting 而永久 fail，也不能把 Done 降级。
func TestS03XunhupayNotifyReplayAfterSettled(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, payment := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	// 无任何退款单：fail closed
	if err := e.w.HandleXunhupayRefundNotify(payment.PaymentId, XunhupayStatusRefunded); err == nil {
		t.Fatal("no refund record must fail closed")
	}
	refund := &model.OrderRefund{
		OrderId: order.OrderId, DetailId: details[0].Id, UserId: e.buyer.Id,
		Amount: 500, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refund).Error; err != nil {
		t.Fatal(err)
	}
	// 首次 CD 通知：结算
	if err := e.w.HandleXunhupayRefundNotify(payment.PaymentId, XunhupayStatusRefunded); err != nil {
		t.Fatalf("first CD notify: %v", err)
	}
	var saved model.OrderRefund
	e.w.DB.Where("`id` = ?", refund.Id).Take(&saved)
	if saved.Status != config.OrderRefundStatusDone {
		t.Fatalf("first CD notify should settle to Done: %+v", saved)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("finance=%d want 1", n)
	}
	// 重放 CD 通知：幂等 nil，不重复记账
	if err := e.w.HandleXunhupayRefundNotify(payment.PaymentId, XunhupayStatusRefunded); err != nil {
		t.Fatalf("replayed CD notify should be idempotent nil: %v", err)
	}
	// 迟到的 RD / UD 通知：幂等 nil 且不把 Done 降级
	for _, st := range []string{XunhupayStatusRefunding, XunhupayStatusRefundFailed} {
		if err := e.w.HandleXunhupayRefundNotify(payment.PaymentId, st); err != nil {
			t.Fatalf("late %s notify should be idempotent nil: %v", st, err)
		}
		e.w.DB.Where("`id` = ?", refund.Id).Take(&saved)
		if saved.Status != config.OrderRefundStatusDone {
			t.Fatalf("late %s must not downgrade Done: %+v", st, saved)
		}
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("replayed/late notify recorded extra finance: %d", n)
	}
}

// P2#1：并发请求或「结算完成后收到派发超时/失败」时，非 Done 回写不得把 Done 覆盖为 Failed；
// 重试/拒绝退款不得重复结算（第二条流水、二次库存回补）。
func TestS03SettlementNotDowngradedByLateFailure(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	refund := &model.OrderRefund{
		OrderId: order.OrderId, DetailId: 0, UserId: e.buyer.Id,
		Amount: 500, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refund).Error; err != nil {
		t.Fatal(err)
	}
	settled, err := e.w.settleScopedRefundDone(refund, nil)
	if err != nil || !settled {
		t.Fatalf("settle: settled=%v err=%v", settled, err)
	}
	stockOf := func() int64 {
		var arch model.Archive
		if err := e.w.DB.Where("`id` = ?", details[0].GoodsId).Take(&arch).Error; err != nil {
			t.Fatal(err)
		}
		return arch.Stock
	}
	stockAfterSettle := stockOf()
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("finance after settle=%d want 1", n)
	}

	// 请求 B 持有阶段一加载的旧快照（Waiting），其网关派发超时后回写 Failed
	stale := *refund
	stale.Status = config.OrderRefundStatusWaiting
	alreadyDone, err := e.w.markRefundFailed(&stale, errors.New("context deadline exceeded"))
	if err != nil || !alreadyDone {
		t.Fatalf("markRefundFailed on settled refund: alreadyDone=%v err=%v", alreadyDone, err)
	}
	if stale.Status != config.OrderRefundStatusDone {
		t.Fatalf("stale refund copy must refresh to Done, got %d", stale.Status)
	}
	got, err := e.w.GetOrderRefundByScope(order.OrderId, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != config.OrderRefundStatusDone {
		t.Fatalf("Done refund was downgraded by failed writeback: %+v", got)
	}

	// 请求 B 的网关返回 Failed/Pending 同样不得降级
	stale2 := *refund
	stale2.Status = config.OrderRefundStatusWaiting
	if err := e.w.applyRefundGatewayResult(&stale2, refundSettleFailed, "", "gateway timeout"); err != nil {
		t.Fatalf("applyRefundGatewayResult: %v", err)
	}
	if stale2.Status != config.OrderRefundStatusDone {
		t.Fatalf("applyRefundGatewayResult must keep Done, got %d", stale2.Status)
	}
	// 迟到通知把 Failed 应用到已 Done 退款单也不得降级
	if err := e.w.ApplyRefundGatewayState(&stale2, order, refundSettleFailed, "", "late fail"); err != nil {
		t.Fatalf("ApplyRefundGatewayState late fail: %v", err)
	}
	got, _ = e.w.GetOrderRefundByScope(order.OrderId, 0)
	if got.Status != config.OrderRefundStatusDone {
		t.Fatalf("late failed state downgraded Done refund: %+v", got)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("late failed writeback recorded extra finance: %d", n)
	}
	if stock := stockOf(); stock != stockAfterSettle {
		t.Fatalf("late failed writeback restored stock twice: got %d want %d", stock, stockAfterSettle)
	}

	// 管理端重试整单退款：已被拒（已全额退款），不产生第二笔流水/二次库存恢复
	loaded, err := e.w.GetOrderInfoByOrderId(order.OrderId)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.w.SetOrderRefund(loaded, 1); err == nil {
		t.Fatal("retry refund after settled must be rejected")
	}
	// 拒绝退款（status != 1）也不得把已完成退款单置为 Failed
	loaded, _ = e.w.GetOrderInfoByOrderId(order.OrderId)
	if err := e.w.SetOrderRefund(loaded, 2); err == nil {
		t.Fatal("rejecting already settled refund must be rejected")
	}
	got, _ = e.w.GetOrderRefundByScope(order.OrderId, 0)
	if got.Status != config.OrderRefundStatusDone {
		t.Fatalf("reject attempt downgraded Done refund: %+v", got)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("retry/reject produced extra finance: %d", n)
	}
	if stock := stockOf(); stock != stockAfterSettle {
		t.Fatalf("retry/reject restored stock twice: got %d want %d", stock, stockAfterSettle)
	}
}

// P2#2：结算事务内直接推进「已寄回」退货售后单；历史「退款 Done + 售后单已寄回」再次确认收货能自愈。
func TestS03SettleAdvancesAftersalesSameTxAndSelfHeal(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item := e.applyReturn(t, order.OrderId, details[0].Id)
	e.auditApprove(t, item.Id)
	e.ship(t, item.Id)
	refund := &model.OrderRefund{
		OrderId: order.OrderId, DetailId: details[0].Id, UserId: e.buyer.Id,
		Amount: 500, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refund).Error; err != nil {
		t.Fatal(err)
	}
	// 直接走结算事务（不经过 ReceiveAftersales）：售后单必须在同一事务内被推进为 Done
	settled, err := e.w.settleScopedRefundDone(refund, nil)
	if err != nil || !settled {
		t.Fatalf("settle: settled=%v err=%v", settled, err)
	}
	gotItem, _ := e.w.GetAftersalesById(item.Id)
	if gotItem.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("settlement tx must advance shipped return aftersales to Done, got %d", gotItem.Status)
	}
	if active, err := e.w.orderHasActiveAftersales(order.OrderId); err != nil || active {
		t.Fatalf("active aftersales must be false after settle: active=%v err=%v", active, err)
	}

	// 历史中间态：只执行 successRefundOrderTx（模拟修复前两步提交在第二步失败/进程退出）
	order2, details2, _ := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item2 := e.applyReturn(t, order2.OrderId, details2[0].Id)
	e.auditApprove(t, item2.Id)
	e.ship(t, item2.Id)
	refund2 := &model.OrderRefund{
		OrderId: order2.OrderId, DetailId: details2[0].Id, UserId: e.buyer.Id,
		Amount: 500, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refund2).Error; err != nil {
		t.Fatal(err)
	}
	tx := e.w.DB.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	fresh, err := e.w.getOrderForUpdateTx(tx, order2.OrderId)
	if err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if _, err = e.w.successRefundOrderTx(tx, refund2, fresh); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	got2, _ := e.w.GetAftersalesById(item2.Id)
	if got2.Status != config.OrderAftersalesStatusShipped {
		t.Fatalf("precondition: historical state requires shipped aftersales, got %d", got2.Status)
	}
	// 再次确认收货：自愈为 Done（不返回 OrderIsInRefundProcess），不重复记账
	healed, err := e.w.ReceiveAftersales(item2.Id)
	if err != nil || healed.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("receive must self-heal done-refund/shipped state: item=%+v err=%v", healed, err)
	}
	if n := financeCount(t, e.w, order2.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("self-heal recorded extra finance: %d", n)
	}
	if active, err := e.w.orderHasActiveAftersales(order2.OrderId); err != nil || active {
		t.Fatalf("active aftersales must be false after self-heal: active=%v err=%v", active, err)
	}
}

// P3：虎皮椒退款单已 Failed 后，重复 UD / 迟到 RD 必须幂等返回 nil 且保持 Failed；
// 唯一 Failed 却收到 CD、或多条 Failed 歧义仍 fail closed。
func TestS03XunhupayNotifyReplayAfterFailed(t *testing.T) {
	e := newRefundTestEnv(t)
	order, details, payment := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	refund := &model.OrderRefund{
		OrderId: order.OrderId, DetailId: details[0].Id, UserId: e.buyer.Id,
		Amount: 500, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refund).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.HandleXunhupayRefundNotify(payment.PaymentId, XunhupayStatusRefundFailed); err != nil {
		t.Fatalf("first UD notify: %v", err)
	}
	reload := func() model.OrderRefund {
		var r model.OrderRefund
		if err := e.w.DB.Where("`id` = ?", refund.Id).Take(&r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	if got := reload(); got.Status != config.OrderRefundStatusFailed {
		t.Fatalf("first UD notify should mark Failed: %+v", got)
	}
	// 重放 UD、迟到 RD：幂等 nil 且保持 Failed
	for _, st := range []string{XunhupayStatusRefundFailed, XunhupayStatusRefunding} {
		if err := e.w.HandleXunhupayRefundNotify(payment.PaymentId, st); err != nil {
			t.Fatalf("replayed %s on failed refund should be idempotent nil: %v", st, err)
		}
		if got := reload(); got.Status != config.OrderRefundStatusFailed {
			t.Fatalf("%s replay changed failed refund status: %+v", st, got)
		}
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 0 {
		t.Fatalf("failed notify created finance: %d", n)
	}
	// 唯一 Failed 却收到 CD（成功）：本地与网关矛盾，fail closed 且不改状态
	if err := e.w.HandleXunhupayRefundNotify(payment.PaymentId, XunhupayStatusRefunded); err == nil {
		t.Fatal("CD notify on only-failed refund must fail closed")
	}
	if got := reload(); got.Status != config.OrderRefundStatusFailed {
		t.Fatalf("CD fail-closed must keep Failed: %+v", got)
	}

	// 多条 Failed 歧义：fail closed
	order2, details2, payment2 := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	for i := 0; i < 2; i++ {
		r := &model.OrderRefund{
			OrderId: order2.OrderId, DetailId: details2[0].Id, UserId: e.buyer.Id,
			Amount: 500, Status: config.OrderRefundStatusFailed,
		}
		if err := e.w.DB.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := e.w.HandleXunhupayRefundNotify(payment2.PaymentId, XunhupayStatusRefundFailed); err == nil {
		t.Fatal("multiple failed refunds must fail closed")
	}
}

func markTestRefundFailed(t *testing.T, e *refundTestEnv, refund *model.OrderRefund) {
	t.Helper()
	alreadyDone, err := e.w.markRefundFailed(refund, errors.New("context deadline exceeded"))
	if err != nil || alreadyDone {
		t.Fatalf("markRefundFailed: alreadyDone=%v err=%v", alreadyDone, err)
	}
	got, err := e.w.GetOrderRefundByScope(refund.OrderId, refund.DetailId)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != config.OrderRefundStatusFailed {
		t.Fatalf("precondition: refund should be Failed, got %+v", got)
	}
}

// P2#3：出金结果不确定标 Failed 后，网关权威成功通知（微信/支付宝/Waffo）必须恢复并结算；
// 重复成功通知幂等；失败/关闭通知不结算。
func TestS03AuthoritativeSuccessNotifyOverridesFailed(t *testing.T) {
	e := newRefundTestEnv(t)

	// 微信：Failed + SUCCESS
	order, details, payment := e.seedOrder(t, 500, []int64{500}, config.OrderStatusDelivering)
	item := e.applyReturn(t, order.OrderId, details[0].Id)
	e.auditApprove(t, item.Id)
	e.ship(t, item.Id)
	refund := &model.OrderRefund{
		OrderId: order.OrderId, DetailId: details[0].Id, UserId: e.buyer.Id,
		Amount: 500, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refund).Error; err != nil {
		t.Fatal(err)
	}
	markTestRefundFailed(t, e, refund)
	if err := e.w.HandleWechatRefundNotify(payment.PaymentId, refund.RefundId, "SUCCESS", "wx-ref-1", "2026-01-02 03:04:05"); err != nil {
		t.Fatalf("wechat success notify must override Failed: %v", err)
	}
	gotRefund, err := e.w.GetOrderRefundByScope(order.OrderId, details[0].Id)
	if err != nil {
		t.Fatal(err)
	}
	if gotRefund.Status != config.OrderRefundStatusDone || gotRefund.TerraceId != "wx-ref-1" {
		t.Fatalf("wechat success notify did not settle: %+v", gotRefund)
	}
	gotOrder, _ := e.w.GetOrderInfoByOrderId(order.OrderId)
	if gotOrder.Status != config.OrderStatusRefunded {
		t.Fatalf("order should be Refunded after authoritative success, got %d", gotOrder.Status)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("finance after override=%d want 1", n)
	}
	archiveStock := func(goodsId int64) int64 {
		var arch model.Archive
		if err := e.w.DB.Where("`id` = ?", goodsId).Take(&arch).Error; err != nil {
			t.Fatal(err)
		}
		return arch.Stock
	}
	if stock := archiveStock(details[0].GoodsId); stock != 11 {
		t.Fatalf("stock restored=%d want 11", stock)
	}
	gotItem, _ := e.w.GetAftersalesById(item.Id)
	if gotItem.Status != config.OrderAftersalesStatusDone {
		t.Fatalf("shipped return aftersales should advance to Done, got %d", gotItem.Status)
	}
	// 重复成功通知幂等：不重复记账/不二次退库存
	if err := e.w.HandleWechatRefundNotify(payment.PaymentId, refund.RefundId, "SUCCESS", "wx-ref-1", "2026-01-02 03:04:05"); err != nil {
		t.Fatalf("duplicate wechat success notify: %v", err)
	}
	if n := financeCount(t, e.w, order.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("duplicate success notify recorded extra finance: %d", n)
	}
	if stock := archiveStock(details[0].GoodsId); stock != 11 {
		t.Fatalf("duplicate success notify restored stock twice: %d", stock)
	}

	// 微信：Waiting + REFUNDCLOSE → Failed 且不结算
	orderC, detailsC, paymentC := e.seedOrder(t, 200, []int64{200}, config.OrderStatusDelivering)
	refundC := &model.OrderRefund{
		OrderId: orderC.OrderId, DetailId: detailsC[0].Id, UserId: e.buyer.Id,
		Amount: 200, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refundC).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.HandleWechatRefundNotify(paymentC.PaymentId, refundC.RefundId, "REFUNDCLOSE", "", ""); err != nil {
		t.Fatalf("REFUNDCLOSE notify: %v", err)
	}
	gotC, _ := e.w.GetOrderRefundByScope(orderC.OrderId, detailsC[0].Id)
	if gotC.Status != config.OrderRefundStatusFailed {
		t.Fatalf("REFUNDCLOSE should mark Failed: %+v", gotC)
	}
	if n := financeCount(t, e.w, orderC.OrderId, config.FinanceActionRefund); n != 0 {
		t.Fatalf("REFUNDCLOSE must not settle, finance=%d", n)
	}
	gotOrderC, _ := e.w.GetOrderInfoByOrderId(orderC.OrderId)
	if gotOrderC.Status == config.OrderStatusRefunded {
		t.Fatal("REFUNDCLOSE must not mark order refunded")
	}

	// 支付宝：Failed + REFUND_SUCCESS → 恢复并结算
	orderA, detailsA, paymentA := e.seedOrder(t, 300, []int64{300}, config.OrderStatusDelivering)
	refundA := &model.OrderRefund{
		OrderId: orderA.OrderId, DetailId: detailsA[0].Id, UserId: e.buyer.Id,
		Amount: 300, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refundA).Error; err != nil {
		t.Fatal(err)
	}
	markTestRefundFailed(t, e, refundA)
	if err := e.w.HandleAlipayRefundNotify(paymentA.PaymentId, "REFUND_SUCCESS", refundA.RefundId, "2026-01-02 03:04:05"); err != nil {
		t.Fatalf("alipay success notify must override Failed: %v", err)
	}
	gotA, _ := e.w.GetOrderRefundByScope(orderA.OrderId, detailsA[0].Id)
	if gotA.Status != config.OrderRefundStatusDone {
		t.Fatalf("alipay success notify did not settle: %+v", gotA)
	}
	if n := financeCount(t, e.w, orderA.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("alipay finance=%d want 1", n)
	}
	gotOrderA, _ := e.w.GetOrderInfoByOrderId(orderA.OrderId)
	if gotOrderA.Status != config.OrderStatusRefunded {
		t.Fatalf("alipay order should be Refunded, got %d", gotOrderA.Status)
	}
	// 支付宝非成功通知不结算
	orderA2, detailsA2, paymentA2 := e.seedOrder(t, 300, []int64{300}, config.OrderStatusDelivering)
	refundA2 := &model.OrderRefund{
		OrderId: orderA2.OrderId, DetailId: detailsA2[0].Id, UserId: e.buyer.Id,
		Amount: 300, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refundA2).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.HandleAlipayRefundNotify(paymentA2.PaymentId, "REFUND_CLOSE", refundA2.RefundId, ""); err != nil {
		t.Fatalf("alipay non-success notify: %v", err)
	}
	gotA2, _ := e.w.GetOrderRefundByScope(orderA2.OrderId, detailsA2[0].Id)
	if gotA2.Status == config.OrderRefundStatusDone {
		t.Fatalf("alipay non-success notify must not settle: %+v", gotA2)
	}
	if n := financeCount(t, e.w, orderA2.OrderId, config.FinanceActionRefund); n != 0 {
		t.Fatalf("alipay non-success notify settled finance=%d", n)
	}

	// Waffo：Failed + ORDER_FULLY_REFUNDED → 恢复并结算
	orderW, detailsW, _ := e.seedOrder(t, 400, []int64{400}, config.OrderStatusDelivering)
	refundW := &model.OrderRefund{
		OrderId: orderW.OrderId, DetailId: detailsW[0].Id, UserId: e.buyer.Id,
		Amount: 400, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refundW).Error; err != nil {
		t.Fatal(err)
	}
	markTestRefundFailed(t, e, refundW)
	if err := e.w.HandleWaffoRefundNotify(refundW.RefundId, WaffoRefundStatusFullyRefunded, "ACQ-1"); err != nil {
		t.Fatalf("waffo success notify must override Failed: %v", err)
	}
	gotW, _ := e.w.GetOrderRefundByScope(orderW.OrderId, detailsW[0].Id)
	if gotW.Status != config.OrderRefundStatusDone || gotW.TerraceId != "ACQ-1" {
		t.Fatalf("waffo success notify did not settle: %+v", gotW)
	}
	if n := financeCount(t, e.w, orderW.OrderId, config.FinanceActionRefund); n != 1 {
		t.Fatalf("waffo finance=%d want 1", n)
	}
	gotOrderW, _ := e.w.GetOrderInfoByOrderId(orderW.OrderId)
	if gotOrderW.Status != config.OrderStatusRefunded {
		t.Fatalf("waffo order should be Refunded, got %d", gotOrderW.Status)
	}

	// Waffo：Waiting + ORDER_REFUND_FAILED → Failed 且不结算
	orderW2, detailsW2, _ := e.seedOrder(t, 400, []int64{400}, config.OrderStatusDelivering)
	refundW2 := &model.OrderRefund{
		OrderId: orderW2.OrderId, DetailId: detailsW2[0].Id, UserId: e.buyer.Id,
		Amount: 400, Status: config.OrderRefundStatusWaiting,
	}
	if err := e.w.DB.Create(refundW2).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.w.HandleWaffoRefundNotify(refundW2.RefundId, WaffoRefundStatusFailed, ""); err != nil {
		t.Fatalf("waffo failed notify: %v", err)
	}
	gotW2, _ := e.w.GetOrderRefundByScope(orderW2.OrderId, detailsW2[0].Id)
	if gotW2.Status != config.OrderRefundStatusFailed {
		t.Fatalf("waffo failed notify should keep Failed: %+v", gotW2)
	}
	if n := financeCount(t, e.w, orderW2.OrderId, config.FinanceActionRefund); n != 0 {
		t.Fatalf("waffo failed notify settled finance=%d", n)
	}
}
