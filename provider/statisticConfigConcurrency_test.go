package provider

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"kandaoni.com/anqicms/config"
)

func newStatisticSettingDriver() (*reviewSQLDriver, func() (int, string)) {
	var mu sync.Mutex
	writes := 0
	lastValue := ""
	d := &reviewSQLDriver{}
	d.onExec = func(query string, args []driver.NamedValue) (driver.Result, error) {
		if strings.Contains(query, "`settings`") {
			mu.Lock()
			writes++
			if len(args) > 0 {
				if s, ok := args[0].Value.(string); ok {
					lastValue = s
				}
			}
			mu.Unlock()
			return driver.RowsAffected(1), nil
		}
		return nil, fmt.Errorf("unexpected exec: %s", query)
	}
	snapshot := func() (int, string) {
		mu.Lock()
		defer mu.Unlock()
		return writes, lastValue
	}
	return d, snapshot
}

func newStatisticSettingSite(t *testing.T, d *reviewSQLDriver, secret string) *Website {
	t.Helper()
	return &Website{
		Id: 7101,
		DB: newReviewSQLDB(t, d),
		PluginStatistics: &config.PluginStatisticConfig{
			Open: false, IpMode: config.StatisticIpModeMask, RetentionDays: 90,
			BotFilter: true, ConsentBannerTitle: "old", SiteSecret: secret,
		},
	}
}

// TestStatisticConfigConcurrentSaveAndSecret 锁住「管理员保存配置与采集侧
// EnsureStatisticSecret 并发」时的两条不变式（配合 -race 运行）：
//   - 不产生共享结构体数据竞争；
//   - 读-改-写在站点级锁内完成，管理员改动不会被旧配置回写覆盖，密钥保持稳定。
//
// 反向对照：旧实现无站点级锁且先替换指针再生成密钥，-race 会报数据竞争。
func TestStatisticConfigConcurrentSaveAndSecret(t *testing.T) {
	d, _ := newStatisticSettingDriver()
	w := newStatisticSettingSite(t, d, "")

	const rounds = 12
	updateErrs := make(chan error, rounds)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			_, err := UpdateStatisticSetting(w, func(cfg *config.PluginStatisticConfig) error {
				cfg.Open = true
				cfg.ConsentBannerTitle = fmt.Sprintf("admin-%d", i)
				cfg.LinkerDomains = []string{"shop.example.com"}
				return nil
			})
			updateErrs <- err
		}
	}()
	go func() {
		defer wg.Done()
		// 缺密钥时并发生成：最终必须稳定为同一个密钥。
		for i := 0; i < rounds; i++ {
			w.EnsureStatisticSecret()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < rounds; i++ {
			snap := w.GetStatisticSetting()
			if len(snap.LinkerDomains) > 0 {
				// 读副本不得影响站内配置。
				snap.LinkerDomains[0] = "mutated.invalid"
			}
		}
	}()
	wg.Wait()
	close(updateErrs)
	for err := range updateErrs {
		if err != nil {
			t.Fatalf("并发的 UpdateStatisticSetting 失败：%v", err)
		}
	}

	secret := w.EnsureStatisticSecret()
	if len(secret) != 64 {
		t.Fatalf("site_secret 应为 hex 64 字符，实得 %d", len(secret))
	}
	if got := w.EnsureStatisticSecret(); got != secret {
		t.Fatalf("密钥应保持稳定：%q vs %q", got, secret)
	}

	// 并发阶段结束后再落一次已知配置：管理员改动必须完整保留。
	final, err := UpdateStatisticSetting(w, func(cfg *config.PluginStatisticConfig) error {
		cfg.Open = true
		cfg.ConsentBannerTitle = "final-admin"
		cfg.LinkerDomains = []string{"shop.example.com", "cdn.example.com"}
		return nil
	})
	if err != nil {
		t.Fatalf("最终保存失败：%v", err)
	}
	if final.SiteSecret != secret {
		t.Fatalf("保存后密钥被改写：%q vs %q", final.SiteSecret, secret)
	}
	if final.ConsentBannerTitle != "final-admin" || len(final.LinkerDomains) != 2 {
		t.Fatalf("管理员改动未保留：%+v", final)
	}
	stored := w.GetStatisticSetting()
	if stored.ConsentBannerTitle != "final-admin" || !stored.Open {
		t.Fatalf("站点内存配置未同步管理员改动：%+v", stored)
	}
	if len(stored.LinkerDomains) != 2 || stored.LinkerDomains[0] != "shop.example.com" {
		t.Fatalf("LinkerDomains 未正确落内存或受读副本污染：%+v", stored.LinkerDomains)
	}
}

// TestStatisticSettingSaveWritesOnce 锁住持久化次数：
//   - 单次 Update 只写库一次（含缺密钥时在同一临界区生成并落库；
//   - 缺失密钥时 EnsureStatisticSecret 只写一次，后续调用不重复写库。
func TestStatisticSettingSaveWritesOnce(t *testing.T) {
	t.Run("Update 单次写库", func(t *testing.T) {
		d, snapshot := newStatisticSettingDriver()
		w := newStatisticSettingSite(t, d, statTestSecret)
		saved, err := UpdateStatisticSetting(w, func(cfg *config.PluginStatisticConfig) error {
			cfg.Open = true
			cfg.ConsentBannerTitle = "new"
			return nil
		})
		if err != nil {
			t.Fatalf("保存失败：%v", err)
		}
		writes, last := snapshot()
		if writes != 1 {
			t.Fatalf("settings 写库次数 = %d, want 1", writes)
		}
		if saved.ConsentBannerTitle != "new" {
			t.Fatalf("返回值未包含改动：%+v", saved)
		}
		var parsed map[string]interface{}
		if err := json.Unmarshal([]byte(last), &parsed); err != nil {
			t.Fatalf("写入值不是合法 JSON：%v", err)
		}
		if got, _ := parsed["consent_banner_title"].(string); got != "new" {
			t.Fatalf("落库值未包含改动：%q", got)
		}
	})

	t.Run("缺少密钥的 Update 只写库一次并生成密钥", func(t *testing.T) {
		d, snapshot := newStatisticSettingDriver()
		w := newStatisticSettingSite(t, d, "")
		saved, err := UpdateStatisticSetting(w, func(cfg *config.PluginStatisticConfig) error {
			cfg.Open = true
			return nil
		})
		if err != nil {
			t.Fatalf("保存失败：%v", err)
		}
		writes, last := snapshot()
		if writes != 1 {
			t.Fatalf("settings 写库次数 = %d, want 1（密钥应随同一次保存落库）", writes)
		}
		if len(saved.SiteSecret) != 64 {
			t.Fatalf("保存后应生成 64 位 hex 密钥，实得 %q", saved.SiteSecret)
		}
		var parsed map[string]interface{}
		if err := json.Unmarshal([]byte(last), &parsed); err != nil {
			t.Fatalf("写入值不是合法 JSON：%v", err)
		}
		if got, _ := parsed["site_secret"].(string); got != saved.SiteSecret {
			t.Fatalf("落库 site_secret 与返回值不一致：%q vs %q", got, saved.SiteSecret)
		}
	})

	t.Run("EnsureStatisticSecret 缺少密钥时只写一次", func(t *testing.T) {
		d, snapshot := newStatisticSettingDriver()
		w := newStatisticSettingSite(t, d, "")
		first := w.EnsureStatisticSecret()
		if len(first) != 64 {
			t.Fatalf("应生成 64 位 hex 密钥，实得 %q", first)
		}
		if writes, _ := snapshot(); writes != 1 {
			t.Fatalf("首次 EnsureStatisticSecret 写库次数 = %d, want 1", writes)
		}
		if second := w.EnsureStatisticSecret(); second != first {
			t.Fatalf("二次调用应返回同一密钥：%q vs %q", first, second)
		}
		if writes, _ := snapshot(); writes != 1 {
			t.Fatalf("已有密钥时不应再写库，写库次数 = %d", writes)
		}
	})
}
