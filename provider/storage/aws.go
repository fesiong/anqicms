package storage

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"kandaoni.com/anqicms/config"
)

type AwsS3Storage struct {
	bucket    string
	region    string
	accessKey string
	secretKey string
	endpoint  string // 自定义 endpoint（R2 用），空则用 AWS 默认
	httpCli   *http.Client
}

func NewAwsStorage(cfg *config.PluginStorageConfig) (*AwsS3Storage, error) {
	return &AwsS3Storage{
		bucket:    cfg.S3Bucket,
		region:    cfg.S3Region,
		accessKey: cfg.S3AccessKey,
		secretKey: cfg.S3SecretKey,
		endpoint:  cfg.S3Endpoint,
		httpCli:   http.DefaultClient,
	}, nil
}

func (s *AwsS3Storage) host() string {
	if s.endpoint != "" {
		return strings.TrimPrefix(strings.TrimPrefix(s.endpoint, "https://"), "http://")
	}
	return fmt.Sprintf("s3.%s.amazonaws.com", s.region)
}

func (s *AwsS3Storage) scheme() string {
	if s.endpoint != "" {
		if strings.HasPrefix(s.endpoint, "https://") {
			return "https"
		}
		return "http"
	}
	return "https"
}

// escapeKey 对 object key 做 URI 编码，供拼 URL 与签名共用。
//
// ⚠️ 不能直接用 url.PathEscape(key)：它会把路径分隔符 `/` 也编码成 `%2F`，
// 于是「签名用的路径」和「线上实际收到的路径」口径不一致，S3/R2 重算签名
// 必然对不上 → 403 SignatureDoesNotMatch。
//
// 正确做法（S3 SigV4 规范）：按 path segment 逐段编码，保留 `/` 作分隔符。
// 这也是 AWS SDK 的行为。
func escapeKey(key string) string {
	segments := strings.Split(key, "/")
	for i, seg := range segments {
		segments[i] = url.PathEscape(seg)
	}
	return strings.Join(segments, "/")
}

func (s *AwsS3Storage) objectURL(key string) string {
	return fmt.Sprintf("%s://%s/%s/%s", s.scheme(), s.host(), s.bucket, escapeKey(key))
}

func (s *AwsS3Storage) objectPath(key string) string {
	return fmt.Sprintf("/%s/%s", s.bucket, escapeKey(key))
}

// sha256Hex 计算 body 的 SHA256 十六进制
func sha256Hex(body []byte) string {
	h := sha256.Sum256(body)
	return hex.EncodeToString(h[:])
}

// hmacSHA256 HMAC-SHA256
func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

// signingKey 计算 AWS SigV4 签名密钥
func signingKey(secretKey, date, region string) []byte {
	kSecret := []byte("AWS4" + secretKey)
	kDate := hmacSHA256(kSecret, date)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	return hmacSHA256(kService, "aws4_request")
}

// canonicalQueryString 按 AWS SigV4 规范生成规范化查询串：
// 参数名与值分别按 RFC3986 编码（空格为 %20 而非 +），先按参数名排序、再按值排序。
func canonicalQueryString(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(q))
	for _, k := range keys {
		values := append([]string(nil), q[k]...)
		sort.Strings(values)
		ek := rfc3986Escape(k)
		for _, v := range values {
			pairs = append(pairs, ek+"="+rfc3986Escape(v))
		}
	}
	return strings.Join(pairs, "&")
}

func rfc3986Escape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// sign 对请求进行 SigV4 签名，设置 Authorization 等头部
func (s *AwsS3Storage) sign(req *http.Request, bodyHash string) {
	now := time.Now().UTC()
	date := now.Format("20060102")
	dateTime := now.Format("20060102T150405Z")

	// 补全必要头部
	req.Header.Set("x-amz-date", dateTime)
	req.Header.Set("x-amz-content-sha256", bodyHash)

	// 收集要签名的头部，按小写字母排序
	var signedHeaders []string
	headersMap := make(map[string]string)

	// host 取自 req.Host（Go 中 Host 头不存储在 Header 中）
	headersMap["host"] = req.Host
	signedHeaders = append(signedHeaders, "host")

	// x-amz-* 头部
	for _, h := range []string{"x-amz-date", "x-amz-content-sha256", "x-amz-copy-source"} {
		if v := req.Header.Get(h); v != "" {
			kl := strings.ToLower(h)
			headersMap[kl] = strings.TrimSpace(v)
			signedHeaders = append(signedHeaders, kl)
		}
	}
	sort.Strings(signedHeaders)

	// 构建 canonical headers
	var canonicalHeaders strings.Builder
	for _, h := range signedHeaders {
		canonicalHeaders.WriteString(h)
		canonicalHeaders.WriteString(":")
		canonicalHeaders.WriteString(headersMap[h])
		canonicalHeaders.WriteString("\n")
	}

	// 1. Canonical Request
	//
	// canonical URI 必须是「按 segment 编码、保留斜杠」的形态，且与
	// objectURL 实际发出的路径完全一致。req.URL.Path 是解码后的值，
	// req.URL.EscapedPath() 在 RawPath 存在时才会返回编码态——两者都不可靠，
	// 这里直接用 escapeKey 重算，保证与 objectURL 同源同口径。
	canonicalURI := escapeKey(req.URL.Path)
	canonicalRequest := req.Method + "\n" +
		canonicalURI + "\n" +
		canonicalQueryString(req.URL.Query()) + "\n" +
		canonicalHeaders.String() + "\n" +
		strings.Join(signedHeaders, ";") + "\n" +
		bodyHash

	// 2. String to Sign
	credentialScope := date + "/" + s.region + "/s3/aws4_request"
	canonicalHash := sha256Hex([]byte(canonicalRequest))
	stringToSign := "AWS4-HMAC-SHA256\n" +
		dateTime + "\n" +
		credentialScope + "\n" +
		canonicalHash

	// 3. Signature
	sKey := signingKey(s.secretKey, date, s.region)
	signature := hex.EncodeToString(hmacSHA256(sKey, stringToSign))

	// 4. Authorization
	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.accessKey, credentialScope, strings.Join(signedHeaders, ";"), signature)
	req.Header.Set("Authorization", auth)
}

func (s *AwsS3Storage) Put(ctx context.Context, key string, r io.Reader) error {
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	bodyHash := sha256Hex(body)

	req, err := http.NewRequestWithContext(ctx, "PUT", s.objectURL(key), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Host = s.host()
	req.Header.Set("Content-Type", mime.TypeByExtension(path.Ext(key)))

	s.sign(req, bodyHash)

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("s3 put failed (status=%d): %s", resp.StatusCode, string(respBody))
	}
	return nil
}

func (s *AwsS3Storage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	emptyHash := sha256Hex(nil)

	req, err := http.NewRequestWithContext(ctx, "GET", s.objectURL(key), nil)
	if err != nil {
		return nil, err
	}
	req.Host = s.host()

	s.sign(req, emptyHash)

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return nil, fmt.Errorf("s3 get failed (status=%d): %s", resp.StatusCode, string(respBody))
	}
	return resp.Body, nil
}

func (s *AwsS3Storage) Delete(ctx context.Context, key string) error {
	emptyHash := sha256Hex(nil)

	req, err := http.NewRequestWithContext(ctx, "DELETE", s.objectURL(key), nil)
	if err != nil {
		return err
	}
	req.Host = s.host()

	s.sign(req, emptyHash)

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode != 404 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("s3 delete failed (status=%d): %s", resp.StatusCode, string(respBody))
	}
	return nil
}

func (s *AwsS3Storage) Exists(ctx context.Context, key string) (bool, error) {
	emptyHash := sha256Hex(nil)

	req, err := http.NewRequestWithContext(ctx, "HEAD", s.objectURL(key), nil)
	if err != nil {
		return false, err
	}
	req.Host = s.host()

	s.sign(req, emptyHash)

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return false, err
	}
	resp.Body.Close()
	return resp.StatusCode == 200, nil
}

func (s *AwsS3Storage) Move(ctx context.Context, src, dest string) error {
	emptyHash := sha256Hex(nil)

	copySource := "/" + s.bucket + "/" + escapeKey(src)

	req, err := http.NewRequestWithContext(ctx, "PUT", s.objectURL(dest), nil)
	if err != nil {
		return err
	}
	req.Host = s.host()
	req.Header.Set("x-amz-copy-source", copySource)

	s.sign(req, emptyHash)

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return fmt.Errorf("s3 copy failed (status=%d): %s", resp.StatusCode, string(respBody))
	}
	resp.Body.Close()

	// 删除源文件
	return s.Delete(ctx, src)
}

// awsUnsignedPayload 是 SigV4 允许的 body 哈希占位值：S3 在 HTTPS 下不校验
// 请求体哈希，服务端仍会校验签名（x-amz-content-sha256 参与签名的 header 列表）。
const awsUnsignedPayload = "UNSIGNED-PAYLOAD"

// useUnsignedPayload 仅在原生 AWS S3 endpoint + HTTPS 时启用 UNSIGNED-PAYLOAD：
// 自定义 endpoint（R2/MinIO 等 S3 兼容实现）是否接受该值没有保证，保留 bodyHash 路径。
func (s *AwsS3Storage) useUnsignedPayload() bool {
	return strings.TrimSpace(s.endpoint) == "" && s.scheme() == "https"
}

// PutFile 直接从本地文件流式上传，避免大备份全量读入内存。
// 原生 S3 + HTTPS 下使用 UNSIGNED-PAYLOAD，跳过上传前的整文件 SHA-256 预读。
func (s *AwsS3Storage) PutFile(ctx context.Context, key, filePath string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	bodyHash := awsUnsignedPayload
	if !s.useUnsignedPayload() {
		hash := sha256.New()
		if _, err := io.Copy(hash, f); err != nil {
			return err
		}
		bodyHash = hex.EncodeToString(hash.Sum(nil))
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}

	req, err := http.NewRequestWithContext(ctx, "PUT", s.objectURL(key), f)
	if err != nil {
		return err
	}
	req.ContentLength = stat.Size()
	req.Host = s.host()
	req.Header.Set("Content-Type", mime.TypeByExtension(path.Ext(key)))
	s.sign(req, bodyHash)

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("s3 put failed (status=%d): %s", resp.StatusCode, string(respBody))
	}
	return nil
}

type s3ListBucketResult struct {
	Contents []struct {
		Key          string `xml:"Key"`
		Size         int64  `xml:"Size"`
		LastModified string `xml:"LastModified"`
	} `xml:"Contents"`
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
}

// List 使用 S3 ListObjectsV2 按前缀列举对象，供备份列表与保留清理使用。
func (s *AwsS3Storage) List(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	emptyHash := sha256Hex(nil)
	var result []ObjectInfo
	token := ""
	for {
		q := url.Values{}
		q.Set("list-type", "2")
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		rawQuery := canonicalQueryString(q)
		req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s://%s/%s?%s", s.scheme(), s.host(), s.bucket, rawQuery), nil)
		if err != nil {
			return nil, err
		}
		req.URL.RawQuery = rawQuery
		req.Host = s.host()
		s.sign(req, emptyHash)

		resp, err := s.httpCli.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("s3 list failed (status=%d): %s", resp.StatusCode, string(body))
		}
		var parsed s3ListBucketResult
		if err := xml.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("s3 list parse failed: %w", err)
		}
		for _, item := range parsed.Contents {
			modTime, _ := time.Parse(time.RFC3339, item.LastModified)
			result = append(result, ObjectInfo{Key: item.Key, Size: item.Size, ModTime: modTime})
		}
		if !parsed.IsTruncated || parsed.NextContinuationToken == "" {
			break
		}
		token = parsed.NextContinuationToken
	}
	return result, nil
}

// 校验接口实现
var _ Storage = (*AwsS3Storage)(nil)
var _ Lister = (*AwsS3Storage)(nil)
var _ FilePutter = (*AwsS3Storage)(nil)
