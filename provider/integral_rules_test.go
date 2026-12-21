package provider

import (
	"errors"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// preservePluginUserConfig 备份并恢复用户插件配置，避免污染共享站点对象。
func preservePluginUserConfig(t *testing.T, w *Website) {
	t.Helper()
	orig := *w.PluginUser
	t.Cleanup(func() { *w.PluginUser = orig })
}

func readUserFrozenIntegral(t *testing.T, w *Website, userId uint) int64 {
	t.Helper()
	var frozen int64
	if err := w.DB.Model(&model.User{}).Where("`id` = ?", userId).Pluck("frozen_integral", &frozen).Error; err != nil {
		t.Fatalf("读取用户冻结积分失败：%v", err)
	}
	return frozen
}

func sumIntegralLogs(t *testing.T, w *Website, userId uint) int64 {
	t.Helper()
	var sum int64
	if err := w.DB.Raw(
		"SELECT COALESCE(SUM(`integral`), 0) FROM `integral_logs` WHERE `user_id` = ?", userId).
		Scan(&sum).Error; err != nil {
		t.Fatalf("汇总积分流水失败：%v", err)
	}
	return sum
}

// TestIntegralLimitRules 覆盖积分上限：
// 只限制非充值来源的正数增加，充值订单到账不受上限约束；超限时余额与流水均不变。
//
// 反向对照：若条件更新去掉 `integral + ? <= ?` 或把 Charge 也算进上限，下面的拒绝/绕过断言会变红。
func TestIntegralLimitRules(t *testing.T) {
	w := newZeroValueTestSite(t)
	preservePluginUserConfig(t, w)
	w.PluginUser.RegisterIntegral = 0
	w.PluginUser.IntegralMax = 100

	user := createIntegralTestUser(t, w)

	log60, err := w.ChangeUserIntegral(user.Id, 60, config.IntegralLogTypeAdminAdjust, "", "首笔加分")
	if err != nil {
		t.Fatalf("+60 应成功：%v", err)
	}
	if log60.AfterIntegral != 60 || log60.FrozenIntegral != 0 || log60.AfterFrozenIntegral != 0 {
		t.Errorf("+60 流水字段不对：%+v", log60)
	}

	if _, err := w.ChangeUserIntegral(user.Id, 50, config.IntegralLogTypeAdminAdjust, "", "超上限"); !errors.Is(err, ErrIntegralLimitExceeded) {
		t.Fatalf("60+50 应返回 ErrIntegralLimitExceeded，实际 %v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 60 {
		t.Errorf("超限拒绝后积分应保持 60，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != 1 {
		t.Errorf("超限拒绝不应新增流水，实际 %d 条", got)
	}

	log40, err := w.ChangeUserIntegral(user.Id, 40, config.IntegralLogTypeSystem, "", "补到上限")
	if err != nil {
		t.Fatalf("+40 到 100 应成功：%v", err)
	}
	if log40.AfterIntegral != 100 {
		t.Errorf("+40 后 AfterIntegral 应为 100，实际 %d", log40.AfterIntegral)
	}
	if _, err := w.ChangeUserIntegral(user.Id, 1, config.IntegralLogTypeAdminAdjust, "", "超 1 分"); !errors.Is(err, ErrIntegralLimitExceeded) {
		t.Fatalf("100+1 应返回 ErrIntegralLimitExceeded，实际 %v", err)
	}

	// 充值订单到账不受上限约束：用户付了钱必须按实到账。
	logCharge, err := w.ChangeUserIntegral(user.Id, 25, config.IntegralLogTypeCharge, "LIMIT-CHARGE", "充值到账")
	if err != nil {
		t.Fatalf("充值到账应绕过上限：%v", err)
	}
	if logCharge.AfterIntegral != 125 || logCharge.Type != config.IntegralLogTypeCharge {
		t.Errorf("充值到账流水不对：%+v", logCharge)
	}

	// 负向调整仍正常。
	logNeg, err := w.ChangeUserIntegral(user.Id, -20, config.IntegralLogTypeAdminAdjust, "", "扣减")
	if err != nil {
		t.Fatalf("-20 应成功：%v", err)
	}
	if logNeg.AfterIntegral != 105 {
		t.Errorf("-20 后 AfterIntegral 应为 105，实际 %d", logNeg.AfterIntegral)
	}

	// IntegralMax=0 表示不限制。
	w.PluginUser.IntegralMax = 0
	if _, err := w.ChangeUserIntegral(user.Id, 50, config.IntegralLogTypeAdminAdjust, "", "不限制"); err != nil {
		t.Fatalf("上限为 0 时 +50 应成功：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 155 {
		t.Errorf("最终积分应为 155，实际 %d", got)
	}
}

// TestIntegralFreezeRules 覆盖冻结/解冻：冻结部分不可消费、解冻不超已冻结、
// 流水记录冻结变动值且总积分不变，以及校验/回滚行为。
//
// 反向对照：若扣减条件仍只看 integral 不看 frozen_integral，消费 -80 会错误成功；
// 若冻结流水写错符号或 AfterFrozenIntegral 用旧值推算，下面字段断言会变红。
func TestIntegralFreezeRules(t *testing.T) {
	w := newZeroValueTestSite(t)
	preservePluginUserConfig(t, w)
	w.PluginUser.RegisterIntegral = 0
	w.PluginUser.IntegralMax = 0

	user := createIntegralTestUser(t, w)
	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeSystem, "", "种子积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}

	freezeLog, err := w.FreezeUserIntegral(user.Id, 30, "冻结30")
	if err != nil {
		t.Fatalf("冻结 30 失败：%v", err)
	}
	if freezeLog.Type != config.IntegralLogTypeFreeze || freezeLog.Integral != 0 ||
		freezeLog.FrozenIntegral != 30 || freezeLog.AfterFrozenIntegral != 30 ||
		freezeLog.AfterIntegral != 100 || freezeLog.OrderId != "" ||
		freezeLog.Status != config.IntegralLogStatusNormal {
		t.Errorf("冻结流水字段不对：%+v", freezeLog)
	}
	if got := readUserIntegral(t, w, user.Id); got != 100 {
		t.Errorf("冻结不改变总积分，应为 100，实际 %d", got)
	}
	if got := readUserFrozenIntegral(t, w, user.Id); got != 30 {
		t.Errorf("冻结后 frozen_integral 应为 30，实际 %d", got)
	}

	// 可用积分 = 100 - 30 = 70：消费 80 必须被拒且余额/冻结不变。
	if _, err := w.ChangeUserIntegral(user.Id, -80, config.IntegralLogTypeAdminAdjust, "", "消费80"); !errors.Is(err, ErrIntegralInsufficient) {
		t.Fatalf("可用 70 时消费 80 应返回 ErrIntegralInsufficient，实际 %v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 100 {
		t.Errorf("消费被拒后总积分应保持 100，实际 %d", got)
	}
	if got := readUserFrozenIntegral(t, w, user.Id); got != 30 {
		t.Errorf("消费被拒后冻结积分应保持 30，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != 2 {
		t.Errorf("消费被拒不应新增流水，应仍为 2 条，实际 %d", got)
	}

	// 消费 70 成功：总积分 30，冻结 30，可用 0。
	log70, err := w.ChangeUserIntegral(user.Id, -70, config.IntegralLogTypeAdminAdjust, "", "消费70")
	if err != nil {
		t.Fatalf("可用 70 时消费 70 应成功：%v", err)
	}
	if log70.AfterIntegral != 30 || log70.AfterFrozenIntegral != 30 {
		t.Errorf("消费 70 流水应为 AfterIntegral=30 / AfterFrozenIntegral=30，实际 %d / %d",
			log70.AfterIntegral, log70.AfterFrozenIntegral)
	}
	if got := readUserIntegral(t, w, user.Id); got != 30 {
		t.Errorf("消费后总积分应为 30，实际 %d", got)
	}
	if _, err := w.ChangeUserIntegral(user.Id, -1, config.IntegralLogTypeAdminAdjust, "", "再消费1"); !errors.Is(err, ErrIntegralInsufficient) {
		t.Fatalf("可用 0 时再消费应返回 ErrIntegralInsufficient，实际 %v", err)
	}

	// 解冻 30：冻结归 0，总积分不变。
	unfreezeLog, err := w.FreezeUserIntegral(user.Id, -30, "解冻30")
	if err != nil {
		t.Fatalf("解冻 30 失败：%v", err)
	}
	if unfreezeLog.Type != config.IntegralLogTypeUnfreeze || unfreezeLog.Integral != 0 ||
		unfreezeLog.FrozenIntegral != -30 || unfreezeLog.AfterFrozenIntegral != 0 ||
		unfreezeLog.AfterIntegral != 30 {
		t.Errorf("解冻流水字段不对：%+v", unfreezeLog)
	}
	if got := readUserIntegral(t, w, user.Id); got != 30 {
		t.Errorf("解冻不改变总积分，应为 30，实际 %d", got)
	}
	if got := readUserFrozenIntegral(t, w, user.Id); got != 0 {
		t.Errorf("解冻后 frozen_integral 应为 0，实际 %d", got)
	}

	// 解冻超出已冻结被拒。
	if _, err := w.FreezeUserIntegral(user.Id, -10, "超额解冻"); !errors.Is(err, ErrIntegralFreezeExceeded) {
		t.Fatalf("解冻超出已冻结应返回 ErrIntegralFreezeExceeded，实际 %v", err)
	}
	// 冻结超出可用被拒。
	if _, err := w.FreezeUserIntegral(user.Id, 40, "超额冻结"); !errors.Is(err, ErrIntegralFreezeExceeded) {
		t.Fatalf("冻结超出可用应返回 ErrIntegralFreezeExceeded，实际 %v", err)
	}
	// 边界：冻结全部可用 30 成功；再冻结 1 被拒。
	if _, err := w.FreezeUserIntegral(user.Id, 30, "边界冻结"); err != nil {
		t.Fatalf("冻结全部可用 30 应成功：%v", err)
	}
	if _, err := w.FreezeUserIntegral(user.Id, 1, "边界超冻"); !errors.Is(err, ErrIntegralFreezeExceeded) {
		t.Fatalf("可用为 0 时再冻结应返回 ErrIntegralFreezeExceeded，实际 %v", err)
	}
	if got := readUserFrozenIntegral(t, w, user.Id); got != 30 {
		t.Errorf("边界冻结后冻结积分应为 30，实际 %d", got)
	}

	// 校验：amount=0 / 空备注 / 不存在用户。
	if _, err := w.FreezeUserIntegral(user.Id, 0, "零值"); !errors.Is(err, ErrIntegralAmountZero) {
		t.Errorf("amount=0 应返回 ErrIntegralAmountZero，实际 %v", err)
	}
	if _, err := w.FreezeUserIntegral(user.Id, 10, "   \t "); !errors.Is(err, ErrIntegralRemarkRequired) {
		t.Errorf("空白 remark 应返回 ErrIntegralRemarkRequired，实际 %v", err)
	}
	var maxId uint
	if err := w.DB.Model(&model.User{}).Select("COALESCE(MAX(`id`), 0)").Scan(&maxId).Error; err != nil {
		t.Fatalf("查询最大用户 ID 失败：%v", err)
	}
	missingId := maxId + 300000
	if _, err := w.FreezeUserIntegral(missingId, 10, "不存在用户"); !errors.Is(err, ErrIntegralUserNotFound) {
		t.Errorf("不存在用户应返回 ErrIntegralUserNotFound，实际 %v", err)
	}

	// 冻结流水 Integral 列恒为 0：流水求和仍等于用户总积分。
	if got, want := sumIntegralLogs(t, w, user.Id), readUserIntegral(t, w, user.Id); got != want {
		t.Errorf("积分流水 integral 求和应等于用户总积分 %d，实际 %d", want, got)
	}

	// 事务回滚：流水写入失败（remark 超长）时冻结变更必须一并回滚。
	beforeFrozen := readUserFrozenIntegral(t, w, user.Id)
	longRemark := strings.Repeat("a", 251)
	if _, err := w.FreezeUserIntegral(user.Id, -10, longRemark); err == nil {
		t.Fatal("超长 remark 应导致流水插入失败，实际成功")
	}
	if got := readUserFrozenIntegral(t, w, user.Id); got != beforeFrozen {
		t.Errorf("流水插入失败后冻结积分应回滚为 %d，实际 %d", beforeFrozen, got)
	}
}

// TestIntegralRefundableWithFrozenIntegral 覆盖退款预检与退款扣回按可用积分（integral - frozen_integral）判断。
//
// 反向对照：若 checkIntegralRefundable 或退款扣回仍只看 integral，冻结 60 时 50 积分的退款会被误放行。
func TestIntegralRefundableWithFrozenIntegral(t *testing.T) {
	w := newZeroValueTestSite(t)
	preservePluginUserConfig(t, w)
	w.PluginUser.RegisterIntegral = 0
	w.PluginUser.IntegralMax = 0

	user := createIntegralTestUser(t, w)
	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeSystem, "", "种子积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	if _, err := w.FreezeUserIntegral(user.Id, 60, "冻结60"); err != nil {
		t.Fatalf("冻结 60 失败：%v", err)
	}

	order := &model.Order{
		OrderId:        testOrderId("frz"),
		UserId:         user.Id,
		Type:           config.OrderTypeIntegral,
		Amount:         300,
		IntegralAmount: 50,
	}
	// 可用 = 100 - 60 = 40：50 应被拒，40 通过。
	if err := w.checkIntegralRefundable(order); err == nil || err.Error() != w.Tr("IntegralRefundInsufficient") {
		t.Fatalf("可用 40 时退款 50 应返回积分不足，实际 %v", err)
	}
	order.IntegralAmount = 40
	if err := w.checkIntegralRefundable(order); err != nil {
		t.Fatalf("可用 40 时退款 40 应通过，实际 %v", err)
	}
	// 解冻 30 后可用 70：退款 50 通过。
	if _, err := w.FreezeUserIntegral(user.Id, -30, "解冻30"); err != nil {
		t.Fatalf("解冻 30 失败：%v", err)
	}
	order.IntegralAmount = 50
	if err := w.checkIntegralRefundable(order); err != nil {
		t.Fatalf("解冻后可用 70 时退款 50 应通过，实际 %v", err)
	}

	// SuccessRefundOrder：冻结导致可用不足时回滚，不会误扣冻结部分。
	orderId := testOrderId("frzr")
	refundOrder := &model.Order{
		OrderId:        orderId,
		UserId:         user.Id,
		Type:           config.OrderTypeIntegral,
		Amount:         300,
		IntegralAmount: 50,
		Status:         config.OrderStatusCompleted,
		PaidTime:       time.Now().Unix(),
	}
	if err := w.DB.Create(refundOrder).Error; err != nil {
		t.Fatalf("造积分充值订单失败：%v", err)
	}
	refund := &model.OrderRefund{
		OrderId: orderId,
		UserId:  user.Id,
		Amount:  refundOrder.Amount,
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

	// 当前 integral=100 frozen=30（可用 70），再冻结 40 → frozen=70、可用 30 < 50。
	if _, err := w.FreezeUserIntegral(user.Id, 40, "再冻结40"); err != nil {
		t.Fatalf("再冻结 40 失败：%v", err)
	}
	loaded, err := w.GetOrderInfoByOrderId(orderId)
	if err != nil {
		t.Fatalf("读取订单失败：%v", err)
	}
	if err := w.SuccessRefundOrder(refund, loaded); err == nil {
		t.Fatal("可用积分不足（被冻结）时 SuccessRefundOrder 应拒绝退款")
	}
	if got := readUserIntegral(t, w, user.Id); got != 100 {
		t.Errorf("退款被拒后总积分应保持 100，实际 %d", got)
	}
	if got := readUserFrozenIntegral(t, w, user.Id); got != 70 {
		t.Errorf("退款被拒后冻结积分应保持 70，实际 %d", got)
	}
	var after model.Order
	if err := w.DB.Where("`id` = ?", refundOrder.Id).Take(&after).Error; err != nil {
		t.Fatalf("读取回滚后订单失败：%v", err)
	}
	if after.Status != config.OrderStatusCompleted {
		t.Errorf("退款被拒后订单状态应回滚为已完成，实际 %d", after.Status)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeRefund); got != 0 {
		t.Errorf("退款被拒不应写退款流水，实际 %d 条", got)
	}

	// 解冻 70 后可用 100，退款 50 成功。
	if _, err := w.FreezeUserIntegral(user.Id, -70, "解冻70"); err != nil {
		t.Fatalf("解冻 70 失败：%v", err)
	}
	loaded, err = w.GetOrderInfoByOrderId(orderId)
	if err != nil {
		t.Fatalf("重新读取订单失败：%v", err)
	}
	if err := w.SuccessRefundOrder(refund, loaded); err != nil {
		t.Fatalf("解冻后退款应成功：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 50 {
		t.Errorf("退款成功后总积分应为 50，实际 %d", got)
	}
	if got := readUserFrozenIntegral(t, w, user.Id); got != 0 {
		t.Errorf("退款成功后冻结积分应为 0，实际 %d", got)
	}
	var refundLog model.IntegralLog
	if err := w.DB.Where("`user_id` = ? AND `type` = ? AND `order_id` = ?", user.Id, config.IntegralLogTypeRefund, orderId).Take(&refundLog).Error; err != nil {
		t.Fatalf("读取退款流水失败：%v", err)
	}
	if refundLog.Integral != -50 || refundLog.AfterIntegral != 50 || refundLog.AfterFrozenIntegral != 0 {
		t.Errorf("退款流水字段不对：%+v", refundLog)
	}
}

// TestIntegralExpireRules 覆盖积分过期清理：
//   - 最近一次正数流水超过有效期才清零可用积分（冻结部分保留）；
//   - 最近有正数流水、无正数流水（历史迁移积分）、可用为 0 的用户不清零；
//   - lastTime <= cutoff 视为到期，重复执行不重复清零；
//   - IntegralExpireDays=0 或站点/配置为空时不清理。
//
// 反向对照：若过期判断忽略 integral > 0 的正数流水条件，无流水用户会被误清；
// 若清理时按 integral 而非可用积分扣减，冻结用户的冻结部分会被一并清零。
func TestIntegralExpireRules(t *testing.T) {
	w := newZeroValueTestSite(t)
	preservePluginUserConfig(t, w)
	w.PluginUser.RegisterIntegral = 0
	w.PluginUser.IntegralMax = 0
	w.PluginUser.IntegralExpireDays = 30

	now := time.Now().Unix()
	cutoff := now - 30*86400
	oldTS := now - 40*86400
	recentTS := now - 10*86400

	makeUser := func(amount int64, logTime int64) (*model.User, *model.IntegralLog) {
		t.Helper()
		u := createIntegralTestUser(t, w)
		if _, err := w.ChangeUserIntegral(u.Id, amount, config.IntegralLogTypeSystem, "", "种子积分"); err != nil {
			t.Fatalf("准备积分失败：%v", err)
		}
		var logRow model.IntegralLog
		if err := w.DB.Where("`user_id` = ? AND `type` = ?", u.Id, config.IntegralLogTypeSystem).
			Order("`id` desc").Take(&logRow).Error; err != nil {
			t.Fatalf("读取种子流水失败：%v", err)
		}
		if err := w.DB.Model(&model.IntegralLog{}).Where("`id` = ?", logRow.Id).
			UpdateColumn("created_time", logTime).Error; err != nil {
			t.Fatalf("改写流水时间失败：%v", err)
		}
		return u, &logRow
	}

	userA, _ := makeUser(50, oldTS)
	userB, _ := makeUser(20, recentTS)
	userC, _ := makeUser(100, oldTS)
	if _, err := w.FreezeUserIntegral(userC.Id, 40, "冻结40"); err != nil {
		t.Fatalf("用户 C 冻结 40 失败：%v", err)
	}
	userD := createIntegralTestUser(t, w)
	if err := w.DB.Model(&model.User{}).Where("`id` = ?", userD.Id).UpdateColumn("integral", 80).Error; err != nil {
		t.Fatalf("给用户 D 直接写积分失败：%v", err)
	}
	userE, _ := makeUser(30, oldTS)
	if _, err := w.FreezeUserIntegral(userE.Id, 30, "冻结30"); err != nil {
		t.Fatalf("用户 E 冻结 30 失败：%v", err)
	}
	userF, _ := makeUser(30, cutoff)   // 恰好到期
	userG, _ := makeUser(30, cutoff+1) // 未到期

	count, err := w.ExpireUserIntegrals(now)
	if err != nil {
		t.Fatalf("过期清理返回错误：%v", err)
	}
	if count < 3 {
		t.Errorf("应至少清零 A/C/F 共 3 个用户，实际 %d", count)
	}

	// 用户 A：到期清零，写入 type=14 流水。
	if got := readUserIntegral(t, w, userA.Id); got != 0 {
		t.Errorf("用户 A 过期后积分应为 0，实际 %d", got)
	}
	var expireA model.IntegralLog
	if err := w.DB.Where("`user_id` = ? AND `type` = ?", userA.Id, config.IntegralLogTypeExpire).Take(&expireA).Error; err != nil {
		t.Fatalf("用户 A 缺少过期流水：%v", err)
	}
	if expireA.Integral != -50 || expireA.AfterIntegral != 0 ||
		expireA.FrozenIntegral != 0 || expireA.AfterFrozenIntegral != 0 ||
		expireA.OrderId != "" || expireA.Status != config.IntegralLogStatusNormal {
		t.Errorf("用户 A 过期流水字段不对：%+v", expireA)
	}
	if expireA.Remark == "" || expireA.Remark != w.Tr("IntegralExpired") {
		t.Errorf("用户 A 过期流水备注应为 %q，实际 %q", w.Tr("IntegralExpired"), expireA.Remark)
	}

	// 用户 B：最近有正数流水，不清零。
	if got := readUserIntegral(t, w, userB.Id); got != 20 {
		t.Errorf("用户 B 未到期积分应保持 20，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", userB.Id, config.IntegralLogTypeExpire); got != 0 {
		t.Errorf("用户 B 不应有过期流水，实际 %d 条", got)
	}

	// 用户 C：integral=100/frozen=40，到期只扣可用 60 → integral=40/frozen=40。
	if got := readUserIntegral(t, w, userC.Id); got != 40 {
		t.Errorf("用户 C 过期后总积分应保留冻结的 40，实际 %d", got)
	}
	if got := readUserFrozenIntegral(t, w, userC.Id); got != 40 {
		t.Errorf("用户 C 过期后冻结积分应保持 40，实际 %d", got)
	}
	var expireC model.IntegralLog
	if err := w.DB.Where("`user_id` = ? AND `type` = ?", userC.Id, config.IntegralLogTypeExpire).Take(&expireC).Error; err != nil {
		t.Fatalf("用户 C 缺少过期流水：%v", err)
	}
	if expireC.Integral != -60 || expireC.AfterIntegral != 40 || expireC.AfterFrozenIntegral != 40 {
		t.Errorf("用户 C 过期流水应为 -60 / After=40 / AfterFrozen=40，实际 %+v", expireC)
	}

	// 用户 D：无任何正数流水（历史迁移积分），不自动过期。
	if got := readUserIntegral(t, w, userD.Id); got != 80 {
		t.Errorf("用户 D 无正数流水不应过期，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", userD.Id, config.IntegralLogTypeExpire); got != 0 {
		t.Errorf("用户 D 不应有过期流水，实际 %d 条", got)
	}

	// 用户 E：可用积分为 0（全部冻结），不清零。
	if got := readUserIntegral(t, w, userE.Id); got != 30 {
		t.Errorf("用户 E 可用为 0 不应过期，实际 %d", got)
	}
	if got := readUserFrozenIntegral(t, w, userE.Id); got != 30 {
		t.Errorf("用户 E 冻结积分应保持 30，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", userE.Id, config.IntegralLogTypeExpire); got != 0 {
		t.Errorf("用户 E 不应有过期流水，实际 %d 条", got)
	}

	// 用户 F：lastTime == cutoff 视为到期。
	if got := readUserIntegral(t, w, userF.Id); got != 0 {
		t.Errorf("用户 F 恰好到期应清零，实际 %d", got)
	}
	// 用户 G：lastTime == cutoff+1 未到期。
	if got := readUserIntegral(t, w, userG.Id); got != 30 {
		t.Errorf("用户 G 未到期应保持 30，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", userG.Id, config.IntegralLogTypeExpire); got != 0 {
		t.Errorf("用户 G 不应有过期流水，实际 %d 条", got)
	}

	// 再次执行：不重复清零、不新增流水。
	aLogs := countIntegralLogs(t, w, "`user_id` = ?", userA.Id)
	count2, err := w.ExpireUserIntegrals(now)
	if err != nil {
		t.Fatalf("二次过期清理返回错误：%v", err)
	}
	if count2 != 0 {
		t.Errorf("二次清理不应再清零用户，实际 %d", count2)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", userA.Id); got != aLogs {
		t.Errorf("二次清理不应新增流水：原 %d 条，现 %d 条", aLogs, got)
	}

	// IntegralExpireDays=0：永不过期。
	w.PluginUser.IntegralExpireDays = 0
	userH, _ := makeUser(30, oldTS)
	count3, err := w.ExpireUserIntegrals(now)
	if err != nil {
		t.Fatalf("关闭过期配置后清理返回错误：%v", err)
	}
	if count3 != 0 {
		t.Errorf("IntegralExpireDays=0 不应清理用户，实际 %d", count3)
	}
	if got := readUserIntegral(t, w, userH.Id); got != 30 {
		t.Errorf("IntegralExpireDays=0 时用户积分应保持 30，实际 %d", got)
	}

	// 半初始化站点（PluginUser/DB 为 nil）安全返回 0。
	if got, err := (&Website{DB: w.DB}).ExpireUserIntegrals(now); err != nil || got != 0 {
		t.Errorf("PluginUser 为 nil 时应返回 0,nil，实际 %d,%v", got, err)
	}
	if got, err := (&Website{}).ExpireUserIntegrals(now); err != nil || got != 0 {
		t.Errorf("DB 为 nil 时应返回 0,nil，实际 %d,%v", got, err)
	}
}

// TestEnsureIntegralSchemaIdempotent 锁定冻结积分相关列/表的幂等迁移：
// 重复调用 ensureUserFrozenIntegralColumn / ensureIntegralLogTable 无报错，且列齐全。
func TestEnsureIntegralSchemaIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)
	for i := 0; i < 2; i++ {
		if err := w.ensureUserFrozenIntegralColumn(); err != nil {
			t.Fatalf("第 %d 次 ensureUserFrozenIntegralColumn 失败：%v", i+1, err)
		}
		if err := w.ensureIntegralLogTable(); err != nil {
			t.Fatalf("第 %d 次 ensureIntegralLogTable 失败：%v", i+1, err)
		}
	}

	checks := []struct {
		table  string
		column string
	}{
		{"users", "frozen_integral"},
		{"integral_logs", "frozen_integral"},
		{"integral_logs", "after_frozen_integral"},
	}
	for _, c := range checks {
		var count int64
		if err := w.DB.Raw(
			"SELECT COUNT(*) FROM information_schema.COLUMNS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?", c.table, c.column).
			Row().Scan(&count); err != nil {
			t.Fatalf("查询 %s.%s 列失败：%v", c.table, c.column, err)
		}
		if count != 1 {
			t.Errorf("%s.%s 列应存在，实际 count=%d", c.table, c.column, count)
		}
	}
}

// TestIntegralOrderRewardLimitSkipped 覆盖订单完成奖励遇到积分上限：
// 奖励会超上限时跳过发放、不阻断订单完成；上限关闭后奖励正常发放。
func TestIntegralOrderRewardLimitSkipped(t *testing.T) {
	w := notifyTestSite(t)
	preservePluginOrderConfig(t, w)
	preservePluginUserConfig(t, w)
	w.PluginUser.RegisterIntegral = 0
	w.PluginUser.IntegralMax = 10
	w.PluginOrder.FinishIntegral = 9

	user := newQuantityTestBuyer(t, w)
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`user_id` = ?", user.Id).Delete(&model.IntegralLog{}).Error
	})
	if _, err := w.ChangeUserIntegral(user.Id, 10, config.IntegralLogTypeSystem, "", "种子积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}

	orderId := testOrderId("frl")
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
		t.Fatalf("奖励超上限不应阻断订单完成：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 10 {
		t.Errorf("奖励超上限跳过后积分应保持 10，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ? AND `order_id` = ?",
		user.Id, config.IntegralLogTypeOrderReward, orderId); got != 0 {
		t.Errorf("奖励超上限不应写奖励流水，实际 %d 条", got)
	}
	var after model.Order
	if err := w.DB.Where("`id` = ?", order.Id).Take(&after).Error; err != nil {
		t.Fatalf("读取订单失败：%v", err)
	}
	if after.Status != config.OrderStatusCompleted {
		t.Errorf("订单仍应完成，实际状态 %d", after.Status)
	}

	// 关闭上限后，同样奖励可正常发放。
	w.PluginUser.IntegralMax = 0
	orderId2 := testOrderId("frl2")
	order2 := &model.Order{
		OrderId: orderId2,
		UserId:  user.Id,
		Amount:  100,
		Status:  config.OrderStatusPaid,
		Type:    config.OrderTypeGoods,
	}
	if err := w.DB.Create(order2).Error; err != nil {
		t.Fatalf("造订单 2 失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`order_id` = ?", orderId2).Delete(&model.Order{}).Error
	})
	if err := w.SetOrderFinished(order2); err != nil {
		t.Fatalf("关闭上限后订单完成失败：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 19 {
		t.Errorf("关闭上限后奖励应到账（10+9=19），实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ? AND `order_id` = ?",
		user.Id, config.IntegralLogTypeOrderReward, orderId2); got != 1 {
		t.Errorf("关闭上限后应写 1 条奖励流水，实际 %d 条", got)
	}
}
