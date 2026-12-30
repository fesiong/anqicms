package provider

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// ArchivePreviewTokenParam 是草稿预览链接上的签名令牌参数名。
const ArchivePreviewTokenParam = "preview_token"

// SignArchivePreviewToken 为某篇未发布草稿签发预览令牌。
//
// 令牌 = HMAC-SHA256(TokenSecret, "<id>:<urlToken>")，只能由站点服务端签发：
// 后台文章列表 / 详情与 MCP 返回的草稿预览链接里会带上它。
// 旧实现只凭客户端任意非空的 ?preview=true 就读取 archive_drafts，且把
// 「拒绝蜘蛛」的判断写反了；现在预览页只认服务端签发的令牌，令牌还绑定
// 草稿 id 与 urlToken，换一篇草稿或改标题（urlToken 变化）都会失效。
func (w *Website) SignArchivePreviewToken(archiveId int64, urlToken string) string {
	if w == nil || w.TokenSecret == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(w.TokenSecret+"-archive-preview-token"))
	_, _ = fmt.Fprintf(mac, "%d:%s", archiveId, urlToken)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyArchivePreviewToken 校验草稿预览令牌。
// 空令牌、空密钥、被篡改或属于其它草稿的令牌一律返回 false（fail closed）。
func (w *Website) VerifyArchivePreviewToken(archiveId int64, urlToken, token string) bool {
	if w == nil || w.TokenSecret == "" || token == "" {
		return false
	}
	expected := w.SignArchivePreviewToken(archiveId, urlToken)
	if expected == "" {
		return false
	}
	return hmac.Equal([]byte(strings.ToLower(strings.TrimSpace(token))), []byte(expected))
}

// BuildArchivePreviewLink 在草稿链接上追加 preview=true 与签名令牌。
// 已经带过令牌时原样返回；只有 preview=true 没有令牌时补上令牌，避免重复拼接。
func (w *Website) BuildArchivePreviewLink(link string, archiveId int64, urlToken string) string {
	if link == "" {
		return link
	}
	if archiveId <= 0 {
		return link
	}
	if strings.Contains(link, ArchivePreviewTokenParam+"=") {
		return link
	}
	token := w.SignArchivePreviewToken(archiveId, urlToken)
	if token == "" {
		return link
	}
	sep := "?"
	if strings.Contains(link, "?") {
		sep = "&"
	}
	if strings.Contains(link, "preview=") {
		return link + sep + ArchivePreviewTokenParam + "=" + token
	}
	return link + sep + "preview=true&" + ArchivePreviewTokenParam + "=" + token
}
