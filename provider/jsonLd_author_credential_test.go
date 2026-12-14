package provider

import (
	"os"
	"strings"
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 作者的资质（hasCredential）与社交账号（sameAs）是 E-E-A-T 的核心证据：
// 前者说明「他凭什么」，后者说明「这个作者就是这个账号背后的人」。
// 两份数据都存成「每行一条」的文本，输出时才拆成数组。
//
// 反向对照：把 hasCredential 改成无条件输出（空也输出空数组），
// TestJsonLdAuthorSkipsEmptyCredential 立即变红。
func TestJsonLdAuthorCredentialAndSameAs(t *testing.T) {
	user := &model.User{
		RealName: "张三",
		// 中间夹空行、结尾带换行：表单粘贴常见，必须只留两条。
		Credentials: "一级建造师\n\n注册安全工程师\n",
		// CRLF：Windows 下粘贴的主页会带 \r，不能让它进 sameAs。
		SocialProfiles: "https://github.com/zhangsan\r\nhttps://www.zhihu.com/people/zhangsan",
	}

	got := buildJsonLdAuthorNode(nil, user)

	credentials, ok := got["hasCredential"].([]iris.Map)
	if !ok {
		t.Fatalf("hasCredential 应为 []iris.Map，实际 %#v", got["hasCredential"])
	}
	if len(credentials) != 2 {
		t.Fatalf("2 条资质应输出 2 个节点（空行不算），实际 %d 个：%#v", len(credentials), credentials)
	}
	for _, credential := range credentials {
		if credential["@type"] != "EducationalOccupationalCredential" {
			t.Errorf("资质节点 @type = %v, want EducationalOccupationalCredential", credential["@type"])
		}
		if name, _ := credential["name"].(string); strings.TrimSpace(name) == "" {
			t.Errorf("资质节点缺 name：%#v", credential)
		}
	}
	if name := credentials[0]["name"]; name != "一级建造师" {
		t.Errorf("第一条资质 = %v, want 一级建造师（顺序不能乱）", name)
	}

	sameAs, ok := got["sameAs"].([]string)
	if !ok {
		t.Fatalf("sameAs 应为 []string，实际 %#v", got["sameAs"])
	}
	if len(sameAs) != 2 {
		t.Fatalf("2 个主页应输出 2 条 sameAs，实际 %d 条：%#v", len(sameAs), sameAs)
	}
	if strings.ContainsRune(sameAs[0], '\r') {
		t.Errorf("sameAs 不能带 \\r：%q", sameAs[0])
	}
}

// 没填就不输出：空数组在结构化数据里等于「声明他有 0 条资质」，
// 比不输出更糟——校验器会当成「有 hasCredential 字段但内容无效」。
func TestJsonLdAuthorSkipsEmptyCredential(t *testing.T) {
	got := buildJsonLdAuthorNode(&config.PluginJsonLdConfig{Author: "主编"}, &model.User{RealName: "李四"})

	if _, ok := got["hasCredential"]; ok {
		t.Errorf("没填资质时不该有 hasCredential 键：%#v", got)
	}
	if _, ok := got["sameAs"]; ok {
		t.Errorf("没填社交账号时不该有 sameAs 键：%#v", got)
	}
}

// 全站兜底作者也要能带这三项，否则「站点只有一个主编、作者没建账号」的场景
// 永远输不出资质。这里同时锁住默认值（空则不输出）。
func TestJsonLdAuthorFallbackCredentialFields(t *testing.T) {
	setting := &config.PluginJsonLdConfig{
		Author:            "主编",
		AuthorImage:       "https://cdn.example.com/author.png",
		AuthorDescription: "十年建材行业经验",
		AuthorSameAs:      []string{"https://github.com/zhubian", "  "},
	}

	got := buildJsonLdAuthorNode(setting, nil)
	if got["image"] != "https://cdn.example.com/author.png" {
		t.Errorf("兜底作者 image = %v", got["image"])
	}
	if got["description"] != "十年建材行业经验" {
		t.Errorf("兜底作者 description = %v", got["description"])
	}
	sameAs, ok := got["sameAs"].([]string)
	if !ok || len(sameAs) != 1 {
		t.Fatalf("兜底作者 sameAs 应过滤空白后剩 1 条，实际 %#v", got["sameAs"])
	}

	// 三项都没填时一个键都不该出现。
	bare := buildJsonLdAuthorNode(&config.PluginJsonLdConfig{Author: "主编"}, nil)
	for _, key := range []string{"image", "description", "sameAs"} {
		if _, ok := bare[key]; ok {
			t.Errorf("兜底作者没填 %s 时不该输出该键：%#v", key, bare)
		}
	}
}

// 取作者信息的 Select 必须带上这两列。
// 漏一列不会报错、不会 panic，只会永远读到空串——资质与社交账号静默消失，
// 而 buildJsonLdAuthorNode 的单元测试仍然全绿（它拿到的是内存里的 user）。
// 反向对照：从 Select 里删掉 credentials，本测试立即变红。
func TestJsonLdAuthorUserSelectsCredentialColumns(t *testing.T) {
	body := readProviderFuncBody(t, "jsonLd.go", "func (w *Website) getJsonLdAuthorUser")

	for _, column := range []string{"credentials", "social_profiles"} {
		if !strings.Contains(body, `"`+column+`"`) {
			t.Fatalf("getJsonLdAuthorUser 的 Select 缺 %q 列（读到的永远是空串）：\n%s", column, body)
		}
	}
}

// 结构化数据里的 image 必须是绝对地址：消费方按 JSON 所在域解析相对路径，
// CMS 放在子目录或独立域名时 /uploads/a.png 会指到别人的域名。
// 转换只在 getJsonLdAuthorUser 一处做，buildJsonLdAuthorNode 保持纯函数。
// 反向对照：删掉 getJsonLdAuthorUser 里的 GetThumb 调用，本测试第二条断言变红。
func TestJsonLdAuthorImageAbsolute(t *testing.T) {
	// 相对路径 → 绝对地址（model.User.GetThumb 是既有实现，这里锁它的行为）。
	got := (&model.User{AvatarURL: "/uploads/a.png"}).GetThumb("https://cdn.example.com")
	if got != "https://cdn.example.com/uploads/a.png" {
		t.Errorf("相对头像应补成绝对地址，实际 %q", got)
	}
	// 已是绝对地址（含协议相对）一律不动，不能拼成 https://cdn.example.com/https://...
	for _, absolute := range []string{"https://cdn.example.com/a.png", "//cdn.example.com/a.png"} {
		if got := (&model.User{AvatarURL: absolute}).GetThumb("https://cdn.example.com"); got != absolute {
			t.Errorf("绝对地址不应被改写：%q → %q", absolute, got)
		}
	}

	body := readProviderFuncBody(t, "jsonLd.go", "func (w *Website) getJsonLdAuthorUser")
	if !strings.Contains(body, "GetThumb(w.PluginStorage.StorageUrl)") {
		t.Fatalf("getJsonLdAuthorUser 必须把头像补成绝对地址（库里的相对路径会原样进 JSON-LD）：\n%s", body)
	}
	// PluginStorage 可能为 nil（站点未初始化存储），必须判空，否则详情页 500。
	if !strings.Contains(body, "w.PluginStorage != nil") {
		t.Errorf("调用 w.PluginStorage 之前必须判空：\n%s", body)
	}
}

// 自定义模板的 {author.*} token 也要覆盖新字段，否则模板作者写不出资质。
func TestJsonLdCustomTokensAuthorCredential(t *testing.T) {
	body := readProviderFuncBody(t, "jsonLd.go", "func (w *Website) jsonLdCustomTokens")

	for _, token := range []string{"{author.image}", "{author.description}", "{author.same_as}", "{author.credentials}"} {
		if !strings.Contains(body, `"`+token+`"`) {
			t.Errorf("jsonLdCustomTokens 缺 %s token", token)
		}
	}
}

// readProviderFuncBody 截取从 signature 开始到下一个顶层 func 之前的源码。
func readProviderFuncBody(t *testing.T, file, signature string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", file, err)
	}
	src := string(b)
	start := strings.Index(src, signature)
	if start < 0 {
		t.Fatalf("%s 里找不到 %q（函数签名被改动？）", file, signature)
	}
	body := src[start:]
	if end := strings.Index(body[1:], "\nfunc "); end > 0 {
		body = body[:end+1]
	}
	return body
}
