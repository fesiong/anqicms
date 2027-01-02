package provider

import (
	"crypto/md5"
	"fmt"
	"mime/multipart"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// 显式 alt 优先于文件名推导出的名称（落库到 attachments.file_name，即附件 ALT）。
func TestResolveAttachmentDisplayNamePrefersExplicitAlt(t *testing.T) {
	if got := resolveAttachmentDisplayName("product-photo", "产品主图"); got != "产品主图" {
		t.Fatalf("显式 alt 未生效，得到 %q", got)
	}
	// 反向对照：未传 alt 时仍沿用原逻辑，不能把已有名称清空。
	if got := resolveAttachmentDisplayName("product-photo", ""); got != "product-photo" {
		t.Fatalf("未传 alt 时应沿用原名，得到 %q", got)
	}
}

// 显式 alt 需要清理空白并按 file_name 列宽（250 rune）截断，
// 确保去重/替换分支的 UpdateColumn 路径也不会写出超长或带换行的值。
func TestNormalizeAttachmentAlt(t *testing.T) {
	if got := normalizeAttachmentAlt("  产品\n主图\t 示例  "); got != "产品 主图 示例" {
		t.Fatalf("空白未归一化，得到 %q", got)
	}
	if got := normalizeAttachmentAlt("   \n\t "); got != "" {
		t.Fatalf("纯空白应归一为空串，得到 %q", got)
	}
	long := strings.Repeat("图", 300)
	got := normalizeAttachmentAlt(long)
	if n := len([]rune(got)); n != 250 {
		t.Fatalf("超长 alt 应截断到 250 rune，得到 %d", n)
	}
}

// 上传时显式指定的 alt 必须真正落到去重早返回分支的库里（该分支此前直接 return，
// 不会走后续 Save），并同步回返回值里的 ALT。
func TestAttachmentUploadDuplicateProcessedVideoAppliesExplicitAlt(t *testing.T) {
	w, d, _, file := newVideoReplacementFixture(t, nil)
	d.duplicate = true
	const currentLocation = "video/3/7/9/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.m3u8"
	d.attachmentLocation = currentLocation
	d.attachmentMD5 = fmt.Sprintf("%x", md5.Sum([]byte("new source")))
	store := w.Storage.(*videoTestStorage)
	store.data = map[string][]byte{currentLocation: []byte("processed playback")}
	w.Content = &config.ContentConfig{Video: config.VideoProcessingConfig{
		Enabled: 0,
		Format:  config.VideoFormatMP4,
	}}

	got, err := w.AttachmentUpload(file, &multipart.FileHeader{
		Filename: "duplicate.mp4",
		Size:     int64(len("new source")),
	}, 0, 0, 1, "  产品主图\n示例 ")
	if err != nil {
		t.Fatal(err)
	}
	if got.FileName != "产品主图 示例" || got.Alt != "产品主图 示例" {
		t.Fatalf("显式 alt 未生效: file_name=%q alt=%q", got.FileName, got.Alt)
	}
	if d.attachmentUpdates != 1 {
		t.Fatalf("显式 alt 应写库一次，实际 attachmentUpdates=%d", d.attachmentUpdates)
	}
	if got.FileLocation != currentLocation || got.IsImage != 2 {
		t.Fatalf("去重命中结果被改变: location=%q is_image=%d", got.FileLocation, got.IsImage)
	}

	// 反向对照：不传 alt 时早返回分支不得多写库（保持原行为）。
	w2, d2, _, file2 := newVideoReplacementFixture(t, nil)
	d2.duplicate = true
	d2.attachmentLocation = currentLocation
	d2.attachmentMD5 = fmt.Sprintf("%x", md5.Sum([]byte("new source")))
	store2 := w2.Storage.(*videoTestStorage)
	store2.data = map[string][]byte{currentLocation: []byte("processed playback")}
	w2.Content = &config.ContentConfig{Video: config.VideoProcessingConfig{
		Enabled: 0,
		Format:  config.VideoFormatMP4,
	}}
	if _, err := w2.AttachmentUpload(file2, &multipart.FileHeader{
		Filename: "duplicate.mp4",
		Size:     int64(len("new source")),
	}, 0, 0, 1, ""); err != nil {
		t.Fatal(err)
	}
	if d2.attachmentUpdates != 0 {
		t.Fatalf("未传 alt 不应写库，实际 attachmentUpdates=%d", d2.attachmentUpdates)
	}
}
