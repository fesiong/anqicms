//go:build !windows

package provider

import "syscall"

// diskFreeBytes 返回目录所在文件系统的可用字节（非 root 用户可用的 Bavail）。
func diskFreeBytes(dir string) (int64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}
