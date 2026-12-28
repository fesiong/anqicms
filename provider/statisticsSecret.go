package provider

import (
	"crypto/hmac"
	cryptorand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	mathrand "math/rand"
	"strings"
	"sync"
	"time"
)

// 站点级统计密钥与加盐哈希。
//
// 站点设置里保存一个 32 字节随机密钥（hex 64 字符），用于：
//   - ip_hash = HMAC-SHA256(site_secret, ip)：无盐 IPv4 哈希可枚举，必须加盐；
//   - 无 Cookie 访客哈希 = HMAC-SHA256(site_secret, siteId|ip|ua|dayKey)。
//
// 密钥只存站点设置、不写日志、不通过管理端读取接口返回。

// statConfigLocks 以站点 id 为 key，统一保护 Website.PluginStatistics 指针的读-改-写：
// 管理员保存保存配置与采集侧自动生成 site_secret 必须互斥，否则会并发读写同一结构体，
// 并可能让基于旧配置的整包回写覆盖刚保存的管理员改动。
var statConfigLocks sync.Map // map[uint]*sync.RWMutex

func statConfigLockFor(siteId uint) *sync.RWMutex {
	lock, _ := statConfigLocks.LoadOrStore(siteId, &sync.RWMutex{})
	return lock.(*sync.RWMutex)
}

// statRandomHex 生成 n 字节随机数的 hex 字符串（长度为 2n）。
// crypto/rand 不可用时降级到 math/rand（仅用于会话/密钥等随机标识）。
func statRandomHex(n int) string {
	if n <= 0 {
		return ""
	}
	buf := make([]byte, n)
	if _, err := cryptorand.Read(buf); err == nil {
		return hex.EncodeToString(buf)
	}
	const hexChars = "0123456789abcdef"
	out := make([]byte, n*2)
	r := mathrand.New(mathrand.NewSource(time.Now().UnixNano()))
	for i := range out {
		out[i] = hexChars[r.Intn(len(hexChars))]
	}
	return string(out)
}

// statHMAC 返回 HMAC-SHA256(secret, parts...) 的 hex（64 字符）。
// 多段之间以 NUL 分隔；单段时等价于 HMAC-SHA256(secret, part)。
func statHMAC(secret string, parts ...string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	for i, p := range parts {
		if i > 0 {
			mac.Write([]byte{0})
		}
		mac.Write([]byte(p))
	}
	return hex.EncodeToString(mac.Sum(nil))
}

// statVisitorHash 计算无 Cookie 访客哈希：
// HMAC-SHA256(site_secret, siteId|ip|ua|dayKey)。
// 使用完整 IP（掩码前）计算，按天轮换，不跨天识别回访。
func statVisitorHash(secret string, siteId uint, ip, ua string, dayKey uint) string {
	return statHMAC(secret, fmt.Sprintf("%d|%s|%s|%d", siteId, ip, ua, dayKey))
}

// EnsureStatisticSecret 返回站点统计密钥，缺失时生成并持久化。
//
// 与管理员保存配置共用站点级写锁；只在 w.DB != nil 时写库，持久化失败也不 panic，
// 内存中仍返回并使用新密钥（后续保存设置时会一并落库）。
func (w *Website) EnsureStatisticSecret() string {
	if w == nil {
		return ""
	}
	lock := statConfigLockFor(w.Id)
	lock.Lock()
	defer lock.Unlock()

	cfg := w.statSettingSnapshotLocked()
	if cfg == nil {
		cfg = defaultStatisticSettingConfig()
	}
	if secret := strings.TrimSpace(cfg.SiteSecret); secret != "" {
		if cfg.SiteSecret != secret {
			cfg.SiteSecret = secret
			commitStatisticConfigLocked(w, cfg)
		}
		return secret
	}
	cfg.SiteSecret = statRandomHex(32)
	if w.DB != nil {
		// 持久化失败不影响本次内存密钥使用。
		_ = w.SaveSettingValue(StatisticSettingKey, *cfg)
	}
	commitStatisticConfigLocked(w, cfg)
	return cfg.SiteSecret
}
