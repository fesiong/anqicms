package storage

import (
	"context"
	"io"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"kandaoni.com/anqicms/config"
)

type AliyunStorage struct {
	client *oss.Bucket
}

func NewAliyunStorage(cfg *config.PluginStorageConfig) (*AliyunStorage, error) {
	client, err := oss.New(cfg.AliyunEndpoint, cfg.AliyunAccessKeyId, cfg.AliyunAccessKeySecret)
	if err != nil {
		return nil, err
	}

	bucket, err := client.Bucket(cfg.AliyunBucketName)
	if err != nil {
		return nil, err
	}

	return &AliyunStorage{
		client: bucket,
	}, nil
}

func (s *AliyunStorage) Put(ctx context.Context, key string, r io.Reader) error {
	err := s.client.PutObject(key, r)
	if err != nil {
		return err
	}

	return nil
}

func (s *AliyunStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	reader, err := s.client.GetObject(key)
	if err != nil {
		return nil, err
	}

	return reader, nil
}

func (s *AliyunStorage) Delete(ctx context.Context, key string) error {
	err := s.client.DeleteObject(key)

	return err
}

func (s *AliyunStorage) Exists(ctx context.Context, key string) (bool, error) {
	exist, err := s.client.IsObjectExist(key)

	return exist, err
}

func (s *AliyunStorage) Move(ctx context.Context, src, dest string) error {
	_, err := s.client.CopyObject(src, dest)
	if err != nil {
		return err
	}

	return s.Delete(ctx, src)
}

// List 按前缀列举对象，供备份列表与保留清理使用。
func (s *AliyunStorage) List(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	var result []ObjectInfo
	marker := ""
	for {
		opts := []oss.Option{oss.Prefix(prefix), oss.MaxKeys(1000)}
		if marker != "" {
			opts = append(opts, oss.Marker(marker))
		}
		res, err := s.client.ListObjects(opts...)
		if err != nil {
			return nil, err
		}
		for _, obj := range res.Objects {
			result = append(result, ObjectInfo{Key: obj.Key, Size: obj.Size, ModTime: obj.LastModified})
		}
		if !res.IsTruncated || res.NextMarker == "" {
			break
		}
		marker = res.NextMarker
	}
	return result, nil
}

var _ Lister = (*AliyunStorage)(nil)
