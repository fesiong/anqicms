package storage

import (
	"context"
	"io"
	"time"
)

type Storage interface {
	Put(ctx context.Context, key string, r io.Reader) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
	Exists(ctx context.Context, key string) (bool, error)
	Move(ctx context.Context, src, dest string) error
}

// ObjectInfo 是远端对象列表中的一项，用于备份列表合并与保留清理。
type ObjectInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// Lister 提供按前缀列举对象的能力（仅备份私有存储需要，公开资源存储不强制实现）。
type Lister interface {
	List(ctx context.Context, prefix string) ([]ObjectInfo, error)
}

// FilePutter 直接从本地文件流式上传，避免大备份被全量读入内存。
type FilePutter interface {
	PutFile(ctx context.Context, key, filePath string) error
}
