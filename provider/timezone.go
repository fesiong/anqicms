package provider

import (
	"fmt"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // 内嵌 IANA 时区库：精简容器/静态二进制没有 /usr/share/zoneinfo 时 LoadLocation 仍可用

	"github.com/kataras/iris/v12"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
)

// DefaultTimezone 是系统设置未配置时区时的默认值。
const DefaultTimezone = "Asia/Shanghai"

var (
	timezoneMu          sync.RWMutex
	appliedTimezone     = DefaultTimezone
	timezoneApplied     bool
	timezoneChangeHooks []func(string)

	// timezoneLocationCache 缓存 time.LoadLocation 的结果：模板每个日期字段都会查一次，
	// 每次都去读 zoneinfo 文件开销太大。仅缓存成功结果，非法名称不进缓存。
	timezoneLocationCache sync.Map // map[string]*time.Location
)

// loadTimezoneLocation 带进程内缓存的 time.LoadLocation。
func loadTimezoneLocation(name string) (*time.Location, error) {
	if v, ok := timezoneLocationCache.Load(name); ok {
		return v.(*time.Location), nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil || loc == nil {
		return nil, err
	}
	timezoneLocationCache.Store(name, loc)
	return loc, nil
}

// ResolveTimezone 规范化并校验时区名称（IANA 名称，如 Asia/Shanghai）。
// 空值回落为 DefaultTimezone。
func ResolveTimezone(tz string) (string, *time.Location, error) {
	name := strings.TrimSpace(tz)
	if name == "" {
		name = DefaultTimezone
	}
	// "Local" 是 Go 对进程本地时区的特殊写法，不是可持久化的 IANA 名称，
	// 落库后换一台机器含义就变了，入口处拒绝。
	if strings.EqualFold(name, "Local") {
		return "", nil, fmt.Errorf("无效的时区：%q", tz)
	}
	loc, err := loadTimezoneLocation(name)
	if err != nil || loc == nil {
		return "", nil, fmt.Errorf("无效的时区：%q", tz)
	}
	return name, loc, nil
}

// NormalizeTimezone 只做规范化与校验，返回可落库的标准时区名。
func NormalizeTimezone(tz string) (string, error) {
	name, _, err := ResolveTimezone(tz)
	return name, err
}

// ApplyTimezone 把时区设置为进程级全局时区：直接替换 time.Local，
// 从而让所有基于 time.Now()/time.Unix()/time.ParseInLocation(..., time.Local)
// 的逻辑（模板日期、发布时间、定时任务、统计日界、导出等）立即按新时区工作。
func ApplyTimezone(tz string) error {
	name, loc, err := ResolveTimezone(tz)
	if err != nil {
		return err
	}
	applyTimezoneLocation(name, loc)
	return nil
}

func applyTimezoneLocation(name string, loc *time.Location) {
	timezoneMu.Lock()
	changed := !timezoneApplied || appliedTimezone != name
	time.Local = loc
	appliedTimezone = name
	timezoneApplied = true
	hooks := append([]func(string){}, timezoneChangeHooks...)
	timezoneMu.Unlock()

	if changed {
		for _, hook := range hooks {
			hook(name)
		}
	}
}

// CurrentTimezone 返回当前生效的时区名称（未显式应用时为 DefaultTimezone）。
func CurrentTimezone() string {
	timezoneMu.RLock()
	defer timezoneMu.RUnlock()
	return appliedTimezone
}

// CurrentLocation 返回当前全局时区。Go 代码里直接用 time.Local 即可，
// 需要显式拿 Location 的地方（如 cron 调度器）走这里。
func CurrentLocation() *time.Location {
	timezoneMu.RLock()
	defer timezoneMu.RUnlock()
	if time.Local != nil {
		return time.Local
	}
	return time.UTC
}

// CurrentTimezoneOffsetSeconds 返回当前时区相对 UTC 的偏移秒数（东区为正）。
func CurrentTimezoneOffsetSeconds() int {
	_, offset := time.Now().In(CurrentLocation()).Zone()
	return offset
}

// TimezoneDateSQL 生成把 Unix 秒列按当前全局时区格式化为 MySQL 日期字符串的 SQL 表达式。
//
// 不用 FROM_UNIXTIME：它按 MySQL 会话时区换算，与 Go 侧 time.Local 无关，
// 改了系统时区后统计图表/归档统计的日期分组会仍停在数据库会话时区（通常是 SYSTEM）。
// 这里直接对 Unix 秒加偏移再用 TIMESTAMPADD 在无时区的 DATETIME 上算，结果只取决于
// 传入的 offset，与 MySQL 会话时区彻底解耦。
//
// expr 必须是已经带反引号/表别名的列表达式，mysqlLayout 必须是内部常量（%Y-%m-%d 等）。
func TimezoneDateSQL(expr, mysqlLayout string) string {
	offset := CurrentTimezoneOffsetSeconds()
	return fmt.Sprintf("DATE_FORMAT(TIMESTAMPADD(SECOND, %s + (%d), '1970-01-01 00:00:00'), '%s')", expr, offset, mysqlLayout)
}

// TimezoneDateSQLFor 是 TimezoneDateSQL 的方言感知版本：MySQL 沿用
// TIMESTAMPADD 写法（逐字不变），PostgreSQL 用
// to_char(to_timestamp(epoch + offset), layout) 达到同样的「按配置时区偏移
// 格式化 Unix 秒列为字符串」语义。PG 连接串固定 TimeZone=UTC（provider/dao.go），
// to_timestamp 返回的 timestamptz 按 UTC 显示，正好等于偏移后的墙上时间。
// expr 需由调用方按方言引用好（例如 a."created_time"）。
func TimezoneDateSQLFor(db *gorm.DB, expr, mysqlLayout string) string {
	if dialect.Of(db).Kind() != dialect.Postgres {
		return TimezoneDateSQL(expr, mysqlLayout)
	}
	offset := CurrentTimezoneOffsetSeconds()
	layout := strings.ReplaceAll(dialect.PGDateLayout(mysqlLayout), "'", "''")
	return fmt.Sprintf("to_char(to_timestamp((%s) + (%d)), '%s')", expr, offset, layout)
}

// SetTimezoneChangeHook 注册时区变更后的回调（例如重建 cron 调度器）。
// 进程内只需要一个监听者，重复设置会覆盖旧值；传 nil 表示清除。
func SetTimezoneChangeHook(fn func(string)) {
	timezoneMu.Lock()
	defer timezoneMu.Unlock()
	if fn == nil {
		timezoneChangeHooks = nil
		return
	}
	timezoneChangeHooks = []func(string){fn}
}

// GetTimezone 返回当前站点副本实际生效的时区名称。
// 优先级：单站点多语言请求级覆盖 → 站点系统设置 → 默认时区。
func (w *Website) GetTimezone() string {
	if w == nil {
		return CurrentTimezone()
	}
	if w.requestTimezone != "" {
		return w.requestTimezone
	}
	if w.System != nil {
		if tz := strings.TrimSpace(w.System.Timezone); tz != "" {
			if name, err := NormalizeTimezone(tz); err == nil {
				return name
			}
		}
	}
	return DefaultTimezone
}

// GetLocation 返回当前站点（或当前请求）实际生效的 Location。
// 模板日期、JSON-LD 等需要按站点时区格式化时间的场景统一走这里，
// 不要在全局 time.Local 上做请求级切换（并发请求会互相污染）。
func (w *Website) GetLocation() *time.Location {
	if w != nil {
		if w.requestLocation != nil {
			return w.requestLocation
		}
		if w.System != nil {
			if tz := strings.TrimSpace(w.System.Timezone); tz != "" && !strings.EqualFold(tz, "Local") {
				if loc, err := loadTimezoneLocation(tz); err == nil {
					return loc
				}
			}
		}
	}
	return CurrentLocation()
}

// ResolveMultiLangTimezone 解析「仅主站点」模式下某个语言站点的生效时区。
// 语言站点未单独配置（或配置非法）时回落到主站点时区。
func ResolveMultiLangTimezone(mainSite *Website, lang string) (*time.Location, string) {
	fallback := DefaultTimezone
	if mainSite != nil {
		fallback = mainSite.GetTimezone()
	}
	if mainSite != nil && mainSite.MultiLanguage != nil && strings.TrimSpace(lang) != "" {
		if site := mainSite.MultiLanguage.GetSite(lang); site != nil {
			if tz := strings.TrimSpace(site.Timezone); tz != "" {
				if name, loc, err := ResolveTimezone(tz); err == nil {
					return loc, name
				}
			}
		}
	}
	if name, loc, err := ResolveTimezone(fallback); err == nil {
		return loc, name
	}
	loc, _ := loadTimezoneLocation(DefaultTimezone)
	return loc, DefaultTimezone
}

// resolveRequestTimezone 根据本次请求命中的语言站点，给站点副本挂上请求级时区覆盖。
//
// 仅主站点模式（SiteType=single）下所有语言共用同一个 Website 实例，
// 不能通过替换进程级 time.Local 来区分语言时区；这里只改请求副本上的字段。
// 内部渲染请求（GetHtmlDataByLocal）通过 Language 请求头携带目标语言，也要识别。
func (w *Website) resolveRequestTimezone(ctx iris.Context) {
	if w == nil || ctx == nil || w.MultiLanguage == nil || !w.MultiLanguage.Open ||
		w.MultiLanguage.SiteType != config.MultiLangSiteTypeSingle {
		return
	}
	lang := ""
	if v, ok := ctx.Values().Get(contextMultiLangSiteLanguage).(string); ok {
		lang = strings.TrimSpace(v)
	}
	if lang == "" {
		lang = strings.TrimSpace(ctx.GetHeader("Language"))
	}
	if lang == "" && w.MultiLanguage.Type == config.MultiLangTypeDomain {
		if host := library.GetHost(ctx); host != "" {
			if site := w.MultiLanguage.GetSiteByBaseUrl(host); site != nil {
				lang = site.Language
			}
		}
	}
	if lang == "" {
		return
	}
	loc, name := ResolveMultiLangTimezone(w, lang)
	if loc != nil {
		w.requestLocation = loc
		w.requestTimezone = name
	}
}

// IsSingleModeLanguageRender 判断当前请求是否是在为「仅主站点」模式的非主语言
// 渲染内页（内部本地渲染会带 Language 请求头）。
// 这类请求的渲染结果会被外层翻译后写入 multiLang 缓存，不能再覆盖主站 HTML 缓存，
// 否则按语言时区渲染出的日期会污染主站缓存文件。
func (w *Website) IsSingleModeLanguageRender(ctx iris.Context) bool {
	if w == nil || ctx == nil || w.MultiLanguage == nil || !w.MultiLanguage.Open ||
		w.MultiLanguage.SiteType != config.MultiLangSiteTypeSingle {
		return false
	}
	lang := strings.TrimSpace(ctx.GetHeader("Language"))
	if lang == "" {
		return false
	}
	mainSite := w.GetMainWebsite()
	if mainSite == nil || mainSite.System == nil {
		return false
	}
	site := w.MultiLanguage.GetSite(lang)
	return site != nil && site.Language != mainSite.System.Language
}
