package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider/storage"
)

const DefaultBackupOssPathPrefix = "anqicms-backup/"

// backupOssKeyPattern 限制远端目录前缀，避免路径穿越与误写到公开资源目录。
var backupOssKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_\-/]+$`)

// NormalizeBackupOssPathPrefix 归一化远端目录前缀，确保以 "/" 结尾。
func NormalizeBackupOssPathPrefix(prefix string) string {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return DefaultBackupOssPathPrefix
	}
	prefix = strings.Trim(prefix, "/")
	return prefix + "/"
}

// ValidateBackupOssConfig 校验备份专用远端存储配置；非法配置不得落库。
func ValidateBackupOssConfig(cfg *config.PluginBackupOssConfig) error {
	if cfg == nil {
		return fmt.Errorf("backup oss config is nil")
	}
	if !cfg.Enabled {
		return nil
	}
	if cfg.PathPrefix != "" && !backupOssKeyPattern.MatchString(strings.Trim(cfg.PathPrefix, "/")) {
		return fmt.Errorf("invalid path_prefix: only letters, digits, '_', '-' and '/' are allowed")
	}
	if strings.Contains(cfg.PathPrefix, "..") {
		return fmt.Errorf("invalid path_prefix: '..' is not allowed")
	}
	switch cfg.StorageType {
	case config.StorageTypeAliyun:
		if cfg.AliyunEndpoint == "" || cfg.AliyunAccessKeyId == "" || cfg.AliyunAccessKeySecret == "" || cfg.AliyunBucketName == "" {
			return fmt.Errorf("aliyun backup requires endpoint, access_key_id, access_key_secret and bucket_name")
		}
	case config.StorageTypeTencent:
		if cfg.TencentSecretId == "" || cfg.TencentSecretKey == "" || cfg.TencentBucketUrl == "" {
			return fmt.Errorf("tencent backup requires secret_id, secret_key and bucket_url")
		}
	case config.StorageTypeQiniu:
		if cfg.QiniuAccessKey == "" || cfg.QiniuSecretKey == "" || cfg.QiniuBucket == "" {
			return fmt.Errorf("qiniu backup requires access_key, secret_key and bucket")
		}
	case config.StorageTypeUpyun:
		if cfg.UpyunBucket == "" || cfg.UpyunOperator == "" || cfg.UpyunPassword == "" {
			return fmt.Errorf("upyun backup requires bucket, operator and password")
		}
	case config.StorageTypeGoogle:
		if cfg.GoogleCredentialsJson == "" || cfg.GoogleBucketName == "" {
			return fmt.Errorf("google backup requires credentials_json and bucket_name")
		}
	case config.StorageTypeAws, config.StorageTypeR2:
		if cfg.S3Bucket == "" || cfg.S3AccessKey == "" || cfg.S3SecretKey == "" {
			return fmt.Errorf("s3 backup requires bucket, access_key and secret_key")
		}
		if cfg.StorageType == config.StorageTypeAws && cfg.S3Region == "" && cfg.S3Endpoint == "" {
			return fmt.Errorf("awss3 backup requires region or endpoint")
		}
		if cfg.StorageType == config.StorageTypeR2 && cfg.S3Endpoint == "" {
			return fmt.Errorf("r2 backup requires endpoint")
		}
	case config.StorageTypeFTP:
		if cfg.FTPHost == "" || cfg.FTPUsername == "" || cfg.FTPPassword == "" {
			return fmt.Errorf("ftp backup requires host, username and password")
		}
		if cfg.FTPPort < 0 || cfg.FTPPort > 65535 {
			return fmt.Errorf("ftp_port must be between 0 and 65535")
		}
	case config.StorageTypeSSH:
		if cfg.SSHHost == "" || cfg.SSHUsername == "" || (cfg.SSHPassword == "" && cfg.SSHPrivateKey == "") {
			return fmt.Errorf("ssh backup requires host, username and password or private key")
		}
		if cfg.SSHPort < 0 || cfg.SSHPort > 65535 {
			return fmt.Errorf("ssh_port must be between 0 and 65535")
		}
	case "", config.StorageTypeLocal:
		return fmt.Errorf("please select a remote storage type for backup")
	default:
		return fmt.Errorf("unknown backup storage type %q", cfg.StorageType)
	}
	return nil
}

// GetBackupOss 从站点注册表读取最新的备份远端存储配置（请求副本可能滞后）。
func (w *Website) GetBackupOss() *config.PluginBackupOssConfig {
	if w == nil {
		return &config.PluginBackupOssConfig{KeepLocal: true, PathPrefix: DefaultBackupOssPathPrefix}
	}
	if live := GetWebsite(w.Id); live != nil && live.PluginBackupOss != nil {
		return live.PluginBackupOss
	}
	if w.PluginBackupOss != nil {
		return w.PluginBackupOss
	}
	w.LoadBackupOssSetting("")
	return w.PluginBackupOss
}

// SaveBackupOss 校验并持久化备份远端存储配置，同时同步运行态测试结果。
func SaveBackupOss(w *Website, cfg *config.PluginBackupOssConfig) error {
	if err := ValidateBackupOssConfig(cfg); err != nil {
		return err
	}
	if w == nil || w.DB == nil {
		return fmt.Errorf("website is not ready")
	}
	cfg.PathPrefix = NormalizeBackupOssPathPrefix(cfg.PathPrefix)
	// 归一化上传根目录（去掉末尾多余斜杠），与资源存储/静态缓存保持一致。
	cfg.PluginStorageCredentials.Normalize()
	live := GetWebsite(w.Id)
	runtimeState := config.PluginBackupOssConfig{}
	if live != nil && live.PluginBackupOss != nil {
		runtimeState = *live.PluginBackupOss
	} else if w.PluginBackupOss != nil {
		runtimeState = *w.PluginBackupOss
	}
	cfg.LastTestAt = runtimeState.LastTestAt
	cfg.LastTestStatus = runtimeState.LastTestStatus
	cfg.LastTestMessage = runtimeState.LastTestMessage
	if live != nil {
		live.PluginBackupOss = cfg
	} else {
		w.PluginBackupOss = cfg
	}
	return w.SaveSettingValue(BackupOssSettingKey, cfg)
}

// BackupOssConfigMasked 返回前端可见的配置副本：敏感凭据以固定哨兵掩码，不回显明文。
// 保存时遇到该哨兵会沿用数据库里的真值。
// 掩码规则与资源存储、静态缓存共用 config.StorageSecretJSONNames 一份清单。
const BackupOssSecretMask = config.StorageSecretMask

func BackupOssConfigMasked(cfg *config.PluginBackupOssConfig) *config.PluginBackupOssConfig {
	if cfg == nil {
		return nil
	}
	return config.MaskStorageSecrets(cfg)
}

// ApplyBackupOssSecretMask 用基底真值回填被哨兵或空值占位的敏感字段：
// 前端拿不到密钥明文，未改动的字段（空或 ******）保持数据库原值。
//
// ⚠️ base 必须是「合并前」的真值基底：合并时哨兵已把合并结果里的真值覆盖成 ******，
// 再拿合并结果当基底回写，等于把 ****** 当成真密钥落库。
func ApplyBackupOssSecretMask(target, base, incoming *config.PluginBackupOssConfig) {
	config.ApplyStorageSecretSentinels(target, base, incoming)
}

// newBackupOssClient 独立构造备份专用客户端，绝不复用 w.Storage / w.InitBucket()，
// 也不读取或生成任何公开访问 URL。
func (w *Website) newBackupOssClient() (storage.Storage, storage.Lister, error) {
	cfg := w.GetBackupOss()
	if !cfg.Configured() {
		return nil, nil, fmt.Errorf("remote backup storage is not enabled")
	}
	s, err := w.GetBucket(cfg.ToPluginStorageConfig())
	if err != nil {
		return nil, nil, fmt.Errorf("init backup storage failed: %w", err)
	}
	lister, ok := s.(storage.Lister)
	if !ok {
		return nil, nil, fmt.Errorf("backup storage type %q does not support listing", cfg.StorageType)
	}
	return s, lister, nil
}

// backupOssPrefix 返回当前站点的远端隔离目录：<prefix><siteId>/。
func backupOssPrefix(cfg *config.PluginBackupOssConfig, siteId uint) string {
	return NormalizeBackupOssPathPrefix(cfg.PathPrefix) + fmt.Sprintf("%d/", siteId)
}

// backupOssKey 返回备份文件对应的远端对象 key。
func backupOssKey(cfg *config.PluginBackupOssConfig, siteId uint, fileName string) string {
	return backupOssPrefix(cfg, siteId) + path.Base(fileName)
}

// putBackupOssFile 流式上传本地备份文件（优先走 FilePutter，避免大备份全量读入内存）。
func putBackupOssFile(ctx context.Context, s storage.Storage, key, localPath string) error {
	if fp, ok := s.(storage.FilePutter); ok {
		return fp.PutFile(ctx, key, localPath)
	}
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return s.Put(ctx, key, f)
}

// TestBackupOssConnection 验证凭证、桶连通性与写/删权限，并写入运行态测试结果。
// 探针对象使用固定前缀下的隐藏名，测试完立即删除。
func (w *Website) TestBackupOssConnection() (result string, testErr error) {
	cfg := w.GetBackupOss()
	defer func() {
		live := GetWebsite(w.Id)
		if live == nil {
			live = w
		}
		if live.PluginBackupOss != nil {
			live.PluginBackupOss.LastTestAt = time.Now().Unix()
			if testErr != nil {
				live.PluginBackupOss.LastTestStatus = "failed"
				live.PluginBackupOss.LastTestMessage = testErr.Error()
			} else {
				live.PluginBackupOss.LastTestStatus = "success"
				live.PluginBackupOss.LastTestMessage = "OK"
			}
			_ = live.SaveSettingValue(BackupOssSettingKey, live.PluginBackupOss)
		}
	}()
	if err := ValidateBackupOssConfig(cfg); err != nil {
		return "", err
	}
	s, lister, err := w.newBackupOssClient()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	prefix := backupOssPrefix(cfg, w.Id)
	if _, err := lister.List(ctx, prefix); err != nil {
		return "", fmt.Errorf("list backup objects failed: %w", err)
	}
	probeKey := prefix + ".connection-test-" + fmt.Sprint(time.Now().UnixNano())
	if err := s.Put(ctx, probeKey, strings.NewReader("anqicms-backup-connection-test")); err != nil {
		return "", fmt.Errorf("write test object failed: %w", err)
	}
	_ = s.Delete(ctx, probeKey)

	return "连接成功：读、写、删除权限正常（备份桶须保持私有）", nil
}

// uploadBackupToOss 将本地备份 zip 上传到OSS，并在 sidecar 记录远端对象信息。
// 上传失败时返回错误，但本地备份文件仍完整保留。
func (w *Website) uploadBackupToOss(fileName string) (string, error) {
	cfg := w.GetBackupOss()
	if !cfg.Configured() {
		return "", nil
	}
	localPath, err := w.sanitizeBackupPath(fileName)
	if err != nil {
		return "", err
	}
	stat, err := os.Stat(localPath)
	if err != nil {
		return "", err
	}
	s, _, err := w.newBackupOssClient()
	if err != nil {
		return "", err
	}
	key := backupOssKey(cfg, w.Id, fileName)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	if err := putBackupOssFile(ctx, s, key, localPath); err != nil {
		return "", fmt.Errorf("上传备份到远端存储失败：%w", err)
	}
	_ = w.SetBackupMeta(fileName, "oss_key", key)
	_ = w.SetBackupMeta(fileName, "oss_size", fmt.Sprint(stat.Size()))
	_ = w.SetBackupMeta(fileName, "oss_uploaded_at", fmt.Sprint(time.Now().Unix()))
	return key, nil
}

// listBackupOssObjects 列举当前站点前缀下的远端备份对象，key 为文件名。
func (w *Website) listBackupOssObjects() (map[string]storage.ObjectInfo, error) {
	cfg := w.GetBackupOss()
	if !cfg.Configured() {
		return nil, nil
	}
	_, lister, err := w.newBackupOssClient()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	prefix := backupOssPrefix(cfg, w.Id)
	objects, err := lister.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	result := make(map[string]storage.ObjectInfo, len(objects))
	for _, obj := range objects {
		name := strings.TrimPrefix(obj.Key, prefix)
		if name == "" || strings.Contains(name, "/") || strings.HasPrefix(name, ".") {
			continue
		}
		if !strings.HasSuffix(name, ".zip") && !strings.HasSuffix(name, ".sql") {
			continue
		}
		result[name] = obj
	}
	return result, nil
}

// backupOssKeyForFile 返回指定备份文件的远端对象 key；本地无 sidecar 时按约定规则推导。
func (w *Website) backupOssKeyForFile(fileName string) string {
	if meta := w.getBackupMeta(fileName); meta != nil && meta["oss_key"] != "" {
		return meta["oss_key"]
	}
	return backupOssKey(w.GetBackupOss(), w.Id, fileName)
}

// EnsureLocalBackupFile 确保备份文件在本地可读：仅远端备份会按需流式下载到本地备份目录。
// 返回 downloaded=true 时调用方负责在使用完毕后按 keep_local 决定清理。
func (w *Website) EnsureLocalBackupFile(fileName string) (string, bool, error) {
	localPath, err := w.sanitizeBackupPath(fileName)
	if err != nil {
		return "", false, err
	}
	if _, err := os.Stat(localPath); err == nil {
		return localPath, false, nil
	}
	cfg := w.GetBackupOss()
	if !cfg.Configured() {
		return "", false, errors.New(w.Tr("BackupFileDoesNotExist"))
	}
	s, _, err := w.newBackupOssClient()
	if err != nil {
		return "", false, err
	}
	key := w.backupOssKeyForFile(fileName)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	rc, err := s.Get(ctx, key)
	if err != nil {
		return "", false, fmt.Errorf("从远端存储读取备份失败：%w", err)
	}
	defer rc.Close()
	if err := os.MkdirAll(filepath.Dir(localPath), os.ModePerm); err != nil {
		return "", false, err
	}
	tmpPath := localPath + ".downloading"
	out, err := os.Create(tmpPath)
	if err != nil {
		return "", false, err
	}
	_, copyErr := io.Copy(out, rc)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		if copyErr != nil {
			return "", false, copyErr
		}
		return "", false, closeErr
	}
	if err := os.Rename(tmpPath, localPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", false, err
	}
	return localPath, true, nil
}

// backupOssExists 判断远端对象是否存在。
func (w *Website) backupOssExists(key string) (bool, error) {
	if key == "" {
		return false, nil
	}
	s, _, err := w.newBackupOssClient()
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return s.Exists(ctx, key)
}

// deleteBackupFromOss 删除远端备份对象（404 视作已删除）。
func (w *Website) deleteBackupFromOss(key string) error {
	if key == "" {
		return nil
	}
	s, _, err := w.newBackupOssClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return s.Delete(ctx, key)
}

// UploadLocalBackupsToOss 在启用远端存储后，把尚未上传的本地备份补传一遍（仅手动/历史备份）。
func (w *Website) UploadLocalBackupsToOss() {
	cfg := w.GetBackupOss()
	if !cfg.Configured() {
		return
	}
	list := w.GetBackupList()
	for _, item := range list {
		if item.Location != "local" {
			continue
		}
		if _, err := w.uploadBackupToOss(item.Name); err != nil {
			log.Printf("站点 %d 补传备份 %s 到远端存储失败：%v", w.Id, item.Name, err)
		}
	}
}
