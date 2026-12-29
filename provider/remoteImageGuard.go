package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 远程图片下载统一出网的 SSRF 防线。
//
// 为什么拦在 DownloadRemoteImage 而不是投稿入口：远程图片下载共有十余个调用方
// （会员投稿、头像、素材/栏目/分站正文导入、后台下载等），只在 /api/archive/publish
// 做校验等于把防线写在一条路径上，漏掉其它入口。所有下载统一经此客户端出网。
//
// 防护要点：
//  1. 仅允许 http/https，拒绝 file/gopher/dict 等协议与带账号信息的 URL；
//  2. DNS 解析得到的**每一个** IP 都不允许落在私网/回环/链路本地/云元数据/
//     保留网段（含 IPv4-mapped IPv6、CGNAT 100.64/10、IPv6 ULA 等）；
//  3. 校验与实际拨号在同一 DialContext 内完成，并直接拨已校验的 IP，
//     堵住「先解析公网 IP 通过校验、再解析内网 IP 发请求」的 DNS rebinding；
//  4. 校验通过后保留多地址回退（双栈 / 多 A 记录逐个尝试），不因首个地址不可达而失败；
//  5. 每一跳重定向重新做 URL / DNS / IP 校验，最多 2 次重定向（共 3 次请求）；
//  6. 不经过系统代理，限制响应体大小与总超时，避免代理绕过与内存耗尽。
const (
	remoteImageTimeout      = 15 * time.Second
	remoteImageDialTimeout  = 10 * time.Second
	remoteImageMaxRedirects = 3
	remoteImageMaxBodyBytes = 10 << 20 // 10 MiB
)

var (
	errRemoteImageForbidden = errors.New("remote image URL is not allowed: private or reserved network")
	errRemoteImageTooLarge  = errors.New("remote image exceeds maximum allowed size")
	errRemoteImageRedirects = errors.New("too many redirects for remote image")

	// blockedRemoteImagePrefixes 覆盖 RFC1918、回环、链路本地（含 169.254.169.254
	// 云元数据）、CGNAT（含 100.100.100.200 云元数据）、保留/文档网段及 IPv6 等价段。
	// netip.Addr.IsGlobalUnicast 对私网 IPv4 也返回 true，所以必须显式列前缀。
	blockedRemoteImagePrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.0.0.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("240.0.0.0/4"),
		netip.MustParsePrefix("::/128"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("64:ff9b::/96"),  // NAT64（可内嵌私网 IPv4）
		netip.MustParsePrefix("100::/64"),      // discard-only
		netip.MustParsePrefix("2001::/32"),     // Teredo（可内嵌 IPv4）
		netip.MustParsePrefix("2001:db8::/32"), // 文档地址
		netip.MustParsePrefix("2002::/16"),     // 6to4（可内嵌 IPv4）
		netip.MustParsePrefix("fc00::/7"),      // IPv6 ULA
		netip.MustParsePrefix("fe80::/10"),     // IPv6 链路本地
		netip.MustParsePrefix("ff00::/8"),      // IPv6 组播
	}

	// 只读默认网络钩子：不设可变全局状态，避免并行测试互相污染。
	defaultRemoteImageNet = remoteImageNet{
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		dial: (&net.Dialer{Timeout: remoteImageDialTimeout}).DialContext,
	}
)

type remoteImageNet struct {
	lookup func(ctx context.Context, host string) ([]netip.Addr, error)
	dial   func(ctx context.Context, network, addr string) (net.Conn, error)
}

func isAllowedRemoteImageIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.Zone() != "" || !ip.IsGlobalUnicast() {
		return false
	}
	for _, prefix := range blockedRemoteImagePrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func validateRemoteImageURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, "\r\n\t") {
		return nil, errRemoteImageForbidden
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errRemoteImageForbidden
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, errRemoteImageForbidden
	}
	host := u.Hostname()
	if host == "" {
		return nil, errRemoteImageForbidden
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, errRemoteImageForbidden
		}
	}
	// IP 字面量直接判定；域名先拒绝明显的 localhost，其余在 DialContext 内解析并校验。
	if ip, err := netip.ParseAddr(host); err == nil {
		if !isAllowedRemoteImageIP(ip) {
			return nil, errRemoteImageForbidden
		}
	} else if strings.EqualFold(host, "localhost") {
		return nil, errRemoteImageForbidden
	}
	return u, nil
}

// dialValidatedRemoteImage 在拨号当下解析并校验目标 IP，随后直接拨该 IP，
// 彻底消除「校验用 IP」与「实际连接 IP」不一致的 DNS rebinding 窗口。
func dialValidatedRemoteImage(cfg remoteImageNet) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, errRemoteImageForbidden
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			if !isAllowedRemoteImageIP(ip) {
				return nil, errRemoteImageForbidden
			}
			return cfg.dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}
		addrs, err := cfg.lookup(ctx, host)
		if err != nil || len(addrs) == 0 {
			return nil, errRemoteImageForbidden
		}
		// 任一解析结果落在内网就整批拒绝：DNS 同时返回公私网 IP 时不做「挑公网」的妥协。
		for _, ip := range addrs {
			if !isAllowedRemoteImageIP(ip) {
				return nil, errRemoteImageForbidden
			}
		}
		// 全部地址均已校验为公网，逐个尝试，保留旧实现的多地址回退能力
		// （双栈 AAAA+A 或多 A 记录中首个地址不可达时仍能连到次选地址）。
		var lastErr error
		for _, ip := range addrs {
			conn, err := cfg.dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
			lastErr = err
			if ctx.Err() != nil {
				break
			}
		}
		if lastErr == nil {
			lastErr = errRemoteImageForbidden
		}
		return nil, lastErr
	}
}

func newSafeRemoteImageClient(cfg remoteImageNet) (*http.Client, *http.Transport) {
	transport := &http.Transport{
		DialContext:           dialValidatedRemoteImage(cfg),
		TLSHandshakeTimeout:   10 * time.Second,
		MaxIdleConnsPerHost:   2,
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: 10 * time.Second,
		// 不设 Proxy：走系统代理会让请求绕开上面的拨号校验。
	}
	client := &http.Client{
		Timeout:   remoteImageTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= remoteImageMaxRedirects {
				return errRemoteImageRedirects
			}
			_, err := validateRemoteImageURL(req.URL.String())
			return err
		},
	}
	return client, transport
}

// fetchRemoteImageBytes 仅从公网 http/https 地址拉取图片字节，供 DownloadRemoteImage 使用。
func fetchRemoteImageBytes(src string) (*http.Response, []byte, error) {
	return fetchRemoteImageBytesWith(src, defaultRemoteImageNet)
}

func fetchRemoteImageBytesWith(src string, cfg remoteImageNet) (*http.Response, []byte, error) {
	u, err := validateRemoteImageURL(src)
	if err != nil {
		return nil, nil, err
	}
	client, transport := newSafeRemoteImageClient(cfg)
	defer transport.CloseIdleConnections()

	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	// 保留原 referer 行为，避免部分图床防盗链直接拒绝。
	req.Header.Set("Referer", u.String())

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("download remote image: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, nil, fmt.Errorf("download remote image: unexpected status %d", resp.StatusCode)
	}
	if resp.ContentLength > remoteImageMaxBodyBytes {
		return nil, nil, errRemoteImageTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, remoteImageMaxBodyBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > remoteImageMaxBodyBytes {
		return nil, nil, errRemoteImageTooLarge
	}
	return resp, body, nil
}
