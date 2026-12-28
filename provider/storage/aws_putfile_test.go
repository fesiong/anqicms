package storage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type awsRoundTripFunc func(*http.Request) (*http.Response, error)

func (f awsRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func writeTempUploadFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "backup.zip")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("写临时文件失败：%v", err)
	}
	return p
}

// TestPutFileNativeS3UsesUnsignedPayload 锁住原生 S3 + HTTPS 的 PutFile 优化：
//   - 使用 UNSIGNED-PAYLOAD，不预读整文件算 SHA-256；
//   - x-amz-content-sha256 与 canonical request / Authorization 一致；
//   - 兼容 endpoint（R2/MinIO 等）仍走原 bodyHash 路径，不默认启用 UNSIGNED-PAYLOAD。
func TestPutFileNativeS3UsesUnsignedPayload(t *testing.T) {
	content := "backup-content-0123456789"
	filePath := writeTempUploadFile(t, content)

	t.Run("native https 使用 UNSIGNED-PAYLOAD 且签名正确", func(t *testing.T) {
		var gotHeader, gotAuth, gotDate string
		var gotBody string
		captured := false
		cli := &http.Client{Transport: awsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			gotHeader = req.Header.Get("x-amz-content-sha256")
			gotAuth = req.Header.Get("Authorization")
			gotDate = req.Header.Get("x-amz-date")
			if req.Body != nil {
				b, _ := io.ReadAll(req.Body)
				gotBody = string(b)
			}
			captured = true
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		})}
		s := &AwsS3Storage{
			bucket: "bucket", region: "us-east-1", accessKey: "AKID", secretKey: "SECRET",
			httpCli: cli,
		}
		if !s.useUnsignedPayload() {
			t.Fatal("原生 S3 + HTTPS 应启用 UNSIGNED-PAYLOAD")
		}
		if err := s.PutFile(context.Background(), "backup/2026/a.zip", filePath); err != nil {
			t.Fatalf("PutFile 失败：%v", err)
		}
		if !captured {
			t.Fatal("未捕获到上传请求")
		}
		if gotHeader != awsUnsignedPayload {
			t.Fatalf("x-amz-content-sha256 = %q, want %q", gotHeader, awsUnsignedPayload)
		}
		if gotBody != content {
			t.Fatalf("上传内容不完整：%q", gotBody)
		}
		ai, err := parseAuth(gotAuth)
		if err != nil {
			t.Fatalf("Authorization 格式异常：%v", err)
		}
		hdr := map[string]string{
			"host":                 "s3.us-east-1.amazonaws.com",
			"x-amz-date":           gotDate,
			"x-amz-content-sha256": awsUnsignedPayload,
		}
		canonical := buildCanonical("PUT", escapeKey("/bucket/backup/2026/a.zip"), ai.signedHeaders, hdr, awsUnsignedPayload)
		sts := "AWS4-HMAC-SHA256\n" + hdr["x-amz-date"] + "\n" +
			ai.date + "/us-east-1/s3/aws4_request\n" + hexOf([]byte(canonical))
		if got := signWith("SECRET", ai.date, "us-east-1", sts); got != ai.signature {
			t.Fatalf("UNSIGNED-PAYLOAD 路径签名不一致：%s vs %s", got, ai.signature)
		}
	})

	t.Run("自定义 endpoint 保留 bodyHash", func(t *testing.T) {
		cases := []string{"https://r2.example.com", "http://127.0.0.1:9000"}
		for _, endpoint := range cases {
			var gotHeader string
			cli := &http.Client{Transport: awsRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				gotHeader = req.Header.Get("x-amz-content-sha256")
				if req.Body != nil {
					_, _ = io.ReadAll(req.Body)
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			})}
			s := &AwsS3Storage{
				bucket: "bucket", region: "auto", accessKey: "AKID", secretKey: "SECRET",
				endpoint: endpoint, httpCli: cli,
			}
			if s.useUnsignedPayload() {
				t.Fatalf("endpoint=%s 不应启用 UNSIGNED-PAYLOAD", endpoint)
			}
			if err := s.PutFile(context.Background(), "backup/a.zip", filePath); err != nil {
				t.Fatalf("endpoint=%s PutFile 失败：%v", endpoint, err)
			}
			if want := sha256Hex([]byte(content)); gotHeader != want {
				t.Fatalf("endpoint=%s x-amz-content-sha256 = %q, want bodyHash %q", endpoint, gotHeader, want)
			}
		}
	})
}

// TestAwsErrorResponsesKeepBody 锁住 S3 失败路径必须保留错误响应体：
// 旧实现先 Close 再 ReadAll，Move/Get 的错误信息体恒为空，排障看不到服务端返回的原因。
// 反向对照：修复前 err.Error() 不含 AccessDeniedDetail。
func TestAwsErrorResponsesKeepBody(t *testing.T) {
	const detail = "AccessDeniedDetail-XYZ"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, detail)
	}))
	defer srv.Close()

	s := &AwsS3Storage{
		bucket: "bucket", region: "us-east-1", accessKey: "AKID", secretKey: "SECRET",
		endpoint: srv.URL, httpCli: srv.Client(),
	}
	if _, err := s.Get(context.Background(), "k"); err == nil || !strings.Contains(err.Error(), detail) {
		t.Fatalf("Get 错误信息未保留响应体：%v", err)
	}
	if err := s.Move(context.Background(), "src", "dst"); err == nil || !strings.Contains(err.Error(), detail) {
		t.Fatalf("Move 错误信息未保留响应体：%v", err)
	}
}
