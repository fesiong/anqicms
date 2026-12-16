package intent

import (
	"context"
	"fmt"
	"testing"
)

// B16 补全护栏：MCP content_place 单条 delete 必须把 confirm 透传到
// POST /plugin/place/delete（R-323 冻结分站删除确认）。

func TestContentPlaceDeleteForwardsConfirm(t *testing.T) {
	spec := mustSpec(t, "content_place")
	confirmSpec, ok := spec.Params["confirm"]
	if !ok {
		t.Fatal("content_place 缺少 confirm 参数")
	}
	if confirmSpec.Type != "boolean" {
		t.Errorf("confirm 参数类型应为 boolean，实际 %q", confirmSpec.Type)
	}

	cases := []struct {
		name     string
		args     map[string]any
		wantPath string
		wantID   string
		wantConf string
	}{
		{
			name:     "带 confirm=true",
			args:     map[string]any{"action": "delete", "id": 42, "confirm": true},
			wantPath: "/system/api/plugin/place/delete",
			wantID:   "42",
			wantConf: "true",
		},
		{
			name:     "未带 confirm（默认不确认）",
			args:     map[string]any{"action": "delete", "id": 42},
			wantPath: "/system/api/plugin/place/delete",
			wantID:   "42",
			wantConf: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var sentMethod, sentPath string
			var sentParams map[string]any
			inv := func(_ context.Context, _ string, m map[string]any) (string, error) {
				sentMethod = fmt.Sprint(m["method"])
				sentPath = fmt.Sprint(m["path"])
				p, _ := m["params"].(map[string]any)
				if p == nil {
					p = m
				}
				sentParams = p
				return `{"ok":true,"code":0,"msg":"","data":null}`, nil
			}
			if _, err := spec.Compose(context.Background(), tc.args, inv); err != nil {
				t.Fatalf("Compose 不应报错：%v", err)
			}
			if sentMethod != "POST" {
				t.Errorf("方法应为 POST，实际 %q", sentMethod)
			}
			if sentPath != tc.wantPath {
				t.Errorf("路径应为 %s，实际 %q", tc.wantPath, sentPath)
			}
			if fmt.Sprint(sentParams["id"]) != tc.wantID {
				t.Errorf("id 应透传为 %s，实际 %v", tc.wantID, sentParams["id"])
			}
			if tc.wantConf != "" && fmt.Sprint(sentParams["confirm"]) != tc.wantConf {
				t.Errorf("confirm 应透传为 %s，实际 %v", tc.wantConf, sentParams["confirm"])
			}
			if tc.wantConf == "" {
				if v, ok := sentParams["confirm"]; ok && fmt.Sprint(v) == "true" {
					t.Errorf("未传 confirm 时不应变成 true，实际 %v", v)
				}
			}
		})
	}
}
