package provider

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kataras/iris/v12/i18n"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/pkg/ai/eino"
	"kandaoni.com/anqicms/provider/sms"
	"kandaoni.com/anqicms/response"
)

const (
	SystemSettingKey   = "system"
	ContentSettingKey  = "content"
	IndexSettingKey    = "index"
	ContactSettingKey  = "contact"
	ShippingSettingKey = "shipping"
	SafeSettingKey     = "safe"
	BannerSettingKey   = "banner"
	SensitiveWordsKey  = "sensitive_words"
	InstallTimeKey     = "install_time"
	CacheTypeKey       = "cache_type"
	DiyFieldsKey       = "diy_fields"

	PushSettingKey           = "push"
	SitemapSettingKey        = "sitemap"
	RewriteSettingKey        = "rewrite"
	AnchorSettingKey         = "anchor"
	GuestbookSettingKey      = "guestbook"
	UploadFilesSettingKey    = "upload_file"
	SendmailSettingKey       = "sendmail"
	SmsSettingKey            = "sms"
	ImportApiSettingKey      = "import_api"
	StorageSettingKey        = "storage"
	PaySettingKey            = "pay"
	WeappSettingKey          = "weapp"
	WechatSettingKey         = "wechat"
	RetailerSettingKey       = "retailer"
	UserSettingKey           = "user"
	OrderSettingKey          = "order"
	FulltextSettingKey       = "fulltext"
	TitleImageSettingKey     = "title_image"
	WatermarkSettingKey      = "watermark"
	HtmlCacheSettingKey      = "html_cache"
	AnqiSettingKey           = "anqi"
	AiGenerateSettingKey     = "ai_generate"
	TimeFactorKey            = "time_factor"
	LimiterSettingKey        = "limiter"
	MultiLangSettingKey      = "multi_lang"
	TranslateSettingKey      = "translate"
	JsonLdSettingKey         = "json_ld"
	GeoSettingKey            = "geo"
	TagFieldsSettingKey      = "tag_fields"
	AkismetSettingKey        = "akismet"
	GoogleAuthSettingKey     = "google_auth"
	CurrencySettingKey       = "currency"
	CommunicationSettingKey  = "communication"
	GoogleMerchantSettingKey = "google_merchant"
	LLMsSettingKey           = "llms"
	StatisticSettingKey      = "statistic"
	ConversionSettingKey     = "conversion"
	AiSettingKey             = "ai_setting"
	PlaceSettingKey          = "place"
	BackupScheduleSettingKey = "backup_schedule"
	BackupOssSettingKey      = "backup_oss"

	CollectorSettingKey = "collector"
	KeywordSettingKey   = "keyword"
	InterferenceKey     = "interference"
	LastRunVersionKey   = "last_run_version"
)

// Share AI settings synchronization across request and async clones of a site.
var aiSettingLocks sync.Map

func (w *Website) aiSettingLock() *sync.Mutex {
	lock, _ := aiSettingLocks.LoadOrStore(w.Id, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

// I18n 来自运行中设置的I18n 对象
var I18n *i18n.I18n

func SetI18n(i *i18n.I18n) {
	I18n = i
	// 全局语言包换了，模板翻译缓存里的结果全部作废
	ResetTplTrCache()
}

func (w *Website) InitSetting() {
	if w.DB == nil {
		return
	}
	// load setting from db
	var settings []*model.Setting
	w.DB.Find(&settings)
	var settingMap = map[string]string{}
	for _, item := range settings {
		settingMap[item.Key] = item.Value
	}
	w.LoadSystemSetting(settingMap[SystemSettingKey])
	w.LoadContentSetting(settingMap[ContentSettingKey])
	w.LoadIndexSetting(settingMap[IndexSettingKey])
	w.LoadContactSetting(settingMap[ContactSettingKey])
	w.LoadShippingSetting(settingMap[ShippingSettingKey])
	w.LoadSafeSetting(settingMap[SafeSettingKey])
	w.LoadBannerSetting(settingMap[BannerSettingKey])
	w.LoadSensitiveWords(settingMap[SensitiveWordsKey])

	w.LoadPushSetting(settingMap[PushSettingKey])
	w.LoadSitemapSetting(settingMap[SitemapSettingKey])
	w.LoadRewriteSetting(settingMap[RewriteSettingKey])
	w.LoadAnchorSetting(settingMap[AnchorSettingKey])
	w.LoadGuestbookSetting(settingMap[GuestbookSettingKey])
	w.LoadUploadFilesSetting(settingMap[UploadFilesSettingKey])
	w.LoadSendmailSetting(settingMap[SendmailSettingKey])
	w.LoadSmsSetting(settingMap[SmsSettingKey])
	w.migrateSmsTrustedProxies(settingMap[SmsSettingKey])
	w.LoadImportApiSetting(settingMap[ImportApiSettingKey])
	w.LoadStorageSetting(settingMap[StorageSettingKey])
	w.LoadWeappSetting(settingMap[WeappSettingKey])
	w.LoadWechatSetting(settingMap[WechatSettingKey])
	w.LoadRetailerSetting(settingMap[RetailerSettingKey])
	w.LoadUserSetting(settingMap[UserSettingKey])
	w.LoadOrderSetting(settingMap[OrderSettingKey])
	w.LoadFulltextSetting(settingMap[FulltextSettingKey])
	w.LoadTitleImageSetting(settingMap[TitleImageSettingKey])
	w.LoadHtmlCacheSetting(settingMap[HtmlCacheSettingKey])
	w.LoadAnqiUser(settingMap[AnqiSettingKey])
	w.LoadAiGenerateSetting(settingMap[AiGenerateSettingKey])
	w.LoadCollectorSetting(settingMap[CollectorSettingKey])
	w.LoadKeywordSetting(settingMap[KeywordSettingKey])
	w.LoadInterferenceSetting(settingMap[InterferenceKey])
	w.LoadWatermarkSetting(settingMap[WatermarkSettingKey])
	w.LoadTimeFactorSetting(settingMap[TimeFactorKey])
	w.LoadMultiLangSetting(settingMap[MultiLangSettingKey])
	w.LoadTranslateSetting(settingMap[TranslateSettingKey])
	w.LoadJsonLdSetting(settingMap[JsonLdSettingKey])
	w.LoadGeoSetting(settingMap[GeoSettingKey])
	w.LoadGeoMonitorSetting(settingMap[GeoMonitorSettingKey])
	w.LoadCurrencySetting(settingMap[CurrencySettingKey])
	w.LoadLLMsSetting(settingMap[LLMsSettingKey])
	w.LoadStatisticSetting(settingMap[StatisticSettingKey])
	w.LoadConversionSetting(settingMap[ConversionSettingKey])
	w.LoadPlaceSetting(settingMap[PlaceSettingKey])
	w.LoadBackupScheduleSetting(settingMap[BackupScheduleSettingKey])
	w.LoadBackupOssSetting(settingMap[BackupOssSettingKey])
	// 检查OpenAIAPI是否可用
	go w.CheckOpenAIAPIValid()
}

func (w *Website) LoadSystemSetting(value string) {
	w.System = &config.SystemConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.System)
	}
	//如果没有设置模板，则默认是default
	if w.System.TemplateName == "" {
		w.System.TemplateName = "default"
	}
	if w.System.Language == "" {
		w.System.Language = "zh-CN"
	}
	if w.System.Timezone == "" {
		w.System.Timezone = DefaultTimezone
	}
	// 默认站点
	if w.Id == 1 {
		w.System.DefaultSite = true
	}
	// 时区是进程级全局状态（time.Local），多站点共享同一进程时以默认站点为准，
	// 避免并发初始化时各站点互相覆盖。后台保存时会对全进程立即生效。
	if w.System.DefaultSite {
		if err := ApplyTimezone(w.System.Timezone); err != nil {
			log.Printf("site %d: invalid timezone %q, falling back to %s: %v", w.Id, w.System.Timezone, DefaultTimezone, err)
			w.System.Timezone = DefaultTimezone
			_ = ApplyTimezone(DefaultTimezone)
		}
	} else if _, err := NormalizeTimezone(w.System.Timezone); err != nil {
		w.System.Timezone = DefaultTimezone
	}
}

func (w *Website) LoadContentSetting(value string) {
	w.Content = &config.ContentConfig{Video: config.DefaultVideoProcessingConfig()}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.Content)
	}
	w.Content.Video.Normalize()
	if w.Content.MaxPage < 1 {
		w.Content.MaxPage = 1000
	}
	if w.Content.MaxLimit < 1 {
		w.Content.MaxLimit = 100
	}
	if w.Content.DefaultThumb != "" && len(w.Content.DefaultThumbs) == 0 {
		w.Content.DefaultThumbs = []string{w.Content.DefaultThumb}
	}
}

func (w *Website) GetDefaultThumb(tmpId int) string {
	if w.Content.DefaultThumbType == 0 {
		if len(w.Content.DefaultThumbs) == 0 {
			return ""
		}
		if len(w.Content.DefaultThumbs) == 1 {
			return w.Content.DefaultThumbs[0]
		}
		// 随机一个
		return w.Content.DefaultThumbs[tmpId%len(w.Content.DefaultThumbs)]
	} else {
		cacheKey := "tiny-attachments-" + strconv.Itoa(w.Content.ThumbCategoryId)
		var attaches []*response.TinyAttachment
		err := w.Cache.Get(cacheKey, &attaches)
		if err != nil {
			attaches = w.GetCategoryImages(w.Content.ThumbCategoryId)
			w.Cache.Set(cacheKey, attaches, 600)
		}
		if len(attaches) == 0 {
			return ""
		}
		if len(attaches) == 1 {
			return attaches[0].FileLocation
		}
		return attaches[tmpId%len(attaches)].FileLocation
	}
}

func (w *Website) LoadIndexSetting(value string) {
	// MaxSnippet 默认 true（R-430）：先放默认值再反序列化，
	// 存量站点库里没有该键时保持开启；显式存成 false 才会关闭。
	w.Index = &config.IndexConfig{MaxSnippet: true}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.Index)
	}
}

func (w *Website) LoadBannerSetting(value string) {
	w.Banner = &config.BannerConfig{}
	if value != "" {
		err := json.Unmarshal([]byte(value), &w.Banner)
		if err != nil {
			// 旧版的，做一下兼容
			var banners []config.BannerItem
			if err = json.Unmarshal([]byte(value), &banners); err == nil {
				for i := range banners {
					if banners[i].Type == "" {
						banners[i].Type = "default"
					}
				}
				var mapBanners = map[string][]config.BannerItem{}
				for _, v := range banners {
					mapBanners[v.Type] = append(mapBanners[v.Type], v)
				}
				for i := range banners {
					if item, ok := mapBanners[banners[i].Type]; ok {
						banner := config.Banner{
							Type: banners[i].Type,
							List: item,
						}
						w.Banner.Banners = append(w.Banner.Banners, banner)
						delete(mapBanners, banners[i].Type)
					}
				}
			}
		}
	}
	if len(w.Banner.Banners) == 0 {
		w.Banner.Banners = append(w.Banner.Banners, config.Banner{
			Type: "default",
		})
	}
}

func (w *Website) LoadSensitiveWords(value string) {
	if value != "" {
		_ = json.Unmarshal([]byte(value), &w.SensitiveWords)
	}
	w.compileSensitiveWords()
}

func (w *Website) compileSensitiveWords() {
	if len(w.SensitiveWords) == 0 {
		w.sensitiveAcMatcher = nil
		w.sensitiveRegexes = nil
		return
	}

	// 词条格式解析抽到 parseWordPatterns：GEO 发布检查复用同一套
	// 「关键词 / 关键词|替换词 / {正则}」语义，见 provider/wordPatterns.go。
	fixedPatterns, regexes, replacements := parseWordPatterns(w.SensitiveWords)

	if len(fixedPatterns) > 0 {
		w.sensitiveAcMatcher = library.NewAhoCorasick(fixedPatterns)
	} else {
		w.sensitiveAcMatcher = nil
	}
	w.sensitiveRegexes = regexes
	w.sensitiveRegexReplacements = replacements
}

func (w *Website) LoadContactSetting(value string) {
	w.Contact = &config.ContactConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.Contact)
	}
}

func (w *Website) LoadShippingSetting(value string) {
	w.Shipping = &config.ShippingConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.Shipping)
	}
	if w.Shipping.Units == nil {
		// 默认支持的单位
		w.Shipping.Units = []config.ShippingUnitItem{
			{
				Name:       "cm",
				VolumeName: "cm³",
				Ratio:      0.01,
			},
			{
				Name:       "m",
				VolumeName: "m³",
				Ratio:      1,
			},
			{
				Name:       "inch",
				VolumeName: "in³",
				Ratio:      0.0254,
			},
		}
	}
	if w.Shipping.WeightUnits == nil {
		// 默认支持的单位
		w.Shipping.WeightUnits = []config.ShippingUnitItem{
			{
				Name:  "kg",
				Ratio: 1,
			},
			{
				Name:  "g",
				Ratio: 1000,
			},
			{
				Name:  "lb",
				Ratio: 0.453592,
			},
			{
				Name:  "pc", // 计件
				Ratio: 1,
			},
		}
	}

}

func (w *Website) LoadSafeSetting(value string) {
	w.Safe = &config.SafeConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.Safe)
	}
}

func (w *Website) LoadPushSetting(value string) {
	w.PluginPush = &config.PluginPushConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginPush)
	}
	// 兼容旧版 jscode
	if w.PluginPush.JsCode != "" {
		w.PluginPush.JsCodes = append(w.PluginPush.JsCodes, config.CodeItem{
			Name:  w.Tr("UnnamedJs"),
			Value: w.PluginPush.JsCode,
		})
		w.PluginPush.JsCode = ""

		_ = w.SaveSettingValue(PushSettingKey, w.PluginPush)
	}
}

func (w *Website) LoadSitemapSetting(value string) {
	w.PluginSitemap = &config.PluginSitemapConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginSitemap)
	}
	// sitemap
	if w.PluginSitemap.Type != "xml" {
		w.PluginSitemap.Type = "txt"
	}
	if w.PluginSitemap.PageSize == 0 {
		// 默认2万
		w.PluginSitemap.PageSize = 20000
	}
}

func (w *Website) LoadRewriteSetting(value string) {
	w.PluginRewrite = &config.PluginRewriteConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginRewrite)
	}
}

func (w *Website) LoadAnchorSetting(value string) {
	w.PluginAnchor = &config.PluginAnchorConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginAnchor)
	}
}

func (w *Website) LoadGuestbookSetting(value string) {
	w.PluginGuestbook = &config.PluginGuestbookConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginGuestbook)
	}
}

func (w *Website) LoadUploadFilesSetting(value string) {
	if value != "" {
		_ = json.Unmarshal([]byte(value), &w.PluginUploadFiles)
	}
}

func (w *Website) LoadSendmailSetting(value string) {
	w.PluginSendmail = &config.PluginSendmail{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginSendmail)
	}
	// todo
	// if len(w.PluginSendmail.SendType) == 0 {
	// 	w.PluginSendmail.SendType = []int{SendTypeGuestbook}
	// }
}

// LoadSmsSetting 读取短信渠道配置，与 LoadSendmailSetting 同形：先建空对象再解 JSON。
// 解完必须跑 sms.ApplyDefaults：8 个验证码参数与区域默认值要在运行期真被填上，
// 不能只停在 config/sms.go 的字段注释里（任务 8 的发码流程直接吃这些值）。
// 这里读的是库里真值，不做掩码——掩码与回写保护属后台读端点（规格 §3.4）。
func (w *Website) LoadSmsSetting(value string) {
	w.PluginSms = &config.PluginSmsConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginSms)
	}
	sms.ApplyDefaults(w.PluginSms)
}

// migrateSmsTrustedProxies 把旧版存在短信配置里的 trusted_proxies 一次性迁到
// 「内容安全设置」（safe）。可信代理现在同时决定访问日志 IP 与短信 IP 限额，
// 放在短信插件里会让未开通短信的 CDN 站点无从配置。
// 只在新配置为空且旧 sms JSON 有值时迁移，并从 sms JSON 删除旧键；重跑幂等。
// 直接操作原始 JSON 的 map，避免重写时误碰短信凭据字段。
func (w *Website) migrateSmsTrustedProxies(legacySms string) {
	if legacySms == "" || w.Safe == nil || len(w.Safe.TrustedProxies) > 0 {
		return
	}
	proxies, stripped := extractLegacySmsTrustedProxies(legacySms)
	if len(proxies) == 0 {
		return
	}
	w.Safe.TrustedProxies = proxies
	if err := w.SaveSettingValue(SafeSettingKey, w.Safe); err != nil {
		return
	}
	_ = w.SaveSettingValueRaw(SmsSettingKey, stripped)
}

// extractLegacySmsTrustedProxies 从旧版 sms 配置 JSON 中取出 trusted_proxies 并返回
// 删除该键后的 JSON（其余字段按原 RawMessage 保留，不触碰短信凭据）。无该键时返回空。
func extractLegacySmsTrustedProxies(legacySms string) ([]string, string) {
	if legacySms == "" {
		return nil, ""
	}
	var legacy struct {
		TrustedProxies []string `json:"trusted_proxies"`
	}
	if err := json.Unmarshal([]byte(legacySms), &legacy); err != nil || len(legacy.TrustedProxies) == 0 {
		return nil, ""
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(legacySms), &raw); err != nil {
		return nil, ""
	}
	delete(raw, "trusted_proxies")
	buf, err := json.Marshal(raw)
	if err != nil {
		return nil, ""
	}
	return legacy.TrustedProxies, string(buf)
}

func (w *Website) LoadImportApiSetting(value string) {
	w.PluginImportApi = &config.PluginImportApiConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginImportApi)
	}
	// 导入API生成
	if w.PluginImportApi.Token == "" || w.PluginImportApi.LinkToken == "" {
		h := md5.New()
		h.Write([]byte(strconv.FormatInt(time.Now().UnixNano(), 10)))
		if w.PluginImportApi.Token == "" {
			w.PluginImportApi.Token = hex.EncodeToString(h.Sum(nil))
		}
		if w.PluginImportApi.LinkToken == "" {
			w.PluginImportApi.LinkToken = w.PluginImportApi.Token
		}
		// 回写
		_ = w.SaveSettingValue(ImportApiSettingKey, w.PluginImportApi)
	}

}

func (w *Website) LoadStorageSetting(value string) {
	w.PluginStorage = &config.PluginStorageConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginStorage)
	}
	if w.PluginStorage.StorageType == "" {
		w.PluginStorage.StorageType = config.StorageTypeLocal
	}
	// 配置默认的storageUrl
	if w.PluginStorage.StorageUrl == "" || w.PluginStorage.StorageType == config.StorageTypeLocal {
		w.PluginStorage.StorageUrl = w.System.BaseUrl
	}
}

func (w *Website) LoadWeappSetting(value string) {
	w.PluginWeapp = &config.PluginWeappConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginWeapp)
	}
}

func (w *Website) LoadWechatSetting(value string) {
	w.PluginWechat = &config.PluginWeappConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginWechat)
	}
}

func (w *Website) LoadRetailerSetting(value string) {
	w.PluginRetailer = &config.PluginRetailerConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginRetailer)
	}
}

func (w *Website) LoadUserSetting(value string) {
	w.PluginUser = &config.PluginUserConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginUser)
	}
	if w.PluginUser.DefaultGroupId == 0 {
		w.PluginUser.DefaultGroupId = 1
	}
	if w.PluginUser.DefaultStatus == "" {
		w.PluginUser.DefaultStatus = "normal"
	}
}

func (w *Website) LoadOrderSetting(value string) {
	w.PluginOrder = &config.PluginOrderConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginOrder)
	}
	if w.PluginOrder.AutoFinishDay <= 0 {
		// default auto finish day
		w.PluginOrder.AutoFinishDay = 10
	}
	if w.PluginOrder.ExpressCompanies == nil {
		// 老站点的 settings.order 里没有这个字段：补一份默认值，
		// 否则发货下拉会是空的。显式存过空数组时不覆盖（允许管理员清空列表）。
		w.PluginOrder.ExpressCompanies = append([]string(nil), config.DefaultExpressCompanies...)
	}
}

func (w *Website) LoadFulltextSetting(value string) {
	w.PluginFulltext = &config.PluginFulltextConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginFulltext)
	}
}

func (w *Website) LoadBackupScheduleSetting(value string) {
	w.PluginBackupSchedule = &config.PluginBackupScheduleConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginBackupSchedule)
	}
	if w.PluginBackupSchedule.Frequency == "" {
		w.PluginBackupSchedule.Frequency = BackupFrequencyDaily
	}
	if w.PluginBackupSchedule.TimeOfDay == "" {
		w.PluginBackupSchedule.TimeOfDay = DefaultBackupTimeOfDay
	}
	if w.PluginBackupSchedule.Weekday <= 0 || w.PluginBackupSchedule.Weekday > 7 {
		w.PluginBackupSchedule.Weekday = 1
	}
	if w.PluginBackupSchedule.MonthDay <= 0 || w.PluginBackupSchedule.MonthDay > 31 {
		w.PluginBackupSchedule.MonthDay = 1
	}
}

func (w *Website) LoadBackupOssSetting(value string) {
	w.PluginBackupOss = &config.PluginBackupOssConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginBackupOss)
	}
	if w.PluginBackupOss.PathPrefix == "" {
		w.PluginBackupOss.PathPrefix = DefaultBackupOssPathPrefix
	}
	// 存量站点无该配置键时默认保留本地副本，避免升级后误删本地备份。
	if value == "" {
		w.PluginBackupOss.KeepLocal = true
	}
}

func (w *Website) LoadTitleImageSetting(value string) {
	w.PluginTitleImage = &config.PluginTitleImageConfig{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginTitleImage)
	}
	if w.PluginTitleImage.Width == 0 {
		w.PluginTitleImage.Width = 800
	}
	if w.PluginTitleImage.Height == 0 {
		w.PluginTitleImage.Height = 600
	}
	if w.PluginTitleImage.FontSize == 0 {
		w.PluginTitleImage.FontSize = 32
	}
	if w.PluginTitleImage.FontColor == "" {
		w.PluginTitleImage.FontColor = "#ffffff"
	}
}

func (w *Website) LoadWatermarkSetting(value string) {
	w.PluginWatermark = &config.PluginWatermark{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginWatermark)
	}
	if w.PluginWatermark.Size == 0 {
		w.PluginWatermark.Size = 20
	}
	if w.PluginWatermark.Position == 0 {
		w.PluginWatermark.Position = 9
	}
	if w.PluginWatermark.Opacity == 0 {
		w.PluginWatermark.Opacity = 100
	}
	if w.PluginWatermark.MinSize == 0 {
		w.PluginWatermark.MinSize = 400
	}
	if w.PluginWatermark.Color == "" {
		w.PluginWatermark.Color = "#ffffff"
	}
}

func (w *Website) LoadHtmlCacheSetting(value string) {
	w.PluginHtmlCache = &config.PluginHtmlCache{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginHtmlCache)
	}
	// if no item, set to default
	// index default cache 5 minutes
	if w.PluginHtmlCache.Open == false {
		w.PluginHtmlCache.IndexCache = 300
		// list default cache 60 minutes
		w.PluginHtmlCache.ListCache = 3600
		// detail default cache 24 hours
		w.PluginHtmlCache.DetailCache = 86400
	}
}

func (w *Website) LoadAnqiUser(value string) {
	if w.Id != 1 {
		return
	}
	if value != "" {
		_ = json.Unmarshal([]byte(value), &config.AnqiUser)
	}

	go w.AnqiCheckLogin(false)
}

func (w *Website) LoadAiGenerateSetting(value string) {
	w.AiGenerateConfig = &config.AiGenerateConfig{}
	if value == "" {
		return
	}

	if err := json.Unmarshal([]byte(value), w.AiGenerateConfig); err != nil {
		return
	}
}

func (w *Website) LoadCollectorSetting(value string) {
	//先读取默认配置
	w.CollectorConfig = &config.DefaultCollectorConfig
	//再根据用户配置来覆盖
	if value == "" {
		return
	}

	var collector config.CollectorJson
	if err := json.Unmarshal([]byte(value), &collector); err != nil {
		return
	}

	// 配置代理
	if collector.ProxyConfig.Open && collector.ProxyConfig.ApiUrl != "" {
		w.CollectorConfig.ProxyConfig = collector.ProxyConfig
		// 启用代理
		w.Proxy = NewProxyIPs(&w.CollectorConfig.ProxyConfig)
	} else {
		// 释放代理
		w.Proxy = nil
	}
	//开始处理
	if collector.ErrorTimes != 0 {
		w.CollectorConfig.ErrorTimes = collector.ErrorTimes
	}
	if collector.Channels != 0 {
		w.CollectorConfig.Channels = collector.Channels
	}
	if collector.TitleMinLength != 0 {
		w.CollectorConfig.TitleMinLength = collector.TitleMinLength
	}
	if collector.ContentMinLength != 0 {
		w.CollectorConfig.ContentMinLength = collector.ContentMinLength
	}

	w.CollectorConfig.AutoCollect = collector.AutoCollect
	w.CollectorConfig.AutoPseudo = collector.AutoPseudo
	w.CollectorConfig.AutoTranslate = collector.AutoTranslate
	w.CollectorConfig.ToLanguage = collector.ToLanguage
	w.CollectorConfig.CategoryId = collector.CategoryId
	w.CollectorConfig.CategoryIds = collector.CategoryIds
	w.CollectorConfig.StartHour = collector.StartHour
	w.CollectorConfig.EndHour = collector.EndHour
	w.CollectorConfig.FromWebsite = collector.FromWebsite
	w.CollectorConfig.CollectMode = collector.CollectMode
	w.CollectorConfig.SaveType = collector.SaveType
	w.CollectorConfig.Language = collector.Language
	w.CollectorConfig.InsertImage = collector.InsertImage
	w.CollectorConfig.Images = collector.Images
	w.CollectorConfig.ImageCategoryId = collector.ImageCategoryId

	if w.CollectorConfig.Language == "" {
		w.CollectorConfig.Language = config.LanguageZh
	}

	if collector.DailyLimit > 0 {
		w.CollectorConfig.DailyLimit = collector.DailyLimit
	}
	if w.CollectorConfig.DailyLimit > 10000 {
		//最大1万，否则发布不完
		w.CollectorConfig.DailyLimit = 10000
	}

	for _, v := range collector.TitleExclude {
		exists := false
		for _, vv := range w.CollectorConfig.TitleExclude {
			if vv == v {
				exists = true
			}
		}
		if !exists {
			w.CollectorConfig.TitleExclude = append(w.CollectorConfig.TitleExclude, v)
		}
	}
	for _, v := range collector.TitleExcludePrefix {
		exists := false
		for _, vv := range w.CollectorConfig.TitleExcludePrefix {
			if vv == v {
				exists = true
			}
		}
		if !exists {
			w.CollectorConfig.TitleExcludePrefix = append(w.CollectorConfig.TitleExcludePrefix, v)
		}
	}
	for _, v := range collector.TitleExcludeSuffix {
		exists := false
		for _, vv := range w.CollectorConfig.TitleExcludeSuffix {
			if vv == v {
				exists = true
			}
		}
		if !exists {
			w.CollectorConfig.TitleExcludeSuffix = append(w.CollectorConfig.TitleExcludeSuffix, v)
		}
	}
	for _, v := range collector.ContentExcludeLine {
		exists := false
		for _, vv := range w.CollectorConfig.ContentExcludeLine {
			if vv == v {
				exists = true
			}
		}
		if !exists {
			w.CollectorConfig.ContentExcludeLine = append(w.CollectorConfig.ContentExcludeLine, v)
		}
	}
	for _, v := range collector.ContentExclude {
		exists := false
		for _, vv := range w.CollectorConfig.ContentExclude {
			if vv == v {
				exists = true
			}
		}
		if !exists {
			w.CollectorConfig.ContentExclude = append(w.CollectorConfig.ContentExclude, v)
		}
	}
	for _, v := range collector.ContentReplace {
		exists := false
		for _, vv := range w.CollectorConfig.ContentReplace {
			if vv == v {
				exists = true
			}
		}
		if !exists {
			w.CollectorConfig.ContentReplace = append(w.CollectorConfig.ContentReplace, v)
		}
	}
}

func (w *Website) LoadKeywordSetting(value string) {
	//先读取默认配置
	w.KeywordConfig = &config.DefaultKeywordConfig
	//再根据用户配置来覆盖
	if value == "" {
		return
	}

	_ = json.Unmarshal([]byte(value), w.KeywordConfig)

	var keyword config.KeywordJson
	if err := json.Unmarshal([]byte(value), &keyword); err != nil {
		return
	}

	w.KeywordConfig.AutoDig = keyword.AutoDig
	w.KeywordConfig.Language = keyword.Language
	w.KeywordConfig.MaxCount = keyword.MaxCount

	for _, v := range keyword.TitleExclude {
		exists := false
		for _, vv := range w.KeywordConfig.TitleExclude {
			if vv == v {
				exists = true
			}
		}
		if !exists {
			w.KeywordConfig.TitleExclude = append(w.KeywordConfig.TitleExclude, v)
		}
	}
	for _, v := range keyword.TitleReplace {
		exists := false
		for _, vv := range w.KeywordConfig.TitleReplace {
			if vv == v {
				exists = true
			}
		}
		if !exists {
			w.KeywordConfig.TitleReplace = append(w.KeywordConfig.TitleReplace, v)
		}
	}
}

func (w *Website) LoadTimeFactorSetting(value string) {
	w.PluginTimeFactor = &config.PluginTimeFactor{}
	if value == "" {
		return
	}

	if err := json.Unmarshal([]byte(value), w.PluginTimeFactor); err != nil {
		return
	}

	return
}

func (w *Website) LoadMultiLangSetting(value string) {
	w.MultiLanguage = &config.PluginMultiLangConfig{}
	if value == "" {
		return
	}

	if err := json.Unmarshal([]byte(value), w.MultiLanguage); err != nil {
		return
	}
	if w.MultiLanguage.SiteType == "" {
		w.MultiLanguage.SiteType = config.MultiLangSiteTypeMulti
	}
	// 语言站点时区做一次校验/规范化：历史脏值不能阻断启动，非法值清空后回落主站点时区。
	for i := range w.MultiLanguage.SubSites {
		tz := strings.TrimSpace(w.MultiLanguage.SubSites[i].Timezone)
		if tz == "" {
			continue
		}
		if normalized, err := NormalizeTimezone(tz); err == nil {
			w.MultiLanguage.SubSites[i].Timezone = normalized
		} else {
			log.Printf("site %d: language %q has invalid timezone %q, falling back to main site timezone", w.Id, w.MultiLanguage.SubSites[i].Language, tz)
			w.MultiLanguage.SubSites[i].Timezone = ""
		}
	}
	w.MultiLanguage.DefaultLanguage = w.System.Language
	return
}

func (w *Website) LoadTranslateSetting(value string) {
	w.PluginTranslate = &config.PluginTranslateConfig{}
	if value == "" {
		return
	}

	if err := json.Unmarshal([]byte(value), w.PluginTranslate); err != nil {
		return
	}

	return
}

func (w *Website) LoadJsonLdSetting(value string) {
	w.PluginJsonLd = &config.PluginJsonLdConfig{}
	if value == "" {
		return
	}

	if err := json.Unmarshal([]byte(value), w.PluginJsonLd); err != nil {
		return
	}

	return
}

func (w *Website) LoadGeoSetting(value string) {
	w.PluginGeo = &config.PluginGeoConfig{}
	if value == "" {
		return
	}
	if err := json.Unmarshal([]byte(value), w.PluginGeo); err != nil {
		// 解析失败保留空对象：消费点会回落旧配置，不会输出半截实体。
		w.PluginGeo = &config.PluginGeoConfig{}
	}
	// 旧库的禁止词存在 forbidden_phrases 下，且历史上没有任何代码消费。
	// 并入新键后立刻清空旧字段：否则下一次 GetGeoSetting 会把两份词表
	// 一起回给前端，保存时又写回旧键，形成永远删不掉的幽灵配置。
	if len(w.PluginGeo.BannedPhrases) == 0 && len(w.PluginGeo.ForbiddenPhrasesLegacy) > 0 {
		w.PluginGeo.BannedPhrases = w.PluginGeo.ForbiddenPhrasesLegacy
	}
	w.PluginGeo.ForbiddenPhrasesLegacy = nil
}

// GetGeoSetting 返回当前的 GEO 实体配置，nil 时给出安全的空对象。
//
// 返回副本：调用方（JSON-LD / 模板标签 / 审计）会往结构里补全地址，
// 直接给指针会让一次渲染改掉站点运行时的共享配置。
func (w *Website) GetGeoSetting() *config.PluginGeoConfig {
	if w == nil || w.PluginGeo == nil {
		return &config.PluginGeoConfig{}
	}
	cp := *w.PluginGeo
	return &cp
}

func (w *Website) LoadLLMsSetting(value string) {
	w.PluginLLMs = &config.PluginLLMsConfig{}
	if value == "" {
		return
	}

	if err := json.Unmarshal([]byte(value), w.PluginLLMs); err != nil {
		return
	}

	return
}

func (w *Website) LoadCurrencySetting(value string) {
	w.Currency = &config.CurrencyConfig{
		Currency: "USD",
		Symbol:   "$",
	}
	if value == "" {
		return
	}
	err := json.Unmarshal([]byte(value), w.Currency)
	if err != nil {
		// 默认没有
		w.Currency = &config.CurrencyConfig{
			Currency: "USD",
			Symbol:   "$",
		}
	}
}

// defaultStatisticSettingConfig 返回统计配置默认值。
func defaultStatisticSettingConfig() *config.PluginStatisticConfig {
	return &config.PluginStatisticConfig{
		Open:          true,
		IpMode:        config.StatisticIpModeMask,
		RetentionDays: 90,
		BotFilter:     true,
	}
}

// LoadStatisticSetting 加载站点访问统计配置。
//
// 存量站点没有该设置键时必须保持「启用」：旧 HTML 里不再注入渲染期 /api/log 信标，
// 若这里默认关闭，升级后所有站点的真人 PV 会静默归零。
// IP 默认按 mask 口径存储（IPv4 /24、IPv6 /64），敏感度更低。
func (w *Website) LoadStatisticSetting(value string) {
	cfg := defaultStatisticSettingConfig()
	if value != "" {
		_ = json.Unmarshal([]byte(value), cfg)
	}
	cfg.Normalize()
	lock := statConfigLockFor(w.Id)
	lock.Lock()
	commitStatisticConfigLocked(w, cfg)
	lock.Unlock()
}

// statSettingSnapshotLocked 返回站点统计配置的当前值副本。
// 必须在持有 statConfigLockFor(w.Id) 读锁或写锁时调用。
// 请求副本可能持有早于注册表的指针：w 自身为空时回落到注册表实例。
func (w *Website) statSettingSnapshotLocked() *config.PluginStatisticConfig {
	if w == nil {
		return nil
	}
	cfg := w.PluginStatistics
	if cfg == nil {
		if live := GetWebsite(w.Id); live != nil {
			cfg = live.PluginStatistics
		}
	}
	return cfg.Clone()
}

// commitStatisticConfigLocked 把 next 写回站点的共享配置指针（原地更新，保持指针身份，
// 这样在配置加载前创建的请求副本也能看到新值）。必须在站点写锁下调用。
func commitStatisticConfigLocked(site *Website, next *config.PluginStatisticConfig) {
	if site == nil || next == nil {
		return
	}
	sites := []*Website{site}
	if live := GetWebsite(site.Id); live != nil && live != site {
		sites = append(sites, live)
	}
	var canonical *config.PluginStatisticConfig
	for _, s := range sites {
		if s.PluginStatistics != nil {
			canonical = s.PluginStatistics
			break
		}
	}
	if canonical == nil {
		// 首次写入：分配一个共享指针，供所有站点副本复用。
		canonical = next.Clone()
	}
	cp := next.Clone()
	for _, s := range sites {
		switch {
		case s.PluginStatistics == nil:
			s.PluginStatistics = canonical
		case s.PluginStatistics == canonical:
			*s.PluginStatistics = *cp
		default:
			// 请求副本持有独立指针：同样同步为最新值。
			*s.PluginStatistics = *next.Clone()
		}
	}
}

// GetStatisticSetting 返回当前站点统计配置的副本（nil 时回落到默认值，不返回 nil）。
// 返回副本而非内部指针：读写共享结构体必须由站点级锁串行化，调用方不得依赖修改返回值回写。
func (w *Website) GetStatisticSetting() *config.PluginStatisticConfig {
	if w == nil {
		return defaultStatisticSettingConfig()
	}
	lock := statConfigLockFor(w.Id)
	lock.RLock()
	defer lock.RUnlock()
	if cfg := w.statSettingSnapshotLocked(); cfg != nil {
		return cfg
	}
	return defaultStatisticSettingConfig()
}

// UpdateStatisticSetting 在站点级写锁下对统计配置做原子读-改-写并持久化。
//
// mutate 拿到的是最新配置的副本；返回错误时不保存也不更新内存。
// 保存前会归一化，并保证最终配置一定带 site_secret（缺失则在同一临界区内生成），
// 整次更新只写库一次。mutate 内不得再调用会获取本站点统计配置锁的导出方法。
func UpdateStatisticSetting(w *Website, mutate func(cfg *config.PluginStatisticConfig) error) (*config.PluginStatisticConfig, error) {
	if w == nil {
		return nil, fmt.Errorf("website is nil")
	}
	lock := statConfigLockFor(w.Id)
	lock.Lock()
	defer lock.Unlock()
	cur := w.statSettingSnapshotLocked()
	if cur == nil {
		cur = defaultStatisticSettingConfig()
	}
	next := cur.Clone()
	if mutate != nil {
		if err := mutate(next); err != nil {
			return nil, err
		}
	}
	next.Normalize()
	if strings.TrimSpace(next.SiteSecret) == "" {
		next.SiteSecret = statRandomHex(32)
	}
	if err := w.SaveSettingValue(StatisticSettingKey, *next); err != nil {
		return nil, err
	}
	commitStatisticConfigLocked(w, next)
	return next.Clone(), nil
}

func (w *Website) statsSettingEnabled() bool {
	return w.GetStatisticSetting().Open
}

// LoadConversionSetting 加载站点广告转化归因与回传配置（P2，settings key = "conversion"）。
//
// 默认关闭（不记录触点/不派发回传）；RequireAdConsent 默认 true（未授予广告同意只留站内归因）。
// 平台 token 原样存库（仅服务端使用），管理端读取由 handler 走 config.MaskConversionSecrets。
func (w *Website) LoadConversionSetting(value string) {
	cfg := &config.PluginConversionConfig{
		Open:                  false,
		AttributionModel:      config.ConversionModelLastClick,
		AttributionWindowDays: 30,
		RequireAdConsent:      true,
		PostbackEnabled:       false,
		PostbackBatchSize:     20,
		PostbackMaxAttempts:   8,
		Currency:              "USD",
	}
	if value != "" {
		_ = json.Unmarshal([]byte(value), cfg)
	}
	cfg.Normalize()
	w.PluginConversion = cfg
}

// GetConversionSetting 返回本站转化归因配置的深拷贝（nil 时回落默认值，不返回 nil）。
// 返回副本：调用方可能修改或脱敏后输出，不能影响站点运行时共享配置。
func (w *Website) GetConversionSetting() *config.PluginConversionConfig {
	if w != nil && w.PluginConversion != nil {
		return w.PluginConversion.DeepCopy()
	}
	return config.DefaultPluginConversionConfig()
}

// SaveConversionSetting 规范化并持久化本站转化归因配置，并同步内存中的站点配置。
// 入参必须是合并并回填过真实 token 的配置（哨兵处理由调用方在合并前基底上完成）。
// 持久化失败返回错误且不更新内存，避免「保存报错但内存生效」的假象。
func (w *Website) SaveConversionSetting(cfg *config.PluginConversionConfig) error {
	if w == nil || cfg == nil {
		return nil
	}
	cp := cfg.DeepCopy()
	cp.Normalize()
	if w.DB != nil {
		if err := w.SaveSettingValue(ConversionSettingKey, cp); err != nil {
			return err
		}
	}
	if w2 := GetWebsite(w.Id); w2 != nil {
		w2.PluginConversion = cp
	}
	w.PluginConversion = cp
	return nil
}

func (w *Website) LoadAiSetting(value string) *eino.Configs {
	var settings eino.Configs
	if w.Id != 1 {
		return &settings
	}

	// Serialize cache fills with saves so an older read cannot undo invalidation.
	lock := w.aiSettingLock()
	lock.Lock()
	defer lock.Unlock()

	// Cache 是接口，站点未完成初始化时它是 nil（createDefaultWebsite 不建缓存，
	// 测试里手工构造的 Website 也不会建）。原样调用会 nil 解引用直接 panic 进程
	// ——这条路径挂在 Agent 调度器的 30 秒 tick 上，等于「跑够 30 秒就崩」。
	// 缓存不可用就当作未命中，继续走读库分支。
	if w.Cache != nil {
		if w.Cache.Get("ai_setting", &settings) == nil {
			return &settings
		}
	}

	if value == "" {
		if w.DB == nil {
			return &settings
		}
		if err := w.DB.Model(&model.Setting{}).Where(dialect.Of(w.DB).QuoteIdent("key")+" = ?", AiSettingKey).Pluck("value", &value).Error; err != nil {
			return &settings
		}
		if value == "" {
			// 空配置可缓存，但不应初始化官方 AI；查询失败则仍需重试。
			if w.Cache != nil {
				w.Cache.Set("ai_setting", settings, 86400)
			}
			return &settings
		}
	}
	if err := json.Unmarshal([]byte(value), &settings); err != nil {
		return &settings
	}
	// 设置默认模型
	if len(settings.Configs) > 0 {
		var cfg *eino.Config
		if settings.LastModel != "" {
			for _, v := range settings.Configs {
				if v.Model == settings.LastModel {
					cfg = v
					break
				}
			}
		}
		if cfg == nil {
			cfg = settings.Configs[0]
		}
		if err := eino.SetGlobalConfig(cfg); err != nil {
			slog.Error("Failed to initialize AI client", "error", err)
		} else {
			slog.Info("AI client initialized successfully")
		}
	} else {
		// 使用官方默认的模型
		if err := eino.SetOfficialConfig(settings.LastModel); err != nil {
			slog.Error("Failed to initialize AI client", "error", err)
		} else {
			slog.Info("AI client initialized successfully")
		}
	}

	if w.Cache != nil {
		w.Cache.Set("ai_setting", settings, 86400)
	}
	return &settings
}

func (w *Website) LoadPlaceSetting(value string) {
	// SubsiteJsonLd 默认 true（R-430）：先放默认值再反序列化，
	// 存量站点库里没有该键时保持开启；显式存成 false 才会关闭。
	// PublishBannedWords 同理先放 R-820 默认禁用词表。
	w.PluginPlace = &config.PluginPlaceConfig{
		SubsiteJsonLd:      true,
		PublishBannedWords: config.DefaultPlacePublishBannedWords(),
		BatchMaxSites:      config.DefaultPlaceBatchMaxSites,
	}
	if value == "" {
		return
	}

	if err := json.Unmarshal([]byte(value), w.PluginPlace); err != nil {
		return
	}
	// 运行期 <=0 视为用默认值；存量库缺键时保持 500。
	if w.PluginPlace.BatchMaxSites <= 0 {
		w.PluginPlace.BatchMaxSites = config.DefaultPlaceBatchMaxSites
	}

	return
}

func (w *Website) GetDiyFieldSetting() []config.CustomField {
	var fields []config.CustomField
	err := w.Cache.Get(DiyFieldsKey, &fields)
	if err != nil {
		value := w.GetSettingValue(DiyFieldsKey)
		if value != "" {
			err = json.Unmarshal([]byte(value), &fields)
			if err == nil {
				_ = w.Cache.Set(DiyFieldsKey, fields, 86400)
			}
		}
	}

	return fields
}

func (w *Website) GetCommunicationSetting() *config.CommunicationConfig {
	var setting config.CommunicationConfig
	err := w.Cache.Get(CommunicationSettingKey, &setting)
	if err != nil {
		value := w.GetSettingValue(CommunicationSettingKey)
		if value != "" {
			err = json.Unmarshal([]byte(value), &setting)
			if err == nil {
				_ = w.Cache.Set(CommunicationSettingKey, setting, 86400)
			}
		}
	}

	return &setting
}

func (w *Website) SaveCommunicationSetting(setting *config.CommunicationConfig) {
	_ = w.SaveSettingValue(CommunicationSettingKey, setting)
	w.Cache.Delete(CommunicationSettingKey)
}

// Tr as Translate
// 这是一个兼容函数，请使用 ctx.Tr
// Tr 翻译并做品牌替换。
//
// 品牌名散落在 9 个语言的 locales 里（安装页标题、默认站点名、未登录提示等），
// 逐个改文件既会漏、也会在升级覆盖 locales 时被冲掉。所以统一在出口替换：
// 与凭据脱敏走同一套思路——集中一处，新增文案自动继承。
func (w *Website) Tr(str string, args ...interface{}) string {
	return config.Brandize(w.tr(str, args...))
}

func (w *Website) tr(str string, args ...interface{}) string {
	if I18n == nil {
		I18n = i18n.New()
		err := I18n.Load(config.ExecPath+"locales/*/*.yml", config.LoadLocales()...)
		if err != nil {
			log.Println("languages err", err)
			I18n.LoadKV(i18n.LangMap{"zh-CN": map[string]interface{}{"anqicms": "安企CMS"}}, "zh-CN")
		}
		// default to chinese
		lang, exists := os.LookupEnv("LANG")
		if !exists {
			lang = "zh-CN"
		} else {
			lang = strings.ReplaceAll(strings.Split(lang, ".")[0], "_", "-")
		}
		I18n.SetDefault(lang)
	}
	if I18n != nil && w != nil {
		tmpStr := I18n.Tr(w.backLanguage, str, args...)
		if tmpStr != "" {
			return tmpStr
		}
	}

	//return fmt.Sprintf(str, args...)
	if len(args) > 0 {
		return str + fmt.Sprint(args...)
	}
	return str
}

// 模板翻译缓存。
//
// 为什么值得缓存：模板里每个 {% tr %} 都要走一次 iris 的 i18n.Tr，而它内部
// 每次都会 language.Parse 一遍语言标签再做匹配（TryMatchString）。详情页模板
// 有几十个 tr 标签，实测占渲染期 5% 左右的 CPU。
// 无格式化参数时，结果是 (站点, 语言, 原文) 的纯函数，缓存完全等价。
//
// 失效时机：
//   - 模板重载 / 切换模板（语言包可能一起换）→ view.LoadTemplates 末尾调 ResetTplTrCache
//   - 全局 I18n 被替换 → SetI18n
var (
	tplTrMu sync.RWMutex
	// 用结构体做键而不是拼字符串：tr 标签每页要命中几十次，
	// 拼接键会多出两次分配（数字转字符串 + 连接），实测能把省下的 CPU 吃回去。
	tplTrCache = make(map[tplTrKey]string, 256)
)

// tplTrKey 把站点 id 和当前语言编进键里：
// 多站点共用同一份模板文件时，同一个原文在不同站点/语言下译文不同。
type tplTrKey struct {
	site uint
	lang string
	str  string
}

// tplTrCacheLimit 上限：键来自模板里的静态文案，正常收敛在几十到几百条，
// 给个上限只是防止异常输入把内存顶起来；满了就不再写入，不做淘汰（避免抖动）。
const tplTrCacheLimit = 4096

// ResetTplTrCache 清空模板翻译缓存。模板包或全局 I18n 变化后必须调用。
func ResetTplTrCache() {
	tplTrMu.Lock()
	if len(tplTrCache) > 0 {
		tplTrCache = make(map[tplTrKey]string, 256)
	}
	tplTrMu.Unlock()
}

func (w *Website) TplTr(str string, args ...interface{}) string {
	if len(args) == 0 {
		key := w.tplTrCacheKey(str)
		tplTrMu.RLock()
		v, ok := tplTrCache[key]
		tplTrMu.RUnlock()
		if ok {
			return v
		}
		// 注意这里仍然转发 args（长度为 0），不要改成 w.tplTr(str)：
		// tplTr 是 printf 包装函数，go vet 会把「非常量格式串 + 无变参」判为错误。
		v = w.tplTr(str, args...)
		tplTrMu.Lock()
		if len(tplTrCache) < tplTrCacheLimit {
			tplTrCache[key] = v
		}
		tplTrMu.Unlock()
		return v
	}
	return w.tplTr(str, args...)
}

// tplTrCacheKey 组装缓存键。lang 取站点当前语言，站点未初始化时为空串。
func (w *Website) tplTrCacheKey(str string) tplTrKey {
	lang := ""
	if w.System != nil {
		lang = w.System.Language
	}
	return tplTrKey{site: w.Id, lang: lang, str: str}
}

// tplTr 是未缓存的翻译实现，保持原有回退链不变。
func (w *Website) tplTr(str string, args ...interface{}) string {
	lang := ""
	if w.System != nil {
		lang = w.System.Language
	}
	if w.TplI18n != nil {
		tmpStr := w.TplI18n.Tr(lang, str, args...)
		if tmpStr != "" {
			return tmpStr
		}
	}
	if I18n != nil {
		tmpStr := I18n.Tr(lang, str, args...)
		if tmpStr != "" {
			return tmpStr
		}
	}
	return fmt.Sprintf(str, args...)
}

func (w *Website) GetSettingValue(key string) string {
	var value string
	if w.DB == nil {
		return value
	}
	w.DB.Model(&model.Setting{}).Where(dialect.Of(w.DB).QuoteIdent("key")+" = ?", key).Pluck("value", &value)
	return value
}

func (w *Website) SaveSettingValue(key string, value interface{}) error {
	if w.DB == nil {
		return nil
	}
	setting := model.Setting{
		Key: key,
	}

	buf, err := json.Marshal(value)
	if err != nil {
		return err
	}
	setting.Value = string(buf)

	if key == AiSettingKey {
		lock := w.aiSettingLock()
		lock.Lock()
		defer lock.Unlock()
	}
	if err := w.DB.Save(&setting).Error; err != nil {
		return err
	}
	if key == AiSettingKey && w.Cache != nil {
		w.Cache.Delete("ai_setting")
	}
	return nil
}

func (w *Website) SaveSettingValueRaw(key string, value interface{}) error {
	if w.DB == nil {
		return nil
	}
	setting := model.Setting{
		Key:   key,
		Value: fmt.Sprint(value),
	}

	if key == AiSettingKey {
		lock := w.aiSettingLock()
		lock.Lock()
		defer lock.Unlock()
	}
	if err := w.DB.Save(&setting).Error; err != nil {
		return err
	}
	if key == AiSettingKey && w.Cache != nil {
		w.Cache.Delete("ai_setting")
	}
	return nil
}

func (w *Website) DeleteCache() {
	// todo, 清理缓存
	w.Cache.CleanAll()
	// ⚠️ 这里过去有 DictClose()（"释放词典"）。词典现在是进程级共享的
	// （provider/segmenter），而 sego 的 Close() 会把 dict.trie 置 nil ——
	// 任何一个站点在后台点"清缓存"，都会让**所有站点**的下一次分词
	// nil 解引用 panic。词典只在进程退出时随地址空间释放。
	// 记录
	filePath := w.CachePath + "cache_clear.log"
	os.WriteFile(filePath, []byte(strconv.FormatInt(time.Now().Unix(), 10)), os.ModePerm)
}

func (w *Website) MatchSensitiveWords(content string) (matches []string) {
	if len(w.SensitiveWords) == 0 || len(content) == 0 {
		return
	}

	if w.sensitiveAcMatcher == nil && len(w.sensitiveRegexes) == 0 {
		w.compileSensitiveWords()
	}

	// content 需要移除代码
	content = library.StripTags(content)
	contentBytes := []byte(content)

	if w.sensitiveAcMatcher != nil {
		acMatches := w.sensitiveAcMatcher.MultiMatch(contentBytes)
		for _, m := range acMatches {
			matches = append(matches, string(m.Pattern))
		}
	}

	for _, re := range w.sensitiveRegexes {
		reMatches := re.FindAll(contentBytes, -1)
		for _, m := range reMatches {
			matches = append(matches, string(m))
		}
	}

	return
}

func (w *Website) ReplaceSensitiveWords(content []byte) []byte {
	if len(w.SensitiveWords) == 0 || len(content) == 0 {
		return content
	}

	if w.sensitiveAcMatcher == nil && len(w.sensitiveRegexes) == 0 {
		w.compileSensitiveWords()
	}

	// 单次遍历：只对 HTML 标签外的文本进行敏感词替换
	// 避免旧方案（标签→占位符→多次 bytes.Replace 恢复）的 O(n²) 开销
	result := make([]byte, 0, len(content))
	i := 0
	for i < len(content) {
		// 查找下一个 < 标签起始
		next := bytes.IndexByte(content[i:], '<')
		if next < 0 {
			// 没有更多标签，处理剩余纯文本
			result = w.appendSensitiveReplaced(result, content[i:])
			break
		}
		// < 之前的文本段
		if next > 0 {
			result = w.appendSensitiveReplaced(result, content[i:i+next])
		}
		i += next

		// 查找标签结束 >，需处理属性值中的引号
		tagStart := i
		i++ // 跳过 '<'
		inQuote := false
		var quoteChar byte
	TagLoop:
		for i < len(content) {
			c := content[i]
			switch {
			case inQuote:
				if c == quoteChar {
					inQuote = false
				}
			case c == '\'' || c == '"':
				inQuote = true
				quoteChar = c
			case c == '>':
				i++
				break TagLoop
			}
			i++
		}
		if i >= len(content) && !inQuote {
			// 遇到未闭合的标签，追加剩余内容
			result = append(result, content[tagStart:]...)
			break
		}
		// 整个标签原样保留（不对标签内做敏感词替换）
		result = append(result, content[tagStart:i]...)
	}

	return result
}

// appendSensitiveReplaced 对纯文本段应用敏感词替换并追加到 buf
func (w *Website) appendSensitiveReplaced(buf, text []byte) []byte {
	if len(text) == 0 {
		return buf
	}

	// 固定字符串敏感词替换（AC 自动机，单次遍历）
	if w.sensitiveAcMatcher != nil {
		text = w.sensitiveAcMatcher.ReplaceAll(text, func(match library.ACMatch) []byte {
			if rep, ok := w.sensitiveRegexReplacements[string(match.Pattern)]; ok && rep != "" {
				return []byte(rep)
			}
			return bytes.Repeat([]byte("*"), utf8.RuneCount(match.Pattern))
		})
	}

	// 正则表达式敏感词替换
	for _, re := range w.sensitiveRegexes {
		text = re.ReplaceAllFunc(text, func(s []byte) []byte {
			if rep, ok := w.sensitiveRegexReplacements[string(re.String())]; ok && rep != "" {
				return []byte(rep)
			}
			return bytes.Repeat([]byte("*"), utf8.RuneCount(s))
		})
	}

	return append(buf, text...)
}

func (w *Website) LoadInterferenceSetting(value string) {
	w.PluginInterference = &config.PluginInterference{}
	if value != "" {
		_ = json.Unmarshal([]byte(value), w.PluginInterference)
	}
}

func (w *Website) GetLimiterSetting() *config.PluginLimiter {
	var limiter config.PluginLimiter
	value := w.GetSettingValue(LimiterSettingKey)
	if value != "" {
		_ = json.Unmarshal([]byte(value), &limiter)
	}

	return &limiter
}

func (w *Website) GetAkismetSetting(focus bool) *config.PluginAkismetConfig {
	var cfg config.PluginAkismetConfig
	if w.Cache == nil {
		return &cfg
	}
	err := w.Cache.Get(AkismetSettingKey, &cfg)
	if err != nil || focus {
		value := w.GetSettingValue(AkismetSettingKey)
		if value != "" {
			_ = json.Unmarshal([]byte(value), &cfg)
		}
		w.Cache.Set(AkismetSettingKey, cfg, 86400)
	}

	return &cfg
}

func (w *Website) GetGoogleAuthSetting() *config.PluginGoogleAuthConfig {
	var cfg config.PluginGoogleAuthConfig
	value := w.GetSettingValue(GoogleAuthSettingKey)
	if value != "" {
		_ = json.Unmarshal([]byte(value), &cfg)
	}
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	cfg.RedirectUrl = frontUrl + "/login/google"

	return &cfg
}

func (w *Website) GetGoogleMerchantSetting() *config.PluginGoogleMerchantConfig {
	var cfg config.PluginGoogleMerchantConfig
	value := w.GetSettingValue(GoogleMerchantSettingKey)
	if value != "" {
		_ = json.Unmarshal([]byte(value), &cfg)
	}
	baseUrl := w.System.BaseUrl
	if w.System.AdminUrl != "" {
		baseUrl = w.System.AdminUrl
	}
	cfg.RedirectUrl = baseUrl + "/system/promotion/googlemerchant/callback"

	return &cfg
}

func (w *Website) ReplaceContentUrl(content string, reverse bool) string {
	if len(content) == 0 {
		return content
	}
	// todo，替换的时候，还需要考虑 Markdown
	// 匹配Markdown ![新的图片](http://xxx/xxx.webp)
	mdRe, _ := regexp.Compile(`!\[([^]]*)\]\(([^)]+)\)`)
	if mdRe.MatchString(content) {
		content = mdRe.ReplaceAllStringFunc(content, func(s string) string {
			match := mdRe.FindStringSubmatch(s)
			if len(match) < 3 {
				return s
			}
			if reverse {
				// 恢复
				if strings.HasPrefix(match[2], "/uploads") {
					s = strings.Replace(s, match[2], w.PluginStorage.StorageUrl+match[2], 1)
				}
			} else {
				s = strings.Replace(s, match[2], strings.TrimPrefix(match[2], w.PluginStorage.StorageUrl), 1)
			}

			return s
		})
	}

	if reverse {
		// 支持替换url
		if strings.HasPrefix(content, "/uploads") {
			content = w.PluginStorage.StorageUrl + content
		} else {
			// 恢复
			content = strings.ReplaceAll(content, "\"/uploads", "\""+w.PluginStorage.StorageUrl+"/uploads")
		}
		return content
	} else {
		// todo 应该只替换 src,href 中的 baseUrl
		// 图片都上传到 uploads
		if strings.HasPrefix(content, w.PluginStorage.StorageUrl) {
			content = strings.TrimPrefix(content, w.PluginStorage.StorageUrl)
		} else {
			content = strings.ReplaceAll(content, "\""+w.PluginStorage.StorageUrl+"/uploads", "\"/uploads")
			// 如果baseUrl 是 127.0.0.1 或者localhost，则把它们全部替换
			if strings.Contains(w.System.BaseUrl, "127.0.0.1") || strings.Contains(w.System.BaseUrl, "localhost") {
				content = strings.ReplaceAll(content, w.System.BaseUrl, "")
			}
		}
	}

	return content
}
