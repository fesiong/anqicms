// GEO 可见度监测前端共享纯函数。
// 注意：本文件不得引入 antd / dayjs / @umijs 等框架依赖，便于 node:test 经 esbuild 打包为 CJS 直接调用。

// 常用语言代码预设（支持自由输入，不限制为以下值）
export const GEO_LOCALE_PRESETS = [
  { value: 'zh-CN', label: 'zh-CN (Simplified Chinese)' },
  { value: 'zh-TW', label: 'zh-TW (Traditional Chinese)' },
  { value: 'en-US', label: 'en-US (English US)' },
  { value: 'en-GB', label: 'en-GB (English UK)' },
  { value: 'ja-JP', label: 'ja-JP (Japanese)' },
  { value: 'ko-KR', label: 'ko-KR (Korean)' },
  { value: 'ru-RU', label: 'ru-RU (Russian)' },
  { value: 'de-DE', label: 'de-DE (German)' },
  { value: 'fr-FR', label: 'fr-FR (French)' },
  { value: 'es-ES', label: 'es-ES (Spanish)' },
  { value: 'pt-BR', label: 'pt-BR (Portuguese)' },
  { value: 'ar-SA', label: 'ar-SA (Arabic)' },
];
// 意图类型（与后端 provider/geoMonitorTypes.go 的 GeoMonitorIntentTypes 对齐）
export const GEO_INTENT_TYPES = [
  'brand',
  'product',
  'compare',
  'price',
  'region',
  'problem',
  'procurement',
  'reputation',
  'howto',
  'other',
] as const;

// 采购阶段（GeoMonitorFunnelStages）
export const GEO_FUNNEL_STAGES = [
  'awareness',
  'consideration',
  'decision',
  'post_purchase',
] as const;

// 信源类型（GeoMonitorSourceTypes）
export const GEO_SOURCE_TYPES = [
  'official',
  'media',
  'directory',
  'social',
  'industry',
  'own',
  'other',
] as const;

// 样本采集方式
export const GEO_SAMPLE_MODES = ['manual', 'csv'] as const;

// 联网搜索状态
export const GEO_SEARCH_MODES = ['on', 'off', 'unknown'] as const;

export interface GeoMetricLike {
  numerator?: number;
  denominator?: number;
  rate?: number | null;
  delta_pp?: number | null;
  insufficient?: boolean;
}

/**
 * 比率展示。分母为 0、样本不足或 rate 为 null 时一律返回 '-'，绝不显示 0%。
 */
export function formatGeoRate(metric?: GeoMetricLike | null): string {
  if (!metric) return '-';
  const denom = metric.denominator ?? 0;
  if (denom <= 0 || metric.insufficient || metric.rate == null) return '-';
  return `${(metric.rate * 100).toFixed(1)}%`;
}

/**
 * 分子/分母展示（如 60/120）；分母为 0 时返回 '-'。
 */
export function formatGeoRatio(metric?: GeoMetricLike | null): string {
  if (!metric) return '-';
  const denom = metric.denominator ?? 0;
  if (denom <= 0) return '-';
  return `${metric.numerator ?? 0}/${denom}`;
}

/**
 * 计数展示：null / undefined / NaN 一律 '-'。
 */
export function formatGeoCount(value?: number | null): string {
  if (value == null || Number.isNaN(value)) return '-';
  return String(value);
}

/**
 * 百分点差值展示；null 返回 '-'。
 */
export function formatGeoDeltaPP(delta?: number | null): string {
  if (delta == null || Number.isNaN(delta)) return '-';
  const sign = delta > 0 ? '+' : '';
  return `${sign}${delta.toFixed(1)}`;
}

/**
 * 筛选参数序列化：剔除 undefined / null / 空串，保留其余值；数组逐项展开。
 */
export function serializeGeoFilters(
  filter: Record<string, any>,
): Record<string, any> {
  const out: Record<string, any> = {};
  Object.keys(filter || {}).forEach((key) => {
    const value = filter[key];
    if (value === undefined || value === null || value === '') return;
    out[key] = value;
  });
  return out;
}

/**
 * 构造 CSV 下载 URL：端点 + 序列化后的查询串；无有效参数时返回端点本身。
 */
export function buildGeoExportUrl(
  endpoint: string,
  filter: Record<string, any>,
): string {
  const params = serializeGeoFilters(filter);
  const qs = new URLSearchParams();
  Object.keys(params).forEach((key) => {
    const value = params[key];
    if (Array.isArray(value)) {
      value.forEach((item) => {
        if (item !== undefined && item !== null && item !== '') {
          qs.append(key, String(item));
        }
      });
    } else {
      qs.append(key, String(value));
    }
  });
  const query = qs.toString();
  return query ? `${endpoint}?${query}` : endpoint;
}

/**
 * 安全 URL 判定：仅接受 http / https，拒绝 javascript: / data: 等协议。
 */
export function isSafeHttpUrl(url?: string | null): boolean {
  if (!url) return false;
  try {
    const parsed = new URL(url);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch {
    return false;
  }
}

/**
 * 平台 key → 展示名：配置 label 优先，回退 key 本身。
 */
export function platformLabel(
  platforms: Array<{ key: string; label: string }> | undefined,
  key: string,
): string {
  const hit = (platforms || []).find((p) => p.key === key);
  return hit && hit.label ? hit.label : key;
}

/**
 * Unix 秒 → YYYY-MM-DD HH:mm（站点时区由后端返回；前端仅做本地展示格式化）。
 * 0 / 空值返回 '-'。
 */
export function formatGeoTimestamp(ts?: number | null): string {
  if (!ts || ts <= 0) return '-';
  const d = new Date(ts * 1000);
  if (Number.isNaN(d.getTime())) return '-';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(
    d.getHours(),
  )}:${pad(d.getMinutes())}`;
}

const FALLBACK_TIMEZONE = 'Asia/Shanghai';

/** 取站点时区下的 YYYY-MM-DD（en-CA 区域即返回该格式），不依赖浏览器本地时区。 */
export function siteDateString(
  date: Date,
  timezone?: string,
): string {
  const fmt = new Intl.DateTimeFormat('en-CA', {
    timeZone: timezone || FALLBACK_TIMEZONE,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
  });
  return fmt.format(date);
}

/**
 * 站点时区下的 Unix 秒格式化。
 * fmt='date' 只返回 YYYY-MM-DD；默认返回 YYYY-MM-DD HH:mm。
 * 0 / 空值 / 非法时间返回 '-'。时区缺失时回退 Asia/Shanghai。
 */
export function formatSiteTime(
  ts?: number | null,
  timezone?: string,
  fmt: 'datetime' | 'date' = 'datetime',
): string {
  if (!ts || ts <= 0) return '-';
  const d = new Date(ts * 1000);
  if (Number.isNaN(d.getTime())) return '-';
  if (fmt === 'date') return siteDateString(d, timezone);
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: timezone || FALLBACK_TIMEZONE,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  }).formatToParts(d);
  const get = (type: string) =>
    parts.find((p) => p.type === type)?.value || '00';
  return `${get('year')}-${get('month')}-${get('day')} ${get('hour')}:${get(
    'minute',
  )}`;
}

/**
 * 站点时区下的默认日期范围：最近 days 天（含今天），YYYY-MM-DD 闭区间。
 * nowUnix 来自后端 setting.now（站点时区对齐）；缺失时回退当前时间。
 */
export function getSiteDateRange(
  nowUnix?: number | null,
  timezone?: string,
  days = 30,
): [string, string] {
  const now = nowUnix && nowUnix > 0 ? nowUnix : Math.floor(Date.now() / 1000);
  const today = siteDateString(new Date(now * 1000), timezone);
  const [y, m, d] = today.split('-').map(Number);
  const todayMs = Date.UTC(y, m - 1, d);
  const fromMs = todayMs - (days - 1) * 86400000;
  const from = siteDateString(new Date(fromMs), 'UTC');
  return [from, today];
}

/**
 * 下钻参数合并：当前筛选 + 当前日期范围 + 特定下钻条件。
 * 不丢已有字段；extra 中的同名键覆盖基础值；空值（undefined/null/''）不写入。
 */
export function buildDrillParams(
  baseFilters?: Record<string, any>,
  baseRange?: { date_from?: string; date_to?: string } | null,
  extra?: Record<string, any>,
): Record<string, any> {
  const out: Record<string, any> = {};
  const assign = (source?: Record<string, any> | null) => {
    Object.keys(source || {}).forEach((key) => {
      const value = (source as Record<string, any>)[key];
      if (value === undefined || value === null || value === '') return;
      out[key] = value;
    });
  };
  assign(baseFilters);
  if (baseRange) {
    if (baseRange.date_from) out.date_from = baseRange.date_from;
    if (baseRange.date_to) out.date_to = baseRange.date_to;
  }
  assign(extra);
  return out;
}

/**
 * 筛选条件合并：保留已有非空字段，incoming 覆盖同名键；剔除空值。
 */
export function mergeDrillFilters(
  prev?: Record<string, any>,
  incoming?: Record<string, any>,
): Record<string, any> {
  return buildDrillParams(prev, null, incoming);
}

/**
 * 日期范围默认值：最近 30 天（含今天），YYYY-MM-DD。
 * 浏览器本地时区兜底；站点页面应优先使用 getSiteDateRange(setting.now, setting.timezone)。
 */
export function defaultGeoDateRange(): [string, string] {
  return getSiteDateRange(null, undefined, 30);
}
