package provider

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// cleanupIntegralGiftUser 删除测试用户及其积分流水。
func cleanupIntegralGiftUser(t *testing.T, w *Website, userId uint) {
	t.Helper()
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`user_id` = ?", userId).Delete(&model.IntegralLog{}).Error
		_ = w.DB.Unscoped().Delete(&model.User{}, userId).Error
	})
}

// TestRegisterIntegralGrant 覆盖 P1-6 注册赠送：
//
//  1. 配置 > 0 时新用户注册到账积分，流水 type=Register、order_id=去重标记、remark 非空；
//  2. 重复/并发调用 ProcessNewUser / grantRegisterIntegral 不重复发放（幂等）；
//  3. 配置为 0 时注册不发放、不写流水。
//
// 反向对照：去掉 grantRegisterIntegral 的幂等检查或去掉 ProcessNewUser 的调用，
// 对应断言会变红。
func TestRegisterIntegralGrant(t *testing.T) {
	w := newZeroValueTestSite(t)
	orig := w.PluginUser.RegisterIntegral
	t.Cleanup(func() { w.PluginUser.RegisterIntegral = orig })

	ts := time.Now().UnixNano()
	w.PluginUser.RegisterIntegral = 30

	// 后台新建用户（SaveUserInfo）也属于注册，应发放赠送积分。
	user, err := w.SaveUserInfo(&request.UserRequest{UserName: fmt.Sprintf("reg_gift_%d", ts)})
	if err != nil {
		t.Fatalf("新建测试用户失败：%v", err)
	}
	cleanupIntegralGiftUser(t, w, user.Id)

	if got := readUserIntegral(t, w, user.Id); got != 30 {
		t.Fatalf("注册赠送后积分应为 30，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeRegister); got != 1 {
		t.Fatalf("注册赠送应写入 1 条 type=%d 流水，实际 %d", config.IntegralLogTypeRegister, got)
	}
	var row model.IntegralLog
	if err := w.DB.Where("`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeRegister).Take(&row).Error; err != nil {
		t.Fatalf("读取注册赠送流水失败：%v", err)
	}
	if row.OrderId != registerIntegralMarker(user.Id) {
		t.Errorf("注册赠送流水去重标记应为 %q，实际 %q", registerIntegralMarker(user.Id), row.OrderId)
	}
	if row.Integral != 30 || row.AfterIntegral != 30 {
		t.Errorf("注册赠送流水应为 +30 / 30，实际 %+v", row)
	}
	if row.Remark == "" || row.Status != config.IntegralLogStatusNormal {
		t.Errorf("注册赠送流水 remark/status 不对：%+v", row)
	}

	// 重复调用 + 并发调用：不能重复发放。
	for i := 0; i < 2; i++ {
		w.grantRegisterIntegral(user)
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.grantRegisterIntegral(user)
		}()
	}
	wg.Wait()
	if got := readUserIntegral(t, w, user.Id); got != 30 {
		t.Fatalf("重复/并发补发后积分应保持 30，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeRegister); got != 1 {
		t.Fatalf("重复/并发补发后流水应只有 1 条，实际 %d", got)
	}

	// 走正式注册入口 RegisterUser 且配置为 0：不发放、不写流水。
	w.PluginUser.RegisterIntegral = 0
	phone := fmt.Sprintf("136%08d", ts%100000000)
	noGiftUser, err := w.RegisterUser(&request.ApiRegisterRequest{
		UserName:        fmt.Sprintf("reg_nogift_%d", ts),
		Password:        "123456",
		Phone:           phone,
		PhoneCountry:    "86",
		PhoneNormalized: true,
	})
	if err != nil {
		t.Fatalf("注册用户失败：%v", err)
	}
	cleanupIntegralGiftUser(t, w, noGiftUser.Id)
	if got := readUserIntegral(t, w, noGiftUser.Id); got != 0 {
		t.Errorf("注册赠送关闭时积分应为 0，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", noGiftUser.Id); got != 0 {
		t.Errorf("注册赠送关闭时不应写积分流水，实际 %d 条", got)
	}
}

// TestOrderFinishRewardIntegral 覆盖 P1-6 订单完成奖励：非积分充值订单完成时按配置赠送积分，
// 且状态闸门保证并发/重复完成不会重复发放；配置为 0 或匿名订单不发放。
func TestOrderFinishRewardIntegral(t *testing.T) {
	w := notifyTestSite(t)
	orig := w.PluginOrder.FinishIntegral
	t.Cleanup(func() { w.PluginOrder.FinishIntegral = orig })

	w.PluginOrder.FinishIntegral = 9
	user := newQuantityTestBuyer(t, w)
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`user_id` = ?", user.Id).Delete(&model.IntegralLog{}).Error
	})
	orderId := testOrderId("fr")
	order := &model.Order{
		OrderId: orderId,
		UserId:  user.Id,
		Amount:  100,
		Status:  config.OrderStatusPaid,
		Type:    config.OrderTypeGoods,
	}
	if err := w.DB.Create(order).Error; err != nil {
		t.Fatalf("造订单失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`order_id` = ?", orderId).Delete(&model.Order{}).Error
	})

	if err := w.SetOrderFinished(order); err != nil {
		t.Fatalf("完成订单失败：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 9 {
		t.Fatalf("订单完成奖励积分应为 9，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ? AND `order_id` = ?", user.Id, config.IntegralLogTypeOrderReward, orderId); got != 1 {
		t.Fatalf("订单完成奖励应写入 1 条流水，实际 %d", got)
	}

	// 重复完成（陈旧副本仍为已付款）：状态闸门拦住，不能重复发奖励。
	stale := &model.Order{Id: order.Id, OrderId: orderId, UserId: user.Id, Status: config.OrderStatusPaid, Type: config.OrderTypeGoods}
	if err := w.SetOrderFinished(stale); err != nil {
		t.Fatalf("重复完成应幂等成功：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 9 {
		t.Fatalf("重复完成后奖励积分应保持 9，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeOrderReward); got != 1 {
		t.Fatalf("重复完成后奖励流水应仍为 1 条，实际 %d", got)
	}

	// 配置为 0：不发放奖励，也不写流水。
	w.PluginOrder.FinishIntegral = 0
	user2 := newQuantityTestBuyer(t, w)
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`user_id` = ?", user2.Id).Delete(&model.IntegralLog{}).Error
	})
	orderId2 := testOrderId("fr0")
	order2 := &model.Order{OrderId: orderId2, UserId: user2.Id, Amount: 100, Status: config.OrderStatusPaid, Type: config.OrderTypeGoods}
	if err := w.DB.Create(order2).Error; err != nil {
		t.Fatalf("造订单 2 失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`order_id` = ?", orderId2).Delete(&model.Order{}).Error
	})
	if err := w.SetOrderFinished(order2); err != nil {
		t.Fatalf("完成订单 2 失败：%v", err)
	}
	if got := readUserIntegral(t, w, user2.Id); got != 0 {
		t.Errorf("关闭奖励后积分应为 0，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user2.Id); got != 0 {
		t.Errorf("关闭奖励后不应写流水，实际 %d 条", got)
	}

	// 匿名订单（UserId=0）完成不应因积分发放失败而阻断。
	w.PluginOrder.FinishIntegral = 9
	orderId3 := testOrderId("fru")
	order3 := &model.Order{OrderId: orderId3, UserId: 0, Amount: 100, Status: config.OrderStatusPaid, Type: config.OrderTypeGoods}
	if err := w.DB.Create(order3).Error; err != nil {
		t.Fatalf("造匿名订单失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`order_id` = ?", orderId3).Delete(&model.Order{}).Error
	})
	if err := w.SetOrderFinished(order3); err != nil {
		t.Fatalf("匿名订单完成失败：%v", err)
	}
}
