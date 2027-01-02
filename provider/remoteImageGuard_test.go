package provider

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	guardTestPublicIP = "93.184.216.34"
	guardTestHost     = "images.example.test"
)

func lookupTo(ip string) func(context.Context, string) ([]netip.Addr, error) {
	parsed := netip.MustParseAddr(ip)
	return func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{parsed}, nil
	}
}

func dialTo(addr string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
}

func TestIsAllowedRemoteImageIP(t *testing.T) {
	blocked := []string{
		"0.0.0.0", "0.1.2.3", "10.0.0.1", "100.64.0.1", "100.100.100.200",
		"127.0.0.1", "127.1.2.3", "169.254.169.254", "172.16.0.1", "172.31.255.254",
		"192.0.0.1", "192.0.2.1", "192.88.99.1", "192.168.1.1", "198.18.0.1",
		"198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1", "255.255.255.255",
		"::", "::1", "64:ff9b::10.0.0.1", "100::1", "2001::1", "2001:db8::1",
		"2002:0a00:0001::1", "fc00::1", "fd00::1", "fe80::1", "ff02::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254",
	}
	for _, s := range blocked {
		if isAllowedRemoteImageIP(netip.MustParseAddr(s)) {
			t.Errorf("blocked IP %s was allowed", s)
		}
	}
	allowed := []string{"93.184.216.34", "1.1.1.1", "8.8.8.8", "2606:2800:220:1:248:1893:25c8:1946"}
	for _, s := range allowed {
		if !isAllowedRemoteImageIP(netip.MustParseAddr(s)) {
			t.Errorf("public IP %s was blocked", s)
		}
	}
}

func TestValidateRemoteImageURLRejectsUnsafeTargets(t *testing.T) {
	bad := []string{
		"", "   ", "file:///etc/passwd", "gopher://127.0.0.1:6379/_INFO",
		"ftp://images.example.test/a.png", "//images.example.test/a.png",
		"http://user:pass@images.example.test/a.png", "http://localhost/a.png",
		"http://[::1]/a.png", "http://127.0.0.1/a.png", "http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/a.png", "http://100.100.100.200/latest/meta-data/",
		"http://images.example.test:99999/a.png", "http://images.example.test:0/a.png",
		"http://images.example.test/a.png\r\nX-Evil: 1",
	}
	for _, raw := range bad {
		if _, err := validateRemoteImageURL(raw); err == nil {
			t.Errorf("unsafe URL %q was accepted", raw)
		}
	}
	for _, raw := range []string{
		"http://images.example.test/a.png", "https://images.example.test:8443/a.png?x=1",
	} {
		if _, err := validateRemoteImageURL(raw); err != nil {
			t.Errorf("legitimate URL %q was rejected: %v", raw, err)
		}
	}
}

// TestRemoteImageGuardBlocksReportedSSRFPath 覆盖漏洞报告里的真实链路：
// 会员投稿 body 中的外链图片落到 DownloadRemoteImage，服务器不得发起任何内网请求。
func TestRemoteImageGuardBlocksReportedSSRFPath(t *testing.T) {
	var hits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("internal-secret"))
	}))
	defer internal.Close()
	port := internal.Listener.Addr().(*net.TCPAddr).Port

	w := &Website{}
	targets := []string{
		"http://127.0.0.1:" + strconv.Itoa(port) + "/secret.png",
		"http://[::1]:" + strconv.Itoa(port) + "/secret.png",
		"http://169.254.169.254/latest/meta-data/iam/security-credentials/",
		"http://100.100.100.200/latest/meta-data/",
		"http://10.0.0.1/secret.png",
		"file:///etc/passwd",
	}
	for _, target := range targets {
		if _, err := w.DownloadRemoteImage(target, "x.png", 0, ""); !errors.Is(err, errRemoteImageForbidden) {
			t.Errorf("target %q: want errRemoteImageForbidden, got %v", target, err)
		}
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("internal server was hit %d times; SSRF guard failed", got)
	}
}

// TestRemoteImageGuardAllowsPublicHostAndPinsDialIP 验证：
//  1. 解析结果是公网 IP 时正常下载；
//  2. 实际拨号地址就是已校验的公网 IP（不是重新解析的结果），从而堵住 DNS rebinding。
func TestRemoteImageGuardAllowsPublicHostAndPinsDialIP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("public-image-bytes"))
	}))
	defer srv.Close()

	var dialedAddr string
	cfg := remoteImageNet{
		lookup: lookupTo(guardTestPublicIP),
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialedAddr = addr
			host, _, err := net.SplitHostPort(addr)
			if err != nil || !isAllowedRemoteImageIP(netip.MustParseAddr(host)) {
				return nil, errRemoteImageForbidden
			}
			// 测试环境无公网出口：把已校验的拨号重定向到本地 httptest 服务。
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}

	resp, body, err := fetchRemoteImageBytesWith("http://"+guardTestHost+"/a.png", cfg)
	if err != nil {
		t.Fatalf("public image fetch failed: %v", err)
	}
	if got := string(body); got != "public-image-bytes" {
		t.Fatalf("unexpected body: %q", got)
	}
	if resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("unexpected content type: %q", resp.Header.Get("Content-Type"))
	}
	if want := net.JoinHostPort(guardTestPublicIP, "80"); dialedAddr != want {
		t.Fatalf("dialed %q, want pinned validated IP %q", dialedAddr, want)
	}
}

// TestRemoteImageGuardBlocksRedirectToInternal 验证重定向每一跳都会重新校验。
func TestRemoteImageGuardBlocksRedirectToInternal(t *testing.T) {
	var hits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("internal-secret"))
	}))
	defer internal.Close()
	port := internal.Listener.Addr().(*net.TCPAddr).Port

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://127.0.0.1:"+strconv.Itoa(port)+"/secret.png")
		w.WriteHeader(http.StatusFound)
	}))
	defer redirect.Close()
	redirectPort := redirect.Listener.Addr().(*net.TCPAddr).Port

	// 第一跳域名解析为公网 IP、实际连到本地重定向服务；第二跳是内网 IP 字面量。
	cfg := remoteImageNet{
		lookup: lookupTo(guardTestPublicIP),
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil || !isAllowedRemoteImageIP(netip.MustParseAddr(host)) {
				return nil, errRemoteImageForbidden
			}
			return (&net.Dialer{}).DialContext(ctx, network, redirect.Listener.Addr().String())
		},
	}
	target := "http://" + guardTestHost + ":" + strconv.Itoa(redirectPort) + "/redirect.png"
	if _, _, err := fetchRemoteImageBytesWith(target, cfg); err == nil {
		t.Fatal("redirect to internal address succeeded; guard failed")
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("internal server was hit %d times on redirect", got)
	}
}

// TestRemoteImageGuardNegativeControl 用「同一主机名、不同解析结果」证明拦截来自
// IP 校验而不是域名字符串黑名单：同一 URL 解析为私网被拒，解析为公网放行。
func TestRemoteImageGuardNegativeControl(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	target := "http://" + guardTestHost + "/pic.jpg"

	if _, _, err := fetchRemoteImageBytesWith(target, remoteImageNet{lookup: lookupTo("10.0.0.5")}); !errors.Is(err, errRemoteImageForbidden) {
		t.Fatalf("private DNS answer should be blocked, got %v", err)
	}
	cfg := remoteImageNet{lookup: lookupTo(guardTestPublicIP), dial: dialTo(srv.Listener.Addr().String())}
	if _, body, err := fetchRemoteImageBytesWith(target, cfg); err != nil || strings.TrimSpace(string(body)) != "ok" {
		t.Fatalf("public DNS answer should succeed, got body=%q err=%v", body, err)
	}
}

func TestRemoteImageGuardRejectsMixedDNSAnswersAndOversizedBody(t *testing.T) {
	// DNS 同时返回公网和私网 IP 时不做「挑公网」的妥协。
	cfg := remoteImageNet{
		lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(guardTestPublicIP), netip.MustParseAddr("10.0.0.1")}, nil
		},
	}
	if _, _, err := fetchRemoteImageBytesWith("http://"+guardTestHost+"/a.png", cfg); !errors.Is(err, errRemoteImageForbidden) {
		t.Fatalf("mixed public/private DNS answer should be blocked, got %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.WriteHeader(http.StatusOK)
		buf := make([]byte, remoteImageMaxBodyBytes+1)
		_, _ = w.Write(buf)
	}))
	defer srv.Close()
	cfg = remoteImageNet{lookup: lookupTo(guardTestPublicIP), dial: dialTo(srv.Listener.Addr().String())}
	if _, _, err := fetchRemoteImageBytesWith("http://"+guardTestHost+"/big.png", cfg); !errors.Is(err, errRemoteImageTooLarge) {
		t.Fatalf("oversized body should be blocked, got %v", err)
	}
}

// TestRemoteImageGuardFallsBackAcrossPublicAddresses 验证多地址回退：
// 校验通过后逐个尝试所有公网地址，首个不可达仍可回退到后续地址；
// 同时确认反向对照——只要混入私网地址，仍在拨号前整批拒绝且零次拨号。
func TestRemoteImageGuardFallsBackAcrossPublicAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("fallback-ok"))
	}))
	defer srv.Close()

	firstErr := errors.New("first address unreachable")
	tests := []struct {
		name         string
		addrs        []netip.Addr
		wantErr      error
		wantBody     string
		wantDials    []string
		wantDialCall int
	}{
		{
			name:         "dual stack second address succeeds",
			addrs:        []netip.Addr{netip.MustParseAddr("2606:2800:220:1:248:1893:25c8:1946"), netip.MustParseAddr(guardTestPublicIP)},
			wantBody:     "fallback-ok",
			wantDials:    []string{net.JoinHostPort("2606:2800:220:1:248:1893:25c8:1946", "80"), net.JoinHostPort(guardTestPublicIP, "80")},
			wantDialCall: 2,
		},
		{
			name:         "multiple public addresses second succeeds",
			addrs:        []netip.Addr{netip.MustParseAddr(guardTestPublicIP), netip.MustParseAddr("1.1.1.1")},
			wantBody:     "fallback-ok",
			wantDials:    []string{net.JoinHostPort(guardTestPublicIP, "80"), net.JoinHostPort("1.1.1.1", "80")},
			wantDialCall: 2,
		},
		{
			name:         "all public addresses fail returns last error",
			addrs:        []netip.Addr{netip.MustParseAddr(guardTestPublicIP), netip.MustParseAddr("1.1.1.1")},
			wantErr:      firstErr,
			wantDials:    []string{net.JoinHostPort(guardTestPublicIP, "80"), net.JoinHostPort("1.1.1.1", "80")},
			wantDialCall: 2,
		},
		{
			name:         "negative control mixed private address still rejected before dialing",
			addrs:        []netip.Addr{netip.MustParseAddr(guardTestPublicIP), netip.MustParseAddr("10.0.0.1")},
			wantErr:      errRemoteImageForbidden,
			wantDialCall: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var dials []string
			cfg := remoteImageNet{
				lookup: func(context.Context, string) ([]netip.Addr, error) {
					return tc.addrs, nil
				},
				dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
					dials = append(dials, addr)
					if len(dials) == 1 && tc.wantBody != "" {
						return nil, firstErr
					}
					if tc.wantBody == "" {
						return nil, firstErr
					}
					return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
				},
			}
			_, body, err := fetchRemoteImageBytesWith("http://"+guardTestHost+"/a.png", cfg)
			if len(dials) != tc.wantDialCall {
				t.Fatalf("dial calls = %d, want %d (sequence %v)", len(dials), tc.wantDialCall, dials)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("want error %v, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if string(body) != tc.wantBody {
				t.Fatalf("body = %q, want %q", body, tc.wantBody)
			}
			if len(dials) != len(tc.wantDials) {
				t.Fatalf("dials = %v, want %v", dials, tc.wantDials)
			}
			for i := range tc.wantDials {
				if dials[i] != tc.wantDials[i] {
					t.Fatalf("dial[%d] = %q, want %q (sequence %v)", i, dials[i], tc.wantDials[i], dials)
				}
			}
		})
	}
}

// TestDownloadRemoteImageUsesGuardedFetcher 是静态护栏：锁住中央 sink 必须走
// 带 SSRF 校验的 fetchRemoteImageBytes，防止日后被改回裸 gorequest.Get。
func TestDownloadRemoteImageUsesGuardedFetcher(t *testing.T) {
	src := readTestSource(t, "attachment.go")
	start := strings.Index(src, "func (w *Website) DownloadRemoteImage(")
	if start < 0 {
		t.Fatal("DownloadRemoteImage not found")
	}
	end := strings.Index(src[start:], "\nfunc ")
	if end < 0 {
		t.Fatal("DownloadRemoteImage body end not found")
	}
	body := src[start : start+end]
	if !strings.Contains(body, "fetchRemoteImageBytes(") {
		t.Fatal("DownloadRemoteImage must use fetchRemoteImageBytes SSRF guard")
	}
	if strings.Contains(body, "gorequest") {
		t.Fatal("DownloadRemoteImage must not use raw gorequest")
	}
}
