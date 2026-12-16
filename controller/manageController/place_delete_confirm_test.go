package manageController

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"kandaoni.com/anqicms/request"
)

// B16 补全护栏：R-323 冻结分站单条删除必须 confirm=true，未确认时不得删除，
// 响应回显冻结数量，成功响应也回显数量。

func checkPlaceDeleteFrozenConfirm(body string) []string {
	var errs []string
	if !strings.Contains(body, "if place.FrozenAt > 0") {
		errs = append(errs, "未按 FrozenAt>0 判定冻结分站")
	}
	if !strings.Contains(body, "frozenCount = 1") {
		errs = append(errs, "冻结分站数量应按 FrozenAt>0 计数")
	}
	guardAt := strings.Index(body, "frozenCount > 0 && !req.Confirm")
	if guardAt < 0 {
		errs = append(errs, "冻结分站未 confirm 时必须拦下")
	}
	deleteAt := strings.Index(body, "err = currentSite.DeletePlace(place)")
	if deleteAt < 0 {
		errs = append(errs, "缺少 DeletePlace 调用")
	}
	if guardAt >= 0 && deleteAt >= 0 && guardAt > deleteAt {
		errs = append(errs, "冻结确认拦截必须在 DeletePlace 之前")
	}
	if !strings.Contains(body, `"require_confirm": true`) {
		errs = append(errs, "未确认响应缺少 require_confirm=true")
	}
	// 失败响应与成功响应都要带 frozen_count
	if strings.Count(body, `"frozen_count"`) < 2 {
		errs = append(errs, "未确认响应与成功响应都应回显 frozen_count")
	}
	if !strings.Contains(body, `"frozen_count": frozenCount`) {
		errs = append(errs, "成功响应未回显实际冻结数量")
	}
	if !strings.Contains(body, `"code": config.StatusFailed`) {
		errs = append(errs, "未确认时必须以失败状态返回")
	}
	if !strings.Contains(body, `"code": config.StatusOK`) {
		errs = append(errs, "确认后仍应返回成功 code")
	}
	// 未确认分支必须在删除前 return
	rejectAt := strings.Index(body, `"require_confirm": true`)
	if rejectAt >= 0 && deleteAt >= 0 && rejectAt > deleteAt {
		errs = append(errs, "未确认分支必须在 DeletePlace 之前")
	}
	if rejectAt >= 0 && deleteAt > rejectAt && !strings.Contains(body[rejectAt:deleteAt], "return") {
		errs = append(errs, "未确认分支必须提前 return，不能继续删除")
	}
	return errs
}

func TestPlaceDeleteFrozenRequiresConfirm(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PlaceDelete"]
	if !ok {
		t.Fatal("PlaceDelete 不存在")
	}
	if errs := checkPlaceDeleteFrozenConfirm(body); len(errs) > 0 {
		t.Fatalf("PlaceDelete 冻结确认实现异常：\n- %s", strings.Join(errs, "\n- "))
	}

	mutations := []struct {
		name     string
		old, new string
	}{
		{"去掉冻结判定", "if place.FrozenAt > 0", "if false"},
		{"拦截条件失效", "frozenCount > 0 && !req.Confirm", "false"},
		{"冻结数量恒 0", "frozenCount = 1", "frozenCount = 0"},
		{"去掉 require_confirm", `"require_confirm": true`, `"require_confirm": false`},
		{"未确认分支不返回", "\"require_confirm\": true,\n\t\t\t},\n\t\t})\n\t\treturn", "\"require_confirm\": true,\n\t\t\t},\n\t\t})\n\t\t_ = frozenCount"},
		{"成功响应不回显数量", `"frozen_count": frozenCount`, `"frozen_count": 0`},
	}
	for _, m := range mutations {
		t.Run("反向对照-"+m.name, func(t *testing.T) {
			bad := strings.Replace(body, m.old, m.new, 1)
			if bad == body {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段，请同步更新断言")
			}
			if errs := checkPlaceDeleteFrozenConfirm(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}

func TestPlaceDeleteRequestCarriesConfirm(t *testing.T) {
	field, ok := reflect.TypeOf(request.PlaceDeleteRequest{}).FieldByName("Confirm")
	if !ok {
		t.Fatal("PlaceDeleteRequest 缺少 Confirm 字段")
	}
	if field.Tag.Get("json") != "confirm" {
		t.Fatalf("Confirm 的 json tag 应为 confirm，实际 %q", field.Tag.Get("json"))
	}
	var req request.PlaceDeleteRequest
	if err := json.Unmarshal([]byte(`{"id":7,"confirm":true}`), &req); err != nil {
		t.Fatalf("解析请求失败：%v", err)
	}
	if !req.Confirm || req.Id != 7 {
		t.Fatalf("confirm 未正确解析：%+v", req)
	}
	// 反向对照：不带 confirm 时默认 false（不能误删冻结分站）
	var noConfirm request.PlaceDeleteRequest
	if err := json.Unmarshal([]byte(`{"id":7}`), &noConfirm); err != nil {
		t.Fatalf("解析请求失败：%v", err)
	}
	if noConfirm.Confirm {
		t.Fatal("未传 confirm 时必须是 false")
	}
}
