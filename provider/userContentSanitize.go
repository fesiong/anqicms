package provider

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// 会员投稿正文清洗。
//
// 前台投稿的内容会进入后台编辑器（默认富文本编辑器把 iframe 渲染成真实节点）、
// 回收站预览（dangerouslySetInnerHTML）以及前台模板，属于不可信输入。
// 后台站长自己保存的内容可以带统计脚本，但会员投稿不行。
//
// 只做与主动内容相关的裁剪，不改动正常排版；未命中的 token 按原始字节输出，
// 避免重排合法 HTML / Markdown。

// memberDroppedTags 是会员正文里会被整段丢弃的元素。
//
// svg / math 也会把解析器切入外来内容：其中的 <style> 在浏览器里不是 HTML
// rawtext 元素，而 tokenizer 只按标签名就进入 rawtext，会把 <img onerror>
// 之类的标记当文本原样放行；SVG <title> 还是 HTML 集成点。会员正文不需要
// 内联 SVG/MathML，直接整段丢弃。
var memberDroppedTags = map[string]bool{
	"script": true,
	"object": true,
	"embed":  true,
	"applet": true,
	"base":   true,
	"meta":   true,
	"link":   true,
	"svg":    true,
	"math":   true,
}

// memberURLAttrs 是可能触发导航或资源加载的属性，需要做协议检查。
var memberURLAttrs = map[string]bool{
	"href":       true,
	"src":        true,
	"action":     true,
	"formaction": true,
	"poster":     true,
	"background": true,
	"cite":       true,
	"data":       true,
	"xlink:href": true,
	"srcset":     true,
	"longdesc":   true,
	"manifest":   true,
}

// SanitizeMemberHTML 清洗普通会员提交的正文 HTML。
//
// 先走逐 token 过滤以保持正常内容的原始字节（Markdown 与手写 HTML 不被重排），
// 再用完整 HTML5 解析器复核结果：tokenizer 不跟踪树构建状态（外来内容的
// 命名空间与 HTML 集成点等）会与浏览器产生分歧，复核不通过时退回 DOM 清洗
// 并重新序列化，宁可失去原格式也不放行主动内容。
func SanitizeMemberHTML(input string) string {
	if input == "" {
		return input
	}

	out := sanitizeMemberHTMLTokens(input)
	if isSafeMemberHTMLFragment(out) {
		return out
	}
	return sanitizeMemberHTMLByDOM(input)
}

func sanitizeMemberHTMLTokens(input string) string {
	z := html.NewTokenizer(strings.NewReader(input))
	var b strings.Builder
	b.Grow(len(input))
	dropTag := ""
	dropDepth := 0

	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return b.String()
		}

		if dropTag != "" {
			switch tt {
			case html.StartTagToken, html.SelfClosingTagToken:
				// 普通元素的同名开标签（含自闭合写法）在浏览器里都要等对应结束标签。
				// rawtext 元素（script/iframe）内部不会再产生标签 token，
				// 但自闭合写法同样会进入 rawtext 状态，所以入口处也必须进入丢弃状态。
				tok := z.Token()
				if tok.Data == dropTag {
					dropDepth++
				}
			case html.EndTagToken:
				tok := z.Token()
				if tok.Data == dropTag {
					dropDepth--
					if dropDepth <= 0 {
						dropTag = ""
						dropDepth = 0
					}
				}
			}
			continue
		}

		switch tt {
		case html.TextToken, html.CommentToken, html.DoctypeToken:
			b.Write(z.Raw())
		case html.StartTagToken, html.SelfClosingTagToken:
			raw := append([]byte(nil), z.Raw()...)
			tok := z.Token()
			tag := tok.Data
			if memberDroppedTags[tag] {
				if tag == "svg" || tag == "math" {
					// 自闭合的 <svg/> / <math/> 在浏览器里不会真正打开外来内容，
					// 只删除标签本身；成对写法才需要连同内部内容一起丢弃。
					if tt == html.StartTagToken {
						dropTag = tag
						dropDepth = 1
					}
					continue
				}
				// void 元素没有结束标签（embed/meta/link/base），只删除标签本身；
				// 进入丢弃等待状态会一直等到 EOF，把后面的正常正文全部吞掉。
				if !isVoidHTMLElement(tag) {
					dropTag = tag
					dropDepth = 1
				}
				continue
			}
			if tag == "iframe" && !isSafeMemberIframeSrc(attrValueOf(tok, "src")) {
				// 自闭合的 <iframe .../> 在浏览器里仍按非自闭合解析并进入 rawtext，
				// 必须连同其后 rawtext 内容一起丢弃，否则后续内容会作为原始文本漏出。
				dropTag = tag
				dropDepth = 1
				continue
			}
			attrs, changed := sanitizeMemberAttrs(tag, tok.Attr)
			if changed {
				tok.Attr = attrs
				b.WriteString(tok.String())
			} else {
				b.Write(raw)
			}
		case html.EndTagToken:
			tok := z.Token()
			if memberDroppedTags[tok.Data] {
				continue
			}
			b.Write(z.Raw())
		}
	}
}

// isVoidHTMLElement 判断是否为没有结束标签的 void 元素。
func isVoidHTMLElement(tag string) bool {
	switch tag {
	case "area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr":
		return true
	}
	return false
}

// memberFragmentContext 是正文 HTML 的解析上下文。
// 前台模板、后台预览都把正文插进普通块级容器，用 div 上下文与浏览器一致。
func memberFragmentContext() *html.Node {
	return &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
}

// isSafeMemberHTMLFragment 用真正的 HTML5 解析器复核 token 清洗结果。
//
// tokenizer 只按标签名切 rawtext，不跟踪树构建状态；浏览器则按命名空间与
// 插入模式解析（SVG/MathML 外来内容里 <style>/<title> 不按 HTML rawtext 处理）。
// 这里按浏览器的方式解析清洗结果，只要 DOM 里出现非 HTML 命名空间、被禁元素、
// 危险属性或不安全 iframe，就判定 token 结果不可信。
func isSafeMemberHTMLFragment(fragment string) bool {
	nodes, err := html.ParseFragment(strings.NewReader(fragment), memberFragmentContext())
	if err != nil {
		return false
	}
	for _, n := range nodes {
		if !isSafeMemberNode(n) {
			return false
		}
	}
	return true
}

func isSafeMemberNode(n *html.Node) bool {
	if n.Type == html.ElementNode {
		if n.Namespace != "" {
			return false
		}
		tag := strings.ToLower(n.Data)
		if memberDroppedTags[tag] {
			return false
		}
		if tag == "iframe" && !isSafeMemberIframeSrc(attrValueOfNode(n, "src")) {
			return false
		}
		for _, a := range n.Attr {
			if a.Namespace != "" {
				return false
			}
			key := strings.ToLower(a.Key)
			if (len(key) > 2 && strings.HasPrefix(key, "on")) || key == "srcdoc" {
				return false
			}
			if memberURLAttrs[key] && isDangerousMemberURL(tag, key, a.Val) {
				return false
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !isSafeMemberNode(c) {
			return false
		}
	}
	return true
}

func attrValueOfNode(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

// sanitizeMemberHTMLByDOM 是 token 复核失败时的兜底路径：
// 按浏览器解析结果删掉不安全节点/属性，再重新序列化。只有出现解析分歧时才会
// 走到这里，正常内容仍由 token 路径保持原始字节。
func sanitizeMemberHTMLByDOM(fragment string) string {
	nodes, err := html.ParseFragment(strings.NewReader(fragment), memberFragmentContext())
	if err != nil {
		return ""
	}
	var b strings.Builder
	b.Grow(len(fragment))
	for _, n := range nodes {
		if !sanitizeMemberNode(n) {
			continue
		}
		if err := html.Render(&b, n); err != nil {
			return ""
		}
	}
	return b.String()
}

// sanitizeMemberNode 就地清理节点树，返回 false 表示整个节点应被移除。
func sanitizeMemberNode(n *html.Node) bool {
	if n.Type == html.ElementNode {
		if n.Namespace != "" {
			return false
		}
		tag := strings.ToLower(n.Data)
		if memberDroppedTags[tag] {
			return false
		}
		if tag == "iframe" && !isSafeMemberIframeSrc(attrValueOfNode(n, "src")) {
			return false
		}
		attrs, _ := sanitizeMemberAttrs(tag, n.Attr)
		kept := attrs[:0]
		for _, a := range attrs {
			if a.Namespace == "" {
				kept = append(kept, a)
			}
		}
		n.Attr = kept
	}
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if !sanitizeMemberNode(c) {
			n.RemoveChild(c)
		}
		c = next
	}
	return true
}

func attrValueOf(tok html.Token, key string) string {
	for _, a := range tok.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func sanitizeMemberAttrs(tag string, attrs []html.Attribute) ([]html.Attribute, bool) {
	out := make([]html.Attribute, 0, len(attrs))
	changed := false
	for _, a := range attrs {
		key := strings.ToLower(a.Key)
		if (len(key) > 2 && strings.HasPrefix(key, "on")) || key == "srcdoc" {
			changed = true
			continue
		}
		if memberURLAttrs[key] && isDangerousMemberURL(tag, key, a.Val) {
			changed = true
			continue
		}
		if key != a.Key {
			a.Key = key
			changed = true
		}
		out = append(out, a)
	}
	return out, changed
}

// normalizeURLForSchemeCheck 去掉 ASCII 控制字符和空白——
// 浏览器解析 URL 时会忽略制表符/换行，`java\tscript:` 与 `javascript:` 等价。
func normalizeURLForSchemeCheck(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r <= 0x20 || r == 0x7f || r == 0xFFFD {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isDangerousMemberURL(tag, attr, value string) bool {
	if attr == "srcset" {
		for _, part := range strings.Split(value, ",") {
			fields := strings.Fields(part)
			if len(fields) > 0 && isDangerousURLScheme(tag, attr, fields[0]) {
				return true
			}
		}
		return false
	}
	return isDangerousURLScheme(tag, attr, value)
}

func isDangerousURLScheme(tag, attr, value string) bool {
	lower := strings.ToLower(normalizeURLForSchemeCheck(value))
	if strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "vbscript:") {
		return true
	}
	if strings.HasPrefix(lower, "data:") {
		// 图片内联 data: 是合法用法；其余 data:（尤其 data:text/html）一律去掉。
		return !(tag == "img" && attr == "src" && strings.HasPrefix(lower, "data:image/"))
	}
	return false
}

func isSafeMemberIframeSrc(src string) bool {
	cleaned := strings.ToLower(normalizeURLForSchemeCheck(src))
	if cleaned == "" {
		return false
	}
	return strings.HasPrefix(cleaned, "http://") ||
		strings.HasPrefix(cleaned, "https://") ||
		strings.HasPrefix(cleaned, "//") ||
		strings.HasPrefix(cleaned, "/")
}
