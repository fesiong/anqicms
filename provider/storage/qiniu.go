package storage

import (
	"bytes"
	"context"
	"io"
	"mime"
	"path"
	"time"

	"github.com/qiniu/go-sdk/v7/auth/qbox"
	storage2 "github.com/qiniu/go-sdk/v7/storage"
	"github.com/qiniu/go-sdk/v7/storagev2/downloader"
	"github.com/qiniu/go-sdk/v7/storagev2/http_client"
	"github.com/qiniu/go-sdk/v7/storagev2/objects"
	"kandaoni.com/anqicms/config"
)

type QiniuStorage struct {
	token  string
	cfg    *config.PluginStorageConfig
	client *qbox.Mac
}

func NewQiniuStorage(cfg *config.PluginStorageConfig) (*QiniuStorage, error) {
	mac := qbox.NewMac(cfg.QiniuAccessKey, cfg.QiniuSecretKey)

	return &QiniuStorage{
		client: mac,
		cfg:    cfg,
	}, nil
}

func (s *QiniuStorage) Put(ctx context.Context, key string, r io.Reader) error {
	putPolicy := storage2.PutPolicy{
		Scope: s.cfg.QiniuBucket + ":" + key,
	}
	upToken := putPolicy.UploadToken(s.client)

	cfg := storage2.Config{}
	// 是否使用https域名
	//cfg.UseHTTPS = true
	// 上传是否使用CDN上传加速
	cfg.UseCdnDomains = false
	region, _ := storage2.GetRegionByID(storage2.RegionID(s.cfg.QiniuRegion))
	cfg.Zone = &region

	formUploader := storage2.NewFormUploader(&cfg)
	ret := storage2.PutRet{}
	putExtra := storage2.PutExtra{
		MimeType: mime.TypeByExtension(path.Ext(key)),
	}
	err := formUploader.Put(context.Background(), &ret, upToken, key, r, -1, &putExtra)
	if err != nil {
		return err
	}
	return nil
}

func (s *QiniuStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	urlsProvider := downloader.SignURLsProvider(downloader.NewDefaultSrcURLsProvider(s.client.AccessKey, nil), downloader.NewCredentialsSigner(s.client), nil)
	r := bytes.NewBuffer(nil)
	downloadManager := downloader.NewDownloadManager(&downloader.DownloadManagerOptions{})
	_, err := downloadManager.DownloadToWriter(context.Background(), key, r, &downloader.ObjectOptions{
		GenerateOptions:      downloader.GenerateOptions{BucketName: s.cfg.QiniuBucket},
		DownloadURLsProvider: urlsProvider,
	})
	if err != nil {
		return nil, err
	}
	return io.NopCloser(r), err
}

func (s *QiniuStorage) Delete(ctx context.Context, key string) error {
	objectsManager := objects.NewObjectsManager(&objects.ObjectsManagerOptions{
		Options: http_client.Options{Credentials: s.client},
	})
	bucket := objectsManager.Bucket(s.cfg.QiniuBucket)
	err := bucket.Object(key).Delete().Call(context.Background())
	if err != nil {
		return err
	}
	return nil
}

func (s *QiniuStorage) Exists(ctx context.Context, key string) (bool, error) {
	objectsManager := objects.NewObjectsManager(&objects.ObjectsManagerOptions{
		Options: http_client.Options{Credentials: s.client},
	})
	bucket := objectsManager.Bucket(s.cfg.QiniuBucket)
	_, err := bucket.Object(key).Stat().Call(context.Background())
	if err != nil {
		return false, err
	}

	return true, nil
}

func (s *QiniuStorage) Move(ctx context.Context, src, dest string) error {
	objectsManager := objects.NewObjectsManager(&objects.ObjectsManagerOptions{
		Options: http_client.Options{Credentials: s.client},
	})
	bucket := objectsManager.Bucket(s.cfg.QiniuBucket)
	err := bucket.Object(src).MoveTo(s.cfg.QiniuBucket, dest).Call(context.Background())
	if err != nil {
		return err
	}

	return nil
}

// PutFile 直接从本地文件流式上传，避免大备份全量读入内存。
func (s *QiniuStorage) PutFile(ctx context.Context, key, filePath string) error {
	putPolicy := storage2.PutPolicy{Scope: s.cfg.QiniuBucket + ":" + key}
	upToken := putPolicy.UploadToken(s.client)
	cfg := storage2.Config{}
	region, _ := storage2.GetRegionByID(storage2.RegionID(s.cfg.QiniuRegion))
	cfg.Zone = &region
	formUploader := storage2.NewFormUploader(&cfg)
	return formUploader.PutFile(ctx, &storage2.PutRet{}, upToken, key, filePath, &storage2.PutExtra{
		MimeType: mime.TypeByExtension(path.Ext(key)),
	})
}

// List 按前缀列举对象，供备份列表与保留清理使用。
func (s *QiniuStorage) List(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	cfg := storage2.Config{}
	region, _ := storage2.GetRegionByID(storage2.RegionID(s.cfg.QiniuRegion))
	cfg.Zone = &region
	mgr := storage2.NewBucketManager(s.client, &cfg)
	var result []ObjectInfo
	marker := ""
	for {
		entries, _, nextMarker, hasNext, err := mgr.ListFiles(s.cfg.QiniuBucket, prefix, "", marker, 1000)
		if err != nil {
			return nil, err
		}
		for _, item := range entries {
			// PutTime 单位为 100 纳秒
			modTime := time.Unix(0, item.PutTime*100).UTC()
			result = append(result, ObjectInfo{Key: item.Key, Size: item.Fsize, ModTime: modTime})
		}
		if !hasNext || nextMarker == "" {
			break
		}
		marker = nextMarker
	}
	return result, nil
}

var _ Lister = (*QiniuStorage)(nil)
var _ FilePutter = (*QiniuStorage)(nil)
