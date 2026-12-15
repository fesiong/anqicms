package provider

import (
	"errors"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// withGeoAiBranchStubs 替换两个引擎调用缝，返回各分支收到的 prompt 记录。
// 只验证「走哪支 + 错误是否透传」，不触碰真实网络或 eino 全局配置。
func withGeoAiBranchStubs(t *testing.T, userReply, officialReply string, userErr, officialErr error) (userCalled, officialCalled *int) {
	t.Helper()
	oldUser, oldOfficial := geoAiUserCompleteFn, geoAiOfficialCompleteFn
	uc, oc := 0, 0
	geoAiUserCompleteFn = func(_ *Website, _ config.AiGenerateConfig, _ string) (string, error) {
		uc++
		return userReply, userErr
	}
	geoAiOfficialCompleteFn = func(_ string) (string, error) {
		oc++
		return officialReply, officialErr
	}
	t.Cleanup(func() {
		geoAiUserCompleteFn = oldUser
		geoAiOfficialCompleteFn = oldOfficial
	})
	return &uc, &oc
}

func TestGeoAiCompleteRoutesDefaultToOfficial(t *testing.T) {
	// AiEngineDefault 即空值：必须走官方分支，不能走用户自配引擎。
	uc, oc := withGeoAiBranchStubs(t, "user-output", "official-output", nil, nil)
	site := &Website{AiGenerateConfig: &config.AiGenerateConfig{AiEngine: config.AiEngineDefault}}

	got, err := site.geoAiComplete("prompt")
	if err != nil {
		t.Fatalf("官方分支不应报错：%v", err)
	}
	if got != "official-output" {
		t.Fatalf("default 引擎应走官方 AI，实际得到 %q", got)
	}
	if *uc != 0 || *oc != 1 {
		t.Fatalf("default 引擎应只调官方分支一次，实际 user=%d official=%d", *uc, *oc)
	}
}

func TestGeoAiCompleteRoutesUserEngineToUserConfig(t *testing.T) {
	uc, oc := withGeoAiBranchStubs(t, "user-output", "official-output", nil, nil)
	for _, engine := range []string{config.AiEngineOpenAI, config.AiEngineDeepSeek, config.AiEngineSpark} {
		site := &Website{AiGenerateConfig: &config.AiGenerateConfig{AiEngine: engine}}
		got, err := site.geoAiComplete("prompt")
		if err != nil {
			t.Fatalf("引擎 %q 不应报错：%v", engine, err)
		}
		if got != "user-output" {
			t.Fatalf("引擎 %q 应走用户配置分支，实际得到 %q", engine, got)
		}
	}
	if *uc != 3 || *oc != 0 {
		t.Fatalf("三种自配引擎应各调用户分支一次、不调官方，实际 user=%d official=%d", *uc, *oc)
	}
}

func TestGeoAiCompleteNilConfigUsesOfficial(t *testing.T) {
	uc, oc := withGeoAiBranchStubs(t, "user-output", "official-output", nil, nil)
	// 空配置 / nil 站点等同于 default：官方 AI 不依赖站点自配 key。
	for _, site := range []*Website{nil, {}} {
		got, err := site.geoAiComplete("prompt")
		if err != nil {
			t.Fatalf("空配置应走官方分支：%v", err)
		}
		if got != "official-output" {
			t.Fatalf("空配置应得到官方输出，实际 %q", got)
		}
	}
	if *uc != 0 || *oc != 2 {
		t.Fatalf("空配置应只调官方分支两次，实际 user=%d official=%d", *uc, *oc)
	}
}

func TestGeoAiCompletePropagatesOfficialError(t *testing.T) {
	want := errors.New("请先绑定安企账号")
	withGeoAiBranchStubs(t, "", "", nil, want)
	site := &Website{AiGenerateConfig: &config.AiGenerateConfig{AiEngine: config.AiEngineDefault}}

	_, err := site.geoAiComplete("prompt")
	if err == nil || !strings.Contains(err.Error(), want.Error()) {
		t.Fatalf("官方分支错误应向上透传，实际：%v", err)
	}
}

func TestGeoAiCompletePropagatesUserError(t *testing.T) {
	want := errors.New("没有可用的 API Key")
	withGeoAiBranchStubs(t, "", "", want, nil)
	site := &Website{AiGenerateConfig: &config.AiGenerateConfig{AiEngine: config.AiEngineOpenAI}}

	_, err := site.geoAiComplete("prompt")
	if err == nil || !strings.Contains(err.Error(), want.Error()) {
		t.Fatalf("用户分支错误应向上透传，实际：%v", err)
	}
}
