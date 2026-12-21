package provider

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// clearIntegralLogsForUser 清空指定用户的积分流水，避免站点注册赠送等配置干扰导出断言。
func clearIntegralLogsForUser(t *testing.T, w *Website, userId uint) {
	t.Helper()
	if err := w.DB.Unscoped().Where("`user_id` = ?", userId).Delete(&model.IntegralLog{}).Error; err != nil {
		t.Fatalf("清理测试用户积分流水失败：%v", err)
	}
}

// TestExportIntegralLogsFiltersAndOrder 覆盖导出筛选（user_id/type/order_id/时间闭区间）、
// id 升序、用户名补齐与回退、积分原值（不 /100）以及无匹配返回空内容。
func TestExportIntegralLogsFiltersAndOrder(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	clearIntegralLogsForUser(t, w, user.Id)

	orderA := testOrderId("exA")
	orderB := testOrderId("exB")
	log1, err := w.ChangeUserIntegral(user.Id, 100, config.IntegralLogTypeAdminAdjust, orderA, "第一笔")
	if err != nil {
		t.Fatalf("写入流水 1 失败：%v", err)
	}
	log2, err := w.ChangeUserIntegral(user.Id, 50, config.IntegralLogTypeSystem, orderB, "第二笔")
	if err != nil {
		t.Fatalf("写入流水 2 失败：%v", err)
	}
	log3, err := w.ChangeUserIntegral(user.Id, -30, config.IntegralLogTypeRefund, orderA, "第三笔")
	if err != nil {
		t.Fatalf("写入流水 3 失败：%v", err)
	}

	t1 := int64(1700000000)
	t2 := int64(1700000100)
	t3 := int64(1700000200)
	for id, ts := range map[uint]int64{log1.Id: t1, log2.Id: t2, log3.Id: t3} {
		if err := w.DB.Model(&model.IntegralLog{}).
			Where("`id` = ?", id).
			UpdateColumn("created_time", ts).Error; err != nil {
			t.Fatalf("调整流水时间失败：%v", err)
		}
	}

	// 全量按 user_id 导出：按 id 升序、字段原值、用户名补齐。
	header, content := w.ExportIntegralLogs(&request.IntegralLogExportRequest{UserId: user.Id})
	expectedHeader := []string{
		w.Tr("Time"),
		w.Tr("IntegralLogUserId"),
		w.Tr("UserName"),
		w.Tr("IntegralLogIntegral"),
		w.Tr("IntegralLogAfterIntegral"),
		w.Tr("IntegralLogType"),
		w.Tr("OrderId"),
		w.Tr("IntegralLogRemark"),
	}
	if len(header) != len(expectedHeader) {
		t.Fatalf("表头列数应为 %d，实际 %d", len(expectedHeader), len(header))
	}
	for i := range expectedHeader {
		if header[i] != expectedHeader[i] {
			t.Errorf("表头第 %d 列应为 %q，实际 %q", i, expectedHeader[i], header[i])
		}
	}
	if len(content) != 3 {
		t.Fatalf("应导出 3 条流水，实际 %d", len(content))
	}
	wantTimes := []string{
		time.Unix(t1, 0).Format("2006-01-02 15:04:05"),
		time.Unix(t2, 0).Format("2006-01-02 15:04:05"),
		time.Unix(t3, 0).Format("2006-01-02 15:04:05"),
	}
	wantIntegral := []int64{100, 50, -30}
	wantAfter := []int64{100, 150, 120}
	wantTypes := []string{
		w.Tr("IntegralLogTypeAdminAdjust"),
		w.Tr("IntegralLogTypeSystem"),
		w.Tr("IntegralLogTypeRefund"),
	}
	wantOrders := []string{orderA, orderB, orderA}
	wantRemarks := []string{"第一笔", "第二笔", "第三笔"}
	for i, row := range content {
		if len(row) != 8 {
			t.Fatalf("第 %d 行列数应为 8，实际 %d", i, len(row))
		}
		if row[0] != wantTimes[i] {
			t.Errorf("第 %d 行时间应为 %q，实际 %v", i, wantTimes[i], row[0])
		}
		if got, ok := row[1].(uint); !ok || got != user.Id {
			t.Errorf("第 %d 行用户ID应为 %d，实际 %v", i, user.Id, row[1])
		}
		if row[2] != user.UserName {
			t.Errorf("第 %d 行用户名应为 %q，实际 %v", i, user.UserName, row[2])
		}
		if got, ok := row[3].(int64); !ok || got != wantIntegral[i] {
			t.Errorf("第 %d 行变动积分应为 %d（原值不 /100），实际 %v", i, wantIntegral[i], row[3])
		}
		if got, ok := row[4].(int64); !ok || got != wantAfter[i] {
			t.Errorf("第 %d 行变动后积分应为 %d，实际 %v", i, wantAfter[i], row[4])
		}
		if row[5] != wantTypes[i] {
			t.Errorf("第 %d 行类型应为 %q，实际 %v", i, wantTypes[i], row[5])
		}
		if row[6] != wantOrders[i] {
			t.Errorf("第 %d 行订单号应为 %q，实际 %v", i, wantOrders[i], row[6])
		}
		if row[7] != wantRemarks[i] {
			t.Errorf("第 %d 行备注应为 %q，实际 %v", i, wantRemarks[i], row[7])
		}
	}

	// 按 type 过滤。
	_, content = w.ExportIntegralLogs(&request.IntegralLogExportRequest{
		UserId: user.Id,
		Type:   config.IntegralLogTypeRefund,
	})
	if len(content) != 1 || content[0][3] != int64(-30) {
		t.Errorf("按 type 过滤应只导出退款流水，实际 %+v", content)
	}

	// 按 order_id 精确过滤。
	_, content = w.ExportIntegralLogs(&request.IntegralLogExportRequest{
		UserId:  user.Id,
		OrderId: orderA,
	})
	if len(content) != 2 {
		t.Fatalf("按 order_id 过滤应导出 2 条，实际 %d", len(content))
	}
	if content[0][6] != orderA || content[1][6] != orderA {
		t.Errorf("按 order_id 过滤结果订单号不匹配：%+v", content)
	}

	// 时间闭区间：StartTime/EndTime 均包含边界。
	_, content = w.ExportIntegralLogs(&request.IntegralLogExportRequest{
		UserId:    user.Id,
		StartTime: t2,
		EndTime:   t2,
	})
	if len(content) != 1 || content[0][0] != wantTimes[1] {
		t.Errorf("时间闭区间应只命中边界 t2 的流水，实际 %+v", content)
	}
	_, content = w.ExportIntegralLogs(&request.IntegralLogExportRequest{
		UserId:    user.Id,
		StartTime: t2,
		EndTime:   t3,
	})
	if len(content) != 2 {
		t.Errorf("StartTime=t2, EndTime=t3 应命中 2 条，实际 %d", len(content))
	}

	// 无匹配：content 为空切片（非 nil 亦可序列化为 []）。
	_, content = w.ExportIntegralLogs(&request.IntegralLogExportRequest{
		OrderId: fmt.Sprintf("no-such-order-%d", time.Now().UnixNano()),
	})
	if len(content) != 0 {
		t.Errorf("无匹配时 content 应为空，实际 %d 条", len(content))
	}

	// 用户不存在时用户名回退为用户 ID 文本。
	orphanOrder := testOrderId("exOrphan")
	orphanUserId := uint(987654321)
	orphan := &model.IntegralLog{
		UserId:        orphanUserId,
		Integral:      7,
		AfterIntegral: 7,
		OrderId:       orphanOrder,
		Type:          config.IntegralLogTypeSystem,
		Remark:        "孤儿流水",
		Status:        config.IntegralLogStatusNormal,
	}
	if err := w.DB.Create(orphan).Error; err != nil {
		t.Fatalf("写入孤儿流水失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", orphan.Id).Delete(&model.IntegralLog{}).Error
	})
	_, content = w.ExportIntegralLogs(&request.IntegralLogExportRequest{OrderId: orphanOrder})
	if len(content) != 1 {
		t.Fatalf("孤儿流水应导出 1 条，实际 %d", len(content))
	}
	if content[0][2] != strconv.FormatUint(uint64(orphanUserId), 10) {
		t.Errorf("用户不存在时用户名应回退为用户ID文本，实际 %v", content[0][2])
	}
}

// TestExportIntegralLogsLimitAndBatch 覆盖导出上限截断与多批游标读取。
func TestExportIntegralLogsLimitAndBatch(t *testing.T) {
	w := newZeroValueTestSite(t)
	user := createIntegralTestUser(t, w)
	clearIntegralLogsForUser(t, w, user.Id)

	for i := 0; i < 5; i++ {
		if _, err := w.ChangeUserIntegral(user.Id, int64(i+1), config.IntegralLogTypeSystem, "", fmt.Sprintf("批量-%d", i)); err != nil {
			t.Fatalf("写入批量流水 %d 失败：%v", i, err)
		}
	}

	origMax := integralLogExportMaxRows
	origBatch := integralLogExportBatchSize
	t.Cleanup(func() {
		integralLogExportMaxRows = origMax
		integralLogExportBatchSize = origBatch
	})

	// 小上限截断：只导出前 3 条，且按 id 升序。
	integralLogExportMaxRows = 3
	integralLogExportBatchSize = 2
	_, content := w.ExportIntegralLogs(&request.IntegralLogExportRequest{UserId: user.Id})
	if len(content) != 3 {
		t.Fatalf("上限为 3 时应只导出 3 条，实际 %d", len(content))
	}
	for i := 1; i < len(content); i++ {
		prev, _ := content[i-1][3].(int64)
		curr, _ := content[i][3].(int64)
		if prev >= curr {
			t.Errorf("导出结果应按 id 升序（积分递增），实际第 %d 条 %d 不小于第 %d 条 %d", i-1, prev, i, curr)
		}
	}

	// 放宽上限并保持小批次：游标分多批读取后仍应完整导出全部 5 条且顺序稳定。
	integralLogExportMaxRows = 100
	_, content = w.ExportIntegralLogs(&request.IntegralLogExportRequest{UserId: user.Id})
	if len(content) != 5 {
		t.Fatalf("放宽上限后应导出全部 5 条，实际 %d", len(content))
	}
	for i, row := range content {
		if got, ok := row[3].(int64); !ok || got != int64(i+1) {
			t.Errorf("第 %d 条变动积分应为 %d，实际 %v", i, i+1, row[3])
		}
	}
}
