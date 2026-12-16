package manageController

import (
	"strings"
	"testing"
)

// TestSettingFormsSyncGeneratedRobots 源码级护栏：调整「按类别拦截蜘蛛」等配置后，
// 已保存的自动生成版 robots.txt 必须跟着重写，且旧默认值快照要在改配置之前取，
// 否则比较基准变成新值；两个条件缺一个都会让后台改了开关、robots 内容不变。
func TestSettingFormsSyncGeneratedRobots(t *testing.T) {
	src := loadControllerSources(t)
	for _, tt := range []struct {
		handler  string
		mutation string
	}{
		{"SettingSystemForm", "currentSite.System.SpiderBanKinds = req.SpiderBanKinds"},
		{"PluginSitemapForm", "currentSite.PluginSitemap.Type = req.Type"},
	} {
		body, ok := src[tt.handler]
		if !ok {
			t.Fatalf("%s 不存在", tt.handler)
		}
		snapshot := strings.Index(body, "oldAutoRobots := provider.BuildAutoRobots(currentSite)")
		mutate := strings.Index(body, tt.mutation)
		if snapshot < 0 || mutate < 0 {
			t.Fatalf("%s 缺少旧默认值快照或配置赋值，无法确认同步逻辑", tt.handler)
		}
		if snapshot > mutate {
			t.Errorf("%s 的旧 robots 快照取在配置赋值之后，比较基准已失效", tt.handler)
		}
		if !strings.Contains(body, "if provider.BuildAutoRobots(currentSite) != oldAutoRobots {") {
			t.Errorf("%s 未在配置确实改变默认 robots 时触发同步", tt.handler)
		}
		if !strings.Contains(body, "currentSite.SyncAutoRobots(oldAutoRobots)") {
			t.Errorf("%s 未调用 SyncAutoRobots 同步已保存的 robots 文件", tt.handler)
		}
	}
}

// TestPluginRobotsFormReturnsActualRobots 清空保存后服务端回退到默认生成内容，
// 响应必须回传实际内容，前端才能回填表单而不是继续显示空文本框。
func TestPluginRobotsFormReturnsActualRobots(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PluginRobotsForm"]
	if !ok {
		t.Fatal("PluginRobotsForm 不存在")
	}
	if !strings.Contains(body, `"robots": currentSite.GetRobots()`) {
		t.Errorf("PluginRobotsForm 响应未回传保存后的实际 robots 内容")
	}
}

// checkSettingRobotsPresetGuard 校验预设端点：快照在改动之前取、改完落库、
// 默认 robots 变化才同步已保存文件（手写内容由 SyncAutoRobots 自己保护）。
func checkSettingRobotsPresetGuard(body string) []string {
	var errs []string
	snapshot := strings.Index(body, "oldAutoRobots := provider.BuildAutoRobots(currentSite)")
	apply := strings.Index(body, "provider.ApplyRobotsPreset(currentSite.System, req.Preset)")
	if snapshot < 0 || apply < 0 {
		errs = append(errs, "SettingRobotsPreset 缺少旧默认值快照或 ApplyRobotsPreset 调用")
	} else if snapshot > apply {
		errs = append(errs, "SettingRobotsPreset 的旧 robots 快照取在 ApplyRobotsPreset 之后，比较基准已失效")
	}
	if !strings.Contains(body, "currentSite.SaveSettingValue(provider.SystemSettingKey, currentSite.System)") {
		errs = append(errs, "SettingRobotsPreset 没有把预设改动写回 system 设置")
	}
	if !strings.Contains(body, "if provider.BuildAutoRobots(currentSite) != oldAutoRobots {") {
		errs = append(errs, "SettingRobotsPreset 未在默认 robots 确实变化时触发同步")
	}
	if !strings.Contains(body, "currentSite.SyncAutoRobots(oldAutoRobots)") {
		errs = append(errs, "SettingRobotsPreset 未调用 SyncAutoRobots 同步已保存的 robots 文件")
	}
	return errs
}

// TestSettingRobotsPresetSyncsAndPersists 源码护栏 + 反向对照（R-1001/R-1003）。
func TestSettingRobotsPresetSyncsAndPersists(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["SettingRobotsPreset"]
	if !ok {
		t.Fatal("SettingRobotsPreset 不存在")
	}
	if errs := checkSettingRobotsPresetGuard(body); len(errs) > 0 {
		t.Fatalf("SettingRobotsPreset 接线异常：\n- %s", strings.Join(errs, "\n- "))
	}
	for _, mutation := range []struct {
		name     string
		old, new string
	}{
		{"去掉快照", "oldAutoRobots := provider.BuildAutoRobots(currentSite)", ""},
		{"去掉落库", "currentSite.SaveSettingValue(provider.SystemSettingKey, currentSite.System)", ""},
		{"去掉同步", "currentSite.SyncAutoRobots(oldAutoRobots)", ""},
	} {
		t.Run("反向对照-"+mutation.name, func(t *testing.T) {
			bad := strings.Replace(body, mutation.old, mutation.new, 1)
			if bad == body {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段，请同步更新断言")
			}
			if errs := checkSettingRobotsPresetGuard(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}
