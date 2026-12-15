package eino

import (
	"context"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// TestGenerateTextOfficialRequiresBoundAccount 验证官方 AI 在没有绑定安企账号
// 或缺少凭证时直接报错，不去构造 client / 发网络请求。
//
// 这是安全护栏：geoAiComplete 的 default 分支不需要站点自配 key，
// 若这里不挡住未绑定账号，就会拿空 token 去撞官方网关。
func TestGenerateTextOfficialRequiresBoundAccount(t *testing.T) {
	old := config.AnqiUser
	t.Cleanup(func() { config.AnqiUser = old })

	config.AnqiUser = config.AnqiUserConfig{AuthId: 0, Token: ""}
	_, err := GenerateTextOfficial(context.Background(), "anqi-flash", "prompt", 100)
	if err == nil || !strings.Contains(err.Error(), "绑定") {
		t.Fatalf("未绑定账号应报绑定提示，实际：%v", err)
	}

	config.AnqiUser = config.AnqiUserConfig{AuthId: 1, Token: ""}
	_, err = GenerateTextOfficial(context.Background(), "anqi-flash", "prompt", 100)
	if err == nil || !strings.Contains(err.Error(), "凭证") {
		t.Fatalf("已绑定但无 token 应报凭证错误，实际：%v", err)
	}
}
