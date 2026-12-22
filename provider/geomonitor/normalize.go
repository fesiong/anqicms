package geomonitor

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// NormalizeQuestion 规范化问题文本：trim、连续空白（含全角空格）折叠为单个 ASCII 空格、
// ASCII 字母转小写；保留中文与标点。规范化结果仅用于计算 question_hash，不改写落库原文。
func NormalizeQuestion(text string) string {
	var b strings.Builder
	prevSpace := true
	started := false
	for _, r := range text {
		if isWhitespaceRune(r) {
			if !prevSpace && started {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		started = true
		prevSpace = false
		b.WriteRune(unicode.ToLower(r))
	}
	out := strings.TrimRight(b.String(), " ")
	return out
}

func isWhitespaceRune(r rune) bool {
	return unicode.IsSpace(r) || r == '　'
}

// QuestionHash 对 NormalizeQuestion(text) 的结果计算 SHA-256 小写十六进制。
func QuestionHash(text string) string {
	sum := sha256.Sum256([]byte(NormalizeQuestion(text)))
	return hex.EncodeToString(sum[:])
}

// NormalizeCitationHost 归一化引用 host：trim、小写、去末尾 '.'、去掉恰好一个开头的 "www."。
func NormalizeCitationHost(host string) string {
	host = strings.TrimSpace(host)
	host = strings.ToLower(host)
	host = strings.TrimRight(host, ".")
	if strings.HasPrefix(host, "www.") {
		host = strings.TrimPrefix(host, "www.")
	}
	return host
}

// NormalizeHost 接受裸 host 或 http(s) URL（取 hostname），归一化后返回。
// 空、非法、非 ASCII（IDN 不转码，明确拒绝）返回 error。
func NormalizeHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("host: 不能为空")
	}

	hostname := raw
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" {
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", fmt.Errorf("host: 仅支持 http/https 协议")
		}
		hostname = u.Hostname()
	} else if i := strings.LastIndex(raw, ":"); i >= 0 {
		// 裸 host 带端口：剥掉端口部分再校验。
		hostname = raw[:i]
	}

	hostname = strings.TrimSpace(hostname)
	if hostname == "" {
		return "", fmt.Errorf("host: 不能为空")
	}
	if strings.ContainsAny(hostname, "/\\") {
		return "", fmt.Errorf("host: 包含非法字符")
	}
	if !isASCII(hostname) {
		return "", fmt.Errorf("host: 不支持非 ASCII（IDN）域名")
	}
	norm := NormalizeCitationHost(hostname)
	if norm == "" {
		return "", fmt.Errorf("host: 不能为空")
	}
	return norm, nil
}

// NormalizeURL 按规格 5.3 归一化 http(s) URL：
// scheme/host 小写；去默认端口（http:80 / https:443）；去 fragment；空 path 归一为 "/"；
// 非根路径去末尾 "/"；query 原样保留（不重排，空 "?" 去掉）；路径/query 大小写敏感；
// 仅接受 http/https 且 host 非空。返回 host 为 NormalizeCitationHost 后的 hostname；
// urlHash = sha256(normalized) 小写 hex。非默认端口保留在 normalized 中。
func NormalizeURL(raw string) (normalized string, urlHash string, host string, err error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", "", fmt.Errorf("url: 不能为空")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", "", "", fmt.Errorf("url: 解析失败: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", "", fmt.Errorf("url: 仅支持 http/https 协议")
	}
	hostname := u.Hostname()
	if hostname == "" {
		return "", "", "", fmt.Errorf("url: host 不能为空")
	}
	if !isASCII(hostname) {
		return "", "", "", fmt.Errorf("url: 不支持非 ASCII（IDN）域名")
	}

	// 返回的 host 字段用于 domain 归属匹配，走 NormalizeCitationHost（剥 www.、去末尾点）。
	// 注意：normalized URL 本身只按规格 5.3 做 scheme/host 小写、去默认端口，
	// 不剥离开头的 www.；www. 剥离只属于自有域名集合 / host 归一化。
	host = NormalizeCitationHost(hostname)
	hostPort := strings.ToLower(u.Host)
	if port := u.Port(); port != "" {
		defaultPort := "80"
		if scheme == "https" {
			defaultPort = "443"
		}
		if port == defaultPort {
			hostPort = hostPort[:len(hostPort)-len(port)-1]
		}
	}

	path := u.EscapedPath()
	if path == "" {
		path = "/"
	} else if len(path) > 1 && strings.HasSuffix(path, "/") {
		path = strings.TrimSuffix(path, "/")
	}

	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	b.WriteString(hostPort)
	b.WriteString(path)
	if u.RawQuery != "" {
		b.WriteByte('?')
		b.WriteString(u.RawQuery)
	}
	normalized = b.String()

	sum := sha256.Sum256([]byte(normalized))
	urlHash = hex.EncodeToString(sum[:])
	return normalized, urlHash, host, nil
}

// BuildOwnedDomainSet 合并站点 baseUrl、配置自有域名、分站 host 为归一化后的 host 集合。
// 非法 / 空条目跳过，不报错（调用方负责校验配置）。
func BuildOwnedDomainSet(baseUrl string, ownedDomains []string, placeHosts []string) map[string]struct{} {
	set := make(map[string]struct{})
	add := func(raw string) {
		norm, err := NormalizeHost(raw)
		if err != nil || norm == "" {
			return
		}
		set[norm] = struct{}{}
	}
	add(baseUrl)
	for _, d := range ownedDomains {
		add(d)
	}
	for _, h := range placeHosts {
		add(h)
	}
	return set
}

// IsOwnDomain host 先归一化，再与集合做精确匹配；不做字符串包含 / 后缀通配。
func IsOwnDomain(host string, owned map[string]struct{}) bool {
	if len(owned) == 0 {
		return false
	}
	norm := NormalizeCitationHost(host)
	if norm == "" {
		return false
	}
	_, ok := owned[norm]
	return ok
}

func isASCII(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII {
			return false
		}
	}
	return true
}

var aliasMetaRe = regexp.MustCompile(`[.*+?^${}()|[\]\\]`)
