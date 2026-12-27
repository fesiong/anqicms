package library

import (
	"path/filepath"
	"strings"
)

// SafeArchivePath 把压缩包条目名拼到 root 目录下，并保证结果不越出 root。
//
// 条目名由上传者 / 迁移来源站点 / 下载源控制，含 ../ 时直接拼到 root 上会写到
// root 之外（Zip Slip，任意文件写）。这里对越界条目一律拒绝（ok=false），
// 由调用方跳过该条目，而不是把它「纠正」到 root 内的某个名字——
// 静默改名会让调用方以为文件已按原名导入。
//
// 判定用 root + 分隔符做前缀比较：这样同前缀的兄弟目录（../public-evil/）
// 也会被拒（它不匹配 root + "/"），而 root 自身（条目名为空或 "."）同样被拒。
//
// 与 provider 里的模板包导入用的是同一套判定，只是语义不同：
// joinArchivePath 是把 ../ 收敛到 root 内（文件仍会被写，名字被改），
// 这里是直接拒绝（条目被跳过）。
func SafeArchivePath(root, rel string) (string, bool) {
	root = filepath.Clean(root)
	if root == "" || root == "." {
		return "", false
	}
	// zip 规范里条目名用 "/" 分隔，但 Windows 打包的包可能带 "\"；
	// 不归一的话在 Windows 上会被当成普通字符，拼出来的路径不越界但名字是错的。
	rel = strings.ReplaceAll(rel, "\\", "/")
	// filepath.Join 会 Clean 掉中间的 "." 和 ".."，越界的条目在这里就已经变成
	// root 之外的绝对路径了。
	joined := filepath.Join(root, filepath.FromSlash(rel))
	if joined == root {
		return "", false
	}
	if !strings.HasPrefix(joined, root+string(filepath.Separator)) {
		return "", false
	}
	return joined, true
}
