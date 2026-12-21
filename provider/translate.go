package provider

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"github.com/sashabaranov/go-openai"
	"golang.org/x/net/html"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

func (w *Website) SelfAiTranslateResult(req *AnqiTranslateTextRequest) (*AnqiTranslateTextRequest, error) {
	// 内容逐个翻译
	// 对于纯txt的打包处理，对于html的单独处理
	var newText []string
	var newIndex []int
	for i := range req.Text {
		content := strings.TrimSpace(req.Text[i])
		if content == "" {
			// 空的跳过
			continue
		}
		if strings.HasPrefix(content, "<") {
			resp, err := w.TranslateHtml(content, req.Language, req.ToLanguage)
			if err != nil {
				return nil, err
			} else {
				// 需要只取 body部分
				htmlR := strings.NewReader(resp)
				doc, err2 := goquery.NewDocumentFromReader(htmlR)
				if err2 == nil {
					htmlCode, err2 := doc.Find("body").Html()
					if err2 == nil {
						resp = htmlCode
					}
				}
				req.Text[i] = resp
			}
		} else {
			newText = append(newText, req.Text[i])
			newIndex = append(newIndex, i)
		}
	}
	if len(newText) > 0 {
		result, err := w.TranslateTexts(newText, req.Language, req.ToLanguage)
		if err != nil {
			return nil, err
		} else {
			// 还原到text
			for i := range result {
				req.Text[newIndex[i]] = result[i]
			}
		}
	}

	return req, nil
}

type BaiduTranslate struct {
	AppId     string
	AppSecret string
}

type BaiduTransResult struct {
	ErrorCode   string `json:"error_code"`
	ErrorMsg    string `json:"error_msg"`
	From        string `json:"from"`
	To          string `json:"to"`
	TransResult []struct {
		Src string `json:"src"`
		Dst string `json:"dst"`
	} `json:"trans_result"`
}

func NewBaiduTranslate(appId, appSecret string) *BaiduTranslate {
	return &BaiduTranslate{
		AppId:     appId,
		AppSecret: appSecret,
	}
}

var baiduChan = make(chan struct{}, 1)

// translateHTTPClient 是第三方翻译接口的统一客户端。
// 原来用 http.Post / &http.Client{}，都没有超时：上游挂住时页面请求会一直等着，
// 批量翻译里 90 个 goroutine 全部卡死。60 秒足够翻译单条文本。
var translateHTTPClient = &http.Client{Timeout: 60 * time.Second}

func (b *BaiduTranslate) Translate(content string, fromLanguage string, toLanguage string) (string, error) {
	lines, err := b.TranslateLines(content, fromLanguage, toLanguage)
	if err != nil {
		return "", err
	}
	return strings.Join(lines, ""), nil
}

// TranslateLines 返回与 q 中行数一致的翻译结果，供批量合并时按行对位。
func (b *BaiduTranslate) TranslateLines(content string, fromLanguage string, toLanguage string) ([]string, error) {
	// 空内容直接拒掉：否则会白跑一次网络往返（还占住 baiduChan 并 sleep 1s），
	// 而服务端对空 q 只会回一个无意义的错误。
	if strings.TrimSpace(content) == "" {
		return nil, errors.New("翻译内容不能为空")
	}
	// 百度翻译的QPS = 1
	baiduChan <- struct{}{}
	defer func() {
		<-baiduChan
	}()
	// 为了qps，所以这里暂停1秒
	time.Sleep(1 * time.Second)
	// 将请求参数中的 APPID(appid)， 翻译 query(q，注意为UTF-8编码)，随机数(salt)，以及平台分配的密钥(可在管理控制台查看) 按照 appid+q+salt+密钥的顺序拼接得到字符串 1。
	salt := config.GenerateRandString(5)
	query := url.Values{}
	query.Add("appid", b.AppId)
	query.Add("q", content)
	query.Add("salt", salt)
	query.Add("from", library.GetLanguageBaiduCode(fromLanguage))
	query.Add("to", library.GetLanguageBaiduCode(toLanguage))
	signStr := b.AppId + content + salt + b.AppSecret
	sign := library.Md5(signStr)
	query.Add("sign", sign)
	urlString := query.Encode()
	resp, err := translateHTTPClient.Post("https://fanyi-api.baidu.com/api/trans/vip/translate", "application/x-www-form-urlencoded", strings.NewReader(urlString))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var result BaiduTransResult
	_ = json.Unmarshal(body, &result)

	if result.ErrorCode != "" {
		return nil, baiduTranslateError(result.ErrorCode, result.ErrorMsg)
	}

	lines := make([]string, 0, len(result.TransResult))
	for _, item := range result.TransResult {
		lines = append(lines, item.Dst)
	}
	if len(lines) == 0 {
		// 空结果已经计费过一次，重试只会再买一次同样的空。
		return nil, permanentTranslateError(errors.New("empty result"))
	}

	return lines, nil
}

// baiduRetryable 只放行真正的瞬时错误码。
// 54001 签名错、54004 余额不足、58000 IP 限制、58001 语言不支持都不可重试。
func baiduRetryable(code string) bool {
	switch code {
	case "52001", "52002", "54003", "54005": // 超时、系统错误、QPS 限制、长 query 频次
		return true
	}
	return false
}

// baiduBatchLimit 是单次合并请求的字符上限（百度 q 上限 6000 字节，留出编码余量）。
const baiduBatchLimit = 3000

// groupBaiduTexts 按字节上限把文本分组，保证单组拼接后不超过 baiduBatchLimit。
// 超长单条仍单独成组（百度会拒绝，由调用方回退逐条并如实报错）。
func groupBaiduTexts(texts []string) [][]string {
	var groups [][]string
	var cur []string
	size := 0
	for _, text := range texts {
		n := len(text) + 1
		if len(cur) > 0 && size+n > baiduBatchLimit {
			groups = append(groups, cur)
			cur = nil
			size = 0
		}
		cur = append(cur, text)
		size += n
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	return groups
}

// translateBatchBaidu 把短文本合并成一次请求：QPS=1 时逐条会把一个页面拖成分钟级。
// 合并用换行分隔，返回行数与请求行数一致才采用；不一致就整批退回逐条，宁可慢不能错位。
func (w *Website) translateBatchBaidu(texts []string, from, to string) (map[string]string, error) {
	candidates := make([]string, 0, len(texts))
	for _, text := range texts {
		if strings.TrimSpace(text) == "" {
			continue
		}
		candidates = append(candidates, text)
	}
	if len(candidates) == 0 {
		return map[string]string{}, nil
	}

	translator := NewBaiduTranslate(w.PluginTranslate.BaiduAppId, w.PluginTranslate.BaiduAppSecret)
	result := make(map[string]string, len(candidates))

	for _, group := range groupBaiduTexts(candidates) {
		lines := make([]string, len(group))
		for i := range group {
			lines[i] = strings.ReplaceAll(strings.ReplaceAll(group[i], "\r", " "), "\n", " ")
		}
		translated, err := translator.TranslateLines(strings.Join(lines, "\n"), from, to)
		if err != nil || len(translated) != len(group) {
			// 整批不可靠：退回逐条，走统一的重试与缓存写入
			for _, text := range group {
				single, err1 := w.translateTextWithRetry(text, from, to)
				if err1 != nil {
					return nil, err1
				}
				result[text] = single
			}
			continue
		}
		for i, text := range group {
			result[text] = translated[i]
			w.saveTranslatedText(text, from, to, translated[i])
		}
	}

	return result, nil
}

type YoudaoTranslate struct {
	AppKey    string
	AppSecret string
}

type YoudaoTranslateResult struct {
	ErrorCode   string   `json:"errorCode"`
	Query       string   `json:"query"`
	Translation []string `json:"translation"`
	L           string   `json:"l"`
}

func NewYoudaoTranslate(appKey, appSecret string) *YoudaoTranslate {
	return &YoudaoTranslate{
		AppKey:    appKey,
		AppSecret: appSecret,
	}
}

func (yt *YoudaoTranslate) Translate(content string, fromLanguage string, toLanguage string) (string, error) {
	// 同百度：空内容直接拒掉，不白跑网络往返。
	if strings.TrimSpace(content) == "" {
		return "", errors.New("翻译内容不能为空")
	}
	// 将请求参数中的 APPID(appid)， 翻译 query(q，注意为UTF-8编码)，随机数(salt)，以及平台分配的密钥(可在管理后台查看) 按照 appid+q+salt+密钥的顺序拼接得到字符串 1。
	salt := config.GenerateRandString(5)
	if strings.ToLower(fromLanguage) == "zh-cn" {
		fromLanguage = "zh-CHS"
	} else if strings.ToLower(fromLanguage) == "zh-tw" {
		fromLanguage = "zh-CHT"
	}
	if strings.ToLower(toLanguage) == "zh-cn" {
		toLanguage = "zh-CHS"
	} else if strings.ToLower(toLanguage) == "zh-tw" {
		toLanguage = "zh-CHT"
	}
	curtime := strconv.FormatInt(time.Now().Unix(), 10)
	query := url.Values{}
	query.Add("appKey", yt.AppKey)
	query.Add("q", content)
	query.Add("salt", salt)
	query.Add("from", fromLanguage)
	query.Add("to", toLanguage)
	query.Add("curtime", curtime)
	query.Add("signType", "v3")
	// appKey + truncate(query) + salt + curtime + key;
	signStr := yt.AppKey + yt.truncate(content) + salt + curtime + yt.AppSecret
	sign := yt.encrypt(signStr)
	query.Add("sign", sign)
	urlString := query.Encode()
	resp, err := translateHTTPClient.Post("https://openapi.youdao.com/api", "application/x-www-form-urlencoded", strings.NewReader(urlString))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	var result YoudaoTranslateResult
	_ = json.Unmarshal(body, &result)
	if result.ErrorCode != "" && result.ErrorCode != "0" {
		// 有道错误码里只有 411（访问频率受限）值得重试，其余是签名/额度/参数问题。
		if result.ErrorCode == "411" {
			return "", transientTranslateError(errors.New("有道翻译访问频率受限: " + result.ErrorCode))
		}
		return "", permanentTranslateError(errors.New("有道翻译失败: " + result.ErrorCode))
	}
	translated := strings.Join(result.Translation, "")
	if len(translated) == 0 {
		return "", permanentTranslateError(errors.New("empty result"))
	}

	return translated, nil
}

func (yt *YoudaoTranslate) truncate(q string) string {
	count := utf8.RuneCountInString(q)
	if count <= 20 {
		return q
	}
	runeText := []rune(q)
	return fmt.Sprintf("%s%d%s", string(runeText[0:10]), count, string(runeText[count-10:]))
}

func (yt *YoudaoTranslate) encrypt(strSrc string) string {
	bt := []byte(strSrc)
	bts := sha256.Sum256(bt)
	return hex.EncodeToString(bts[:])
}

func (yt *YoudaoTranslate) getInput(q string) string {
	str := []rune(q)
	strLen := len(str)
	if strLen <= 20 {
		return q
	} else {
		return string(str[:10]) + strconv.Itoa(strLen) + string(str[strLen-10:])
	}
}

func (yt *YoudaoTranslate) getUuid() string {
	b := make([]byte, 16)
	_, err := io.ReadFull(rand.Reader, b)
	if err != nil {
		return ""
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type Deepl struct {
	baseURL string
	apiKey  string
}

type TranslationPayload struct {
	Text       []string `json:"text"`
	TargetLang string   `json:"target_lang"`
	SourceLang string   `json:"source_lang"`
	GlossaryID string   `json:"glossary_id"`
}

type TranslationResponse struct {
	Translations []Translation `json:"translations"`
}

type Translation struct {
	DetectedSourceLanguage string `json:"detected_source_language"`
	Text                   string `json:"text"`
}

func NewDeepl(apiKey string) *Deepl {
	baseURL := "https://api.deepl.com/v2"
	if strings.HasSuffix(apiKey, ":fx") {
		baseURL = "https://api-free.deepl.com/v2"
	}

	return &Deepl{apiKey: apiKey, baseURL: baseURL}
}

func (d *Deepl) Translate(text string, sourceLang, targetLang string, glossaryID string) (string, string, error) {
	sourceLang = strings.ToUpper(sourceLang)
	targetLang = strings.ToUpper(targetLang)

	payload := TranslationPayload{
		Text:       []string{text},
		TargetLang: targetLang,
		SourceLang: sourceLang,
		GlossaryID: glossaryID,
	}

	j, err := json.Marshal(payload)

	if err != nil {
		return "", "", err
	}

	apiUrl := fmt.Sprintf("%s/translate", d.baseURL)

	req, err := http.NewRequest("POST", apiUrl, bytes.NewBuffer(j))

	if err != nil {
		return "", "", err
	}

	req.Header.Set("Authorization", fmt.Sprintf("DeepL-Auth-Key %s", d.apiKey))
	req.Header.Set("Content-Type", "application/json")

	resp, err := translateHTTPClient.Do(req)

	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		// 403/456（额度耗尽）/400 都不可重试，只有 5xx 值得再试一次。
		if resp.StatusCode >= http.StatusInternalServerError {
			return "", "", fmt.Errorf("deepl 状态码 %d: %s", resp.StatusCode, string(body))
		}
		return "", "", permanentTranslateError(fmt.Errorf("deepl 状态码 %d: %s", resp.StatusCode, string(body)))
	}

	responseData := TranslationResponse{}

	body, _ := io.ReadAll(resp.Body)
	err = json.Unmarshal(body, &responseData)

	if err != nil {
		return "", "", err
	}

	var result []string
	for _, item := range responseData.Translations {
		sourceLang = item.DetectedSourceLanguage
		result = append(result, item.Text)
	}

	return strings.Join(result, "\n"), sourceLang, nil
}

func (d *Deepl) GetGlossaries() (string, error) {

	url := fmt.Sprintf("%s/glossaries", d.baseURL)

	req, err := http.NewRequest("GET", url, nil)

	if err != nil {
		return "", err
	}

	req.Header.Set("Authorization", fmt.Sprintf("DeepL-Auth-Key %s", d.apiKey))

	client := &http.Client{}
	resp, err := client.Do(req)

	if err != nil {
		return "", err
	}

	defer resp.Body.Close()

	buf := new(bytes.Buffer)
	return buf.String(), nil
}

type CreateGlossaryPayload struct {
	Name          string `json:"name"`
	SourceLang    string `json:"source_lang"`
	TargetLang    string `json:"target_lang"`
	EntriesFormat string `json:"entries_format"`
	Entries       string `json:"entries"`
}

type Glossary struct {
	ID           string `json:"glossary_id"`
	Name         string `json:"name"`
	Ready        bool   `json:"ready"`
	SourceLang   string `json:"source_lang"`
	TargetLang   string `json:"target_lang"`
	CreationTime string `json:"creation_time"`
	EntryCount   int    `json:"entry_count"`
}

func (d *Deepl) CreateGlossary(name, sourceLang, targetLang string, entriesTSV io.Reader) (*Glossary, error) {

	buf := new(strings.Builder)
	_, err := io.Copy(buf, entriesTSV)

	if err != nil {
		return nil, err
	}

	entries := strings.ReplaceAll(buf.String(), "\r\n", "\n")

	payload := CreateGlossaryPayload{
		Name:          name,
		SourceLang:    sourceLang,
		TargetLang:    targetLang,
		EntriesFormat: "tsv",
		Entries:       entries,
	}

	j, err := json.Marshal(payload)

	if err != nil {
		return nil, err
	}

	url := fmt.Sprintf("%s/glossaries", d.baseURL)

	req, err := http.NewRequest("POST", url, bytes.NewBuffer(j))

	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", fmt.Sprintf("DeepL-Auth-Key %s", d.apiKey))
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	resp, err := client.Do(req)

	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	createdGlossary := Glossary{}

	err = json.NewDecoder(resp.Body).Decode(&createdGlossary)

	if err != nil {
		return nil, err
	}

	return &createdGlossary, nil
}

// TranslateHtml 将传入的html中的文字翻译成对应的语言
func (w *Website) TranslateHtml(content string, from, to string) (string, error) {
	// 解析HTML
	doc, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return "", err
	}

	// 提取需要翻译的文本
	textNodes := extractTextNodes(doc)
	texts := make([]string, len(textNodes))
	for i, info := range textNodes {
		texts[i] = info.text
	}

	// 翻译文本
	translatedTexts, err := w.TranslateTexts(texts, from, to)
	if err != nil {
		return "", err
	}

	// 将翻译后的文本替换回HTML
	for i, info := range textNodes {
		if i < len(translatedTexts) {
			if info.node.Type == html.ElementNode {
				// 处理属性翻译
				for j, attr := range info.node.Attr {
					if (attr.Key == "title" || attr.Key == "placeholder" || attr.Key == "alt" || attr.Key == "value") ||
						(info.node.Data == "meta" && attr.Key == "content" &&
							(containsAttr(info.node, "name", "description") ||
								containsAttr(info.node, "name", "keywords") ||
								containsAttr(info.node, "name", "title") ||
								containsAttr(info.node, "property", "description") ||
								containsAttr(info.node, "property", "keywords") ||
								containsAttr(info.node, "property", "title") ||
								containsAttr(info.node, "property", "image:alt") ||
								containsAttr(info.node, "property", "site_name"))) {
						info.node.Attr[j].Val = translatedTexts[i]
						break
					}
				}
			} else if info.node.Type == html.TextNode {
				info.node.Data = translatedTexts[i]
			}
		}
	}

	var output strings.Builder
	if err = html.Render(&output, doc); err != nil {
		return "", err
	}

	return output.String(), nil
}

// TranslateTexts 翻译文本数组
func (w *Website) TranslateTexts(texts []string, from, to string) ([]string, error) {
	// 源语言必须在查缓存前归一化：translateBatch 内部把空源语言当成 "auto"
	// 再写缓存键，这里若仍用 ""，查的键（"-en-xxx"）和写的键（"auto-en-xxx"）
	// 永远对不上 —— 表现就是缓存永不命中、每条文本都重新计费。
	if from == "" {
		from = "auto"
	}
	// 创建去重映射表
	textMap := make(map[string]string)
	textIndices := make(map[string][]int)
	var uniqueTexts []string

	// 构建去重映射
	for i, text := range texts {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		// 有一些字符，是不需要走接口翻译的
		text2, isNeed := localReplace(text)
		if !isNeed {
			textMap[text] = text2
		} else {
			if _, exists := textMap[text]; !exists {
				textMap[text] = "" // 添加到映射表，先存空值
				uniqueTexts = append(uniqueTexts, text)
			}
		}
		textIndices[text] = append(textIndices[text], i)
	}

	// 从缓存中批量获取已翻译的文本
	var uncachedTexts = make([]string, 0, len(uniqueTexts))
	if w.DB != nil {
		for _, text := range uniqueTexts {
			// 使用MD5哈希作为缓存键
			textMd5 := library.Md5(from + "-" + to + "-" + text)
			var textLog model.TranslateTextLog
			if err := w.DB.Where(dialect.Q(w.DB, "`md5` = ?"), textMd5).First(&textLog).Error; err == nil {
				textMap[text] = textLog.Translated
			} else {
				uncachedTexts = append(uncachedTexts, text)
			}
		}
	} else {
		// 半初始化站点（DB 未就绪）不能因为一次页面访问直接 panic。
		uncachedTexts = append(uncachedTexts, uniqueTexts...)
	}
	//
	uniqueTexts = uncachedTexts

	// 处理未缓存的文本
	if len(uniqueTexts) > 0 {
		translatedBatch, err := w.translateBatch(uniqueTexts, from, to)
		if err != nil {
			return nil, err
		}
		for text, translated := range translatedBatch {
			textMap[text] = translated
		}
	}

	// 还原翻译结果到原始顺序
	translatedTexts := make([]string, len(texts))
	for text, indices := range textIndices {
		translated := textMap[text]
		for _, idx := range indices {
			translatedTexts[idx] = translated
		}
	}

	// 处理空文本
	for i, text := range texts {
		if strings.TrimSpace(text) == "" {
			translatedTexts[i] = text
		}
	}

	return translatedTexts, nil
}

// 翻译批量的并发与重试策略。
//
// 为什么要有上限：翻译是逐文本调接口的（一篇 4KB 文章实测拆出 23 个文本节点，
// 一个首页 159 个/去重 91 个）。原来每个文本一个 goroutine 且不限并发，
// AI 引擎下就是一个页面瞬间 91~159 个并发请求，直接把上游打到 429；
// 429 又被当成可重试，于是额度继续被烧。
const (
	// translateConcurrency 是单次批量的并发上限。
	translateConcurrency = 4
	// translateMaxRetries 是瞬时故障的重试次数（总共 1+2 次尝试）。
	// 原来是固定 10 次，1+2+…+10 共 55 秒，且"余额不足 / 返回空"也会重试。
	translateMaxRetries = 2
)

// nonRetryableTranslateError 标记"再试也没用"的错误：配置缺失、额度耗尽、
// 签名错误、模型返回空内容。这类错误重试只会重复计费。
type nonRetryableTranslateError struct{ err error }

func (e *nonRetryableTranslateError) Error() string { return e.err.Error() }
func (e *nonRetryableTranslateError) Unwrap() error { return e.err }

func permanentTranslateError(err error) error {
	if err == nil {
		return nil
	}
	return &nonRetryableTranslateError{err: err}
}

// retryableTranslateError 标记“上游瞬时故障”（限流、超时、系统繁忙）。
// 与 permanentTranslateError 相反：这类错误值得按退避重试。
// 没有这个类型时，各家接口返回的瞬时错误码只是普通 errors.New，
// translateRetryable 会一律判成不可重试，重试分支等于不存在。
type retryableTranslateError struct{ err error }

func (e *retryableTranslateError) Error() string { return e.err.Error() }
func (e *retryableTranslateError) Unwrap() error { return e.err }

func transientTranslateError(err error) error {
	if err == nil {
		return nil
	}
	return &retryableTranslateError{err: err}
}

// baiduTranslateError 按错误码分流：瞬时码可重试，签名/额度/IP 限制/
// 语言不支持一律永久失败，避免重试时重复买同一份失败。
func baiduTranslateError(code, msg string) error {
	err := errors.New("百度翻译失败: " + msg + " (" + code + ")")
	if baiduRetryable(code) {
		return transientTranslateError(err)
	}
	return permanentTranslateError(err)
}

// translateRetryable 判断错误是否值得重试。原则是"默认不重试"：
// 只有网络抖动与上游 5xx 才重试，因为每次重试都是一次真实计费请求。
func translateRetryable(err error) bool {
	if err == nil {
		return false
	}
	var fatal *nonRetryableTranslateError
	if errors.As(err, &fatal) {
		return false
	}
	// 各家接口自己判定的瞬时错误（如百度 52001/54003、有道 411）显式标记。
	var transient *retryableTranslateError
	if errors.As(err, &transient) {
		return true
	}
	// go-openai 的 APIError 带 HTTP 状态码：429 是配额、4xx 是鉴权/参数，均不可重试。
	var apiErr *openai.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.HTTPStatusCode {
		case http.StatusRequestTimeout, http.StatusConflict, http.StatusInternalServerError,
			http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return true
		}
		return false
	}
	// 网络层错误（连接失败、超时）值得重试。
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return true
	}
	return false
}

// translateBatch 批量翻译文本
func (w *Website) translateBatch(texts []string, from, to string) (map[string]string, error) {
	if from == "" {
		from = "auto"
	}
	// 百度免费版 QPS=1，逐条排队会把一个页面拖成分钟级；能合并就合并。
	// 合并失败时 translateBatchBaidu 内部已退回逐条，这里不要再兜一层，
	// 否则失败路径会把整批文本各翻译两次。
	if w.PluginTranslate != nil && w.PluginTranslate.Engine == config.TranslateEngineBaidu {
		return w.translateBatchBaidu(texts, from, to)
	}

	result := make(map[string]string)
	var batchMu sync.Mutex
	var firstErr error
	sem := make(chan struct{}, translateConcurrency)

	wg := sync.WaitGroup{}
	for _, text := range texts {
		if len(text) == 0 {
			continue
		}
		wg.Add(1)
		go func(text string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			translated, err := w.translateTextWithRetry(text, from, to)
			if err != nil {
				// 原来多个 goroutine 写同一个 err 变量（数据竞争），
				// 且后写的 nil 不会覆盖，但语义上仍不可靠。统一用锁保护。
				batchMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				batchMu.Unlock()
				return
			}
			batchMu.Lock()
			result[text] = translated
			batchMu.Unlock()
		}(text)
	}

	wg.Wait()

	if firstErr != nil {
		return nil, firstErr
	}

	return result, nil
}

// translateTextWithRetry 只对瞬时故障重试：总等待从 55 秒降到最多 3 秒，
// 且额度耗尽、内容为空这类永久错误一次都不会重试。
func (w *Website) translateTextWithRetry(text, from, to string) (string, error) {
	var translated string
	var err error
	for attempt := 0; attempt <= translateMaxRetries; attempt++ {
		translated, err = w.TranslateText(text, from, to)
		if err == nil {
			return translated, nil
		}
		if !translateRetryable(err) {
			if attempt > 0 {
				log.Printf("翻译失败（第 %d 次尝试，不可重试）: %v", attempt+1, err)
			}
			return "", err
		}
		if attempt == translateMaxRetries {
			break
		}
		wait := time.Duration(attempt+1) * time.Second
		log.Printf("翻译重试 %d/%d（%v 后）: %v", attempt+1, translateMaxRetries, wait, err)
		time.Sleep(wait)
	}
	return "", err
}

func (w *Website) TranslateText(text, from, to string) (string, error) {
	var content string
	var err error
	// 使用AI翻译
	if w.PluginTranslate.Engine == config.TranslateEngineAi {
		content, err = w.SelfAiTranslate(text, to)
		if err != nil {
			return "", err
		}
	} else if w.PluginTranslate.Engine == config.TranslateEngineBaidu {
		// 使用百度翻译
		baiduTranslate := NewBaiduTranslate(w.PluginTranslate.BaiduAppId, w.PluginTranslate.BaiduAppSecret)
		content, err = baiduTranslate.Translate(text, from, to)
		if err != nil {
			return "", err
		}
	} else if w.PluginTranslate.Engine == config.TranslateEngineYoudao {
		// 有道翻译
		youdaoTranslate := NewYoudaoTranslate(w.PluginTranslate.YoudaoAppKey, w.PluginTranslate.YoudaoAppSecret)
		content, err = youdaoTranslate.Translate(text, from, to)
		if err != nil {
			return "", err
		}
	} else if w.PluginTranslate.Engine == config.TranslateEngineDeepl {
		// Deepl翻译
		// 不再每次先打一次 /glossaries：该函数从不读取响应体、glossaryID 也从未被
		// 配置过，等于每条文本白跑一次网络往返（批量翻译时就是几十次）。
		client := NewDeepl(w.PluginTranslate.DeeplAuthKey)
		content, _, err = client.Translate(
			text,
			from,
			to,
			"",
		)
		if err != nil {
			return "", err
		}
	} else {
		err = permanentTranslateError(errors.New(w.Tr("NoAiGenerationSourceSelected")))
	}
	if content != "" {
		w.saveTranslatedText(text, from, to, content)
	}

	return content, err
}

// saveTranslatedText 把成功翻译的文本写入 text 缓存表。
//
// 为什么用 FirstOrCreate 而不是 Create：同一段文本可能在多处并发命中，
// md5 上有唯一索引（见 ensureTranslateTextUniqueIndex），并发插入会撞
// 1062 Duplicate entry —— 被忽略即可，那一行本来就已存在。
func (w *Website) saveTranslatedText(text, from, to, translated string) {
	if translated == "" || w.DB == nil {
		return
	}
	textMd5 := library.Md5(from + "-" + to + "-" + text)
	textLog := model.TranslateTextLog{
		Md5:        textMd5,
		Language:   from,
		ToLanguage: to,
		Text:       text,
		Translated: translated,
	}
	_ = w.DB.Where(dialect.Q(w.DB, "`md5` = ?"), textMd5).FirstOrCreate(&textLog).Error
}

// contains 检查字符串是否在切片中
func contains(slice []string, s string) bool {
	for _, item := range slice {
		if item == s {
			return true
		}
	}
	return false
}

func containsAttr(node *html.Node, key, val string) bool {
	for _, attr := range node.Attr {
		if attr.Key == key && strings.Contains(attr.Val, val) {
			return true
		}
	}
	return false
}

type textNodeInfo struct {
	node  *html.Node
	text  string
	index int
}

// extractTextNodes 从HTML节点中提取需要翻译的文本节点
func extractTextNodes(n *html.Node) []textNodeInfo {
	var textNodes []textNodeInfo
	var traverse func(*html.Node, bool)
	var ignoreClass = []string{
		"languages",
	}
	var ignoreId = []string{
		"languages",
	}
	traverse = func(node *html.Node, parentSkip bool) {
		// 如果父节点被跳过，则当前节点及其所有子节点都跳过
		if parentSkip {
			return
		}

		// 跳过script和style标签，code标签
		if node.Type == html.ElementNode && (node.Data == "script" || node.Data == "style" || node.Data == "code") {
			return
		}

		// 检查是否需要跳过该节点
		shouldSkip := false
		for _, attr := range node.Attr {
			// 跳过 ignore-translate 类的节点
			if attr.Key == "ignore-translate" && attr.Val != "false" {
				shouldSkip = true
				break
			}
			if attr.Key == "class" && contains(ignoreClass, attr.Val) {
				shouldSkip = true
				break
			}
			if attr.Key == "id" && contains(ignoreId, attr.Val) {
				shouldSkip = true
				break
			}
			// 提取需要翻译的属性文本
			if !shouldSkip && node.Type == html.ElementNode {
				switch {
				case (attr.Key == "title" || attr.Key == "placeholder" || attr.Key == "alt" || attr.Key == "value") && strings.TrimSpace(attr.Val) != "":
					textNodes = append(textNodes, textNodeInfo{
						node:  node,
						text:  attr.Val,
						index: len(textNodes),
					})
				case node.Data == "meta" && attr.Key == "content" &&
					(containsAttr(node, "name", "description") ||
						containsAttr(node, "name", "keywords") ||
						containsAttr(node, "name", "title") ||
						containsAttr(node, "property", "description") ||
						containsAttr(node, "property", "keywords") ||
						containsAttr(node, "property", "title") ||
						containsAttr(node, "property", "image:alt") ||
						containsAttr(node, "property", "site_name")) && strings.TrimSpace(attr.Val) != "":
					textNodes = append(textNodes, textNodeInfo{
						node:  node,
						text:  attr.Val,
						index: len(textNodes),
					})
				}
			}
		}

		if !shouldSkip && node.Type == html.TextNode && strings.TrimSpace(node.Data) != "" {
			textNodes = append(textNodes, textNodeInfo{
				node:  node,
				text:  strings.TrimSpace(node.Data),
				index: len(textNodes),
			})
		}

		// 递归遍历子节点，传递当前节点是否应该被跳过的状态
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			traverse(child, shouldSkip)
		}
	}

	traverse(n, false)
	return textNodes
}

// localReplace 本地直接替换的部分，不需要翻译。
// return 字符串，字符串是否还需要翻译
func localReplace(s string) (string, bool) {
	// 本地直接替换的部分，不需要翻译。
	// 从中文的标点符号直接替换为英文的标点符号
	if len(s) < 2 {
		return s, false
	}

	if utf8.RuneCountInString(s) == 1 {
		// 从中文的标点符号直接替换为英文的标点符号
		switch s {
		case "，":
			return ",", false
		case "。":
			return ".", false
		case "；":
			return ";", false
		case "：":
			return ":", false
		case "？":
			return "?", false
		case "！":
			return "!", false
		case "（":
			return "(", false
		case "）":
			return ")", false
		case "【":
			return "[", false
		case "】":
			return "]", false
		case "《":
			return "<", false
		case "》":
			return ">", false
		case "“":
			return "\"", false
		case "”":
			return "\"", false
		case "‘":
			return "'", false
		case "’":
			return "'", false
		case "、":
			return "/", false
		case "～":
			return "~", false
		default:
			return s, true
		}
	} else {
		// s 是纯数字和点
		isNumberAndDot := true
		for _, r := range s {
			if !((r >= '0' && r <= '9') || r == '.' || r == ' ' || r == ':' || r == '-' || r == '(' || r == ')') {
				isNumberAndDot = false
				break
			}
		}
		if isNumberAndDot {
			return s, false
		}

		// s 是备案号
		// 备案号格式：京ICP备12345678号-1 或 粤ICP备12345678号
		beianRegex := regexp.MustCompile(`^[京津沪渝冀豫云辽黑湘皖鲁新苏浙赣鄂桂甘晋蒙陕吉闽贵粤青藏川宁琼使领][A-Z]{2,3}备\d{6,10}号(-\d+)?$`)
		if beianRegex.MatchString(s) {
			return s, false
		}
	}

	return s, true
}

func (w *Website) ReplaceTranslateText(buf []byte, oldText, newText string) ([]byte, bool) {
	if len(oldText) == 0 {
		return buf, false
	}
	if bytes.Contains(buf, []byte(oldText)) {
		// 只替换 >.*< 以及 alt=".*" 之间的内容
		buf = regexp.MustCompile(`(>[^<]*?)`+regexp.QuoteMeta(oldText)+`([^<]*<)`).ReplaceAllFunc(buf, func(match []byte) []byte {
			return bytes.Replace(match, []byte(oldText), []byte(newText), 1)
		})
		buf = regexp.MustCompile(`(\balt\s*=\s*["\'][^"\']*?)`+regexp.QuoteMeta(oldText)+`([^"\']*?["\'])`).ReplaceAllFunc(buf, func(match []byte) []byte {
			return bytes.Replace(match, []byte(oldText), []byte(newText), 1)
		})
		buf = regexp.MustCompile(`(\btitle\s*=\s*["\'][^"\']*?)`+regexp.QuoteMeta(oldText)+`([^"\']*?["\'])`).ReplaceAllFunc(buf, func(match []byte) []byte {
			return bytes.Replace(match, []byte(oldText), []byte(newText), 1)
		})
		buf = regexp.MustCompile(`(\bcontent\s*=\s*["\'][^"\']*?)`+regexp.QuoteMeta(oldText)+`([^"\']*?["\'])`).ReplaceAllFunc(buf, func(match []byte) []byte {
			return bytes.Replace(match, []byte(oldText), []byte(newText), 1)
		})
		return buf, true
	}
	return buf, false
}
