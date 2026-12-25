package storage

import (
	"bytes"
	"context"
	"io"
	"mime"
	"path"
	"strings"

	"github.com/upyun/go-sdk/v3/upyun"
	"kandaoni.com/anqicms/config"
)

type UpyunStorage struct {
	client *upyun.UpYun
}

func NewUpyunStorage(cfg *config.PluginStorageConfig) (*UpyunStorage, error) {
	up := upyun.NewUpYun(&upyun.UpYunConfig{
		Bucket:   cfg.UpyunBucket,
		Operator: cfg.UpyunOperator,
		Password: cfg.UpyunPassword,
	})

	return &UpyunStorage{
		client: up,
	}, nil
}

func (s *UpyunStorage) Put(ctx context.Context, key string, r io.Reader) error {
	contentType := mime.TypeByExtension(path.Ext(key))
	headers := map[string]string{}
	if contentType != "" {
		headers["Content-Type"] = contentType
	}
	err := s.client.Put(&upyun.PutObjectConfig{
		Path:    key,
		Reader:  r,
		Headers: headers,
	})

	if err != nil {
		return err
	}

	return nil
}

func (s *UpyunStorage) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	r := bytes.NewBuffer(nil)
	_, err := s.client.Get(&upyun.GetObjectConfig{
		Path:   key,
		Writer: r,
	})
	if err != nil {
		return nil, err
	}

	return io.NopCloser(r), nil
}

func (s *UpyunStorage) Delete(ctx context.Context, key string) error {
	err := s.client.Delete(&upyun.DeleteObjectConfig{
		Path: key,
	})

	return err
}

func (s *UpyunStorage) Exists(ctx context.Context, key string) (bool, error) {
	info, err := s.client.GetInfo(key)
	if err != nil {
		return false, err
	}

	if info != nil {
		return true, nil
	}
	return false, nil
}

func (s *UpyunStorage) Move(ctx context.Context, src, dest string) error {
	return s.client.Move(&upyun.MoveObjectConfig{
		SrcPath:  src,
		DestPath: dest,
	})
}

// List 按前缀列举对象，供备份列表与保留清理使用。
func (s *UpyunStorage) List(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	dir := "/" + strings.Trim(prefix, "/")
	if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}
	var result []ObjectInfo
	iter := ""
	seenIters := map[string]bool{}
	for {
		files, nextIter, err := s.client.ListObjects(&upyun.ListObjectsConfig{
			Path:  dir,
			Iter:  iter,
			Limit: 1000,
		})
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if f.IsDir {
				continue
			}
			key := strings.TrimLeft(prefix, "/") + f.Name
			result = append(result, ObjectInfo{Key: key, Size: f.Size, ModTime: f.Time})
		}
		if nextIter == "" || seenIters[nextIter] {
			break
		}
		seenIters[nextIter] = true
		iter = nextIter
	}
	return result, nil
}

var _ Lister = (*UpyunStorage)(nil)
