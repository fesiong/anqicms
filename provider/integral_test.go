package provider

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// createIntegralTestUser 新建一个带唯一用户名的临时用户，并在测试结束时清理其积分流水与用户行。
func createIntegralTestUser(t *testing.T, w *Website) *model.User {
	t.Helper()
	userName := fmt.Sprintf("user_integral_%d", time.Now().UnixNano())
	user, err := w.SaveUserInfo(&request.UserRequest{UserName: userName})
	if err != nil {
		t.Fatalf("新建测试用户失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`user_id` = ?", user.Id).Delete(&model.IntegralLog{}).Error
		_ = w.DB.Unscoped().Delete(&model.User{}, user.Id).Error
	})
	return user
}

func readUserIntegral(t *testing.T, w *Website, userId uint) int64 {
	t.Helper()
	var integral int64
	if err := w.DB.Model(&model.User{}).Where("`id` = ?", userId).Pluck("integral", &integral).Error; err != nil {
		t.Fatalf("读取用户积分失败：%v", err)
	}
	return integral
}

func countIntegralLogs(t *testing.T, w *Website, where string, args ...interface{}) int64 {
	t.Helper()
	var count int64
	tx := w.DB.Model(&model.IntegralLog{})
	if where != "" {
		tx = tx.Where(where, args...)
	}
	if err := tx.Count(&count).Error; err != nil {
		t.Fatalf("统计积分流水失败：%v", err)
	}
	return count
}

// TestIntegralChangeUserIntegral 覆盖正常加分/扣分的余额与流水一致性。
//
// 反向对照：若 AfterIntegral 改用更新前的值 ± amount 推算，或条件更新丢掉了
// 行数校验，下面对 log.AfterIntegral 与 users.integral 的断言会变红。
func TestIntegralChangeUserIntegral(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)

	if got := readUserIntegral(t, w, user.Id); got != 0 {
		t.Fatalf("新用户积分默认应为 0，实际 %d", got)
	}

	logRow, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "  初始发放  ")
	if err != nil {
		t.Fatalf("增加积分失败：%v", err)
	}
	if logRow == nil {
		t.Fatal("增加积分返回的流水为空")
	}
	if logRow.UserId != user.Id || logRow.Integral != 100 || logRow.AfterIntegral != 100 {
		t.Errorf("加分流水字段不对：%+v", logRow)
	}
	if logRow.Type != config.IntegralLogTypeAdminAdjust || logRow.Status != config.IntegralLogStatusNormal {
		t.Errorf("加分流水类型/状态不对：type=%d status=%d", logRow.Type, logRow.Status)
	}
	if logRow.Remark != "初始发放" {
		t.Errorf("remark 应 trim 后入库，实际 %q", logRow.Remark)
	}
	if got := readUserIntegral(t, w, user.Id); got != 100 {
		t.Errorf("加分后用户积分应为 100，实际 %d", got)
	}

	logRow2, err := w.ChangeUserIntegral(user.Id, -30, config.IntegralLogTypeAdminAdjust, "", "扣减30")
	if err != nil {
		t.Fatalf("扣减积分失败：%v", err)
	}
	if logRow2.Integral != -30 || logRow2.AfterIntegral != 70 {
		t.Errorf("扣减流水应为 -30 / 70，实际 %d / %d", logRow2.Integral, logRow2.AfterIntegral)
	}
	if got := readUserIntegral(t, w, user.Id); got != 70 {
		t.Errorf("扣减后用户积分应为 70，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != 2 {
		t.Errorf("应写入 2 条流水，实际 %d", got)
	}
}

// TestIntegralChangeUserIntegralValidation 覆盖 amount=0 与空/空白 remark 的拒绝。
func TestIntegralChangeUserIntegralValidation(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)

	if _, err := w.ChangeUserIntegral(user.Id, 0, config.IntegralLogTypeAdminAdjust, "", "零值"); !errors.Is(err, ErrIntegralAmountZero) {
		t.Errorf("amount=0 应返回 ErrIntegralAmountZero，实际 %v", err)
	}
	if _, err := w.ChangeUserIntegral(user.Id, 50, config.IntegralLogTypeAdminAdjust, "", ""); !errors.Is(err, ErrIntegralRemarkRequired) {
		t.Errorf("空 remark 应返回 ErrIntegralRemarkRequired，实际 %v", err)
	}
	if _, err := w.ChangeUserIntegral(user.Id, 50, config.IntegralLogTypeAdminAdjust, "", "   \t\n "); !errors.Is(err, ErrIntegralRemarkRequired) {
		t.Errorf("纯空白 remark 应返回 ErrIntegralRemarkRequired，实际 %v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 0 {
		t.Errorf("校验失败不应改动积分，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != 0 {
		t.Errorf("校验失败不应写流水，实际 %d 条", got)
	}
}

// TestIntegralChangeUserIntegralInsufficient 覆盖超额扣减被拒且余额、流水均不变。
//
// 反向对照：条件更新若去掉 `integral + ? >= 0`，积分会变成负数且多出一条流水。
func TestIntegralChangeUserIntegralInsufficient(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)

	if _, err := w.ChangeUserIntegral(user.Id, 70, config.IntegralLogTypeSystem, "", "种子积分"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	logRow, err := w.ChangeUserIntegral(user.Id, -1000, config.IntegralLogTypeAdminAdjust, "", "超额扣减")
	if !errors.Is(err, ErrIntegralInsufficient) {
		t.Fatalf("超额扣减应返回 ErrIntegralInsufficient，实际 %v", err)
	}
	if logRow != nil {
		t.Errorf("超额扣减不应返回流水，实际 %+v", logRow)
	}
	if got := readUserIntegral(t, w, user.Id); got != 70 {
		t.Errorf("超额扣减后积分应保持 70，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != 1 {
		t.Errorf("超额扣减不应新增流水（应只有种子 1 条），实际 %d", got)
	}
}

// TestIntegralChangeUserIntegralUserNotFound 覆盖不存在的用户被拒绝且不写流水。
func TestIntegralChangeUserIntegralUserNotFound(t *testing.T) {
	w := newZeroValueTestSite(t)

	var maxId uint
	if err := w.DB.Model(&model.User{}).Select("COALESCE(MAX(`id`), 0)").Scan(&maxId).Error; err != nil {
		t.Fatalf("查询最大用户 ID 失败：%v", err)
	}
	missingId := maxId + 100000
	if _, err := w.ChangeUserIntegral(missingId, 10, config.IntegralLogTypeAdminAdjust, "", "不存在用户"); !errors.Is(err, ErrIntegralUserNotFound) {
		t.Errorf("不存在的用户应返回 ErrIntegralUserNotFound，实际 %v", err)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", missingId); got != 0 {
		t.Errorf("不存在的用户不应有流水，实际 %d 条", got)
	}
}

// TestIntegralChangeUserIntegralTx 覆盖外部事务提交可见、回滚全部撤销，以及流水插入失败整体回滚。
func TestIntegralChangeUserIntegralTx(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)

	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, "", "种子"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

	// ① 外部事务：事务内能看到更新，Rollback 后积分与流水完全恢复。
	tx := w.DB.Begin()
	if tx.Error != nil {
		t.Fatalf("开启外部事务失败：%v", tx.Error)
	}
	logRow, err := w.ChangeUserIntegralTx(tx, user.Id, 25, config.IntegralLogTypeAdminAdjust, "ORD-EXTERNAL", "外部事务")
	if err != nil {
		tx.Rollback()
		t.Fatalf("外部事务内变更积分失败：%v", err)
	}
	if logRow.AfterIntegral != 125 {
		t.Errorf("外部事务内流水 AfterIntegral 应为 125，实际 %d", logRow.AfterIntegral)
	}
	var txIntegral int64
	if err := tx.Model(&model.User{}).Where("`id` = ?", user.Id).Pluck("integral", &txIntegral).Error; err != nil {
		tx.Rollback()
		t.Fatalf("事务内读取积分失败：%v", err)
	}
	if txIntegral != 125 {
		tx.Rollback()
		t.Errorf("事务内应可见积分 125，实际 %d", txIntegral)
	}
	var txLogs int64
	if err := tx.Model(&model.IntegralLog{}).Where("`user_id` = ?", user.Id).Count(&txLogs).Error; err != nil {
		tx.Rollback()
		t.Fatalf("事务内统计流水失败：%v", err)
	}
	if txLogs != baselineLogs+1 {
		tx.Rollback()
		t.Errorf("事务内流水应增加 1 条，实际 %d（基线 %d）", txLogs, baselineLogs)
	}
	if err := tx.Rollback().Error; err != nil {
		t.Fatalf("回滚外部事务失败：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 100 {
		t.Errorf("回滚后积分应恢复为 100，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs {
		t.Errorf("回滚后流水应恢复为 %d 条，实际 %d", baselineLogs, got)
	}

	// ② 流水插入失败（remark 超过 varchar(250) 在严格模式下报 1406）：积分变更必须一并回滚。
	longRemark := strings.Repeat("a", 251)
	if _, err := w.ChangeUserIntegral(user.Id, -10, config.IntegralLogTypeAdminAdjust, "", longRemark); err == nil {
		t.Fatal("超长 remark 应导致流水插入失败，实际成功")
	}
	if got := readUserIntegral(t, w, user.Id); got != 100 {
		t.Errorf("流水插入失败后积分应回滚为 100，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs {
		t.Errorf("流水插入失败后不应新增流水，实际 %d 条（基线 %d）", got, baselineLogs)
	}
}

// TestIntegralChangeUserIntegralConcurrency 覆盖并发扣减防超扣：100 积分并发两笔 -60 只成功一笔。
//
// 反向对照：若不做条件更新而是先读后写，两笔都会成功并把积分扣成负数。
func TestIntegralChangeUserIntegralConcurrency(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)

	if _, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeSystem, "", "种子"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	for i := 0; i < 2; i++ {
		go func(i int) {
			defer wg.Done()
			_, errs[i] = w.ChangeUserIntegral(user.Id, -60, config.IntegralLogTypeAdminAdjust, "", "并发扣减")
		}(i)
	}
	wg.Wait()

	success, insufficient := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrIntegralInsufficient):
			insufficient++
		default:
			t.Errorf("并发扣减出现非预期错误：%v", err)
		}
	}
	if success != 1 || insufficient != 1 {
		t.Errorf("并发扣减应恰好 1 成功 1 积分不足，实际成功 %d、不足 %d", success, insufficient)
	}
	if got := readUserIntegral(t, w, user.Id); got != 40 {
		t.Errorf("并发扣减后积分应为 40，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ? AND `remark` = ?", user.Id, "并发扣减"); got != 1 {
		t.Errorf("并发扣减应只新增 1 条流水，实际 %d", got)
	}
}

// TestIntegralGetIntegralLogs 覆盖 user_id / type / 时间范围筛选、分页、倒序与用户名补齐。
func TestIntegralGetIntegralLogs(t *testing.T) {
	w := newZeroValueTestSite(t)
	userA := createIntegralTestUser(t, w)
	userB := createIntegralTestUser(t, w)

	logB1, err := w.ChangeUserIntegral(userB.Id, 7, config.IntegralLogTypeSystem, "", "B 系统赠送")
	if err != nil {
		t.Fatalf("用户 B 写流水失败：%v", err)
	}
	logA1, err := w.ChangeUserIntegral(userA.Id, 10, config.IntegralLogTypeAdminAdjust, "", "A 后台调整")
	if err != nil {
		t.Fatalf("用户 A 写流水 1 失败：%v", err)
	}
	if _, err := w.ChangeUserIntegral(userA.Id, 5, config.IntegralLogTypeSystem, "", "A 系统赠送"); err != nil {
		t.Fatalf("用户 A 写流水 2 失败：%v", err)
	}
	if _, err := w.ChangeUserIntegral(userA.Id, -3, config.IntegralLogTypeRefund, "", "A 退款扣回"); err != nil {
		t.Fatalf("用户 A 写流水 3 失败：%v", err)
	}

	// 按 user_id 筛选 + 分页（倒序）。
	opsA := func(tx *gorm.DB) *gorm.DB { return tx.Where("`user_id` = ?", userA.Id) }
	page1, total, err := w.GetIntegralLogs(opsA, 1, 2)
	if err != nil {
		t.Fatalf("分页查询积分流水失败：%v", err)
	}
	if total != 3 {
		t.Errorf("userA 流水总数应为 3，实际 %d", total)
	}
	if len(page1) != 2 {
		t.Fatalf("第 1 页应返回 2 条，实际 %d", len(page1))
	}
	if page1[0].Id <= page1[1].Id {
		t.Errorf("流水应按 id 倒序，实际 %d, %d", page1[0].Id, page1[1].Id)
	}
	for _, row := range page1 {
		if row.UserId != userA.Id || row.UserName != userA.UserName {
			t.Errorf("userA 流水用户名应补齐为 %q，实际 %+v", userA.UserName, row)
		}
	}
	page2, total2, err := w.GetIntegralLogs(opsA, 2, 2)
	if err != nil {
		t.Fatalf("第 2 页查询积分流水失败：%v", err)
	}
	if total2 != 3 || len(page2) != 1 {
		t.Errorf("第 2 页应为 total=3 len=1，实际 total=%d len=%d", total2, len(page2))
	}
	if page2[0].Id >= page1[1].Id {
		t.Errorf("第 2 页应接在第 1 页之后：page1 末条 id=%d，page2 首条 id=%d", page1[1].Id, page2[0].Id)
	}
	// 页码与每页条数归一：非法值不得 panic 或放大结果集。
	normalized, normalizedTotal, err := w.GetIntegralLogs(opsA, 0, 1000)
	if err != nil {
		t.Fatalf("非法分页参数查询失败：%v", err)
	}
	if normalizedTotal != 3 || len(normalized) != 3 {
		t.Errorf("分页参数归位后应返回全部 3 条，实际 total=%d len=%d", normalizedTotal, len(normalized))
	}

	// 按 type 筛选：限定在本用例的两个临时用户内，避免 dev 库里其它历史 type=2 流水干扰计数。
	typeLogs, typeTotal, err := w.GetIntegralLogs(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("`type` = ? AND `user_id` IN ?", config.IntegralLogTypeSystem, []uint{userA.Id, userB.Id})
	}, 1, 20)
	if err != nil {
		t.Fatalf("按类型查询积分流水失败：%v", err)
	}
	if typeTotal != 2 || len(typeLogs) != 2 {
		t.Errorf("type=2 应命中 2 条，实际 total=%d len=%d", typeTotal, len(typeLogs))
	}
	names := map[uint]string{}
	for _, row := range typeLogs {
		if row.Type != config.IntegralLogTypeSystem {
			t.Errorf("type 筛选失效：%+v", row)
		}
		names[row.UserId] = row.UserName
	}
	if names[userA.Id] != userA.UserName || names[userB.Id] != userB.UserName {
		t.Errorf("type 筛选结果用户名未补齐：%v", names)
	}

	// 被移入回收站的用户：流水仍保留且能补出用户名（不随软删隐藏，便于对账）。
	recycledAt := time.Now().Unix()
	if err := w.DB.Model(&model.User{}).Where("`id` = ?", userB.Id).
		UpdateColumn("recycled_at", recycledAt).Error; err != nil {
		t.Fatalf("把用户 B 移入回收站失败：%v", err)
	}
	recycledLogs, recycledTotal, err := w.GetIntegralLogs(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("`user_id` = ?", userB.Id)
	}, 1, 20)
	if err != nil {
		t.Fatalf("查询回收站用户流水失败：%v", err)
	}
	if recycledTotal != 1 || len(recycledLogs) != 1 || recycledLogs[0].UserName != userB.UserName {
		t.Errorf("回收站用户的流水应保留并补出用户名 %q，实际 total=%d logs=%+v", userB.UserName, recycledTotal, recycledLogs)
	}
	if err := w.DB.Model(&model.User{}).Where("`id` = ?", userB.Id).
		UpdateColumn("recycled_at", 0).Error; err != nil {
		t.Fatalf("恢复用户 B 回收站状态失败：%v", err)
	}

	// 按时间范围筛选：把一条流水的 created_time 改到 5000 秒前，只有它落在旧时间窗内。
	oldTS := time.Now().Unix() - 5000
	if err := w.DB.Model(&model.IntegralLog{}).Where("`id` = ?", logA1.Id).
		UpdateColumn("created_time", oldTS).Error; err != nil {
		t.Fatalf("改写流水时间失败：%v", err)
	}
	timeLogs, timeTotal, err := w.GetIntegralLogs(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("`user_id` = ? AND `created_time` >= ? AND `created_time` <= ?", userA.Id, oldTS-10, oldTS+10)
	}, 1, 20)
	if err != nil {
		t.Fatalf("按时间范围查询积分流水失败：%v", err)
	}
	if timeTotal != 1 || len(timeLogs) != 1 || timeLogs[0].Id != logA1.Id {
		t.Errorf("时间范围筛选应只命中流水 %d，实际 total=%d len=%d", logA1.Id, timeTotal, len(timeLogs))
	}
	_ = logB1

	// 用户不存在时保留空 UserName（不报错、不 panic）。
	var maxId uint
	if err := w.DB.Model(&model.User{}).Select("COALESCE(MAX(`id`), 0)").Scan(&maxId).Error; err != nil {
		t.Fatalf("查询最大用户 ID 失败：%v", err)
	}
	missingId := maxId + 200000
	missingLog := &model.IntegralLog{
		UserId:        missingId,
		Integral:      1,
		AfterIntegral: 1,
		Type:          config.IntegralLogTypeSystem,
		Remark:        "缺失用户流水",
		Status:        config.IntegralLogStatusNormal,
	}
	if err := w.DB.Create(missingLog).Error; err != nil {
		t.Fatalf("写入缺失用户流水失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`user_id` = ?", missingId).Delete(&model.IntegralLog{}).Error
	})
	missingLogs, missingTotal, err := w.GetIntegralLogs(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("`user_id` = ?", missingId)
	}, 1, 20)
	if err != nil {
		t.Fatalf("查询缺失用户流水失败：%v", err)
	}
	if missingTotal != 1 || len(missingLogs) != 1 {
		t.Errorf("缺失用户流水应命中 1 条，实际 total=%d len=%d", missingTotal, len(missingLogs))
	}
	if missingLogs[0].UserName != "" {
		t.Errorf("用户不存在时 UserName 应保持空串，实际 %q", missingLogs[0].UserName)
	}
}

// TestIntegralUserInfoWriteProtection 覆盖 P0-6：通过用户详情保存接口携带 integral 不得改动积分。
//
// 反向对照：若 SaveUserInfo / UpdateUserInfo 把 req.Integral 写入 user（或去掉 Omit("integral")
// 后整行保存旧对象），下面 55 的断言会变红。
func TestIntegralUserInfoWriteProtection(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)

	if _, err := w.ChangeUserIntegral(user.Id, 55, config.IntegralLogTypeSystem, "", "保护测试种子"); err != nil {
		t.Fatalf("准备积分失败：%v", err)
	}
	baselineLogs := countIntegralLogs(t, w, "`user_id` = ?", user.Id)

	// SaveUserInfo（PATCH 与 UpdateAll 两种语义）都不得写积分。
	saved, err := w.SaveUserInfo(&request.UserRequest{
		Id:       user.Id,
		RealName: library.Ptr("保护测试-1"),
		Integral: library.Ptr(int64(999)),
	})
	if err != nil {
		t.Fatalf("PATCH 保存用户失败：%v", err)
	}
	if saved.Integral != 55 {
		t.Errorf("SaveUserInfo 返回的 integral 不应被请求体改写，实际 %d", saved.Integral)
	}
	if got := readUserIntegral(t, w, user.Id); got != 55 {
		t.Errorf("PATCH 保存带 integral=999 后积分应保持 55，实际 %d", got)
	}

	if _, err := w.SaveUserInfo(&request.UserRequest{
		Id:        user.Id,
		RealName:  library.Ptr("保护测试-2"),
		Integral:  library.Ptr(int64(999)),
		UpdateAll: true,
	}); err != nil {
		t.Fatalf("全量保存用户失败：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 55 {
		t.Errorf("UpdateAll 保存带 integral=999 后积分应保持 55，实际 %d", got)
	}

	if err := w.UpdateUserInfo(user.Id, &request.UserRequest{
		RealName: library.Ptr("保护测试-3"),
		Integral: library.Ptr(int64(888)),
	}); err != nil {
		t.Fatalf("UpdateUserInfo 失败：%v", err)
	}
	if got := readUserIntegral(t, w, user.Id); got != 55 {
		t.Errorf("UpdateUserInfo 带 integral=888 后积分应保持 55，实际 %d", got)
	}
	if got := countIntegralLogs(t, w, "`user_id` = ?", user.Id); got != baselineLogs {
		t.Errorf("用户资料保存不应产生积分流水，实际 %d 条（基线 %d）", got, baselineLogs)
	}
}

// TestIntegralSchemaEnsureIdempotent 锁定 P0-1/P0-2 的幂等迁移：重复执行补列/补表/补索引无报错且索引齐全。
func TestIntegralSchemaEnsureIdempotent(t *testing.T) {
	w := newZeroValueTestSite(t)

	for i := 0; i < 2; i++ {
		if err := w.ensureUserIntegralColumn(); err != nil {
			t.Fatalf("第 %d 次 ensureUserIntegralColumn 失败：%v", i+1, err)
		}
		if err := w.ensureIntegralLogTable(); err != nil {
			t.Fatalf("第 %d 次 ensureIntegralLogTable 失败：%v", i+1, err)
		}
	}

	var colCount int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'users' AND COLUMN_NAME = 'integral'").
		Row().Scan(&colCount); err != nil {
		t.Fatalf("查询 users.integral 列失败：%v", err)
	}
	if colCount != 1 {
		t.Fatalf("users.integral 列应存在，实际 count=%d", colCount)
	}

	for _, idxName := range []string{
		"idx_integral_logs_user_id_id",
		"idx_created_time",
		"idx_updated_time",
		"idx_integral_logs_user_id",
		"idx_integral_logs_order_id",
	} {
		var idxCount int64
		if err := w.DB.Raw(
			"SELECT COUNT(*) FROM information_schema.STATISTICS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'integral_logs' AND INDEX_NAME = ?", idxName).
			Row().Scan(&idxCount); err != nil {
			t.Fatalf("查询索引 %s 失败：%v", idxName, err)
		}
		if idxCount == 0 {
			t.Errorf("integral_logs 缺少索引 %s", idxName)
		}
	}

	var compositeCols int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.STATISTICS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'integral_logs' " +
			"AND INDEX_NAME = 'idx_integral_logs_user_id_id' " +
			"AND ((SEQ_IN_INDEX = 1 AND COLUMN_NAME = 'user_id') OR (SEQ_IN_INDEX = 2 AND COLUMN_NAME = 'id'))").
		Row().Scan(&compositeCols); err != nil {
		t.Fatalf("查询复合索引列失败：%v", err)
	}
	if compositeCols != 2 {
		t.Errorf("idx_integral_logs_user_id_id 应为 (user_id, id) 复合索引，实际匹配 %d 列", compositeCols)
	}
}
