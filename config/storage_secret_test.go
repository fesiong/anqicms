package config

import (
	"testing"
)

// TestMaskStorageSecretsHidesEveryCredentialField 护栏：所有敏感凭据字段都必须被掩码。
//
// 实测踩过（2026-12-25）：资源存储与静态缓存的 GET 端点直接把配置塞进响应，
// AccessKeySecret / SecretKey / Password 明文下发到浏览器；备份 OSS 有掩码，
// 三处行为不一致。这里把掩码清单收敛成一份并逐字段钉死。
//
// 反向对照：断言逐个字段比对，清单里少一个字段就会变红。
func TestMaskStorageSecretsHidesEveryCredentialField(t *testing.T) {
	cfg := &PluginStorageConfig{
		StorageUrl:  "https://cdn.example.com",
		StorageType: StorageTypeAliyun,
		PluginStorageCredentials: PluginStorageCredentials{
			AliyunEndpoint:        "oss-cn-hangzhou.aliyuncs.com",
			AliyunAccessKeyId:     "AKID", // AccessKeyId 不是密钥，不该被掩码
			AliyunAccessKeySecret: "aliyun-secret",
			TencentSecretId:       "TID",
			TencentSecretKey:      "tencent-secret",
			QiniuAccessKey:        "QAK",
			QiniuSecretKey:        "qiniu-secret",
			UpyunBucket:           "bucket",
			UpyunOperator:         "op",
			UpyunPassword:         "upyun-secret",
			FTPHost:               "127.0.0.1",
			FTPUsername:           "ftp-user",
			FTPPassword:           "ftp-secret",
			SSHHost:               "127.0.0.1",
			SSHUsername:           "ssh-user",
			SSHPassword:           "ssh-secret",
			SSHPrivateKey:         "ssh_private_key.key", // 文件名，不是密钥内容
			GoogleProjectId:       "proj",
			GoogleBucketName:      "g-bucket",
			GoogleCredentialsJson: `{"type":"service_account"}`,
			S3Region:              "us-east-1",
			S3Bucket:              "s3-bucket",
			S3AccessKey:           "S3AK",
			S3SecretKey:           "s3-secret",
		},
	}

	masked := MaskStorageSecrets(cfg)
	if masked == cfg {
		t.Fatal("掩码必须返回副本，不能原地修改原配置")
	}
	// 逐个核对敏感字段
	checks := map[string]string{
		"aliyun_access_key_secret": masked.AliyunAccessKeySecret,
		"tencent_secret_key":       masked.TencentSecretKey,
		"qiniu_secret_key":         masked.QiniuSecretKey,
		"upyun_password":           masked.UpyunPassword,
		"ftp_password":             masked.FTPPassword,
		"ssh_password":             masked.SSHPassword,
		"google_credentials_json":  masked.GoogleCredentialsJson,
		"s3_secret_key":            masked.S3SecretKey,
	}
	for name, got := range checks {
		if got != StorageSecretMask {
			t.Errorf("字段 %s 未被掩码，得到 %q", name, got)
		}
	}
	// 非敏感字段必须原样保留
	if masked.AliyunAccessKeyId != "AKID" || masked.TencentSecretId != "TID" || masked.QiniuAccessKey != "QAK" {
		t.Errorf("AccessKeyId 类字段不应被掩码：%+v", masked)
	}
	if masked.SSHPrivateKey != "ssh_private_key.key" {
		t.Errorf("ssh_private_key 是文件名，不应被掩码，得到 %q", masked.SSHPrivateKey)
	}
	if masked.StorageUrl != "https://cdn.example.com" || masked.S3Bucket != "s3-bucket" {
		t.Errorf("非敏感字段被误改：%+v", masked)
	}
	// 原对象不能被改动
	if cfg.AliyunAccessKeySecret != "aliyun-secret" {
		t.Fatalf("原配置被修改：%q", cfg.AliyunAccessKeySecret)
	}
}

// TestMaskStorageSecretsCoversEmbeddedFields 护栏：静态缓存内嵌的存储配置同样要掩码。
func TestMaskStorageSecretsCoversEmbeddedFields(t *testing.T) {
	cfg := PluginHtmlCache{
		Open: true,
		PluginStorageConfig: PluginStorageConfig{
			StorageType: StorageTypeAws,
			PluginStorageCredentials: PluginStorageCredentials{
				S3AccessKey:           "S3AK",
				S3SecretKey:           "s3-secret",
				AliyunAccessKeySecret: "aliyun-secret",
			},
		},
	}
	masked := MaskStorageSecrets(cfg)
	if masked.S3SecretKey != StorageSecretMask || masked.AliyunAccessKeySecret != StorageSecretMask {
		t.Fatalf("内嵌存储配置的密钥未掩码：%+v", masked.PluginStorageConfig)
	}
	if masked.S3AccessKey != "S3AK" {
		t.Errorf("非敏感字段被误改：%+v", masked.PluginStorageConfig)
	}
	if !masked.Open {
		t.Error("外层字段不应受影响")
	}
}

// TestMaskStorageSecretsKeepsEmptyAsEmpty 空值保持为空，区分「没配」与「配了但不回显」。
func TestMaskStorageSecretsKeepsEmptyAsEmpty(t *testing.T) {
	cfg := &PluginStorageConfig{StorageType: StorageTypeAliyun}
	masked := MaskStorageSecrets(cfg)
	if masked.AliyunAccessKeySecret != "" {
		t.Errorf("空密钥应保持为空，得到 %q", masked.AliyunAccessKeySecret)
	}
}

// TestApplyStorageSecretSentinelsKeepsRealValue 护栏：哨兵/空值必须沿用真值，新值才覆盖。
//
// ⚠️ base 必须是合并前的真值基底：曾经踩过「以合并结果为基底」的坑——
// 合并时前端回传的 ****** 已经把真值覆盖掉了，再拿它回写等于把 ****** 当真密钥落库。
func TestApplyStorageSecretSentinelsKeepsRealValue(t *testing.T) {
	base := &PluginStorageConfig{
		PluginStorageCredentials: PluginStorageCredentials{
			S3SecretKey:           "real-s3-secret",
			AliyunAccessKeySecret: "real-aliyun-secret",
			FTPPassword:           "real-ftp-password",
		},
	}
	target := *base
	// 模拟合并结果：前端回传哨兵把合并结果里的密钥覆盖掉了
	target.S3SecretKey = StorageSecretMask
	target.AliyunAccessKeySecret = StorageSecretMask

	incoming := &PluginStorageConfig{
		PluginStorageCredentials: PluginStorageCredentials{
			S3SecretKey:           StorageSecretMask,
			AliyunAccessKeySecret: "",
			FTPPassword:           "new-ftp-password",
		},
	}
	ApplyStorageSecretSentinels(&target, base, incoming)

	if target.S3SecretKey != "real-s3-secret" {
		t.Errorf("哨兵应沿用真值，得到 %q", target.S3SecretKey)
	}
	if target.AliyunAccessKeySecret != "real-aliyun-secret" {
		t.Errorf("空值应沿用真值，得到 %q", target.AliyunAccessKeySecret)
	}
	if target.FTPPassword != "new-ftp-password" {
		t.Errorf("新值应覆盖，得到 %q", target.FTPPassword)
	}
}

// TestApplyStorageSecretSentinelsOnEmbeddedConfig 护栏：静态缓存内嵌配置的哨兵回写。
func TestApplyStorageSecretSentinelsOnEmbeddedConfig(t *testing.T) {
	base := &PluginHtmlCache{
		PluginStorageConfig: PluginStorageConfig{
			PluginStorageCredentials: PluginStorageCredentials{
				S3SecretKey: "real-s3-secret",
			},
		},
	}
	target := *base
	target.S3SecretKey = StorageSecretMask
	incoming := &PluginHtmlCache{
		PluginStorageConfig: PluginStorageConfig{
			PluginStorageCredentials: PluginStorageCredentials{
				S3SecretKey: StorageSecretMask,
			},
		},
	}
	ApplyStorageSecretSentinels(&target, base, incoming)
	if target.S3SecretKey != "real-s3-secret" {
		t.Errorf("内嵌配置的哨兵应沿用真值，得到 %q", target.S3SecretKey)
	}
}

// TestStorageSecretMaskListMatchesConfigFields 护栏：掩码清单里的字段名必须真实存在。
//
// 清单写错字段名不会报错，只会「这个字段根本没被掩码」——静默失效。
func TestStorageSecretMaskListMatchesConfigFields(t *testing.T) {
	if len(StorageSecretJSONNames) == 0 {
		t.Fatal("掩码清单不能为空")
	}
	for _, name := range StorageSecretJSONNames {
		if !IsStorageSecretJSONName(name) {
			t.Errorf("字段 %s 未登记进掩码判定", name)
		}
	}
	// 反向对照：不在清单里的名字必须不被判为敏感
	if IsStorageSecretJSONName("storage_url") || IsStorageSecretJSONName("ssh_private_key") {
		t.Fatal("反向对照失效：非敏感字段被误判")
	}
}
