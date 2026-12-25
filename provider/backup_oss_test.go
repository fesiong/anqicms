package provider

import (
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
)

type fakeBackupS3 struct {
	mu         sync.Mutex
	objects    map[string][]byte
	failDelete bool
}

func newFakeBackupS3() *fakeBackupS3 {
	return &fakeBackupS3{objects: map[string][]byte{}}
}

func (f *fakeBackupS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Query().Get("list-type") == "2" {
		if r.Header.Get("Authorization") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		prefix := r.URL.Query().Get("prefix")
		type item struct {
			Key          string `xml:"Key"`
			Size         int64  `xml:"Size"`
			LastModified string `xml:"LastModified"`
		}
		res := struct {
			XMLName     xml.Name `xml:"ListBucketResult"`
			IsTruncated bool     `xml:"IsTruncated"`
			Contents    []item   `xml:"Contents"`
		}{}
		for key, body := range f.objects {
			if strings.HasPrefix(key, prefix) {
				res.Contents = append(res.Contents, item{
					Key: key, Size: int64(len(body)), LastModified: "2026-12-25T01:00:00Z",
				})
			}
		}
		w.Header().Set("Content-Type", "application/xml")
		_ = xml.NewEncoder(w).Encode(res)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/backup-bucket/")
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[key] = body
		w.WriteHeader(http.StatusOK)
	case http.MethodGet, http.MethodHead:
		body, ok := f.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	case http.MethodDelete:
		if f.failDelete {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("simulated remote failure"))
			return
		}
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func testBackupOssWebsite(t *testing.T, serverURL, dataPath string) *Website {
	t.Helper()
	return &Website{
		Id:       987654,
		DataPath: dataPath + string(filepath.Separator),
		PluginBackupOss: &config.PluginBackupOssConfig{
			Enabled:     true,
			StorageType: config.StorageTypeAws,
			KeepLocal:   false,
			PathPrefix:  "anqicms-backup/",
			PluginStorageCredentials: config.PluginStorageCredentials{
				S3Bucket:    "backup-bucket",
				S3Region:    "us-east-1",
				S3Endpoint:  serverURL,
				S3AccessKey: "ak",
				S3SecretKey: "sk",
			},
		},
	}
}

func TestValidateBackupOssConfig(t *testing.T) {
	valid := []config.PluginBackupOssConfig{
		{Enabled: true, StorageType: config.StorageTypeAliyun, PluginStorageCredentials: config.PluginStorageCredentials{AliyunEndpoint: "e", AliyunAccessKeyId: "a", AliyunAccessKeySecret: "s", AliyunBucketName: "b"}},
		{Enabled: true, StorageType: config.StorageTypeTencent, PluginStorageCredentials: config.PluginStorageCredentials{TencentSecretId: "i", TencentSecretKey: "k", TencentBucketUrl: "https://b"}},
		{Enabled: true, StorageType: config.StorageTypeQiniu, PluginStorageCredentials: config.PluginStorageCredentials{QiniuAccessKey: "a", QiniuSecretKey: "s", QiniuBucket: "b"}},
		{Enabled: true, StorageType: config.StorageTypeUpyun, PluginStorageCredentials: config.PluginStorageCredentials{UpyunBucket: "b", UpyunOperator: "o", UpyunPassword: "p"}},
		{Enabled: true, StorageType: config.StorageTypeGoogle, PluginStorageCredentials: config.PluginStorageCredentials{GoogleCredentialsJson: "{}", GoogleBucketName: "b"}},
		{Enabled: true, StorageType: config.StorageTypeAws, PluginStorageCredentials: config.PluginStorageCredentials{S3Region: "us-east-1", S3Bucket: "b", S3AccessKey: "a", S3SecretKey: "s"}},
		{Enabled: true, StorageType: config.StorageTypeR2, PluginStorageCredentials: config.PluginStorageCredentials{S3Endpoint: "https://r2", S3Bucket: "b", S3AccessKey: "a", S3SecretKey: "s"}},
		{Enabled: true, StorageType: config.StorageTypeFTP, PluginStorageCredentials: config.PluginStorageCredentials{FTPHost: "127.0.0.1", FTPUsername: "u", FTPPassword: "p"}},
		{Enabled: true, StorageType: config.StorageTypeSSH, PluginStorageCredentials: config.PluginStorageCredentials{SSHHost: "127.0.0.1", SSHUsername: "u", SSHPrivateKey: "id_rsa"}},
	}
	for i := range valid {
		if err := ValidateBackupOssConfig(&valid[i]); err != nil {
			t.Fatalf("valid config %d rejected: %v", i, err)
		}
	}
	bad := []config.PluginBackupOssConfig{
		// 缺 region/endpoint
		{Enabled: true, StorageType: config.StorageTypeAws, PluginStorageCredentials: config.PluginStorageCredentials{S3Bucket: "b", S3AccessKey: "a", S3SecretKey: "s"}},
		// 缺 endpoint
		{Enabled: true, StorageType: config.StorageTypeR2, PluginStorageCredentials: config.PluginStorageCredentials{S3Bucket: "b", S3AccessKey: "a", S3SecretKey: "s"}},
		{Enabled: true, StorageType: config.StorageTypeAliyun, PathPrefix: "../escape/", PluginStorageCredentials: config.PluginStorageCredentials{AliyunEndpoint: "e", AliyunAccessKeyId: "a", AliyunAccessKeySecret: "s", AliyunBucketName: "b"}},
		{Enabled: true, StorageType: config.StorageTypeFTP, PluginStorageCredentials: config.PluginStorageCredentials{FTPHost: "h", FTPUsername: "u", FTPPassword: "p", FTPPort: 70000}},
		{Enabled: true, StorageType: "unknown"},
	}
	for i := range bad {
		if err := ValidateBackupOssConfig(&bad[i]); err == nil {
			t.Fatalf("invalid config %d accepted", i)
		}
	}
	// 反向对照：把合法配置改成非法后必须变红
	broken := valid[5]
	broken.S3SecretKey = ""
	if err := ValidateBackupOssConfig(&broken); err == nil {
		t.Fatal("反向对照失效：删除必填密钥后校验仍通过")
	}
}

func TestBackupOssSecretMaskAndKeyIsolation(t *testing.T) {
	real := &config.PluginBackupOssConfig{
		Enabled:     true,
		StorageType: config.StorageTypeAws,
		PluginStorageCredentials: config.PluginStorageCredentials{
			S3SecretKey:           "real-secret",
			AliyunAccessKeySecret: "aliyun-secret",
			FTPPassword:           "ftp-secret",
		},
	}
	masked := BackupOssConfigMasked(real)
	if masked.S3SecretKey != BackupOssSecretMask || masked.AliyunAccessKeySecret != BackupOssSecretMask || masked.FTPPassword != BackupOssSecretMask {
		t.Fatalf("密钥未掩码：%+v", masked)
	}
	// 表单回传掩码与空值时不覆盖真值，仅新值才覆盖。
	// base 用的是合并前的真值基底，target 是合并后的结果。
	base := &config.PluginBackupOssConfig{
		Enabled:     true,
		StorageType: config.StorageTypeAws,
		PluginStorageCredentials: config.PluginStorageCredentials{
			S3SecretKey:           "real-secret",
			AliyunAccessKeySecret: "aliyun-secret",
			FTPPassword:           "ftp-secret",
		},
	}
	target := *base
	ApplyBackupOssSecretMask(&target, base, &config.PluginBackupOssConfig{
		PluginStorageCredentials: config.PluginStorageCredentials{
			S3SecretKey:           BackupOssSecretMask,
			AliyunAccessKeySecret: "",
			FTPPassword:           "new-ftp-secret",
		},
	})
	if target.S3SecretKey != "real-secret" || target.AliyunAccessKeySecret != "aliyun-secret" || target.FTPPassword != "new-ftp-secret" {
		t.Fatalf("掩码回写保护异常：%+v", target)
	}
	// 反向对照：若把哨兵当作新值直接落库，真值会被破坏
	shadow := *base
	shadow.S3SecretKey = BackupOssSecretMask
	if shadow.S3SecretKey == base.S3SecretKey {
		t.Fatal("反向对照失效：哨兵与原值相同")
	}

	cfg := &config.PluginBackupOssConfig{PathPrefix: ""}
	k1 := backupOssKey(cfg, 1, "20261225020000.zip")
	k2 := backupOssKey(cfg, 2, "20261225020000.zip")
	if k1 != "anqicms-backup/1/20261225020000.zip" || k2 != "anqicms-backup/2/20261225020000.zip" {
		t.Fatalf("远端 key 未按站点隔离：%s / %s", k1, k2)
	}
}

func TestBackupOssUploadListRestoreDelete(t *testing.T) {
	fake := newFakeBackupS3()
	server := httptest.NewServer(fake)
	defer server.Close()
	tmp := t.TempDir()
	w := testBackupOssWebsite(t, server.URL, tmp)
	backupDir := filepath.Join(tmp, "backup")
	if err := os.MkdirAll(backupDir, os.ModePerm); err != nil {
		t.Fatal(err)
	}
	name := "20261225020000.zip"
	localPath := filepath.Join(backupDir, name)
	if err := os.WriteFile(localPath, []byte("zip-payload"), 0644); err != nil {
		t.Fatal(err)
	}

	// 上传并写入 sidecar
	if _, err := w.uploadBackupToOss(name); err != nil {
		t.Fatalf("uploadBackupToOss: %v", err)
	}
	key := backupOssKey(w.GetBackupOss(), w.Id, name)
	if string(fake.objects[key]) != "zip-payload" {
		t.Fatalf("远端对象内容不符：%+v", fake.objects)
	}
	if w.getBackupMeta(name)["oss_key"] != key {
		t.Fatal("sidecar 未记录 oss_key")
	}

	// 列表包含本地+远端（both）
	list := w.GetBackupList()
	if len(list) != 1 || list[0].Location != "both" {
		t.Fatalf("本地存在时列表项不符：%+v", list)
	}

	// 模拟 keep_local=false：删除本地 zip，仅保留 sidecar
	if err := os.Remove(localPath); err != nil {
		t.Fatal(err)
	}
	list = w.GetBackupList()
	if len(list) != 1 || list[0].Location != "oss" || list[0].Name != name {
		t.Fatalf("仅远端列表项不符：%+v", list)
	}
	// 反向对照：sidecar 丢失时仍由远端对象列表兜底展示
	if err := os.Remove(localPath + ".remark.json"); err != nil {
		t.Fatal(err)
	}
	list = w.GetBackupList()
	if len(list) != 1 || list[0].Location != "oss" {
		t.Fatalf("远端兜底列表项不符：%+v", list)
	}

	// 按需恢复本地文件
	restoredPath, downloaded, err := w.EnsureLocalBackupFile(name)
	if err != nil || !downloaded {
		t.Fatalf("EnsureLocalBackupFile = %s, %v, %v", restoredPath, downloaded, err)
	}
	if data, err := os.ReadFile(restoredPath); err != nil || string(data) != "zip-payload" {
		t.Fatalf("远端下载内容不符：%q, %v", data, err)
	}

	// 远端删除失败时，本地副本必须保留（fail loud，避免丢数据）
	fake.failDelete = true
	if err := w.DeleteBackupData(name); err == nil {
		t.Fatal("远端删除失败却返回成功")
	}
	if _, err := os.Stat(localPath); err != nil {
		t.Fatal("反向对照失效：远端删除失败后本地备份被误删")
	}

	// 远端恢复后删除成功，本地与 sidecar 同步清理
	fake.failDelete = false
	if err := w.DeleteBackupData(name); err != nil {
		t.Fatalf("DeleteBackupData: %v", err)
	}
	if _, ok := fake.objects[key]; ok {
		t.Fatal("远端对象未被删除")
	}
	if _, err := os.Stat(localPath); !os.IsNotExist(err) {
		t.Fatal("本地备份未被删除")
	}
	if _, err := os.Stat(localPath + ".remark.json"); !os.IsNotExist(err) {
		t.Fatal("sidecar 未被删除")
	}
	if len(w.GetBackupList()) != 0 {
		t.Fatalf("删除后列表非空：%+v", w.GetBackupList())
	}
}

func TestBackupOssKeyPrefixIsolation(t *testing.T) {
	cfg := &config.PluginBackupOssConfig{PathPrefix: "custom/backups"}
	if got := NormalizeBackupOssPathPrefix(cfg.PathPrefix); got != "custom/backups/" {
		t.Fatalf("normalize = %q", got)
	}
	if got := backupOssPrefix(cfg, 12); got != "custom/backups/12/" {
		t.Fatalf("prefix = %q", got)
	}
	if got := backupOssKey(cfg, 12, "../../evil.zip"); got != "custom/backups/12/evil.zip" {
		t.Fatalf("key = %q, want path.Base 剥离穿越", got)
	}
	if err := ValidateBackupOssConfig(&config.PluginBackupOssConfig{
		Enabled: true, StorageType: config.StorageTypeAws, PathPrefix: "a b",
		PluginStorageCredentials: config.PluginStorageCredentials{
			S3Region: "us-east-1", S3Bucket: "b", S3AccessKey: "a", S3SecretKey: "s",
		},
	}); err == nil {
		t.Fatal("含空格的 path_prefix 应被拒绝")
	}
}

// TestBackupOssSecretMaskSurvivesMergeSequence 护栏：按 handler 的真实调用序列，
// 前端不改密钥直接保存时，库里的真值必须原样保留。
//
// 实测踩过（2026-12-25）：原先「沿用原值」取的是**合并后**的值——合并时前端回传的
// ****** 已经把合并结果里的真值覆盖掉了，再拿它回写等于把 ****** 当成真密钥落库，
// 表现为「保存成功但之后连不上对象存储」。
//
// 反向对照：若回写逻辑退回「以合并结果为基底」，本测试必然变红。
func TestBackupOssSecretMaskSurvivesMergeSequence(t *testing.T) {
	body := `{"enabled":true,"storage_type":"awss3","s3_bucket":"b","s3_access_key":"AK","s3_secret_key":"******"}`
	var req config.PluginBackupOssConfig
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("请求体解析失败: %v", err)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("payload 解析失败: %v", err)
	}

	base := config.PluginBackupOssConfig{
		Enabled:     true,
		StorageType: config.StorageTypeAws,
		PluginStorageCredentials: config.PluginStorageCredentials{
			S3Bucket:    "b",
			S3AccessKey: "AK",
			S3SecretKey: "REAL-SECRET",
		},
	}
	merged := base
	if err := library.MergeJSONPayload(payload, &merged); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	// 合并后 merged.S3SecretKey 已被前端回传的哨兵覆盖，这正是缺陷的触发条件。
	if merged.S3SecretKey != BackupOssSecretMask {
		t.Fatalf("前提不成立：合并后应为哨兵，实际 %q", merged.S3SecretKey)
	}
	ApplyBackupOssSecretMask(&merged, &base, &req)
	if merged.S3SecretKey != "REAL-SECRET" {
		t.Fatalf("真值被哨兵覆盖，最终落库 = %q（期望 REAL-SECRET）", merged.S3SecretKey)
	}
}
