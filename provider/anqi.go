package provider

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"math/rand"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/parnurzeal/gorequest"
	"golang.org/x/net/html"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// AnqiApi 是账号/授权/AI 网关的根地址，随 OEM 品牌在编译期固化。
//
// 官方版的值与历史上硬编码的地址完全一致，因此改造不改变官方行为；
// OEM 版把它指向自己的网关（或代理到官网并带 oem 头）。
var AnqiApi = config.Brand().AuthBase

// oemHeader 是出站请求携带的品牌标识头。
// 服务端据此区分是哪个 OEM 的客户端在请求（授权、升级包、AI 配额都按它分发），
// 与查询参数 oem 同源，避免两处各写一遍。
func oemHeader() string {
	return config.CurrentOEMID()
}

// userAgent 形如 anqicms/3.8.0，标识由品牌 ID 决定。
// 用 ID 而不是品牌展示名，是为了让官方版的 UA 与改造前逐字节一致。
func userAgent() string {
	return config.CurrentOEMID() + "/" + config.Version
}

var ErrDoing = errors.New("doing")

type AnqiLoginResult struct {
	Code int                    `json:"code"`
	Msg  string                 `json:"msg"`
	Data *config.AnqiUserConfig `json:"data"`
}

// AnqiPackage 是官网下发的一个充值套餐。price 单位是分，有效期单位由 unit 描述。
// 价格与档位完全由官网配置决定，客户端不得写死或缓存过久——官网调价后本地还显示
// 老价格，付完就对不上账。
type AnqiPackage struct {
	GoodsId   uint   `json:"goods_id"`
	Title     string `json:"title"`
	Price     int64  `json:"price"`
	ExpireDay int64  `json:"expire_day"`
	Total     int64  `json:"total"`
	Unit      string `json:"unit"`
}

type AnqiPackages struct {
	Vip      []AnqiPackage `json:"vip"`
	Integral AnqiPackage   `json:"integral"`
	PayWays  []string      `json:"pay_ways"`
}

type AnqiPackagesResult struct {
	Code int          `json:"code"`
	Msg  string       `json:"msg"`
	Data AnqiPackages `json:"data"`
}

// AnqiRechargeOrder 是下单后的支付参数。
// 微信返回 code_url（可直接放进 img src 的 data URI），支付宝返回 jump_url。
type AnqiRechargeOrder struct {
	OrderId   string  `json:"order_id"`
	Amount    float64 `json:"amount"`
	AmountFen int64   `json:"amount_fen"`
	PayWay    string  `json:"pay_way"`
	CodeUrl   string  `json:"code_url"`
	JumpUrl   string  `json:"jump_url"`
}

type AnqiRechargeResult struct {
	Code int               `json:"code"`
	Msg  string            `json:"msg"`
	Data AnqiRechargeOrder `json:"data"`
}

type AnqiRechargeStatus struct {
	OrderId string                 `json:"order_id"`
	Status  int                    `json:"status"`
	Paid    bool                   `json:"paid"`
	Amount  float64                `json:"amount"`
	User    *config.AnqiUserConfig `json:"user"`
}

type AnqiRechargeStatusResult struct {
	Code int                `json:"code"`
	Msg  string             `json:"msg"`
	Data AnqiRechargeStatus `json:"data"`
}

type AnqiTemplateResult struct {
	Code int                    `json:"code"`
	Msg  string                 `json:"msg"`
	Data response.DesignPackage `json:"data"`
}

type AnqiDownloadTemplateResult struct {
	Code int         `json:"code"`
	Msg  string      `json:"msg"`
	Data interface{} `json:"data"`
}

type AnqiAttachment struct {
	Id           uint   `json:"id"`
	FileName     string `json:"file_name"`
	FileLocation string `json:"file_location"`
	FileSize     int64  `json:"file_size"`
	FileMd5      string `json:"file_md5"`
	IsImage      int    `json:"is_image"`
	Logo         string `json:"logo"`
	Thumb        string `json:"thumb"`
}

type AnqiAttachmentResult struct {
	Code int            `json:"code"`
	Msg  string         `json:"msg"`
	Data AnqiAttachment `json:"data"`
}

type AnqiAiRequest struct {
	Keyword    string `json:"keyword"`
	Demand     string `json:"demand"`
	Prompt     string `json:"prompt"`
	Language   string `json:"language"`
	ToLanguage string `json:"to_language"`
	Title      string `json:"title"`
	Content    string `json:"content"`
	TextLength int64  `json:"text_length"`
	AiRemain   int64  `json:"ai_remain"`
	Async      bool   `json:"async"`      // 是否异步处理
	Cost       bool   `json:"cost"`       // 支付需要支付
	ArticleId  int64  `json:"article_id"` // 本地的文档ID

	Type  int   `json:"type"`
	ReqId int64 `json:"req_id"`
}

type AnqiTranslateTextRequest struct {
	Language   string   `json:"language"`
	ToLanguage string   `json:"to_language"`
	Text       []string `json:"text"`   // 需要翻译的文本。可以是字符串，也可以是HTML文章
	Usage      int64    `json:"usage"`  // 消耗Token
	Status     int      `json:"status"` // 返回的时候包含
	UseSelf    bool     `json:"-"`
	Uri        string   `json:"uri"`
	Remark     string   `json:"remark"`
	Count      int64    `json:"count"` // 总量

	OriginTitle   string `json:"origin_title"`
	OriginContent string `json:"origin_content"`
}

type AnqiAiPlanRequest struct {
	ReqId int64 `json:"req_id"`
}

// AnqiAiResult 是结合了2中结构体的内容，一种是plan，一种是article
type AnqiAiResult struct {
	Id          int64  `json:"id"`
	CreatedTime int64  `json:"created_time"`
	Type        int    `json:"type"`
	Language    string `json:"language"`
	ToLanguage  string `json:"to_language"`
	Keyword     string `json:"keyword"`
	Demand      string `json:"demand"`
	PayCount    int64  `json:"pay_count"`
	Status      int    `json:"status"`

	Title         string `json:"title"`
	Content       string `json:"content"`
	ReqId         int64  `json:"req_id"`
	ArticleId     int64  `json:"-"`
	UseSelf       bool   `json:"-"`
	OriginTitle   string `json:"origin_title"`
	OriginContent string `json:"origin_content"`
}

type AnqiAiResponse struct {
	Code int          `json:"code"`
	Msg  string       `json:"msg"`
	Data AnqiAiResult `json:"data"`
}

type AnqiTranslateResponse struct {
	Code int                      `json:"code"`
	Msg  string                   `json:"msg"`
	Data AnqiTranslateTextRequest `json:"data"`
}

type AnqiAiStreamResult struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data string `json:"data"`
}

type AnqiSensitiveResult struct {
	Code int      `json:"code"`
	Msg  string   `json:"msg"`
	Data []string `json:"data"`
}

type AnqiExtractResult struct {
	Code int      `json:"code"`
	Msg  string   `json:"msg"`
	Data []string `json:"data"`
}

type AnqiAiChatResult struct {
	Status  int    `json:"status"`
	Content string `json:"content"`
}

type AnqiTranslateHtmlRequest struct {
	Uri         string   `json:"uri"`
	Html        string   `json:"html"`
	Language    string   `json:"language"`    // 源语言，如果不传，则会自动推断
	ToLanguage  string   `json:"to_language"` // 目标语言，必传
	IgnoreClass []string `json:"ignore_class"`
	IgnoreId    []string `json:"ignore_id"`
}

type AnqiTranslateHtmlResult struct {
	Uri        string `json:"uri"` // 这个一般不用传
	Html       string `json:"html"`
	Language   string `json:"language"`
	ToLanguage string `json:"to_language"`
	Status     int    `json:"status"`
	Count      int64  `json:"count"` // 总量
	Usage      int64  `json:"usage"` // 用量
	Remark     string `json:"remark"`
}

type AnqiTranslateHtmlResponse struct {
	Code int                     `json:"code"`
	Msg  string                  `json:"msg"`
	Data AnqiTranslateHtmlResult `json:"data"`
}

type AnqiTranslateTextResponse struct {
	Code int                      `json:"code"`
	Msg  string                   `json:"msg"`
	Data AnqiTranslateTextRequest `json:"data"`
}

type AnqiAiImage struct {
	Id          int    `json:"id"`
	Usage       int64  `json:"usage"` // 本次请求用量，Token，单次 10000 Token
	Prompt      string `json:"prompt"`
	Type        int    `json:"type"`   // 0 文生图，2 图生图 ...
	Status      string `json:"status"` // waiting / in_progress / success / failure / cancelled
	Result      string `json:"result"` // 链接，有效期1天
	CreatedTime int64  `json:"created_time"`
}

type AnqiImageAiResult struct {
	Code int         `json:"code"`
	Msg  string      `json:"msg"`
	Data AnqiAiImage `json:"data"`
}

type AnqiImageAiHistoriesResult struct {
	Code  int           `json:"code"`
	Msg   string        `json:"msg"`
	Data  []AnqiAiImage `json:"data"`
	Total int64         `json:"total"`
}

// AnqiLogin
// anqi 账号只需要登录一次，全部站点通用，信息记录在
func (w *Website) AnqiLogin(req *request.AnqiLoginRequest) error {
	defaultSite := CurrentSite(nil)
	if w.Id == 1 {
		defaultSite = w
	}
	// 重置
	config.AnqiUser = config.AnqiUserConfig{}
	_ = defaultSite.SaveSettingValue(AnqiSettingKey, config.AnqiUser)
	var result AnqiLoginResult
	_, body, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/login").Send(req).EndStruct(&result)

	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return errs[0]
	}

	if result.Code != 0 {
		return errors.New(result.Msg)
	}

	// login success
	config.AnqiUser = *result.Data
	config.AnqiUser.LoginTime = time.Now().Unix()
	config.AnqiUser.CheckTime = config.AnqiUser.LoginTime
	err := defaultSite.SaveSettingValue(AnqiSettingKey, config.AnqiUser)
	if err != nil {
		return err
	}

	return nil
}

// AnqiRegister 在后台内嵌完成官网账号注册。
//
// 官网 /register 注册成功即返回 token（见 docs/oem-account-api.md），
// 所以这里不需要再走一次 /login；直接把返回的账号信息写成登录态。
// oem 放在请求体里：官网 AuthRegister 优先读 body.oem，header 是兜底。
func (w *Website) AnqiRegister(req *request.AnqiRegisterRequest) error {
	defaultSite := CurrentSite(nil)
	if w.Id == 1 {
		defaultSite = w
	}
	payload := map[string]string{
		"user_name": req.UserName,
		"password":  req.Password,
		"email":     req.Email,
		"phone":     req.Phone,
		"oem":       oemHeader(),
	}
	var result AnqiLoginResult
	_, body, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/register").Send(payload).EndStruct(&result)

	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return errs[0]
	}

	if result.Code != 0 {
		return errors.New(result.Msg)
	}

	if result.Data == nil || result.Data.Token == "" {
		// 官网契约里 data 必带 token；缺失说明协议变了，不能当成功处理。
		return errors.New(w.Tr("RegisterFailedPleaseTryAgain"))
	}

	config.AnqiUser = *result.Data
	config.AnqiUser.LoginTime = time.Now().Unix()
	config.AnqiUser.CheckTime = config.AnqiUser.LoginTime
	if err := defaultSite.SaveSettingValue(AnqiSettingKey, config.AnqiUser); err != nil {
		return err
	}

	return nil
}

// AnqiPackages 拉取官网充值套餐，供后台内嵌的购买弹窗展示。
func (w *Website) AnqiPackages() (*AnqiPackages, error) {
	var result AnqiPackagesResult
	_, body, errs := w.NewAuthReq(gorequest.TypeJSON).Get(AnqiApi + "/packages").EndStruct(&result)

	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return nil, errs[0]
	}

	if result.Code != 0 {
		return nil, errors.New(result.Msg)
	}

	return &result.Data, nil
}

// AnqiRecharge 在官网下单并取回支付参数。
//
// 资金流是官网代收：本地只拿到二维码或跳转地址，不接触任何支付凭据。
func (w *Website) AnqiRecharge(req *request.AnqiRechargeRequest) (*AnqiRechargeOrder, error) {
	if config.AnqiUser.AuthId == 0 || config.AnqiUser.Token == "" {
		return nil, errors.New(w.Tr("PleaseLogInToAnqicmsAccountFirst"))
	}

	var result AnqiRechargeResult
	_, body, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/recharge").Send(req).EndStruct(&result)

	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return nil, errs[0]
	}

	if result.Code != 0 {
		return nil, errors.New(result.Msg)
	}

	return &result.Data, nil
}

// AnqiRechargeStatus 轮询订单状态，已付款时把最新账号信息同步回本地登录态。
//
// 走轮询而不是回调：OEM 客户大量内网部署，官网打不进去，只能客户端主动问。
func (w *Website) AnqiRechargeStatus(orderId string) (*AnqiRechargeStatus, error) {
	var result AnqiRechargeStatusResult
	_, body, errs := w.NewAuthReq(gorequest.TypeJSON).Get(AnqiApi + "/recharge/status").Query("order_id=" + orderId).EndStruct(&result)

	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return nil, errs[0]
	}

	if result.Code != 0 {
		return nil, errors.New(result.Msg)
	}

	if result.Data.Paid && result.Data.User != nil {
		// ⚠️ 官网在这条响应里**故意把 token 清空**（不复用支付通道下发凭据）。
		// 整体覆盖会把本地 token 抹掉，之后所有 /auth 请求都会 401，所以这里必须
		// 先留存再回填——与 AnqiCheckLogin 的字段级合并是同一个原因。
		token := config.AnqiUser.Token
		config.AnqiUser = *result.Data.User
		config.AnqiUser.Token = token
		config.AnqiUser.CheckTime = time.Now().Unix()

		defaultSite := CurrentSite(nil)
		if w.Id == 1 {
			defaultSite = w
		}
		_ = defaultSite.SaveSettingValue(AnqiSettingKey, config.AnqiUser)
	}

	return &result.Data, nil
}

func (w *Website) AnqiCheckLogin(force bool) {
	if config.AnqiUser.AuthId == 0 {
		return
	}
	if !force && config.AnqiUser.CheckTime > time.Now().Add(-3600*time.Second).Unix() {
		return
	}
	defaultSite := CurrentSite(nil)
	if w.Id == 1 {
		defaultSite = w
	}
	var result AnqiLoginResult
	_, body, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/check").Send(config.AnqiUser).EndStruct(&result)

	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		config.AnqiUser.CheckTime = time.Now().Unix()
		return
	}

	if result.Code != 0 {
		// 重置
		config.AnqiUser = config.AnqiUserConfig{}
		_ = defaultSite.SaveSettingValue(AnqiSettingKey, config.AnqiUser)
		return
	}

	// login success
	if result.Data != nil {
		config.AnqiUser.AuthId = result.Data.AuthId
		config.AnqiUser.UserName = result.Data.UserName
		config.AnqiUser.ExpireTime = result.Data.ExpireTime
		config.AnqiUser.Integral = result.Data.Integral
		config.AnqiUser.Status = result.Data.Status
		config.AnqiUser.FreeToken = result.Data.FreeToken
		config.AnqiUser.TotalToken = result.Data.TotalToken
		config.AnqiUser.UnPayToken = result.Data.UnPayToken
		config.AnqiUser.IsOweFee = result.Data.IsOweFee
	}
	config.AnqiUser.CheckTime = time.Now().Unix()
	_ = defaultSite.SaveSettingValue(AnqiSettingKey, config.AnqiUser)
}

func GetAuthInfo() *config.AnqiUserConfig {
	config.AnqiUser.Valid = config.AnqiUser.ExpireTime > time.Now().Unix()

	return &config.AnqiUser
}

func (w *Website) AnqiShareTemplate(req *request.AnqiTemplateRequest) error {
	if config.AnqiUser.AuthId == 0 {
		return errors.New(w.Tr("PleaseLogInToAnqicmsAccountFirst"))
	}
	design, err := w.GetDesignInfo(req.Package, false)
	if err != nil {
		return err
	}
	if req.AutoBackup {
		// 先自动备份
		err = w.BackupDesignData(req.Package)
		if err != nil {
			return err
		}
	}
	// 需要先推送design
	var result AnqiTemplateResult
	designData, err := w.CreateDesignZip(design.Package)
	if err != nil {
		return err
	}
	attach, err := w.AnqiUploadAttachment(designData.Bytes(), design.Package+".zip")
	if err != nil {
		return err
	}
	req.TemplatePath = attach.FileLocation
	req.TemplateType = design.TemplateType
	req.TemplateId = design.TemplateId
	// 开始提交数据
	_, body, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/template/share").Send(req).EndStruct(&result)
	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return errs[0]
	}

	if result.Code != 0 {
		return errors.New(result.Msg)
	}
	design.TemplateId = result.Data.TemplateId
	design.AuthId = result.Data.AuthId
	design.Name = result.Data.Name
	design.Version = result.Data.Version
	design.Description = result.Data.Description
	design.Author = result.Data.Author
	design.Homepage = result.Data.Homepage
	err = w.writeDesignInfo(design)

	return err
}

func (w *Website) AnqiSendFeedback(req *request.AnqiFeedbackRequest) error {
	req.Version = config.Version
	req.Platform = runtime.GOOS
	if req.UserName == "" {
		req.UserName = w.System.SiteName
	}
	if req.Contact == "" {
		req.Contact = w.Contact.Cellphone
	}
	req.Return = "json"
	// 开始提交数据
	var result AnqiDownloadTemplateResult
	_, body, errs := w.NewAuthReq(gorequest.TypeMultipart).SetDebug(true).Post(config.Brand().Website + "/guestbook.html").Send(req).EndStruct(&result)
	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return errs[0]
	}

	if result.Code != 0 {
		return errors.New(result.Msg)
	}

	return nil
}

// replaceFileExt 把文件名后缀替换为实际编码类型，name 无后缀时直接追加。
// realType 来自 encodeImage 的返回值，webp 成功为 "webp"，cwebp 不可用时为 "png"/"jpg"。
func replaceFileExt(name, realType string) string {
	if realType == "" {
		return name
	}
	if ext := filepath.Ext(name); ext != "" {
		name = strings.TrimSuffix(name, ext)
	}
	return name + "." + realType
}

func (w *Website) AnqiUploadAttachment(data []byte, name string) (*AnqiAttachment, error) {
	if config.AnqiUser.AuthId == 0 {
		return nil, errors.New(w.Tr("PleaseLogInToAnqicmsAccountFirst"))
	}

	// 上传之前，先进行图片处理，减少数据的传输
	img, _, err := image.Decode(bytes.NewReader(data))
	if err == nil {
		// 处理成 webp
		buf, realType, err := encodeImage(img, "webp", 85)
		if err == nil {
			data = buf
			// multipart 的 filename 必须与实际编码一致：cwebp 不可用时
			// encodeImage 会静默退化成 png，云端按错误后缀生成缩略图会得到灰底。
			name = replaceFileExt(name, realType)
		}
	}

	var result AnqiAttachmentResult
	_, body, errs := w.NewAuthReq(gorequest.TypeMultipart).Post(AnqiApi+"/template/upload").SendFile(data, name, "attach").EndStruct(&result)
	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return nil, errs[0]
	}
	if result.Code != 0 {
		return nil, errors.New(result.Msg)
	}

	return &result.Data, nil
}

func (w *Website) AnqiDownloadTemplate(req *request.AnqiDownloadTemplateRequest) error {
	var result AnqiDownloadTemplateResult

	_, body, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/template/download").Send(req).EndStruct(&result)
	if len(errs) > 0 {
		library.DebugLog(config.ExecPath+"cache/", "error.log", string(body))
		return errs[0]
	}
	if result.Code != 0 {
		return errors.New(result.Msg)
	}

	downloadUrl, ok := result.Data.(string)
	if !ok {
		return errors.New(w.Tr("ErrorInReadingDownloadAddress"))
	}

	_, body, errs = w.NewAuthReq(gorequest.TypeHTML).Get(downloadUrl).EndBytes()
	if errs != nil {
		return errs[0]
	}

	info := &multipart.FileHeader{
		Filename: filepath.Base(downloadUrl),
		Header:   nil,
		Size:     int64(len(body)),
	}
	file := bytes.NewReader(body)

	// 将模板写入到本地
	err := w.UploadDesignZip(file, info, "")
	if err != nil {
		return err
	}

	return nil
}

// errOfficialTranslateDisabled 是"选了非官方引擎就不许回退官方"的统一错误。
// 用同一个哨兵便于日志/测试识别，也避免各处临时拼接文案。
var errOfficialTranslateDisabled = errors.New("已选择非官方翻译引擎，不回退到安企官方接口")

// requireOfficialTranslate 守住官方翻译接口的最后一道门。
// 只要当前站点选了非官方引擎（或站点还没加载完翻译配置），就不再调用
// AnqiApi 的 /translate 与 /translate/text，直接把配置问题暴露出来。
func (w *Website) requireOfficialTranslate() error {
	if w.PluginTranslate == nil || w.PluginTranslate.Engine != config.TranslateEngineDefault {
		return errOfficialTranslateDisabled
	}
	return nil
}

// nonOfficialEngineForTarget 判断目标语言站点是否明确选了非官方引擎。
// 只负责"拒绝回退"，不接管子站配置：配置仍应放到真正执行翻译的站点上。
// 这样即使主站还是默认值，也不会因为多语言同步而悄悄调用官方接口。
func (w *Website) nonOfficialEngineForTarget(toLanguage string) bool {
	if w == nil || toLanguage == "" {
		return false
	}
	mainSite := w.GetMainWebsite()
	if mainSite == nil || mainSite.MultiLanguage == nil || !mainSite.MultiLanguage.Open {
		return false
	}
	for _, sub := range mainSite.MultiLanguage.SubSites {
		if sub.Id == 0 || !strings.EqualFold(sub.Language, toLanguage) {
			continue
		}
		subSite := GetWebsite(sub.Id)
		if subSite != nil && subSite.PluginTranslate != nil && subSite.PluginTranslate.Engine != config.TranslateEngineDefault {
			return true
		}
	}
	return false
}

// AnqiTranslateString 翻译任意文本内容
func (w *Website) AnqiTranslateString(req *AnqiTranslateTextRequest) (result *AnqiTranslateTextRequest, err error) {
	if req.Language == "" {
		req.Language = w.System.Language
	}
	if req.ToLanguage == "" {
		return nil, errors.New(w.Tr("PleaseSelectTargetLanguage"))
	}
	// 如果不是正常的文本，如读取的是二进制文件，如图片内容等，则不进行翻译
	if !utf8.ValidString(strings.Join(req.Text, "")) {
		return req, nil
	}
	// 如果设置了使用AI翻译，则使用自己翻译
	if w.PluginTranslate.Engine != config.TranslateEngineDefault {
		result, err = w.SelfAiTranslateResult(req)
		if err != nil {
			return nil, err
		}
		if len(result.Text) < len(req.Text) {
			return nil, errors.New("text num error")
		}
		result.UseSelf = true

		// 记录翻译记录
		AddTranslateLog(result)

		return result, nil
	} else {
		if err := w.requireOfficialTranslate(); err != nil {
			return nil, err
		}
		if w.nonOfficialEngineForTarget(req.ToLanguage) {
			return nil, errOfficialTranslateDisabled
		}
		var res AnqiTranslateResponse
		_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Timeout(60 * time.Second).Post(AnqiApi + "/translate").Send(req).EndStruct(&res)
		if len(errs) > 0 {
			return nil, errs[0]
		}
		if res.Code != 0 {
			return nil, errors.New(res.Msg)
		}
		if len(res.Data.Text) < len(req.Text) {
			return nil, errors.New("text num error")
		}
		res.Data.UseSelf = false
		// 记录翻译记录
		AddTranslateLog(&res.Data)

		return &res.Data, nil
	}
}

func (w *Website) AnqiAiPseudoArticle(archive *model.Archive, isDraft bool) error {
	archiveData, err := w.GetArchiveDataById(archive.Id)
	if err != nil {
		return err
	}

	req := &AnqiAiRequest{
		Title:    archive.Title,
		Content:  archiveData.Content,
		Language: w.System.Language, // 以系统语言为标准
		Async:    true,              // 异步返回结果
	}
	if w.AiGenerateConfig.AiEngine != config.AiEngineDefault {
		req, err = w.SelfAiPseudoResult(req)
		if err != nil {
			return err
		}
		archive.Title = req.Title
		archive.Description = library.ParseDescription(strings.ReplaceAll(library.StripTags(req.Content), "\n", " "), 250)
		archive.HasPseudo = 1
		tx := w.DB
		if isDraft {
			tx = tx.Model(&model.ArchiveDraft{})
		} else {
			tx = tx.Model(&model.Archive{})
		}
		err = tx.Where("id = ?", archive.Id).UpdateColumns(map[string]interface{}{
			"title":       archive.Title,
			"description": archive.Description,
			"has_pseudo":  archive.HasPseudo,
		}).Error
		// 再保存内容
		archiveData.Content = req.Content
		w.DB.Save(archiveData)
		// 添加到plan，并标记完成
		result := AnqiAiResult{
			Type:      config.AiArticleTypeAiPseudo,
			Language:  req.Language,
			Keyword:   req.Keyword,
			Demand:    req.Demand,
			Status:    config.AiArticleStatusCompleted,
			Title:     req.Title,
			Content:   req.Content,
			ArticleId: archive.Id,
		}
		_, err = w.SaveAiArticlePlan(&result, true)
	} else {
		var result AnqiAiResponse
		_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/ai/pseudo").Send(req).EndStruct(&result)
		if len(errs) > 0 {
			return errs[0]
		}
		if result.Code != 0 {
			return errors.New(result.Msg)
		}
		// 添加到plan中
		result.Data.Status = config.AiArticleStatusDoing
		result.Data.ArticleId = archive.Id
		_, err = w.SaveAiArticlePlan(&result.Data, false)
		if err != nil {
			return err
		}
	}

	return nil
}

// AnqiAiGenerateArticle 该函数尝试采用同步返回
func (w *Website) AnqiAiGenerateArticle(keyword *model.Keyword) (int, error) {
	// 检查是否生成过
	_, err := w.GetAiArticlePlanByKeyword(config.AiArticleTypeGenerate, keyword.Title)
	if err == nil {
		//log.Println("已存在于数据库", keyword.Title)
		return 1, nil
	}

	req := &AnqiAiRequest{
		Keyword:  keyword.Title,
		Language: w.System.Language, // 以系统语言为标准
		Demand:   w.AiGenerateConfig.Demand,
		Async:    true,
	}
	if w.AiGenerateConfig.AiEngine != config.AiEngineDefault {
		req, err = w.SelfAiGenerateResult(req)
		if err != nil {
			return 0, err
		}
		var content = strings.Split(req.Content, "\n")
		if w.AiGenerateConfig.InsertImage == config.CollectImageInsert && len(w.AiGenerateConfig.Images) > 0 {
			img := w.AiGenerateConfig.Images[rand.Intn(len(w.AiGenerateConfig.Images))]
			index := len(content) / 3
			content = append(content, "")
			copy(content[index+1:], content[index:])
			imgTag := "<img src='" + img + "' alt='" + req.Title + "' />"
			// ![新的图片](http://xxx/xxx.webp)
			if w.Content.Editor == "markdown" {
				imgTag = fmt.Sprintf("![%s](%s)", req.Title, img)
			}
			content[index] = imgTag
		}
		if w.AiGenerateConfig.InsertImage == config.CollectImageCategory {
			// 根据分类每次只取其中一张
			img := w.GetRandImageFromCategory(w.AiGenerateConfig.ImageCategoryId, keyword.Title)
			if len(img) > 0 {
				index := len(content) / 3
				content = append(content, "")
				copy(content[index+1:], content[index:])
				imgTag := "<img src='" + img + "' alt='" + req.Title + "' />"
				// ![新的图片](http://xxx/xxx.webp)
				if w.Content.Editor == "markdown" {
					imgTag = fmt.Sprintf("![%s](%s)", req.Title, img)
				}
				content[index] = imgTag
			}
		}

		categoryId := keyword.CategoryId
		if categoryId == 0 {
			if len(w.AiGenerateConfig.CategoryIds) > 0 {
				categoryId = w.AiGenerateConfig.CategoryIds[rand.Intn(len(w.AiGenerateConfig.CategoryIds))]
			} else if w.AiGenerateConfig.CategoryId > 0 {
				categoryId = w.AiGenerateConfig.CategoryId
			}
			if categoryId == 0 {
				var category model.Category
				w.DB.Where("module_id = 1").Take(&category)
				w.AiGenerateConfig.CategoryIds = []uint{category.Id}
				categoryId = category.Id
			}
		}

		archiveReq := request.Archive{
			Title:      req.Title,
			ModuleId:   0,
			CategoryId: categoryId,
			Keywords:   library.Ptr(keyword.Title),
			Content:    strings.Join(content, "\n"),
			KeywordId:  library.Ptr(keyword.Id),
			OriginUrl:  keyword.Title,
			OriginId:   library.Ptr(config.ArchiveFromAi),
			ForceSave:  true,
		}
		if w.AiGenerateConfig.SaveType == 0 {
			archiveReq.Draft = true
		} else {
			archiveReq.Draft = false
		}
		archive, err2 := w.SaveArchive(&archiveReq)
		if err2 != nil {
			log.Println("保存AI文章出错：", archiveReq.Title, err2.Error())
			return 0, nil
		}
		//文章计数
		w.UpdateTodayArticleCount(0, 1)
		// 添加到plan，并标记完成
		result := AnqiAiResult{
			Type:      config.AiArticleTypeGenerate,
			Language:  req.Language,
			Keyword:   req.Keyword,
			Demand:    req.Demand,
			Status:    config.AiArticleStatusCompleted,
			Title:     req.Title,
			Content:   req.Content,
			ArticleId: archive.Id,
		}
		_, err = w.SaveAiArticlePlan(&result, true)
	} else {
		var result AnqiAiResponse
		_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/ai/generate").Send(req).EndStruct(&result)
		if len(errs) > 0 {
			return 0, errs[0]
		}
		if result.Code != 0 {
			return 0, errors.New(result.Msg)
		}
		// 添加到plan中
		result.Data.Status = config.AiArticleStatusDoing
		plan, err2 := w.SaveAiArticlePlan(&result.Data, false)
		if err2 != nil {
			return 0, err2
		}
		// 同步等待数据, 最多等待5分钟, 10秒检查一次
		for i := 0; i < 30; i++ {
			time.Sleep(10 * time.Second)
			err = w.AnqiSyncAiPlanResult(plan)
			if err == nil {
				break
			}
			if !errors.Is(err, ErrDoing) {
				// 不是继续等待的类型，跳出
				break
			}
		}
	}

	return 1, nil
}

func (w *Website) AnqiSyncAiPlanResult(plan *model.AiArticlePlan) error {
	var err error
	// 重新检查状态
	plan, err = w.GetAiArticlePlanById(plan.Id)
	if err != nil {
		w.DB.Model(plan).UpdateColumn("status", config.AiArticleStatusError)
		return err
	}
	if plan.ReqId == 0 {
		w.DB.Model(plan).UpdateColumn("status", config.AiArticleStatusError)
		return errors.New("req-id is empty")
	}
	if plan.Status != config.AiArticleStatusDoing {
		return errors.New(w.Tr("ThePlanHasBeenProcessed"))
	}
	req := &AnqiAiRequest{
		ReqId: plan.ReqId,
	}
	var result AnqiAiResponse
	_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/ai/syncplan").Send(req).EndStruct(&result)
	if len(errs) > 0 {
		return errs[0]
	}
	if result.Code != 0 {
		plan.Status = config.AiArticleStatusError
		w.DB.Model(plan).UpdateColumn("status", plan.Status)
		return errors.New(result.Msg)
	}
	if result.Data.Status == config.AiArticleStatusDoing || result.Data.Status == config.AiArticleStatusWaiting {
		// 进行中，跳过
		return ErrDoing
	}
	if result.Data.Status == config.AiArticleStatusCompleted {
		// 异步返回的不记录log
		// 成功
		if plan.ArticleId > 0 {
			// 更新文章
			// 如果是草稿，则更新草稿箱，查询正式表不存在的话，就认为是草稿
			_, err = w.GetArchiveById(plan.ArticleId)
			tx := w.DB
			if err != nil {
				// 不存在，视为草稿
				tx = tx.Model(&model.ArchiveDraft{})
			} else {
				tx = tx.Model(&model.Archive{})
			}
			tx.Where(dialect.Q(tx, "`id` = ?"), plan.ArticleId).UpdateColumns(map[string]interface{}{
				"title":       result.Data.Title,
				"description": library.ParseDescription(strings.ReplaceAll(library.StripTags(result.Data.Content), "\n", " "), 250),
			})
			// 再保存内容
			w.DB.Model(&model.ArchiveData{}).Where(dialect.Q(w.DB, "`id` = ?"), plan.ArticleId).UpdateColumn("content", result.Data.Content)
			// 更新plan
			plan.Status = config.AiArticleStatusCompleted
			w.DB.Model(plan).UpdateColumn("status", plan.Status)
		} else {
			// 先检查是否已经入库过了
			_, err2 := w.GetArchiveByTitle(result.Data.Title)
			if err2 == nil {
				// 已存在
				plan.Status = config.AiArticleStatusCompleted
				w.DB.Model(plan).UpdateColumn("status", plan.Status)
				return nil
			}
			var content = strings.Split(req.Content, "\n")
			if w.AiGenerateConfig.InsertImage == config.CollectImageInsert && len(w.AiGenerateConfig.Images) > 0 {
				img := w.AiGenerateConfig.Images[rand.Intn(len(w.AiGenerateConfig.Images))]
				index := len(content) / 3
				content = append(content, "")
				copy(content[index+1:], content[index:])
				imgTag := "<img src='" + img + "' alt='" + req.Title + "' />"
				content[index] = imgTag
			}
			if w.AiGenerateConfig.InsertImage == config.CollectImageCategory {
				// 根据分类每次只取其中一张
				img := w.GetRandImageFromCategory(w.AiGenerateConfig.ImageCategoryId, result.Data.Keyword)
				if len(img) > 0 {
					index := len(content) / 3
					content = append(content, "")
					copy(content[index+1:], content[index:])
					imgTag := "<img src='" + img + "' alt='" + req.Title + "' />"
					content[index] = imgTag
				}
			}
			var keyword *model.Keyword
			categoryId := w.AiGenerateConfig.CategoryId
			if len(w.AiGenerateConfig.CategoryIds) > 0 {
				categoryId = w.AiGenerateConfig.CategoryIds[rand.Intn(len(w.AiGenerateConfig.CategoryIds))]
			}
			keyword, err = w.GetKeywordByTitle(plan.Keyword)
			if err == nil {
				if keyword.CategoryId > 0 {
					categoryId = keyword.CategoryId
				}
			}
			if categoryId == 0 {
				var category model.Category
				w.DB.Where("module_id = 1").Take(&category)
				w.AiGenerateConfig.CategoryIds = []uint{category.Id}
				categoryId = category.Id
			}

			archive := request.Archive{
				Title:      result.Data.Title,
				ModuleId:   0,
				CategoryId: categoryId,
				Keywords:   library.Ptr(result.Data.Keyword),
				Content:    result.Data.Content,
				ForceSave:  true,
			}
			if keyword != nil {
				archive.KeywordId = library.Ptr(keyword.Id)
				archive.OriginUrl = keyword.Title
			}
			if w.AiGenerateConfig.SaveType == 0 {
				archive.Draft = true
			} else {
				archive.Draft = false
			}
			res, err := w.SaveArchive(&archive)
			if err != nil {
				log.Println("保存AI文章出错：", archive.Title, err.Error())
				return err
			}
			//文章计数
			w.UpdateTodayArticleCount(0, 1)
			// 更新plan
			plan.ArticleId = res.Id
			plan.Status = config.AiArticleStatusCompleted
			w.DB.Model(plan).UpdateColumns(map[string]interface{}{
				"status":     plan.Status,
				"article_id": plan.ArticleId,
			})
		}
		// 如果是AI改写
		if plan.Type == config.AiArticleTypeAiPseudo {
			w.DB.Model(&model.Archive{}).Where(dialect.Q(w.DB, "`id` = ?"), plan.ArticleId).UpdateColumn("has_pseudo", 1)
		}
	} else {
		// 其它类型
		plan.Status = result.Data.Status
		w.DB.Model(plan).UpdateColumn("status", plan.Status)
		return errors.New(w.Tr("OtherErrors"))
	}

	return nil
}

type StreamData struct {
	Content  string `json:"content"`
	Err      string `json:"err"`
	Finished bool   `json:"finished"`
}

type AiStreamStore struct {
	mu   sync.Mutex
	list map[string]*StreamData
}

func (a *AiStreamStore) UpdateStreamData(streamId, content, err string, finished bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	data, ok := a.list[streamId]
	if !ok {
		data = &StreamData{}
		a.list[streamId] = data
	}
	data.Content = data.Content + content
	data.Err = err
	data.Finished = finished
}

func (a *AiStreamStore) LoadStreamData(streamId string) (content, err string, finished bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	data, ok := a.list[streamId]
	if !ok {
		return "", "", true
	}
	content = data.Content
	err = data.Err
	finished = data.Finished
	data.Content = ""

	return
}

func (a *AiStreamStore) DeleteStreamData(streamId string) {
	a.mu.Lock()
	defer a.mu.Unlock()

	delete(a.list, streamId)
}

var AiStreamResults = AiStreamStore{
	mu:   sync.Mutex{},
	list: map[string]*StreamData{},
}

func (w *Website) AnqiLoadStreamData(streamId string) (content, err string, finished bool) {
	return AiStreamResults.LoadStreamData(streamId)
}

func (w *Website) AnqiAiGenerateStream(keyword *request.KeywordRequest) (string, error) {
	req := &AnqiAiRequest{
		Keyword:  keyword.Title,
		Demand:   keyword.Demand,
		Language: w.System.Language, // 以系统语言为标准
	}

	streamId := strconv.FormatInt(time.Now().UnixMilli(), 10)
	if w.AiGenerateConfig.AiEngine != config.AiEngineDefault {
		prompt := "以\"" + req.Keyword + "\"为题生成一篇SEO文章。 要求如下: 1.充分理解标题的意思,为文章确定一个主题;2.文章字数1000-1500字,避免冗长,追求表达清晰; 3.自然引用,无明显痕迹;逻辑严谨,内容连贯无歧义; 4.关键词恰当融入,避免堆砌; 5.文章需要一个标题，标题放在第一行; 6.重点内容采用加粗、斜体等标记并且确保文章原创度高于90%;7.文章无需结束语。"
		if strings.HasPrefix(req.Language, config.LanguageEn) || strings.HasPrefix(w.AiGenerateConfig.Language, config.LanguageEn) {
			prompt = "Generate an SEO article titled '" + req.Keyword + "'. The requirements are as follows: 1. Fully understand the meaning of the title and determine a theme for the article; 2. The word count of the article should be 1000-1500 words, avoiding being lengthy and pursuing clear expression; 3. Natural citation without obvious traces; Rigorous logic, coherent and unambiguous content; 4. Incorporate keywords appropriately and avoid piling them up; 5. The article needs a title, which should be placed on the first line; 6. Key content should be marked in bold, italics, etc., and the originality of the article should be ensured to be above 90%; 8. The article does not require a conclusion."
		}
		if len(req.Demand) > 0 {
			prompt += "\n" + req.Demand
		}
		if w.AiGenerateConfig.AiEngine == config.AiEngineOpenAI {
			if !w.AiGenerateConfig.ApiValid {
				return "", errors.New(w.Tr("InterfaceUnavailable"))
			}
			key := w.GetOpenAIKey()
			if key == "" {
				return "", errors.New(w.Tr("NoAvailableKey"))
			}
			stream, err := w.GetOpenAIStreamResponse(key, prompt)
			if err != nil {
				msg := err.Error()
				re, _ := regexp.Compile(`code: (\d+),`)
				match := re.FindStringSubmatch(msg)
				if len(match) > 1 {
					if match[1] == "401" || match[1] == "429" {
						// Key 已失效
						w.SetOpenAIKeyInvalid(key)
					}
				}
				return "", err
			}
			go func() {
				defer stream.Close()
				for {
					resp, err2 := stream.Recv()
					if errors.Is(err2, io.EOF) {
						break
					}
					if err2 != nil {
						err = err2
						fmt.Printf("\nStream error: %v\n", err2)
						break
					}
					AiStreamResults.UpdateStreamData(streamId, resp.Choices[0].Delta.Content, "", false)
				}
				if err != nil {
					if strings.Contains(err.Error(), "You exceeded your current quota") {
						w.SetOpenAIKeyInvalid(key)
					}

					AiStreamResults.UpdateStreamData(streamId, "", err.Error(), true)
				} else {
					AiStreamResults.UpdateStreamData(streamId, "", "", true)
				}

				time.AfterFunc(5*time.Second, func() {
					AiStreamResults.DeleteStreamData(streamId)
				})
			}()
		} else if w.AiGenerateConfig.AiEngine == config.AiEngineSpark {
			buf, _, err := GetSparkStream(w.AiGenerateConfig.Spark, prompt)
			if err != nil {
				return "", err
			}
			go func() {
				for {
					line := <-buf

					if line == "EOF" {
						break
					}

					AiStreamResults.UpdateStreamData(streamId, line, "", false)
				}
				AiStreamResults.UpdateStreamData(streamId, "", "", true)

				time.AfterFunc(5*time.Second, func() {
					AiStreamResults.DeleteStreamData(streamId)
				})
			}()
		} else {
			// 错误
			return "", errors.New(w.Tr("NoAiGenerationSourceSelected"))
		}
	} else {
		buf, _ := json.Marshal(req)

		client := &http.Client{
			Timeout: 300 * time.Second,
		}
		anqiReq, err := http.NewRequest("POST", AnqiApi+"/ai/stream", bytes.NewReader(buf))
		if err != nil {
			return "", err
		}
		anqiReq.Header.Add("token", config.AnqiUser.Token)
		anqiReq.Header.Add("User-Agent", userAgent())
		anqiReq.Header.Add("oem", oemHeader())
		anqiReq.Header.Add("domain", w.System.BaseUrl)
		resp, err := client.Do(anqiReq)
		if err != nil {
			return "", err
		}

		go func() {
			// 开始处理
			defer resp.Body.Close()
			reader := bufio.NewReader(resp.Body)
			for {
				line, err2 := reader.ReadBytes('\n')
				var isEof bool
				if err2 != nil {
					isEof = true
				}
				var aiResponse AnqiAiStreamResult
				err2 = json.Unmarshal(line, &aiResponse)
				if err2 != nil {
					if isEof {
						AiStreamResults.UpdateStreamData(streamId, "", "", true)
						break
					}
					continue
				}
				AiStreamResults.UpdateStreamData(streamId, aiResponse.Data, "", isEof)

				if aiResponse.Code != 0 {
					AiStreamResults.UpdateStreamData(streamId, "", aiResponse.Msg, true)
					return
				}
			}
		}()
	}

	return streamId, nil
}

func (w *Website) AnqiSyncSensitiveWords() error {
	var result AnqiSensitiveResult
	_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/sensitive/sync").EndStruct(&result)
	if len(errs) > 0 {
		return errs[0]
	}
	if result.Code != 0 {
		return errors.New(result.Msg)
	}

	if len(result.Data) > 0 {
		w.SensitiveWords = result.Data
		w2 := websites.MustGet(w.Id)
		w2.SensitiveWords = result.Data
		w.SaveSettingValue(SensitiveWordsKey, w.SensitiveWords)
	}

	return nil
}

func (w *Website) AnqiExtractKeywords(req *request.AnqiExtractRequest) ([]string, error) {
	var result AnqiExtractResult

	_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/extract/keywords").Send(req).EndStruct(&result)
	if len(errs) > 0 {
		return nil, errs[0]
	}
	if result.Code != 0 {
		return nil, errors.New(result.Msg)
	}

	if len(result.Data) > 0 {
		return result.Data, nil
	}

	return nil, nil
}

func (w *Website) AnqiExtractDescription(req *request.AnqiExtractRequest) ([]string, error) {
	var result AnqiExtractResult

	_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/extract/summarize").Send(req).EndStruct(&result)
	if len(errs) > 0 {
		return nil, errs[0]
	}
	if result.Code != 0 {
		return nil, errors.New(result.Msg)
	}

	if len(result.Data) > 0 {
		return result.Data, nil
	}

	return nil, nil
}

func AddTranslateLog(result *AnqiTranslateTextRequest) {
	if len(result.Text) == 0 {
		return
	}
	// 直接用 defaultDB：GetDefaultDB() 在 defaultDB 为 nil 且配置里配了库时
	// 会尝试连接、失败就 os.Exit(-1)。日志函数不该有能力把进程带走
	// （半初始化站点、单元测试都会走到这里）。
	if defaultDB == nil {
		return
	}
	// translate log 只记录到主站点的库里
	db := defaultDB
	title := result.Text[0]
	if utf8.RuneCountInString(title) > 190 {
		title = string([]rune(title)[:190])
	}
	// md5 的值 = 原始字符串+翻译的语言
	md5Str := library.Md5(fmt.Sprint(result.Text) + "-" + result.ToLanguage)
	logData := model.TranslateLog{
		Language:    result.Language,
		ToLanguage:  result.ToLanguage,
		OriginTitle: title,
		Md5:         md5Str,
	}

	q := db.Model(&model.TranslateLog{})
	if dialect.Of(db).Kind() == dialect.Postgres {
		// translate_logs.md5 只有普通索引（翻译日志允许重复），不是唯一约束：
		// PG 的 ON CONFLICT ("md5") 会直接报 42P10。MySQL 侧该冲突键在非唯一
		// 索引下同样从不命中（等价于普通 INSERT），因此 PG 走普通插入保持语义一致。
		q.Create(&logData)
	} else {
		q.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "md5"}},
			UpdateAll: true,
		}).Where(dialect.Q(db, "`md5` = ?"), md5Str).Create(&logData)
	}
}

func AddTranslateHtmlLog(result *AnqiTranslateHtmlResult) {
	// 同 AddTranslateLog：defaultDB 未就绪时直接跳过，不触发懒连接与 os.Exit。
	if defaultDB == nil {
		return
	}
	// translate log 只记录到主站点的库里
	db := defaultDB
	if len(result.Uri) > 190 {
		result.Uri = result.Uri[:190]
	}
	logData := model.TranslateHtmlLog{
		Uri:        result.Uri,
		Language:   result.Language,
		ToLanguage: result.ToLanguage,
		Count:      result.Count,
		UseCount:   result.Usage,
		Status:     result.Status,
		Remark:     result.Remark,
	}

	db.Model(&model.TranslateHtmlLog{}).Create(&logData)
}

// AnqiTranslateHtml 多语言html翻译，从原站语言翻译成目标语言
func (w *Website) AnqiTranslateHtml(req *AnqiTranslateHtmlRequest) (content string, err error) {
	// 这个入口历史上无条件打官方 /translate/text。调用方已经按引擎分过流，
	// 这里再守一次：非官方引擎绝不能因为误调用而悄悄回退到官方接口。
	if err := w.requireOfficialTranslate(); err != nil {
		return "", err
	}
	if w.nonOfficialEngineForTarget(req.ToLanguage) {
		return "", errOfficialTranslateDisabled
	}
	if req.Language == "" {
		req.Language = w.System.Language
	}
	if req.ToLanguage == "" {
		return "", errors.New(w.Tr("PleaseSelectTargetLanguage"))
	}

	// 先转成texts，再翻译
	// 解析HTML
	doc, err := html.Parse(strings.NewReader(req.Html))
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
			textMd5 := library.Md5(req.Language + "-" + req.ToLanguage + "-" + text)
			var textLog model.TranslateTextLog
			if err := w.DB.Where(dialect.Q(w.DB, "`md5` = ?"), textMd5).First(&textLog).Error; err == nil {
				textMap[text] = textLog.Translated
			} else {
				uncachedTexts = append(uncachedTexts, text)
			}
		}
	} else {
		uncachedTexts = append(uncachedTexts, uniqueTexts...)
	}
	//
	uniqueTexts = uncachedTexts
	// 处理未缓存的文本
	if len(uniqueTexts) > 0 {
		var req2 = AnqiTranslateTextRequest{
			Text:       uniqueTexts,
			Language:   req.Language,
			ToLanguage: req.ToLanguage,
			Uri:        req.Uri,
		}

		var res AnqiTranslateTextResponse
		_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Timeout(60 * time.Second).Post(AnqiApi + "/translate/text").Send(req2).EndStruct(&res)
		if len(errs) > 0 {
			msg := errs[0].Error()
			if utf8.RuneCountInString(msg) > 190 {
				msg = string([]rune(msg)[:190])
			}
			AddTranslateHtmlLog(&AnqiTranslateHtmlResult{
				Uri:        req.Uri,
				Html:       "",
				Language:   req.Language,
				ToLanguage: req.ToLanguage,
				Remark:     msg,
			})
			return "", errs[0]
		}
		if res.Code != 0 {
			msg := res.Msg
			if utf8.RuneCountInString(msg) > 190 {
				msg = string([]rune(msg)[:190])
			}
			AddTranslateHtmlLog(&AnqiTranslateHtmlResult{
				Uri:        req.Uri,
				Html:       "",
				Language:   req.Language,
				ToLanguage: req.ToLanguage,
				Remark:     msg,
			})
			return "", errors.New(res.Msg)
		}
		// 条数校验必须放在"记成功日志"之前：接口少回条数时，原代码只跳过
		// 超出部分，对应文本在 textMap 里留空 —— 替换回 HTML 就是把页面文字
		// 清空，额度花了、页面还变空白。与 AnqiTranslateString 的 text num
		// error 保持一致，整页判失败。
		ln := len(res.Data.Text)
		if len(uniqueTexts) > 0 && ln < len(uniqueTexts) {
			msg := fmt.Sprintf("翻译接口返回条数不足：请求 %d 条，返回 %d 条", len(uniqueTexts), ln)
			AddTranslateHtmlLog(&AnqiTranslateHtmlResult{
				Uri:        req.Uri,
				Html:       "",
				Language:   req.Language,
				ToLanguage: req.ToLanguage,
				Remark:     msg,
			})
			return "", errors.New(msg)
		}
		// 是否需要记录翻译日志？要的
		res.Data.Uri = req.Uri // 因为返回的没有这个，因此这里要补上
		res.Data.Status = 1
		AddTranslateHtmlLog(&AnqiTranslateHtmlResult{
			Uri:        req.Uri,
			Language:   req.Language,
			ToLanguage: req.ToLanguage,
			Count:      res.Data.Count,
			Remark:     res.Data.Remark,
			Usage:      res.Data.Usage,
			Status:     res.Data.Status,
		})

		for i, text := range uniqueTexts {
			if i < ln {
				translated := res.Data.Text[i]
				// 数据库存储内容
				if translated != "" && w.DB != nil {
					textMd5 := library.Md5(req.Language + "-" + req.ToLanguage + "-" + text)
					textLog := model.TranslateTextLog{
						Md5:        textMd5,
						Language:   req.Language,
						ToLanguage: req.ToLanguage,
						Text:       text,
						Translated: translated,
					}
					_ = w.DB.Where(dialect.Q(w.DB, "`md5` = ?"), textMd5).FirstOrCreate(&textLog).Error
				} else {
					log.Printf("no translate text, %+v", text)
				}

				textMap[text] = translated
			}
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
	//////////

	return output.String(), nil
}

func (w *Website) AnqiGetImageAiResponse(req *request.AnqiImageAiRequest) (*AnqiAiImage, error) {
	var result AnqiImageAiResult
	_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Post(AnqiApi + "/ai/image").Send(req).EndStruct(&result)
	if len(errs) > 0 {
		return nil, errs[0]
	}
	if result.Code != 0 {
		return nil, errors.New(result.Msg)
	}

	return &result.Data, nil
}

func (w *Website) AnqiGetAiGenerateImageHistories(page int, pageSize int) ([]AnqiAiImage, int64) {
	var result AnqiImageAiHistoriesResult
	_, _, errs := w.NewAuthReq(gorequest.TypeJSON).Get(AnqiApi + "/ai/image/histories").Query(map[string]string{
		"page":  strconv.Itoa(page),
		"limit": strconv.Itoa(pageSize),
	}).EndStruct(&result)
	if len(errs) > 0 {
		return nil, 0
	}

	return result.Data, result.Total
}

// anqiAuthTransport 是所有认证请求（NewAuthReq）共享的包级 Transport。
//
// gorequest.New() 默认给每个请求新建一个 Transport 且 DisableKeepAlives=true，
// 导致每个请求都要完整走一次 TCP 建连 + TLS 握手、连接永不复用；AI 计划批量
// 轮询场景下每秒数十次握手（叠加握手帧与重传）直接打满外网带宽。
// 认证请求统一挂到这份开启 keep-alive 的共享 Transport 上，由 net/http
// 连接池按 host 复用长连接，从根上砍掉握手开销。
// http.Transport 并发安全，共享使用正是 net/http 的设计用法。
var (
	anqiAuthTransportOnce sync.Once
	anqiAuthTransport     *http.Transport
)

func anqiSharedAuthTransport() *http.Transport {
	anqiAuthTransportOnce.Do(func() {
		anqiAuthTransport = &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
			ForceAttemptHTTP2:   true,
			// DisableKeepAlives 保持默认 false：认证请求必须复用长连接。
		}
	})
	return anqiAuthTransport
}

func (w *Website) NewAuthReq(contentType string) *gorequest.SuperAgent {
	req := gorequest.New().
		SetDoNotClearSuperAgent(true).
		Timeout(300*time.Second).
		Type(contentType).
		Set("token", config.AnqiUser.Token).
		//set key header
		Set("domain", w.System.BaseUrl).
		//set oem header
		Set("oem", oemHeader()).
		Set("User-Agent", userAgent())
	// 覆盖 gorequest 默认的「每请求新建 + 禁用 keep-alive」Transport：
	// gorequest 在 makeRequest 发请求前会把 s.Transport 挂到 s.Client 上，
	// 因此在链式调用之后替换 s.Transport 即可让本次请求复用共享连接池。
	// 每个 SuperAgent 仍持有独立的 Cookie Jar 与 300s 超时，行为不变。
	req.Transport = anqiSharedAuthTransport()

	return req
}

// Restart first need to stop iris. so it will call after iris shutdown complete.
func Restart() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// 升级换主程序后，/proc/self/exe 会指向被改名或已删除的 inode（甚至带 " (deleted)"），
	// 直接 exec 会失败把服务留在已退出状态。归一化 + 回落见 resolveRestartTarget。
	self, err = resolveRestartTarget(self)
	if err != nil {
		return err
	}
	args := os.Args
	env := os.Environ()
	// Windows does not support exec syscall.
	if runtime.GOOS == "windows" {
		cmd := exec.Command(self, args[1:]...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		cmd.Env = env
		err = cmd.Run()
		if err == nil {
			os.Exit(0)
		}
		return err
	}
	return syscall.Exec(self, args, env)
}

func Shutdown() {
	sites := GetWebsites()
	for _, w := range sites {
		shutdownWebsite(w)
	}
}

// shutdownWebsite 是单个站点的停机序列：停渠道长连接 → 停通知工作者 → 关库 → 关日志。
//
// 顺序不能换：两个后台循环都会周期性读写数据库（续租、扫表、UPDATE 投递行），
// 关库之后再停就是让它们对着已关闭的连接打空转。
func shutdownWebsite(w *Website) {
	if w == nil {
		return
	}
	// 先取消渠道长连接并等待 worker 退出，再关闭数据库：
	// 反过来 worker 的续租会打到已关闭的连接上。
	w.StopChannelManager()
	// 通知工作者与渠道管理器同生命周期，同样必须先停。
	w.StopNotifyWorker()
	w.StopVideoWorker()
	// 关闭数据库
	if w.DB != nil {
		db, err := w.DB.DB()
		if err == nil {
			_ = db.Close()
		}
	}
	// 关闭日志文件
	if w.StatisticLog != nil {
		w.StatisticLog.Close()
	}
}
