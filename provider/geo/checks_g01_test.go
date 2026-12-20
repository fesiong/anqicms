package geo

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newG01Context(t *testing.T, rt roundTripFunc) *auditContext {
	t.Helper()
	base, err := url.Parse("https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	f := &Fetcher{
		base: base,
		client: &http.Client{Transport: rt, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("跳转次数过多")
			}
			if req.URL.Host != base.Host {
				return http.ErrUseLastResponse
			}
			return nil
		}},
		noRedirectClient: &http.Client{Transport: rt, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		uaPool: UAPool,
	}
	return &auditContext{
		opts:    Options{BaseURL: "https://example.com", Timeout: time.Second},
		fetcher: f,
		home:    Fetched{StatusCode: 200, Duration: 100 * time.Millisecond},
	}
}

func redirectResponse(req *http.Request, status int, location string) *http.Response {
	h := make(http.Header)
	h.Set("Location", location)
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader("")),
		Request:    req,
	}
}

func okResponse(req *http.Request) *http.Response {
	return &http.Response{
		StatusCode: 200,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader("ok")),
		Request:    req,
	}
}

// TestCheckG01FollowsConfirmedRedirect 锁住真实场景：nginx 已对 http 做 301 到 https。
// 反向对照：若 G-01 改用跟随跳转的 Get（或 NewFetcher 只建跟随客户端），
// 自定义 RoundTripper 会返回 301 后被客户端跟随到 https 的 200，本用例立即变红。
func TestCheckG01FollowsConfirmedRedirect(t *testing.T) {
	c := newG01Context(t, func(req *http.Request) (*http.Response, error) {
		if req.URL.Scheme == "https" {
			return okResponse(req), nil
		}
		return redirectResponse(req, http.StatusMovedPermanently, "https://example.com/"), nil
	})
	res := checkG01(c)
	if res.Status != Pass {
		t.Fatalf("301 到 https 应判 pass，实际 %s（证据 %v）", res.Status, res.Evidence)
	}
	if !strings.Contains(strings.Join(res.Evidence, "|"), "301 跳转到 HTTPS") {
		t.Fatalf("证据应写明 301 跳转到 HTTPS，实际 %v", res.Evidence)
	}
}

// TestCheckG01HTTPDirect200 验证 http 直接 200 仍判 partial。
func TestCheckG01HTTPDirect200(t *testing.T) {
	c := newG01Context(t, func(req *http.Request) (*http.Response, error) {
		return okResponse(req), nil
	})
	res := checkG01(c)
	if res.Status != Partial {
		t.Fatalf("http 直接 200 应判 partial，实际 %s", res.Status)
	}
	if !strings.Contains(strings.Join(res.Evidence, "|"), "直接返回 200") {
		t.Fatalf("证据应写明直接返回 200，实际 %v", res.Evidence)
	}
}

// TestCheckG01NonHTTPSTarget 验证 3xx 但目标仍是 http（或相对路径）时不判通过。
func TestCheckG01NonHTTPSTarget(t *testing.T) {
	for _, loc := range []string{"http://example.com/", "/landing", ""} {
		c := newG01Context(t, func(req *http.Request) (*http.Response, error) {
			return redirectResponse(req, http.StatusFound, loc), nil
		})
		res := checkG01(c)
		if res.Status != Partial {
			t.Fatalf("Location=%q 应判 partial，实际 %s（证据 %v）", loc, res.Status, res.Evidence)
		}
	}
}

// TestCheckG01HTTPUnreachable 验证 80 端口不可达时仍按已强制 HTTPS 放行。
func TestCheckG01HTTPUnreachable(t *testing.T) {
	c := newG01Context(t, func(req *http.Request) (*http.Response, error) {
		return nil, errors.New("connection refused")
	})
	res := checkG01(c)
	if res.Status != Pass {
		t.Fatalf("HTTP 不可达应判 pass，实际 %s（证据 %v）", res.Status, res.Evidence)
	}
}

// TestGetNoRedirectKeeps3xx 验证新方法与默认 Get 的差异：
// 默认 Get 跟随同域跳转最终看到 200；GetNoRedirect 保留原始 301 与 Location。
func TestGetNoRedirectKeeps3xx(t *testing.T) {
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Scheme == "https" {
			return okResponse(req), nil
		}
		return redirectResponse(req, http.StatusMovedPermanently, "https://example.com/"), nil
	})
	c := newG01Context(t, rt)

	followed := c.fetcher.Get(t.Context(), "http://example.com/")
	if followed.StatusCode != 200 || !strings.HasPrefix(followed.FinalURL, "https://") {
		t.Fatalf("默认 Get 应跟随同域跳转，实际 status=%d final=%s", followed.StatusCode, followed.FinalURL)
	}
	raw := c.fetcher.GetNoRedirect(t.Context(), "http://example.com/")
	if raw.StatusCode != http.StatusMovedPermanently {
		t.Fatalf("GetNoRedirect 应保留 301，实际 %d", raw.StatusCode)
	}
	if raw.Location != "https://example.com/" {
		t.Fatalf("GetNoRedirect 应读取 Location，实际 %q", raw.Location)
	}
}
