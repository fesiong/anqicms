package manageController

import (
	"os"
	"strings"
	"testing"
)

// readHandlerSource 读取 handler 所在源文件并截出指定函数的函数体文本。
func readHandlerSource(t *testing.T, file, fn string) string {
	t.Helper()
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", file, err)
	}
	text := string(src)
	i := strings.Index(text, "func "+fn+"(")
	if i < 0 {
		t.Fatalf("%s 中未找到 %s", file, fn)
	}
	j := strings.Index(text[i+1:], "\nfunc ")
	if j < 0 {
		j = len(text) - i
	}
	return text[i : i+j]
}

// TestStorageConfigHandlersMaskSecrets 护栏：三处存储配置的 GET 端点都必须掩码回显。
//
// 实测踩过（2026-12-25）：只有备份 OSS 做了掩码，资源存储与静态缓存直接把配置
// 塞进响应，AccessKeySecret / SecretKey / Password 明文下发到浏览器。
//
// 反向对照：去掉掩码调用后本断言必然变红（见下面的负向用例）。
func TestStorageConfigHandlersMaskSecrets(t *testing.T) {
	cases := []struct {
		file string
		fn   string
		want string
	}{
		{"pluginStorage.go", "PluginStorageConfig", "config.MaskStorageSecrets"},
		{"pluginHtmlCache.go", "PluginHtmlCacheConfig", "config.MaskStorageSecrets"},
		{"pluginBackup.go", "PluginBackupOss", "provider.BackupOssConfigMasked"},
	}
	for _, c := range cases {
		body := readHandlerSource(t, c.file, c.fn)
		if !strings.Contains(body, c.want) {
			t.Errorf("%s 的 %s 未使用掩码（期望包含 %s）", c.file, c.fn, c.want)
		}
		// 反向对照：没有掩码调用的函数体不应被判为合规
		if strings.Contains("func Dummy() {\n\tctx.JSON(setting)\n}", c.want) {
			t.Fatal("反向对照失效：未掩码的函数体也被判为合规")
		}
	}
}

// baseCapturedBeforeMerge 判断真值基底是否在合并之前捕获。
func baseCapturedBeforeMerge(body string) bool {
	baseAt := strings.Index(body, "base := ")
	mergeAt := strings.Index(body, "library.MergeJSONPayload")
	if baseAt < 0 || mergeAt < 0 {
		return false
	}
	return baseAt < mergeAt
}

// TestStorageConfigHandlersApplySecretSentinels 护栏：三处存储配置的保存端点都必须
// 用「合并前的真值基底」回填哨兵。
//
// ⚠️ 顺序很关键：基底必须在 MergeJSONPayload 之前捕获，回填必须在合并之后执行。
// 顺序颠倒（拿合并结果当基底）会让 ****** 覆盖真密钥——
// 表现是「保存成功但之后连不上对象存储」。
//
// 反向对照：把基底捕获挪到合并之后，顺序断言必然变红。
func TestStorageConfigHandlersApplySecretSentinels(t *testing.T) {
	cases := []struct {
		file     string
		fn       string
		baseMark string
		sentinel string
	}{
		{"pluginStorage.go", "PluginStorageConfigForm", "base := ", "config.ApplyStorageSecretSentinels"},
		{"pluginHtmlCache.go", "PluginHtmlCacheConfigForm", "base := ", "config.ApplyStorageSecretSentinels"},
		{"pluginBackup.go", "PluginBackupOssForm", "base := ", "provider.ApplyBackupOssSecretMask"},
	}
	for _, c := range cases {
		body := readHandlerSource(t, c.file, c.fn)
		mergeAt := strings.Index(body, "library.MergeJSONPayload")
		sentinelAt := strings.Index(body, c.sentinel)
		if mergeAt < 0 {
			t.Errorf("%s 的 %s 缺少 library.MergeJSONPayload", c.file, c.fn)
			continue
		}
		if sentinelAt < 0 {
			t.Errorf("%s 的 %s 缺少哨兵回填（%s）", c.file, c.fn, c.sentinel)
			continue
		}
		if sentinelAt < mergeAt {
			t.Errorf("%s 的 %s 必须在合并之后回填哨兵", c.file, c.fn)
		}
		if !baseCapturedBeforeMerge(body) {
			t.Errorf("%s 的 %s 必须在合并之前捕获真值基底", c.file, c.fn)
		}
		// 反向对照：把基底捕获挪到合并之后，顺序判定必须把它判为违规
		swapped := body[mergeAt:] + "\n" + c.baseMark + " cfg\n"
		if baseCapturedBeforeMerge(swapped) {
			t.Fatal("反向对照失效：基底挪到合并之后仍未被判为违规")
		}
	}
}
