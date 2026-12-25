package config

import (
	"encoding/json"
	"testing"

	"kandaoni.com/anqicms/library"
)

// saveFlow 复刻三处保存端点的真实调用序列：
//
//  1. 以库里的真值为基底 req := base
//  2. library.MergeJSONPayload(payload, &req) 部分更新
//  3. ApplyStorageSecretSentinels(&req, &base, &raw) 哨兵回填（必须用合并前的 base）
//  4. 整体拷贝到站点配置（AssignTo）
//
// 任何一步顺序错了都会出现「保存成功但密钥变成 ******」或「新值没生效」。
func saveFlow[T any](t *testing.T, base T, body string, raw T) T {
	t.Helper()
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("payload 解析失败: %v", err)
	}
	req := base
	if err := library.MergeJSONPayload(payload, &req); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	ApplyStorageSecretSentinels(&req, &base, &raw)
	return req
}

// TestStorageSaveFlowKeepsUnchangedSecrets 护栏：三处存储配置保存时，
// 没动过的密钥必须保留原值，动了的必须写入新值。
//
// ⚠️ 曾经的真实缺陷：回填时以「合并后的结果」作基底，而合并过程已经用前端回传的
// ****** 覆盖掉了真值，于是回填等于把 ****** 当成真密钥落库——
// 表现为「保存成功但之后连不上对象存储」。
//
// 反向对照：断言逐字段比对；若把回填基底换成合并结果，本用例必然变红。
func TestStorageSaveFlowKeepsUnchangedSecrets(t *testing.T) {
	// ── 资源存储 ──
	base := PluginStorageConfig{
		StorageType: StorageTypeAliyun,
		PluginStorageCredentials: PluginStorageCredentials{
			AliyunAccessKeyId:     "AKID",
			AliyunAccessKeySecret: "real-aliyun-secret",
			AliyunBucketName:      "bucket",
			S3SecretKey:           "real-s3-secret",
		},
	}
	body := `{"storage_type":"aliyun","aliyun_access_key_secret":"******","s3_secret_key":"new-s3-secret"}`
	var raw PluginStorageConfig
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("请求体解析失败: %v", err)
	}
	merged := saveFlow(t, base, body, raw)
	if merged.AliyunAccessKeySecret != "real-aliyun-secret" {
		t.Errorf("未改动的阿里云密钥应沿用真值，得到 %q", merged.AliyunAccessKeySecret)
	}
	if merged.S3SecretKey != "new-s3-secret" {
		t.Errorf("新填的 S3 密钥应生效，得到 %q", merged.S3SecretKey)
	}
	if merged.AliyunAccessKeyId != "AKID" {
		t.Errorf("非敏感字段不应被覆盖，得到 %q", merged.AliyunAccessKeyId)
	}
	// 整体拷贝到站点配置
	var stored PluginStorageConfig
	merged.PluginStorageCredentials.AssignTo(&stored.PluginStorageCredentials)
	if stored.AliyunAccessKeySecret != "real-aliyun-secret" || stored.S3SecretKey != "new-s3-secret" {
		t.Errorf("拷贝后密钥不对：%+v", stored.PluginStorageCredentials)
	}
}

// TestHtmlCacheSaveFlowKeepsUnchangedSecrets 护栏：静态缓存（两层嵌入）同样不能把
// 哨兵当密钥落库，也不能把新值丢掉。
func TestHtmlCacheSaveFlowKeepsUnchangedSecrets(t *testing.T) {
	base := PluginHtmlCache{
		Open: true,
		PluginStorageConfig: PluginStorageConfig{
			StorageType: StorageTypeAws,
			PluginStorageCredentials: PluginStorageCredentials{
				S3AccessKey:           "AK",
				S3SecretKey:           "real-s3-secret",
				GoogleCredentialsJson: "real-google-json",
			},
		},
	}
	body := `{"storage_type":"awss3","s3_secret_key":"******","google_credentials_json":"new-json"}`
	var raw PluginHtmlCache
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("请求体解析失败: %v", err)
	}
	merged := saveFlow(t, base, body, raw)
	if merged.S3SecretKey != "real-s3-secret" {
		t.Errorf("未改动的 S3 密钥应沿用真值，得到 %q", merged.S3SecretKey)
	}
	if merged.GoogleCredentialsJson != "new-json" {
		t.Errorf("新填的 Google 密钥应生效，得到 %q", merged.GoogleCredentialsJson)
	}
	if !merged.Open || merged.IndexCache != 0 {
		t.Errorf("外层缓存字段不应受影响：%+v", merged)
	}
	var stored PluginHtmlCache
	merged.PluginStorageCredentials.AssignTo(&stored.PluginStorageConfig.PluginStorageCredentials)
	if stored.S3SecretKey != "real-s3-secret" {
		t.Errorf("拷贝后密钥不对：%+v", stored.PluginStorageCredentials)
	}
}

// TestBackupOssSaveFlowKeepsUnchangedSecrets 护栏：备份专用远端存储同样遵守哨兵回写保护。
func TestBackupOssSaveFlowKeepsUnchangedSecrets(t *testing.T) {
	base := PluginBackupOssConfig{
		Enabled:     true,
		StorageType: StorageTypeQiniu,
		PluginStorageCredentials: PluginStorageCredentials{
			QiniuAccessKey: "AK",
			QiniuSecretKey: "real-qiniu-secret",
			QiniuBucket:    "bucket",
		},
	}
	body := `{"storage_type":"qiniu","qiniu_secret_key":"******","qiniu_bucket":"new-bucket"}`
	var raw PluginBackupOssConfig
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatalf("请求体解析失败: %v", err)
	}
	merged := saveFlow(t, base, body, raw)
	if merged.QiniuSecretKey != "real-qiniu-secret" {
		t.Errorf("未改动的七牛密钥应沿用真值，得到 %q", merged.QiniuSecretKey)
	}
	if merged.QiniuBucket != "new-bucket" {
		t.Errorf("新填的桶名应生效，得到 %q", merged.QiniuBucket)
	}
	var stored PluginBackupOssConfig
	merged.PluginStorageCredentials.AssignTo(&stored.PluginStorageCredentials)
	if stored.QiniuSecretKey != "real-qiniu-secret" {
		t.Errorf("拷贝后密钥不对：%+v", stored.PluginStorageCredentials)
	}
}

// TestSaveFlowReverseControlOnWrongBase 反向对照：把回填基底换成「合并后的结果」，
// 真密钥必然被哨兵覆盖——证明上面的用例不是空转。
func TestSaveFlowReverseControlOnWrongBase(t *testing.T) {
	base := PluginStorageConfig{
		PluginStorageCredentials: PluginStorageCredentials{
			AliyunAccessKeySecret: "real-aliyun-secret",
		},
	}
	body := `{"aliyun_access_key_secret":"******"}`
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("payload 解析失败: %v", err)
	}
	merged := base
	if err := library.MergeJSONPayload(payload, &merged); err != nil {
		t.Fatalf("MergeJSONPayload: %v", err)
	}
	if merged.AliyunAccessKeySecret != StorageSecretMask {
		t.Fatalf("前提不成立：合并后应为哨兵，实际 %q", merged.AliyunAccessKeySecret)
	}
	// 错误做法：拿合并结果当基底回填
	wrong := merged
	ApplyStorageSecretSentinels(&wrong, &merged, &merged)
	if wrong.AliyunAccessKeySecret != StorageSecretMask {
		t.Fatalf("反向对照失效：错误基底竟然保住了真值，得到 %q", wrong.AliyunAccessKeySecret)
	}
}
