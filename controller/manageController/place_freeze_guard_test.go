package manageController

import (
	"strings"
	"testing"
)

// B15 护栏：PlaceDetailForm 把 R-940 的冻结警告并入 msg（不阻断保存，code 仍为成功）。
// MCP 出口从端点响应的 msg 透传提示，所以警告必须出现在 msg 里而不是只存在 data.warnings。

func checkPlaceDetailFormFreezeWarnings(body string) []string {
	var errs []string
	saveAt := strings.Index(body, "place, err := currentSite.SavePlace(&req)")
	if saveAt < 0 {
		errs = append(errs, "PlaceDetailForm 缺少 SavePlace 调用")
	}
	warnAt := strings.Index(body, "len(place.Warnings) > 0")
	if warnAt < 0 {
		errs = append(errs, "PlaceDetailForm 没有检查 SavePlace 返回的 Warnings")
	} else if saveAt >= 0 && warnAt < saveAt {
		errs = append(errs, "Warnings 检查必须在 SavePlace 调用之后")
	}
	if !strings.Contains(body, `strings.Join(place.Warnings, "；")`) {
		errs = append(errs, "PlaceDetailForm 没有把 Warnings 拼接进 msg")
	}
	if !strings.Contains(body, `"code": config.StatusOK`) {
		errs = append(errs, "有警告时仍应返回成功 code（确认级警告不阻断保存）")
	}
	if !strings.Contains(body, `"msg":  msg`) {
		errs = append(errs, "PlaceDetailForm 的响应没有使用拼接后的 msg")
	}
	if !strings.Contains(body, `"data": place`) {
		errs = append(errs, "PlaceDetailForm 没有回传分站数据")
	}
	return errs
}

func TestPlaceDetailFormMergesFreezeWarnings(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PlaceDetailForm"]
	if !ok {
		t.Fatal("PlaceDetailForm 不存在")
	}
	if errs := checkPlaceDetailFormFreezeWarnings(body); len(errs) > 0 {
		t.Fatalf("PlaceDetailForm 冻结警告返回异常：\n- %s", strings.Join(errs, "\n- "))
	}

	mutations := []struct {
		name     string
		old, new string
	}{
		{"去掉警告检查", "len(place.Warnings) > 0", "false"},
		{"警告不并入 msg", `msg += "；" + strings.Join(place.Warnings, "；")`, ""},
		{"把警告当作失败返回", `"code": config.StatusOK`, `"code": config.StatusFailed`},
		{"响应不使用拼接后的 msg", `"msg":  msg`, `"msg":  "ok"`},
	}
	for _, m := range mutations {
		t.Run("反向对照-"+m.name, func(t *testing.T) {
			bad := strings.Replace(body, m.old, m.new, 1)
			if bad == body {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段，请同步更新断言")
			}
			if errs := checkPlaceDetailFormFreezeWarnings(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}
