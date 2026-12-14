package controller

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
)

const (
	testSearchBotUA = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
	testTrainBotUA  = "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; GPTBot/1.2; +https://openai.com/gptbot"
	// Claude-User 的 UA 里既没有 bot 也没有 spider（见 library 规则表注释）。
	testUserBotUA = "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; Claude-User/1.0; +Claude-User@anthropic.com"
	testHumanUA   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36"
)

// TestSpiderBanKind 覆盖按类别拦截与旧配置兼容。
func TestSpiderBanKind(t *testing.T) {
	for _, tt := range []struct {
		name     string
		system   *config.SystemConfig
		ua       string
		wantKind string
		wantBan  bool
	}{
		{"未初始化站点不 panic", nil, testTrainBotUA, "", false},
		{"空 UA 不拦", &config.SystemConfig{}, "", "", false},
		{"默认配置不拦检索类", &config.SystemConfig{}, testSearchBotUA, "search", false},
		{"默认配置不拦训练类", &config.SystemConfig{}, testTrainBotUA, "train", false},
		{"拦训练类命中", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindTrain}}, testTrainBotUA, "train", true},
		{"拦训练类不误伤检索", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindTrain}}, testSearchBotUA, "search", false},
		{"配置脏值（大小写/空格）仍命中", &config.SystemConfig{SpiderBanKinds: []string{" TRAIN "}}, testTrainBotUA, "train", true},
		{"拦用户触发命中", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindUser}}, testUserBotUA, "user", true},
		{"旧配置 ban_spider=1 拦检索类", &config.SystemConfig{BanSpider: 1}, testSearchBotUA, "", true},
		{"旧配置 ban_spider=1 拦用户触发", &config.SystemConfig{BanSpider: 1}, testUserBotUA, "", true},
		{"真人浏览器永不拦", &config.SystemConfig{BanSpider: 1}, testHumanUA, "", false},
		{"未知机器人归 other", &config.SystemConfig{SpiderBanKinds: []string{library.SpiderKindOther}}, "SomeRandomCrawler/1.0 (spider)", "other", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			kind, banned := spiderBanKind(tt.system, tt.ua)
			if banned != tt.wantBan {
				t.Fatalf("banned = %v, want %v（kind=%q）", banned, tt.wantBan, kind)
			}
			if banned && kind != tt.wantKind {
				t.Fatalf("命中类别 = %q, want %q", kind, tt.wantKind)
			}
		})
	}
}

// TestOldBotSubstringRuleMissesUserFetcher 说明旧实现为什么漏：
// 旧代码直接找 UA 里的 bot/spider 子串，Claude-User 两个词都没有，
// 于是「禁止蜘蛛抓取」开着也照常被抓，后台蜘蛛统计里也看不到它。
func TestOldBotSubstringRuleMissesUserFetcher(t *testing.T) {
	ua := strings.ToLower(testUserBotUA)
	if strings.Contains(ua, "spider") || strings.Contains(ua, "bot") {
		t.Fatalf("该 UA 竟含 bot/spider 子串，本反向对照失效: %q", ua)
	}
	if _, banned := spiderBanKind(&config.SystemConfig{BanSpider: 1}, ua); !banned {
		t.Fatal("ban_spider=1 未拦住用户触发抓取（旧实现的漏点已回归）")
	}
}
