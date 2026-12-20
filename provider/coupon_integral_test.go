package provider

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// createIntegralCouponForTest 直接落一张积分兑换券（type=6），并在测试结束时清理券码与券行。
func createIntegralCouponForTest(t *testing.T, w *Website, mutate func(*model.Coupon)) *model.Coupon {
	t.Helper()
	now := time.Now().Unix()
	coupon := &model.Coupon{
		Title:        fmt.Sprintf("积分兑换券-%d", time.Now().UnixNano()),
		Description:  "积分兑换测试券",
		Money:        1000,
		Status:       1,
		Type:         config.CouponTypeIntegral,
		Expire:       30,
		StartTime:    now - 60,
		EndTime:      now + 3600,
		NeedIntegral: 30,
		MoneyType:    config.CouponMoneyTypeFixed,
	}
	if mutate != nil {
		mutate(coupon)
	}
	if err := w.DB.Create(coupon).Error; err != nil {
		t.Fatalf("创建积分兑换券失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`coupon_id` = ?", coupon.Id).Delete(&model.CouponCode{}).Error
		_ = w.DB.Unscoped().Delete(&model.Coupon{}, coupon.Id).Error
	})
	return coupon
}

func countCouponCodesForTest(t *testing.T, w *Website, couponId int64, userId int64) int64 {
	t.Helper()
	var count int64
	tx := w.DB.Model(&model.CouponCode{}).Where("`coupon_id` = ?", couponId)
	if userId > 0 {
		tx = tx.Where("`user_id` = ?", userId)
	}
	if err := tx.Count(&count).Error; err != nil {
		t.Fatalf("统计券码失败：%v", err)
	}
	return count
}

// TestCouponIntegralExchangeSuccess 覆盖积分兑换券的正常兑换：
// 扣积分、写兑换流水、发券码三者一致。
//
// 反向对照：若兑换不扣积分、流水类型不是兑换、OrderId 没记券 ID，或券码
// 不是绑定到该用户/该券，下面的余额、流水与券码断言会分别变红。
func TestCouponIntegralExchangeSuccess(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	coupon := createIntegralCouponForTest(t, w, nil)
	baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

	code, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
	if err != nil {
		t.Fatalf("积分兑换优惠券失败：%v", err)
	}
	if code == nil {
		t.Fatal("兑换成功但未返回券码")
	}
	if code.Code == "" {
		t.Error("兑换返回的券码为空")
	}
	if code.UserId != int64(user.Id) {
		t.Errorf("券码应绑定用户 %d，实际 %d", user.Id, code.UserId)
	}
	if code.CouponId != coupon.Id {
		t.Errorf("券码应属于券 %d，实际 %d", coupon.Id, code.CouponId)
	}
	if code.Status != config.CouponStatusUnused {
		t.Errorf("新兑换的券码应为未使用（%d），实际 %d", config.CouponStatusUnused, code.Status)
	}
	if code.Money != coupon.GetMoney() {
		t.Errorf("券码面额应为 %d，实际 %d", coupon.GetMoney(), code.Money)
	}
	if code.Type != config.CouponTypeIntegral || code.Coupon == nil || code.Coupon.Id != coupon.Id {
		t.Errorf("返回券码未回填券信息：type=%d coupon=%+v", code.Type, code.Coupon)
	}

	if got := readUserIntegral(t, w, user.Id); got != 70 {
		t.Errorf("兑换后积分应为 70，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs+1 {
		t.Errorf("兑换应新增 1 条流水（基线 %d），实际 %d", baselineLogs, got)
	}
	var logRow model.IntegralLog
	if err := w.DB.Where("`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeExchange).
		Order("`id` desc").Take(&logRow).Error; err != nil {
		t.Fatalf("查询兑换流水失败：%v", err)
	}
	if logRow.Integral != -30 {
		t.Errorf("兑换流水 Integral 应为 -30，实际 %d", logRow.Integral)
	}
	if logRow.AfterIntegral != 70 {
		t.Errorf("兑换流水 AfterIntegral 应为 70，实际 %d", logRow.AfterIntegral)
	}
	if logRow.Type != config.IntegralLogTypeExchange || logRow.OrderId != strconv.FormatInt(coupon.Id, 10) {
		t.Errorf("兑换流水类型/单据号不对：type=%d order_id=%q", logRow.Type, logRow.OrderId)
	}
	if got := countCouponCodesForTest(t, w, coupon.Id, int64(user.Id)); got != 1 {
		t.Errorf("兑换后应存在 1 张券码，实际 %d 张", got)
	}
	var stored model.CouponCode
	if err := w.DB.Where("`coupon_id` = ? AND `user_id` = ?", coupon.Id, user.Id).Take(&stored).Error; err != nil {
		t.Fatalf("查询落库券码失败：%v", err)
	}
	if stored.Code != code.Code {
		t.Errorf("落库券码与返回券码不一致：%q vs %q", stored.Code, code.Code)
	}
}

// TestCouponIntegralExchangeInsufficient 覆盖积分不足时整体拒绝：不扣分、不发券、不写流水。
//
// 反向对照：若积分条件更新缺失或发券与扣分不在同一事务，会出现余额变化、
// 多出流水或留下无扣分的券码，下面的三条断言会变红。
func TestCouponIntegralExchangeInsufficient(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	if _, err := w.ChangeUserIntegral(user.Id, 10, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	coupon := createIntegralCouponForTest(t, w, nil)
	baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

	code, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
	if !errors.Is(err, ErrIntegralInsufficient) {
		t.Fatalf("积分不足应返回 ErrIntegralInsufficient，实际 %v", err)
	}
	if code != nil {
		t.Errorf("积分不足不应返回券码，实际 %+v", code)
	}
	if got := readUserIntegral(t, w, user.Id); got != 10 {
		t.Errorf("积分不足时余额应保持 10，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs {
		t.Errorf("积分不足不应新增流水（基线 %d），实际 %d", baselineLogs, got)
	}
	if got := countCouponCodesForTest(t, w, coupon.Id, 0); got != 0 {
		t.Errorf("积分不足不应发放券码，实际 %d 张", got)
	}
}

// TestCouponIntegralExchangeFree 覆盖 NeedIntegral=0 的免费兑换：
// 券码正常发放，但没有任何积分流水（ChangeUserIntegralTx 不接受 0 变动）。
//
// 反向对照：若免费兑换仍调用 ChangeUserIntegralTx(-0)，会因零值错误整单失败，
// 券码发不出来；若绕过它却写了一条 0 分流水，下面的流水数断言会变红。
func TestCouponIntegralExchangeFree(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	coupon := createIntegralCouponForTest(t, w, func(c *model.Coupon) {
		c.NeedIntegral = 0
	})

	code, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
	if err != nil {
		t.Fatalf("免费兑换应成功，实际 %v", err)
	}
	if code == nil || code.Code == "" {
		t.Fatalf("免费兑换应返回券码，实际 %+v", code)
	}
	if got := readUserIntegral(t, w, user.Id); got != 0 {
		t.Errorf("免费兑换不应改动积分，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != 0 {
		t.Errorf("免费兑换不应写积分流水，实际 %d 条", got)
	}
	if got := countCouponCodesForTest(t, w, coupon.Id, int64(user.Id)); got != 1 {
		t.Errorf("免费兑换应发放 1 张券码，实际 %d 张", got)
	}
}

// TestCouponIntegralBulkForbidden 覆盖批量生成（userId=0）被拒：
// 积分兑换券必须由用户用积分兑换，后台批量发码不扣分也不绑用户。
//
// 反向对照：若积分券判断放在 `userId==0` 批量分支之后，会生成一批免费券码，
// 下面的「0 张券码 + 哨兵错误」断言会变红。
func TestCouponIntegralBulkForbidden(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	coupon := createIntegralCouponForTest(t, w, nil)
	baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

	code, err := w.MakeCouponCode(coupon.Id, 0, 5)
	if !errors.Is(err, ErrCouponIntegralBulkForbidden) {
		t.Fatalf("积分兑换券批量生成应返回 ErrCouponIntegralBulkForbidden，实际 %v", err)
	}
	if code != nil {
		t.Errorf("批量拒绝不应返回券码，实际 %+v", code)
	}
	if got := countCouponCodesForTest(t, w, coupon.Id, 0); got != 0 {
		t.Errorf("批量拒绝不应生成任何券码，实际 %d 张", got)
	}
	if got := readUserIntegral(t, w, user.Id); got != 100 {
		t.Errorf("批量拒绝不应改动积分，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs {
		t.Errorf("批量拒绝不应新增流水（基线 %d），实际 %d", baselineLogs, got)
	}
}

// TestCouponIntegralExchangeValidation 覆盖券状态/时间窗/积分配置的逐项校验。
//
// 反向对照：每项都校验「哨兵错误 + 积分不变 + 无流水 + 无券码」；若某项校验
// 缺失，该子用例的哨兵错误断言会变红（不会被后面的余额断言掩盖）。
func TestCouponIntegralExchangeValidation(t *testing.T) {
	w := newZeroValueTestSite(t)
	now := time.Now().Unix()
	cases := []struct {
		name   string
		mutate func(*model.Coupon)
		want   error
	}{
		{"停用", func(c *model.Coupon) { c.Status = 0 }, ErrCouponDisabled},
		{"未开始", func(c *model.Coupon) { c.StartTime = now + 3600 }, ErrCouponNotStarted},
		{"已过期", func(c *model.Coupon) { c.EndTime = now - 3600 }, ErrCouponExpired},
		{"负积分", func(c *model.Coupon) { c.NeedIntegral = -5 }, ErrCouponIntegralInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			user := createIntegralTestUser(t, w)
			if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
				t.Fatalf("准备积分失败：%v", err)
			}
			coupon := createIntegralCouponForTest(t, w, tc.mutate)
			baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

			code, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
			if !errors.Is(err, tc.want) {
				t.Fatalf("应返回 %v，实际 %v", tc.want, err)
			}
			if code != nil {
				t.Errorf("校验失败不应返回券码，实际 %+v", code)
			}
			if got := readUserIntegral(t, w, user.Id); got != 100 {
				t.Errorf("校验失败积分应保持 100，实际 %d", got)
			}
			if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs {
				t.Errorf("校验失败不应新增流水（基线 %d），实际 %d", baselineLogs, got)
			}
			if got := countCouponCodesForTest(t, w, coupon.Id, 0); got != 0 {
				t.Errorf("校验失败不应生成券码，实际 %d 张", got)
			}
		})
	}
}

// TestCouponIntegralExchangeDoubleRejected 覆盖重复兑换被拒且不二次扣分：
// 已持有未使用的该券时第二次兑换返回 ErrCouponAlreadyOwned。
//
// 反向对照：若去掉「已持有未使用券」检查，第二次会再扣 30 分并多发一张码，
// 下面的余额 70、1 张码、1 条兑换流水断言会变红。
func TestCouponIntegralExchangeDoubleRejected(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	coupon := createIntegralCouponForTest(t, w, nil)
	baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

	first, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
	if err != nil || first == nil {
		t.Fatalf("首次兑换应成功，err=%v code=%+v", err, first)
	}
	if got := readUserIntegral(t, w, user.Id); got != 70 {
		t.Fatalf("首次兑换后积分应为 70，实际 %d", got)
	}

	second, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
	if !errors.Is(err, ErrCouponAlreadyOwned) {
		t.Fatalf("重复兑换应返回 ErrCouponAlreadyOwned，实际 %v", err)
	}
	if second != nil {
		t.Errorf("重复兑换不应返回券码，实际 %+v", second)
	}
	if got := readUserIntegral(t, w, user.Id); got != 70 {
		t.Errorf("重复兑换后积分应保持 70，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeExchange); got != 1 {
		t.Errorf("重复兑换后兑换流水应仍为 1 条，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs+1 {
		t.Errorf("重复兑换不应新增流水（基线 %d），实际 %d", baselineLogs, got)
	}
	if got := countCouponCodesForTest(t, w, coupon.Id, int64(user.Id)); got != 1 {
		t.Errorf("重复兑换后券码应仍为 1 张，实际 %d", got)
	}
}

// TestCouponIntegralExchangeRollback 覆盖事务中发券失败的整单回滚：
// ① 券码超长导致插入失败；② 随机源失败在进事务前中止。
//
// 反向对照：若扣分与发券不在同一事务，①里积分会被扣掉 100→70 且留下流水；
// 若随机源在扣分之后才读取，②里同样会留下扣分痕迹；下面两条断言会变红。
func TestCouponIntegralExchangeRollback(t *testing.T) {
	w := newZeroValueTestSite(t)

	t.Run("发券落库失败回滚", func(t *testing.T) {
		orig := couponCodeRand
		defer func() { couponCodeRand = orig }()
		couponCodeRand = func() (string, error) { return strings.Repeat("a", 300), nil }

		user := createIntegralTestUser(t, w)
		if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
			t.Fatalf("准备积分失败：%v", err)
		}
		coupon := createIntegralCouponForTest(t, w, nil)
		baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

		code, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
		if err == nil {
			t.Fatalf("300 字节券码应超出 varchar(128) 导致落库失败，实际成功（券码=%+v）："+
				"本地库很可能处于非严格模式并静默截断，请检查 sql_mode", code)
		}
		if code != nil {
			t.Errorf("发券失败不应返回券码，实际 %+v", code)
		}
		if got := readUserIntegral(t, w, user.Id); got != 100 {
			t.Errorf("发券失败后积分应回滚为 100，实际 %d", got)
		}
		if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs {
			t.Errorf("发券失败后不应留下流水（基线 %d），实际 %d", baselineLogs, got)
		}
		if got := countCouponCodesForTest(t, w, coupon.Id, 0); got != 0 {
			t.Errorf("发券失败后不应留下券码，实际 %d 张", got)
		}
	})

	t.Run("随机源失败不扣分", func(t *testing.T) {
		orig := couponCodeRand
		defer func() { couponCodeRand = orig }()
		boom := errors.New("熵源不可用")
		couponCodeRand = func() (string, error) { return "", boom }

		user := createIntegralTestUser(t, w)
		if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
			t.Fatalf("准备积分失败：%v", err)
		}
		coupon := createIntegralCouponForTest(t, w, nil)
		baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

		code, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
		if !errors.Is(err, boom) {
			t.Fatalf("随机源失败应能被 errors.Is 溯源，实际 %v", err)
		}
		if code != nil {
			t.Errorf("随机源失败不应返回券码，实际 %+v", code)
		}
		if got := readUserIntegral(t, w, user.Id); got != 100 {
			t.Errorf("随机源失败后积分应保持 100，实际 %d", got)
		}
		if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs {
			t.Errorf("随机源失败后不应新增流水（基线 %d），实际 %d", baselineLogs, got)
		}
		if got := countCouponCodesForTest(t, w, coupon.Id, 0); got != 0 {
			t.Errorf("随机源失败后不应留下券码，实际 %d 张", got)
		}
	})
}

// TestCouponIntegralExchangeConcurrency 覆盖同一用户并发兑换：
// 100 积分并发两笔各需 60，只能成功一笔，不能双扣也不能双发券。
//
// 反向对照：若没有用户行锁 + 事务内未使用券检查，两个请求会都通过检查各扣
// 60（余额变 -20 或第二笔积分不足但两条路径都可能失败），无法稳定得到
// 「恰好 1 成功 1 已拥有、余额 40、1 张码、1 条兑换流水」。
func TestCouponIntegralExchangeConcurrency(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "初始积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	coupon := createIntegralCouponForTest(t, w, func(c *model.Coupon) {
		c.NeedIntegral = 60
	})
	baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
		}(i)
	}
	wg.Wait()

	success, alreadyOwned := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrCouponAlreadyOwned):
			alreadyOwned++
		default:
			t.Errorf("并发兑换出现非预期错误：%v", err)
		}
	}
	if success != 1 || alreadyOwned != 1 {
		t.Errorf("并发兑换应恰好 1 成功 1 已拥有，实际成功 %d、已拥有 %d", success, alreadyOwned)
	}
	if got := readUserIntegral(t, w, user.Id); got != 40 {
		t.Errorf("并发兑换后积分应为 40，实际 %d", got)
	}
	if got := countCouponCodesForTest(t, w, coupon.Id, int64(user.Id)); got != 1 {
		t.Errorf("并发兑换后应只存在 1 张券码，实际 %d 张", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `type` = ?", user.Id, config.IntegralLogTypeExchange); got != 1 {
		t.Errorf("并发兑换后应只有 1 条兑换流水，实际 %d 条", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs+1 {
		t.Errorf("并发兑换后流水总数应为 %d，实际 %d", baselineLogs+1, got)
	}
}

// TestCouponIntegralSourceGuard 用 go/ast 锁住接线：
//  1. MakeCouponCode 必须处理 CouponTypeIntegral（并派发到 exchangeCouponWithIntegral），
//     且除「userId==0 批量生成成功后 data=null」那一处外不得再出现 `return nil, nil`
//     （类型分支落空的假成功根因），函数末尾必须是显式错误返回；
//  2. exchangeCouponWithIntegral 必须调用 ChangeUserIntegralTx 与 tx.Create，
//     并在事务内使用 Begin/Commit/Rollback，且随机券码生成在 Begin 之前。
//
// 反向对照：若把积分分支删掉、把末尾改回 `return nil, nil`、把扣分从兑换函数里
// 拿掉或把随机生成挪到事务之后，对应断言会变红。
// 注意：批量分支（userId==0）成功时没有单张券码可返回，接口约定 data=null，
// 因此该分支内的 `return nil, nil` 是合法成功路径，护栏按位置把它排除在假成功之外。
func TestCouponIntegralSourceGuard(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "coupon.go", nil, 0)
	if err != nil {
		t.Fatalf("解析 coupon.go 失败：%v", err)
	}
	funcs := map[string]*ast.FuncDecl{}
	for _, decl := range parsed.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			funcs[fn.Name.Name] = fn
		}
	}
	makeFn, ok := funcs["MakeCouponCode"]
	if !ok {
		t.Fatal("coupon.go 里找不到 MakeCouponCode，测试前提不成立")
	}
	exchangeFn, ok := funcs["exchangeCouponWithIntegral"]
	if !ok {
		t.Fatal("coupon.go 里找不到 exchangeCouponWithIntegral，测试前提不成立")
	}

	collectIdents := func(fn *ast.FuncDecl) map[string]bool {
		idents := map[string]bool{}
		ast.Inspect(fn, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				idents[id.Name] = true
			}
			return true
		})
		return idents
	}

	makeIdents := collectIdents(makeFn)
	for _, want := range []struct{ name, why string }{
		{"CouponTypeIntegral", "MakeCouponCode 必须识别积分兑换券类型"},
		{"exchangeCouponWithIntegral", "积分兑换券必须走独立的积分兑换流程"},
		{"ErrCouponIntegralBulkForbidden", "积分兑换券必须拒绝后台批量生成"},
	} {
		if !makeIdents[want.name] {
			t.Errorf("MakeCouponCode 里看不到 %s：%s", want.name, want.why)
		}
	}

	// 定位批量生成分支（userId == 0 且函数体调用 createCouponCodes）的函数体范围：
	// 该分支成功后返回 nil, nil 是约定（批量生成多张，接口 data=null）。
	var bulkStart, bulkEnd token.Pos
	ast.Inspect(makeFn, func(n ast.Node) bool {
		ifStmt, ok := n.(*ast.IfStmt)
		if !ok {
			return true
		}
		bin, ok := ifStmt.Cond.(*ast.BinaryExpr)
		if !ok || bin.Op != token.EQL {
			return true
		}
		x, okX := bin.X.(*ast.Ident)
		y, okY := bin.Y.(*ast.BasicLit)
		if !(okX && okY && x.Name == "userId" && y.Kind == token.INT && y.Value == "0") {
			return true
		}
		isBulk := false
		ast.Inspect(ifStmt.Body, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "createCouponCodes" {
				isBulk = true
			}
			return true
		})
		if isBulk {
			bulkStart, bulkEnd = ifStmt.Body.Lbrace, ifStmt.Body.Rbrace
		}
		return true
	})
	if bulkStart == 0 || bulkEnd == 0 {
		t.Fatal("MakeCouponCode 里找不到 userId == 0 的批量分支，测试前提不成立")
	}

	ast.Inspect(makeFn, func(n ast.Node) bool {
		ret, ok := n.(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 2 {
			return true
		}
		a, okA := ret.Results[0].(*ast.Ident)
		b, okB := ret.Results[1].(*ast.Ident)
		if okA && okB && a.Name == "nil" && b.Name == "nil" {
			if ret.Pos() > bulkStart && ret.End() < bulkEnd {
				return true // 批量生成成功、无单张券码可返回（data=null）
			}
			t.Errorf("MakeCouponCode 在批量分支之外仍存在 `return nil, nil` 假成功路径（位置 %v）", fset.Position(ret.Pos()))
		}
		return true
	})
	// 函数末尾必须是显式错误返回，防止未知券类型再次落入静默 nil, nil。
	if len(makeFn.Body.List) == 0 {
		t.Fatal("MakeCouponCode 函数体为空")
	}
	lastStmt, ok := makeFn.Body.List[len(makeFn.Body.List)-1].(*ast.ReturnStmt)
	if !ok || len(lastStmt.Results) != 2 {
		t.Errorf("MakeCouponCode 末尾应为显式错误返回，实际 %T", makeFn.Body.List[len(makeFn.Body.List)-1])
	} else {
		a, okA := lastStmt.Results[0].(*ast.Ident)
		b, okB := lastStmt.Results[1].(*ast.Ident)
		if okA && okB && a.Name == "nil" && b.Name == "nil" {
			t.Errorf("MakeCouponCode 末尾不得为 `return nil, nil`（位置 %v）", fset.Position(lastStmt.Pos()))
		}
		if b, okB := lastStmt.Results[1].(*ast.Ident); okB && b.Name == "nil" {
			t.Errorf("MakeCouponCode 末尾应返回非 nil 错误（位置 %v）", fset.Position(lastStmt.Pos()))
		}
	}

	exchangeIdents := collectIdents(exchangeFn)
	for _, want := range []struct{ name, why string }{
		{"ChangeUserIntegralTx", "积分兑换必须在同一事务内扣积分并写流水"},
		{"Create", "积分兑换必须写入券码"},
		{"Begin", "扣分与发券必须在事务内"},
		{"Commit", "事务提交失败必须上报"},
		{"Rollback", "任一失败路径必须回滚"},
		{"couponCodeRand", "券码必须走统一随机源"},
		{"IntegralLogTypeExchange", "兑换流水类型必须为积分兑换"},
		{"ErrCouponAlreadyOwned", "已持有未使用券必须拒绝重复兑换"},
	} {
		if !exchangeIdents[want.name] {
			t.Errorf("exchangeCouponWithIntegral 里看不到 %s：%s", want.name, want.why)
		}
	}

	// 顺序护栏：随机券码生成必须早于事务开始，扣分必须早于券码落库。
	firstPos := func(name string) token.Pos {
		var pos token.Pos
		ast.Inspect(exchangeFn, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == name && pos == 0 {
				pos = id.Pos()
			}
			return true
		})
		return pos
	}
	posRand := firstPos("couponCodeRand")
	posBegin := firstPos("Begin")
	posChange := firstPos("ChangeUserIntegralTx")
	posCreate := firstPos("Create")
	for _, p := range []struct {
		name string
		pos  token.Pos
	}{
		{"couponCodeRand", posRand},
		{"Begin", posBegin},
		{"ChangeUserIntegralTx", posChange},
		{"Create", posCreate},
	} {
		if p.pos == 0 {
			t.Fatalf("exchangeCouponWithIntegral 找不到标识符 %s", p.name)
		}
	}
	if !(posRand < posBegin) {
		t.Errorf("券码随机生成必须早于事务开始（couponCodeRand=%v, Begin=%v）", posRand, posBegin)
	}
	if !(posBegin < posChange && posChange < posCreate) {
		t.Errorf("兑换顺序应为 Begin → ChangeUserIntegralTx → Create，实际 %v → %v → %v", posBegin, posChange, posCreate)
	}
}

// TestMakeCouponCodeUnsupportedTypeReturnsError 覆盖未知券类型不再假成功：
// 旧实现在所有分支都不命中时 return nil, nil，接口会回成功却拿不到券码。
//
// 反向对照：若恢复 `return nil, nil`，本用例的 err != nil 断言会变红。
func TestMakeCouponCodeUnsupportedTypeReturnsError(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	coupon := createIntegralCouponForTest(t, w, func(c *model.Coupon) {
		c.Type = 99
	})

	code, err := w.MakeCouponCode(coupon.Id, int64(user.Id), 1)
	if err == nil {
		t.Fatalf("未知券类型应返回错误，实际成功且券码=%+v", code)
	}
	if code != nil {
		t.Errorf("未知券类型不应返回券码，实际 %+v", code)
	}
	if !strings.Contains(err.Error(), "unsupported coupon type") {
		t.Errorf("错误信息应说明不支持的券类型，实际 %v", err)
	}
	if got := countCouponCodesForTest(t, w, coupon.Id, 0); got != 0 {
		t.Errorf("未知券类型不应生成券码，实际 %d 张", got)
	}
}
