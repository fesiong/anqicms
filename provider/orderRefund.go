package provider

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// refundGatewayError 区分「网关发起/交互失败（需要保留失败退款单供重试）」与
// 「事务内部 DB 错误（必须回滚）」。调用方遇到前者要保留 Failed 记录与 RefundId。
type refundGatewayError struct {
	err error
}

func (e *refundGatewayError) Error() string { return e.err.Error() }
func (e *refundGatewayError) Unwrap() error { return e.err }

func isRefundGatewayError(err error) bool {
	var e *refundGatewayError
	return errors.As(err, &e)
}

// scopedRefundPlan 是「阶段一」事务产出的出金计划：事务已提交，校验已完成，
// 退款单（含稳定 RefundId）已落库/复用。网关调用在事务与行锁之外执行。
type scopedRefundPlan struct {
	Order       *model.Order
	Refund      *model.OrderRefund
	Payment     *model.Payment
	SkipGateway bool
}

// refundAfterGatewayHook 仅供测试在「网关出金已返回、本地结算之前」注入并发状态
// （例如积分在出金后被消费，导致本地结算失败）；生产环境恒为 nil。
var refundAfterGatewayHook func(orderId string)

// SetOrderRefund 后台手动退款入口：作用域固定为整单/剩余可退款项（detailId=0）。
func (w *Website) SetOrderRefund(order *model.Order, status int) error {
	if order == nil {
		return errors.New("order is nil")
	}
	settled, refund, err := w.setOrderRefundScoped(order, status, 0, false)
	if err != nil {
		return err
	}
	if settled {
		w.sendRefundEmailAfterSettle(order, refund)
	}
	w.emitRefundEvent(order, refund, "refunded")
	return nil
}

func (w *Website) sendRefundEmailAfterSettle(order *model.Order, refund *model.OrderRefund) {
	if order == nil || refund == nil || order.UserId == 0 {
		return
	}
	user, err := w.GetUserInfoById(order.UserId)
	if err != nil || user == nil {
		return
	}
	if err = w.SendRefundOrderEmail(user, order, refund); err != nil {
		log.Printf("send refund email failed order=%s refund=%s: %v", order.OrderId, refund.RefundId, err)
	}
}

func (w *Website) emitRefundEvent(order *model.Order, refund *model.OrderRefund, status string) {
	if order == nil || refund == nil {
		return
	}
	w.CreateEvent(EventOrderRefund, map[string]interface{}{
		"order_id":      order.OrderId,
		"amount":        float64(order.Amount) / 100,
		"refund_amount": float64(refund.Amount) / 100,
		"refund_reason": refund.Remark,
		"status":        status,
	}, &model.User{Id: uint(order.UserId)})
}

// prepareScopedRefundTx 是「阶段一」：在订单行锁下完成全部校验，并落/复用一张
// Waiting 退款单（携带稳定的 RefundId），**不调用任何网关**。
// 调用方提交本事务后再调用 dispatchGatewayRefund 出金，避免把 HTTP 与行锁捆在一起。
func (w *Website) prepareScopedRefundTx(tx *gorm.DB, order *model.Order, status int, detailId uint, fromAftersales bool) (*scopedRefundPlan, error) {
	if order == nil {
		return nil, errors.New("order is nil")
	}
	fresh, err := w.getOrderForUpdateTx(tx, order.OrderId)
	if err != nil {
		return nil, err
	}
	if status != 1 {
		// 不同意退款：仅复位订单退款状态并把退款单标记为取消/失败。
		// 已完成退款的单不可撤销（不得把 Done 覆盖成 Failed）。
		if existing, eErr := w.getOrderRefundByScopeTx(tx, fresh.OrderId, detailId); eErr == nil {
			if existing.Status == config.OrderRefundStatusDone {
				if detailId > 0 {
					return nil, errors.New(w.Tr("AftersalesDetailAlreadyRefunded"))
				}
				return nil, errors.New(w.Tr("OrderHasBeenFullyRefunded"))
			}
		} else if !errors.Is(eErr, gorm.ErrRecordNotFound) {
			return nil, eErr
		}
		refund, err := w.ensureOrderRefundTx(tx, fresh, detailId, fresh.Amount)
		if err != nil {
			return nil, err
		}
		res := tx.Model(&model.OrderRefund{}).
			Where(dialect.Q(tx, "`id` = ? AND `status` <> ?"), refund.Id, config.OrderRefundStatusDone).
			UpdateColumn("status", config.OrderRefundStatusFailed)
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected == 0 {
			latest, qErr := w.reloadOrderRefundById(refund.Id)
			if qErr != nil {
				return nil, qErr
			}
			if latest.Status == config.OrderRefundStatusDone {
				if detailId > 0 {
					return nil, errors.New(w.Tr("AftersalesDetailAlreadyRefunded"))
				}
				return nil, errors.New(w.Tr("OrderHasBeenFullyRefunded"))
			}
		}
		refund.Status = config.OrderRefundStatusFailed
		now := time.Now().Unix()
		if err = tx.Model(&model.Order{}).Where(dialect.Q(tx, "`id` = ?"), fresh.Id).
			Updates(map[string]interface{}{"refund_status": 0, "finished_time": now}).Error; err != nil {
			return nil, err
		}
		fresh.RefundStatus = 0
		fresh.FinishedTime = now
		return &scopedRefundPlan{Order: fresh, Refund: refund, SkipGateway: true}, nil
	}
	if !fromAftersales {
		active, err := w.orderHasActiveAftersalesTx(tx, fresh.OrderId)
		if err != nil {
			return nil, err
		}
		if active {
			return nil, errors.New(w.Tr("OrderHasActiveAftersales"))
		}
	}
	var amount int64
	if detailId > 0 {
		var detail model.OrderDetail
		if err := tx.Where(dialect.Q(tx, "`id` = ? AND `order_id` = ?"), detailId, fresh.OrderId).Take(&detail).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, errors.New(w.Tr("InvalidOrderDetail"))
			}
			return nil, err
		}
		if detail.Amount <= 0 {
			return nil, errors.New(w.Tr("InvalidOrderDetail"))
		}
		amount = detail.Amount
	} else {
		remaining, err := w.remainingRefundableAmountTx(tx, fresh.OrderId, fresh.Amount)
		if err != nil {
			return nil, err
		}
		if remaining <= 0 {
			return nil, errors.New(w.Tr("OrderHasBeenFullyRefunded"))
		}
		amount = remaining
	}
	// 同作用域已有成功退款单：拒绝（每作用域一次成功退款）
	if existing, err := w.getOrderRefundByScopeTx(tx, fresh.OrderId, detailId); err == nil {
		if existing.Status == config.OrderRefundStatusDone {
			if detailId > 0 {
				return nil, errors.New(w.Tr("AftersalesDetailAlreadyRefunded"))
			}
			return nil, errors.New(w.Tr("OrderHasBeenFullyRefunded"))
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if detailId > 0 {
		done, err := w.detailHasSuccessfulAftersalesTx(tx, fresh.OrderId, detailId)
		if err != nil {
			return nil, err
		}
		if done {
			return nil, errors.New(w.Tr("AftersalesDetailAlreadyRefunded"))
		}
	}
	if fresh.Type == config.OrderTypeIntegral && fresh.IntegralAmount > 0 {
		if err := w.checkIntegralRefundableTx(tx, fresh); err != nil {
			return nil, err
		}
	}
	payment, err := w.GetPaymentInfoByPaymentId(fresh.PaymentId)
	if err != nil {
		return nil, err
	}
	if payment.PayWay == config.PayWayNowpayment {
		// NOWPayments 不支持自动退款：在落退款单之前拒绝，不留下无意义的待处理单
		return nil, errors.New("nowpayment does not support automatic refund, please refund manually in NOWPayments dashboard")
	}
	doneSum, err := w.sumDoneRefundsTx(tx, fresh.OrderId)
	if err != nil {
		return nil, err
	}
	if amount <= 0 || amount > payment.Amount-doneSum {
		return nil, fmt.Errorf("%s (amount=%d, paid=%d, refunded=%d)", w.Tr("RefundAmountExceedsPaid"), amount, payment.Amount, doneSum)
	}
	refund, err := w.ensureOrderRefundTx(tx, fresh, detailId, amount)
	if err != nil {
		return nil, err
	}
	if refund.Amount != amount {
		if err := tx.Model(&model.OrderRefund{}).Where(dialect.Q(tx, "`id` = ?"), refund.Id).
			UpdateColumn("amount", amount).Error; err != nil {
			return nil, err
		}
		refund.Amount = amount
	}
	return &scopedRefundPlan{Order: fresh, Refund: refund, Payment: payment}, nil
}

// dispatchGatewayRefund 在事务外调用网关出金，只返回状态与网关侧信息，不写库。
// 使用带超时的 context，避免单次 HTTP 卡死占住请求。
func (w *Website) dispatchGatewayRefund(payment *model.Payment, refund *model.OrderRefund) (refundSettleState, string, string, error) {
	if payment == nil || refund == nil {
		return refundSettlePending, "", "", errors.New("payment or refund is nil")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	switch payment.PayWay {
	case config.PayWayWechat, config.PayWayWeapp:
		state, err := w.RefundWechatPayment(ctx, payment, refund)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		return state, refund.TerraceId, wxRefundRemark(state), nil
	case config.PayWayAlipay:
		account, err := w.GetPaymentAccountById(payment.PaymentAccountId)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		client, err := alipay.NewClient(account.PayConfig.AppId, account.PayConfig.AppSecret, !account.PayConfig.Sandbox)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		client.SetCharset("utf-8").
			SetSignType(alipay.RSA2).
			SetNotifyUrl(w.System.BaseUrl + "/notify/alipay/pay")
		certPath := w.DataPath + "cert/" + account.PayConfig.CertPath
		rootCertPath := w.DataPath + "cert/" + account.PayConfig.RootCertPath
		publicCertPath := w.DataPath + "cert/" + account.PayConfig.PublicCertPath
		publicKey, err := os.ReadFile(publicCertPath)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		client.AutoVerifySign(publicKey)
		if err = client.SetCertSnByPath(certPath, rootCertPath, publicCertPath); err != nil {
			return refundSettlePending, "", "", err
		}
		bm := make(gopay.BodyMap)
		bm.Set("out_trade_no", payment.PaymentId)
		bm.Set("out_request_no", refund.RefundId)
		bm.Set("refund_amount", fmt.Sprintf("%.2f", float64(refund.Amount)/100))
		resp, err := client.TradeRefund(ctx, bm)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		remark := resp.Response.Msg
		if resp.Response.SubCode != "" {
			remark = resp.Response.SubMsg
		}
		if resp.Response.Code != "10000" || resp.Response.SubCode != "" {
			return refundSettlePending, "", "", errors.New(remark)
		}
		return refundSettleDone, "", remark, nil
	case config.PayWayPaypal:
		completed, err := w.RefundPaypalPayment(ctx, payment, refund)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		if !completed {
			return refundSettlePending, refund.TerraceId, refund.Remark, nil
		}
		return refundSettleDone, refund.TerraceId, refund.Remark, nil
	case config.PayWayStripe:
		state, err := w.RefundStripePayment(ctx, payment, refund)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		return state, refund.TerraceId, stripeRefundRemark(state), nil
	case config.PayWayXunhupay:
		account, err := w.GetPaymentAccountById(payment.PaymentAccountId)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		state, err := w.RefundXunhupayPayment(payment, account, refund.Amount, refund.Remark)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		return state, refund.TerraceId, "", nil
	case config.PayWayWaffo:
		account, err := w.GetPaymentAccountById(payment.PaymentAccountId)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		notifyUrl := ""
		if w.System != nil {
			notifyUrl = strings.TrimRight(w.System.BaseUrl, "/") + "/notify/waffo/pay"
		}
		state, err := w.RefundWaffoPayment(account, payment, refund, notifyUrl)
		if err != nil {
			return refundSettlePending, "", "", err
		}
		return state, refund.TerraceId, waffoRefundRemark(state), nil
	default:
		// 线下支付等：无需网关出金，直接本地结算
		return refundSettleDone, "", "", nil
	}
}

// applyRefundGatewayResult 在独立（小）事务外以单条 UPDATE 持久化网关返回的
// terrace_id/remark 与非 Done 状态。Done 状态不在此写 status（交给结算闸门），
// 这样即使后续本地结算失败回滚，退款单仍保留同一 RefundId/terrace_id，重试不换号。
// 所有 status 回写都带 `status <> Done` 条件：并发请求可能已完成结算，
// 另一个请求的网关超时/失败绝不能把 Done 降级成 Failed（否则重试会重复结算）。
func (w *Website) applyRefundGatewayResult(refund *model.OrderRefund, state refundSettleState, terraceId, remark string) error {
	if refund == nil || refund.Id == 0 {
		return nil
	}
	updates := make(map[string]interface{}, 3)
	if terraceId = strings.TrimSpace(terraceId); terraceId != "" {
		refund.TerraceId = terraceId
		updates["terrace_id"] = terraceId
	}
	if remark = truncateRunes(strings.TrimSpace(remark), 255); remark != "" {
		refund.Remark = remark
		updates["remark"] = remark
	}
	statusUpdate := false
	newStatus := refund.Status
	switch state {
	case refundSettleFailed:
		statusUpdate = true
		newStatus = config.OrderRefundStatusFailed
		updates["status"] = newStatus
	case refundSettlePending:
		if refund.Status == config.OrderRefundStatusFailed {
			statusUpdate = true
			newStatus = config.OrderRefundStatusWaiting
			updates["status"] = newStatus
		}
	}
	if len(updates) == 0 {
		return nil
	}
	q := w.DB.Model(&model.OrderRefund{}).Where(dialect.Q(w.DB, "`id` = ?"), refund.Id)
	if statusUpdate {
		q = q.Where(dialect.Q(w.DB, "`status` <> ?"), config.OrderRefundStatusDone)
	}
	res := q.Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if statusUpdate {
		refund.Status = newStatus
		if res.RowsAffected == 0 {
			// 可能是同值更新（MySQL RowsAffected=0），也可能是已被并发请求结算为 Done：
			// 以库为准刷新；若已 Done 则保持 Done，不降级。
			latest, err := w.reloadOrderRefundById(refund.Id)
			if err != nil {
				return err
			}
			refund.Status = latest.Status
			if latest.Status == config.OrderRefundStatusDone {
				refund.Remark = latest.Remark
				refund.TerraceId = latest.TerraceId
			}
		}
	}
	return nil
}

func (w *Website) reloadOrderRefundById(id uint) (*model.OrderRefund, error) {
	var refund model.OrderRefund
	if err := w.DB.Model(&model.OrderRefund{}).Where(dialect.Q(w.DB, "`id` = ?"), id).Take(&refund).Error; err != nil {
		return nil, err
	}
	return &refund, nil
}

// markRefundFailed 在网关调用失败（未出金或不确定）时把退款单置 Failed 并提交，
// 保留 RefundId 供重试复用（避免重试生成新退款单换号导致重复出金）。
// 条件更新 `status <> Done`：若并发请求已结算为 Done，则保持 Done 并返回 alreadyDone=true，
// 调用方据此把本次请求按「已结算」幂等返回，绝不能降级后让重试二次记账。
func (w *Website) markRefundFailed(refund *model.OrderRefund, cause error) (bool, error) {
	if refund == nil || refund.Id == 0 {
		return false, nil
	}
	msg := truncateRunes(strings.TrimSpace(cause.Error()), 255)
	updates := map[string]interface{}{"status": config.OrderRefundStatusFailed, "remark": msg}
	if strings.TrimSpace(refund.TerraceId) != "" {
		updates["terrace_id"] = refund.TerraceId
	}
	res := w.DB.Model(&model.OrderRefund{}).
		Where(dialect.Q(w.DB, "`id` = ? AND `status` <> ?"), refund.Id, config.OrderRefundStatusDone).
		Updates(updates)
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		latest, err := w.reloadOrderRefundById(refund.Id)
		if err != nil {
			return false, err
		}
		if latest.Status == config.OrderRefundStatusDone {
			refund.Status = config.OrderRefundStatusDone
			refund.Remark = latest.Remark
			refund.TerraceId = latest.TerraceId
			return true, nil
		}
		// 同值更新（已是 Failed 且文案相同）等情况：以库为准刷新内存
		refund.Status = latest.Status
		refund.Remark = latest.Remark
		return false, nil
	}
	refund.Status = config.OrderRefundStatusFailed
	refund.Remark = msg
	return false, nil
}

// settleScopedRefundDone 在独立事务中完成 Done 结算（锁订单行 → 闸门 → 流水/库存/佣金），
// 并在同一事务内把匹配的「已寄回」退货售后单推进为 Done，避免「退款 Done 而售后单停在 2」
// 的中间态（该函数是 status=2 的条件更新，幂等）。
// 结算失败只回滚本事务；阶段一已提交的退款单/RefundId/terrace_id 不受影响。
func (w *Website) settleScopedRefundDone(refund *model.OrderRefund, order *model.Order) (bool, error) {
	if refund == nil {
		return false, errors.New("refund is nil")
	}
	if refund.Status == config.OrderRefundStatusFailed {
		return false, fmt.Errorf("refund %s status failed, refuse to mark order refunded", refund.RefundId)
	}
	tx := w.DB.Begin()
	if tx.Error != nil {
		return false, tx.Error
	}
	fresh, err := w.getOrderForUpdateTx(tx, refund.OrderId)
	if err != nil {
		tx.Rollback()
		return false, err
	}
	settled, err := w.successRefundOrderTx(tx, refund, fresh)
	if err != nil {
		tx.Rollback()
		return false, err
	}
	if err = w.advanceShippedReturnAftersalesTx(tx, refund); err != nil {
		tx.Rollback()
		return false, err
	}
	if err = tx.Commit().Error; err != nil {
		return false, err
	}
	if order != nil {
		order.Status = fresh.Status
		order.RefundStatus = fresh.RefundStatus
		order.FinishedTime = fresh.FinishedTime
	}
	return settled, nil
}

// setOrderRefundScoped 按作用域（detailId=0 整单 / >0 明细）执行退款，分为：
// 阶段一 事务内校验+落/复用退款单（RefundId 稳定）→ 提交；
// 阶段二 事务外调用网关出金；
// 阶段三 单条 UPDATE 持久化网关结果（terrace_id/remark/非 Done 状态）；
// 阶段四 Done 时在独立事务内结算（闸门只命中一次）。
func (w *Website) setOrderRefundScoped(order *model.Order, status int, detailId uint, fromAftersales bool) (bool, *model.OrderRefund, error) {
	if order == nil {
		return false, nil, errors.New("order is nil")
	}
	tx := w.DB.Begin()
	if tx.Error != nil {
		return false, nil, tx.Error
	}
	plan, err := w.prepareScopedRefundTx(tx, order, status, detailId, fromAftersales)
	if err != nil {
		tx.Rollback()
		return false, nil, err
	}
	if err = tx.Commit().Error; err != nil {
		return false, nil, err
	}
	refund := plan.Refund
	if plan.SkipGateway {
		order.RefundStatus = 0
		order.FinishedTime = plan.Order.FinishedTime
		return false, refund, nil
	}
	state, terraceId, remark, gErr := w.dispatchGatewayRefund(plan.Payment, refund)
	if gErr != nil {
		alreadyDone, mErr := w.markRefundFailed(refund, gErr)
		if mErr != nil {
			log.Printf("mark refund %s failed error: %v", refund.RefundId, mErr)
		}
		if alreadyDone {
			// 并发请求已完成结算并置 Done：保持 Done，本次按成功/已结算幂等返回
			return false, refund, nil
		}
		return false, refund, &refundGatewayError{err: gErr}
	}
	if err = w.applyRefundGatewayResult(refund, state, terraceId, remark); err != nil {
		return false, refund, err
	}
	if state != refundSettleDone {
		// 本次网关返回非 Done；若并发请求已结算为 Done，applyRefundGatewayResult 已把
		// refund.Status 刷成 Done（不降级），此处直接按当前状态返回即可。
		return false, refund, nil
	}
	if refundAfterGatewayHook != nil {
		refundAfterGatewayHook(plan.Order.OrderId)
	}
	settled, err := w.settleScopedRefundDone(refund, order)
	if err != nil {
		return false, refund, err
	}
	return settled, refund, nil
}

// ensureOrderRefundTx 按作用域取退款单，没有就补一张；已有记录仅在金额 <=0 时补金额，
// 不覆盖已有部分金额；失败/取消的记录重试时复用原记录（RefundId 幂等键不变）。
func (w *Website) ensureOrderRefundTx(tx *gorm.DB, order *model.Order, detailId uint, amount int64) (*model.OrderRefund, error) {
	refund, err := w.getOrderRefundByScopeTx(tx, order.OrderId, detailId)
	if err == nil {
		updates := map[string]interface{}{}
		if refund.Amount <= 0 && amount > 0 {
			refund.Amount = amount
			updates["amount"] = amount
		}
		if refund.Status == config.OrderRefundStatusFailed {
			refund.Status = config.OrderRefundStatusWaiting
			updates["status"] = refund.Status
		}
		if len(updates) > 0 {
			if err = tx.Model(&model.OrderRefund{}).Where(dialect.Q(tx, "`id` = ?"), refund.Id).Updates(updates).Error; err != nil {
				return nil, err
			}
		}
		return refund, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	refund = &model.OrderRefund{
		OrderId:  order.OrderId,
		DetailId: detailId,
		UserId:   order.UserId,
		Amount:   amount,
		Status:   config.OrderRefundStatusWaiting,
	}
	if err = tx.Create(refund).Error; err != nil {
		return nil, err
	}
	return refund, nil
}

// ApplyOrderRefund 用户申请整单退款（作用域 detail_id=0），金额为剩余可退金额。
func (w *Website) ApplyOrderRefund(order *model.Order) error {
	if order == nil {
		return errors.New("order is nil")
	}
	// ⚠️ 只有「钱已经收到」的订单能申请退款。
	if !intInSlice(order.Status, refundableOrderStatuses) {
		return errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	var refund *model.OrderRefund
	var eventOrder *model.Order
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		fresh, err := w.getOrderForUpdateTx(tx, order.OrderId)
		if err != nil {
			return err
		}
		if !intInSlice(fresh.Status, refundableOrderStatuses) {
			return errors.New(w.Tr("TheOrderIsNotOperational"))
		}
		active, err := w.orderHasActiveAftersalesTx(tx, fresh.OrderId)
		if err != nil {
			return err
		}
		if active {
			return errors.New(w.Tr("OrderHasActiveAftersales"))
		}
		remaining, err := w.remainingRefundableAmountTx(tx, fresh.OrderId, fresh.Amount)
		if err != nil {
			return err
		}
		if remaining <= 0 {
			return errors.New(w.Tr("OrderHasBeenFullyRefunded"))
		}
		existing, err := w.getOrderRefundByScopeTx(tx, fresh.OrderId, 0)
		if err == nil {
			switch existing.Status {
			case config.OrderRefundStatusWaiting, config.OrderRefundStatusDone:
				// 已有进行中/成功的整单退款单：幂等返回，不新建
				return nil
			}
			updates := map[string]interface{}{"status": config.OrderRefundStatusWaiting, "amount": remaining}
			if err = tx.Model(&model.OrderRefund{}).Where(dialect.Q(tx, "`id` = ?"), existing.Id).Updates(updates).Error; err != nil {
				return err
			}
			existing.Status = config.OrderRefundStatusWaiting
			existing.Amount = remaining
			refund = existing
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			refund = &model.OrderRefund{
				OrderId:  fresh.OrderId,
				DetailId: 0,
				UserId:   fresh.UserId,
				Amount:   remaining,
				Status:   config.OrderRefundStatusWaiting,
				Remark:   w.Tr("UserAppliesForARefund"),
			}
			if err = tx.Create(refund).Error; err != nil {
				return err
			}
		} else {
			return err
		}
		if fresh.RefundStatus != config.OrderStatusRefunding {
			if err = tx.Model(&model.Order{}).Where(dialect.Q(tx, "`id` = ?"), fresh.Id).
				UpdateColumn("refund_status", config.OrderStatusRefunding).Error; err != nil {
				return err
			}
			fresh.RefundStatus = config.OrderStatusRefunding
		}
		eventOrder = fresh
		return nil
	})
	if err != nil {
		return err
	}
	if refund == nil {
		return nil
	}
	order.RefundStatus = config.OrderStatusRefunding
	if eventOrder != nil && eventOrder.UserId > 0 {
		if user, uErr := w.GetUserInfoById(eventOrder.UserId); uErr == nil && user != nil {
			// 推送事件（退款状态邮件只在退款完成时发）
			w.CreateEvent(EventOrderRefund, map[string]interface{}{
				"order_id":      eventOrder.OrderId,
				"amount":        float64(eventOrder.Amount) / 100,
				"refund_amount": float64(refund.Amount) / 100,
				"refund_reason": refund.Remark,
				"status":        "request",
			}, user)
		}
	}
	return nil
}

// GetOrderRefundByOrderId 仅保留整单视角兼容调用：等价于 detail_id=0 作用域。
func (w *Website) GetOrderRefundByOrderId(orderId string) (*model.OrderRefund, error) {
	return w.GetOrderRefundByScope(orderId, 0)
}

// SuccessRefundOrder 把退款单推进到 Done 并结算订单（幂等闸门是退款单本身 status <> Done）。
func (w *Website) SuccessRefundOrder(refund *model.OrderRefund, order *model.Order) error {
	if refund == nil {
		return errors.New("refund is nil")
	}
	if refund.Status == config.OrderRefundStatusFailed {
		// 网关明确拒绝/关闭了退款：绝不能因为调用方忘了判断就把订单算成已退款。
		return fmt.Errorf("refund %s status failed, refuse to mark order refunded", refund.RefundId)
	}
	var err error
	if order == nil {
		order, err = w.GetOrderInfoByOrderId(refund.OrderId)
		if err != nil {
			return err
		}
	}
	tx := w.DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	settled, err := w.successRefundOrderTx(tx, refund, order)
	if err != nil {
		tx.Rollback()
		return err
	}
	if err = w.advanceShippedReturnAftersalesTx(tx, refund); err != nil {
		tx.Rollback()
		return err
	}
	if err = tx.Commit().Error; err != nil {
		return err
	}
	if settled && order.UserId > 0 {
		user, uErr := w.GetUserInfoById(order.UserId)
		if uErr == nil && user != nil {
			_ = w.SendRefundOrderEmail(user, order, refund)
		}
	}
	return nil
}

// successRefundOrderTx 退款成功的事务结算：
// 锁订单行 → 退款单条件更新闸门（非 Done→Done）→ 财务流水/库存/佣金回退。
// 闸门未命中（重复通知）直接返回 settled=false，不重复记账。
// 注意：本函数不因 refund.Status==Failed 拒绝结算——是否允许由调用方决定：
// 非权威入口（SuccessRefundOrder、settleScopedRefundDone）在调用前拒绝 Failed；
// 网关权威成功通知（applyRefundGatewayStateTx 的 Done 路径）先把 Failed 恢复为 Waiting 再进入闸门。
func (w *Website) successRefundOrderTx(tx *gorm.DB, refund *model.OrderRefund, order *model.Order) (bool, error) {
	if tx == nil || refund == nil {
		return false, errors.New("refund is nil")
	}
	if refund.Id == 0 {
		return false, errors.New("refund id is empty")
	}
	fresh, err := w.getOrderForUpdateTx(tx, refund.OrderId)
	if err != nil {
		return false, err
	}
	now := time.Now().Unix()
	if refund.RefundTime == 0 {
		refund.RefundTime = now
	}
	res := tx.Model(&model.OrderRefund{}).
		Where(dialect.Q(tx, "`id` = ? AND `status` <> ?"), refund.Id, config.OrderRefundStatusDone).
		Updates(map[string]interface{}{
			"status":      config.OrderRefundStatusDone,
			"refund_time": refund.RefundTime,
		})
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		// 重复通知：只回填最新状态供调用方使用，不重复记账/退库存/退佣金
		var latest model.OrderRefund
		if qErr := tx.Model(&model.OrderRefund{}).Where(dialect.Q(tx, "`id` = ?"), refund.Id).Take(&latest).Error; qErr == nil {
			refund.Status = latest.Status
			refund.RefundTime = latest.RefundTime
			refund.TerraceId = latest.TerraceId
		}
		refund.Status = config.OrderRefundStatusDone
		return false, nil
	}
	refund.Status = config.OrderRefundStatusDone

	// 判断订单是否所有明细都已成功退款（整单退款直接视为全覆盖）
	allMarked := true
	var details []*model.OrderDetail
	if err = tx.Where(dialect.Q(tx, "`order_id` = ?"), fresh.OrderId).Find(&details).Error; err != nil {
		return false, err
	}
	if refund.DetailId != 0 {
		found := false
		for _, d := range details {
			if d.Id == refund.DetailId {
				found = true
			}
			if d.Amount <= 0 {
				continue
			}
			if d.Id == refund.DetailId {
				continue
			}
			done, dErr := w.detailHasDoneRefundTx(tx, fresh.OrderId, d.Id)
			if dErr != nil {
				return false, dErr
			}
			if !done {
				allMarked = false
			}
		}
		if !found {
			allMarked = false
		}
	}
	if allMarked {
		if err = tx.Model(&model.Order{}).Where(dialect.Q(tx, "`id` = ?"), fresh.Id).
			Updates(map[string]interface{}{
				"status":        config.OrderStatusRefunded,
				"refund_status": config.OrderStatusRefunded,
			}).Error; err != nil {
			return false, err
		}
		fresh.Status = config.OrderStatusRefunded
		fresh.RefundStatus = config.OrderStatusRefunded
	}
	// 积分充值订单退款：扣回已发放积分（仅整单退款全部完成时）
	if allMarked && fresh.Type == config.OrderTypeIntegral {
		deductAmount := fresh.IntegralAmount
		if deductAmount <= 0 {
			var stored int64
			if qErr := tx.Model(&model.Order{}).Where(dialect.Q(tx, "`id` = ?"), fresh.Id).Pluck("integral_amount", &stored).Error; qErr == nil {
				deductAmount = stored
				fresh.IntegralAmount = stored
			}
		}
		if deductAmount > 0 {
			if _, iErr := w.ChangeUserIntegralTx(tx, fresh.UserId, -deductAmount, config.IntegralLogTypeRefund, fresh.OrderId, w.Tr("IntegralRechargeRefundDeduct")); iErr != nil {
				if errors.Is(iErr, ErrIntegralInsufficient) {
					return false, errors.New(w.Tr("IntegralRefundInsufficient"))
				}
				return false, iErr
			}
		}
	}
	// 买家退款流水（每条退款单一条，金额为本次 refund.Amount）
	var userBalance int64
	if err = tx.Model(&model.User{}).Where(dialect.Q(tx, "`id` = ?"), fresh.UserId).Pluck("balance", &userBalance).Error; err != nil {
		return false, err
	}
	finance := model.Finance{
		UserId:      fresh.UserId,
		Direction:   config.FinanceOutput,
		Amount:      refund.Amount,
		AfterAmount: userBalance,
		Action:      config.FinanceActionRefund,
		OrderId:     fresh.OrderId,
		Status:      1,
	}
	if err = tx.Create(&finance).Error; err != nil {
		return false, err
	}
	// 退还库存（仅本次作用域：明细退款只退该明细；整单退款退尚未成功退款的明细）
	if fresh.Type != config.OrderTypeVip && fresh.Type != config.OrderTypeIntegral {
		if refund.DetailId != 0 {
			var detail model.OrderDetail
			if err = tx.Where(dialect.Q(tx, "`id` = ? AND `order_id` = ?"), refund.DetailId, fresh.OrderId).Take(&detail).Error; err != nil {
				return false, err
			}
			if err = w.restoreOrderDetailStockTx(tx, &detail); err != nil {
				return false, err
			}
		} else {
			for _, detail := range details {
				done, dErr := w.detailHasDoneRefundTx(tx, fresh.OrderId, detail.Id)
				if dErr != nil {
					return false, dErr
				}
				if done {
					continue
				}
				if err = w.restoreOrderDetailStockTx(tx, detail); err != nil {
					return false, err
				}
			}
		}
	}
	// 佣金按退款金额占比回退（含单明细退款）
	if err = w.refundCommissionsTx(tx, fresh, allMarked); err != nil {
		return false, err
	}
	if order != nil {
		order.Status = fresh.Status
		order.RefundStatus = fresh.RefundStatus
		order.FinishedTime = fresh.FinishedTime
	}
	return true, nil
}

// advanceShippedReturnAftersalesTx 在退款结算后把匹配作用域的「已寄回」退货售后单推进为 Done。
// 作用于异步网关（pending → 通知/同步结算）路径，避免售后单永远停在已寄回：
// status=2 的条件更新幂等，重复通知/已 Done 不会重复改写。
func (w *Website) advanceShippedReturnAftersalesTx(tx *gorm.DB, refund *model.OrderRefund) error {
	if tx == nil || refund == nil {
		return nil
	}
	now := time.Now().Unix()
	return tx.Model(&model.OrderAftersales{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `detail_id` = ? AND `type` = ? AND `status` = ?"),
			refund.OrderId, refund.DetailId, config.OrderAftersalesTypeReturn, config.OrderAftersalesStatusShipped).
		Updates(map[string]interface{}{
			"status":        config.OrderAftersalesStatusDone,
			"finished_time": now,
			"updated_time":  now,
		}).Error
}

func (w *Website) restoreOrderDetailStockTx(tx *gorm.DB, detail *model.OrderDetail) error {
	if detail == nil {
		return nil
	}
	if detail.GoodsSkuId > 0 {
		if err := tx.Model(&model.ArchiveSku{}).Where(dialect.Q(tx, "`id` = ?"), detail.GoodsSkuId).
			UpdateColumn("stock", gorm.Expr(dialect.Q(tx, "`stock` + ?"), detail.Quantity)).Error; err != nil {
			return err
		}
	}
	if detail.GoodsId > 0 {
		if err := tx.Model(&model.Archive{}).Where(dialect.Q(tx, "`id` = ?"), detail.GoodsId).
			UpdateColumn("stock", gorm.Expr(dialect.Q(tx, "`stock` + ?"), detail.Quantity)).Error; err != nil {
			return err
		}
	}
	var records []*model.OrderOptionStock
	if err := tx.Where(dialect.Q(tx, "`order_detail_id` = ?"), detail.Id).Find(&records).Error; err != nil {
		return err
	}
	for _, record := range records {
		if err := tx.Model(&model.ArchiveOptionValue{}).Where(dialect.Q(tx, "`id` = ?"), record.OptionValueId).
			UpdateColumn("stock", gorm.Expr(dialect.Q(tx, "`stock` + ?"), record.Quantity)).Error; err != nil {
			return err
		}
	}
	return nil
}

// refundCommissionsTx 按累计退款占比回退该订单全部未提现佣金。
func (w *Website) refundCommissionsTx(tx *gorm.DB, order *model.Order, fullyRefunded bool) error {
	var commissions []*model.Commission
	if err := tx.Where(dialect.Q(tx, "`order_id` = ?"), order.OrderId).Order("id asc").Find(&commissions).Error; err != nil {
		return err
	}
	if len(commissions) == 0 {
		return nil
	}
	totalDone, err := w.sumDoneRefundsTx(tx, order.OrderId)
	if err != nil {
		return err
	}
	for _, c := range commissions {
		if c.Status == config.CommissionStatusCancel {
			continue
		}
		if c.Status == config.CommissionStatusPaid {
			if c.RefundedAmount < c.Amount {
				log.Printf("refund: order %s commission %d (user %d) already paid out, manual recovery required", order.OrderId, c.Id, c.UserId)
			}
			continue
		}
		if c.Status != config.CommissionStatusWait {
			continue
		}
		var target int64
		if fullyRefunded {
			target = c.Amount
		} else if c.OrderAmount > 0 && c.Amount > 0 {
			target = c.Amount * totalDone / c.OrderAmount
			if target > c.Amount {
				target = c.Amount
			}
		}
		delta := target - c.RefundedAmount
		if delta <= 0 {
			continue
		}
		updates := map[string]interface{}{"refunded_amount": target}
		newStatus := c.Status
		if target >= c.Amount {
			newStatus = config.CommissionStatusCancel
			updates["status"] = newStatus
		}
		if err := tx.Model(&model.Commission{}).Where(dialect.Q(tx, "`id` = ?"), c.Id).Updates(updates).Error; err != nil {
			return err
		}
		res := tx.Model(&model.User{}).Where(dialect.Q(tx, "`id` = ?"), c.UserId).
			UpdateColumn("balance", gorm.Expr(dialect.Q(tx, "`balance` - ?"), delta))
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return fmt.Errorf("commission %d: user %d not found", c.Id, c.UserId)
		}
		var balance int64
		if err := tx.Model(&model.User{}).Where(dialect.Q(tx, "`id` = ?"), c.UserId).Pluck("balance", &balance).Error; err != nil {
			return err
		}
		finance := model.Finance{
			UserId:      c.UserId,
			Direction:   config.FinanceOutput,
			Amount:      delta,
			AfterAmount: balance,
			Action:      config.FinanceActionRefund,
			OrderId:     order.OrderId,
			Status:      1,
		}
		if err := tx.Create(&finance).Error; err != nil {
			return err
		}
		c.RefundedAmount = target
		c.Status = newStatus
	}
	return nil
}
