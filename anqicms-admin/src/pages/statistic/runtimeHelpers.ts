// Pure helpers shared by the runtime event statistics pages
// (overview.tsx / pages.tsx / sources.tsx / setting.tsx).
// No React or antd imports: runtime_stats.test.cjs bundles this file with
// esbuild and runs the functions directly in node.

export type OverviewPoint = {
  day_key?: number;
  date?: string;
  pv?: number;
  visitors?: number;
  sessions?: number;
  new_visitors?: number;
};

export type TrendRow = {
  date: string;
  name: string;
  value: number;
};

// Seconds -> "1m 05s" / "45s" / "1h 02m 03s". Invalid or non-positive -> "0s".
export function formatDuration(seconds?: number | null): string {
  const total = Number(seconds);
  if (!Number.isFinite(total) || total <= 0) {
    return '0s';
  }
  const rounded = Math.round(total);
  const hours = Math.floor(rounded / 3600);
  const minutes = Math.floor((rounded % 3600) / 60);
  const secs = rounded % 60;
  const pad = (value: number) => String(value).padStart(2, '0');
  if (hours > 0) {
    return `${hours}h ${pad(minutes)}m ${pad(secs)}s`;
  }
  if (minutes > 0) {
    return `${minutes}m ${pad(secs)}s`;
  }
  return `${secs}s`;
}

// 0..1 ratio -> "12.5%". Invalid / non-positive -> "0.0%".
export function formatRate(ratio?: number | null): string {
  const value = Number(ratio);
  if (!Number.isFinite(value) || value <= 0) {
    return '0.0%';
  }
  return `${(value * 100).toFixed(1)}%`;
}

export const PAGE_SORT_FIELDS = [
  'pv',
  'visitors',
  'entries',
  'exits',
  'bounces',
  'duration_sum',
];

export type PageReportQuery = {
  start_date: string;
  end_date: string;
  current: number;
  pageSize: number;
  keyword?: string;
  order_by: string;
  order: 'asc' | 'desc';
};

// Builds the query object for GET /statistic/page from ProTable request input.
// `sort` is the second argument ProTable passes to request: { pv: 'descend' }.
export function buildPageQuery(input: any = {}): PageReportQuery {
  const currentRaw = Math.floor(Number(input.current));
  const current = Number.isFinite(currentRaw) && currentRaw > 0 ? currentRaw : 1;
  const sizeRaw = Math.floor(Number(input.pageSize));
  const pageSize = Number.isFinite(sizeRaw)
    ? Math.min(200, Math.max(1, sizeRaw))
    : 20;

  const query: PageReportQuery = {
    start_date: String(input.start_date || ''),
    end_date: String(input.end_date || ''),
    current,
    pageSize,
    order_by: 'pv',
    order: 'desc',
  };

  const keyword = String(input.keyword || '').trim();
  if (keyword) {
    query.keyword = keyword;
  }

  const sort = input.sort;
  if (sort && typeof sort === 'object') {
    const field = Object.keys(sort).find((key) =>
      PAGE_SORT_FIELDS.includes(key),
    );
    const direction = field ? String(sort[field] || '') : '';
    if (field && (direction === 'ascend' || direction === 'descend')) {
      query.order_by = field;
      query.order = direction === 'ascend' ? 'asc' : 'desc';
    }
  }

  return query;
}

// Flattens the daily overview rows into one series row per metric so the
// plots Line component can draw PV / visitors / sessions in one chart.
export function buildOverviewTrend(
  list: OverviewPoint[] | null | undefined,
  labels: { pv: string; visitors: string; sessions: string },
): TrendRow[] {
  const rows: TrendRow[] = [];
  (list || []).forEach((item) => {
    if (!item) {
      return;
    }
    const date = String(item.date || '');
    rows.push({ date, name: labels.pv, value: Number(item.pv) || 0 });
    rows.push({ date, name: labels.visitors, value: Number(item.visitors) || 0 });
    rows.push({ date, name: labels.sessions, value: Number(item.sessions) || 0 });
  });
  return rows;
}

// Spreadsheet apps execute cells starting with these characters as formulas
// (OWASP CSV injection). Leading whitespace is often ignored by the parser, so
// check the trimmed start too; a leading tab/CR is itself enough to trigger it.
const CSV_FORMULA_PREFIX = /^[\s]*[=+\-@]/;
const CSV_RAW_FORMULA_PREFIX = /^[\t\r]/;

function neutralizeCsvFormula(text: string): string {
  if (CSV_FORMULA_PREFIX.test(text) || CSV_RAW_FORMULA_PREFIX.test(text)) {
    return `'${text}`;
  }
  return text;
}

function csvCell(value: any): string {
  if (value === null || value === undefined) {
    return '';
  }
  // Numbers (e.g. negative statistics) stay numeric and are never prefixed;
  // string cells are always neutralized (even a string like "-123").
  const text =
    typeof value === 'number' ? String(value) : neutralizeCsvFormula(String(value));
  if (/[",\r\n]/.test(text)) {
    return `"${text.replace(/"/g, '""')}"`;
  }
  return text;
}

// CSV text with a header row (CRLF line endings).
export function toCsv(header: any[], rows: any[][]): string {
  const all = [header || [], ...(rows || [])];
  return all.map((row) => (row || []).map(csvCell).join(',')).join('\r\n');
}

// Triggers a client-side download for a blob (no-op outside the browser).
function triggerBlobDownload(filename: string, blob: Blob): boolean {
  if (typeof document === 'undefined' || typeof Blob === 'undefined') {
    return false;
  }
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  link.style.display = 'none';
  document.body.appendChild(link);
  link.click();
  document.body.removeChild(link);
  URL.revokeObjectURL(url);
  return true;
}

// Triggers a client-side CSV download (BOM prefix keeps Excel UTF-8 happy).
export function downloadCsv(
  filename: string,
  header: any[],
  rows: any[][],
): boolean {
  if (typeof document === 'undefined' || typeof Blob === 'undefined') {
    return false;
  }
  const csv = toCsv(header, rows);
  const blob = new Blob([`\ufeff${csv}`], {
    type: 'text/csv;charset=utf-8;',
  });
  return triggerBlobDownload(filename, blob);
}

// ---------------------------------------------------------------------------
// New runtime statistic report helpers (audience / events / realtime / content)
// ---------------------------------------------------------------------------

export const EMPTY_CELL = '-';

// Stringifies a value for display, falling back to "-" for blank cells.
export function displayDash(value: any): string {
  if (value === null || value === undefined) {
    return EMPTY_CELL;
  }
  const text = String(value).trim();
  return text ? text : EMPTY_CELL;
}

// Built-in event names emitted by the tracker / server -> i18n label keys.
// Custom events reported via _aq.push() have no mapping and keep their raw name.
export const STAT_EVENT_LABEL_KEYS: Record<string, string> = {
  pageview: 'statistic.runtime.event.pageview',
  pageleave: 'statistic.runtime.event.pageleave',
  generate_lead: 'statistic.runtime.event.generate_lead',
  order_submit: 'statistic.runtime.event.order_submit',
  qualify_lead: 'statistic.runtime.event.qualify_lead',
  disqualify_lead: 'statistic.runtime.event.disqualify_lead',
  form_submit: 'statistic.runtime.event.form_submit',
  view_item: 'statistic.runtime.event.view_item',
  add_to_cart: 'statistic.runtime.event.add_to_cart',
  begin_checkout: 'statistic.runtime.event.begin_checkout',
  purchase: 'statistic.runtime.event.purchase',
};

// Resolves the i18n key for a built-in event name; '' when the name is custom.
export function statEventLabelKey(eventName?: string | null): string {
  const name = String(eventName === null || eventName === undefined ? '' : eventName)
    .trim()
    .toLowerCase();
  return STAT_EVENT_LABEL_KEYS[name] || '';
}

// Readable label for an event name: built-in events are translated, custom
// events keep their raw name, blank values fall back to "-".
export function statEventLabel(
  eventName: any,
  translate?: (id: string, defaultMessage?: string) => string,
): string {
  if (eventName === null || eventName === undefined) {
    return EMPTY_CELL;
  }
  const raw = String(eventName).trim();
  if (!raw) {
    return EMPTY_CELL;
  }
  const key = statEventLabelKey(raw);
  if (!key || typeof translate !== 'function') {
    return raw;
  }
  return translate(key, raw);
}

// Event name cell text: readable label for built-in events followed by the raw
// event name ("<label> (<raw>)") so the raw identifier stays visible; custom
// events and unknown names show just the raw name.
export function statEventDisplay(
  eventName: any,
  translate?: (id: string, defaultMessage?: string) => string,
): string {
  const raw =
    eventName === null || eventName === undefined ? '' : String(eventName).trim();
  if (!raw) {
    return EMPTY_CELL;
  }
  const label = statEventLabel(raw, translate);
  return label === raw ? raw : `${label} (${raw})`;
}

export type StatisticRangeQuery = {
  start_date: string;
  end_date: string;
};

// Normalizes a date-range pair into the query object shared by report APIs.
export function buildStatisticRangeQuery(
  input: any = {},
): StatisticRangeQuery {
  return {
    start_date: String(input?.start_date || '').trim(),
    end_date: String(input?.end_date || '').trim(),
  };
}

export type DeviceMetricRow = {
  device?: string;
  browser?: string;
  os?: string;
  pv?: number;
  visitors?: number;
};

export type GeoMetricRow = {
  country?: string;
  region?: string;
  city?: string;
  pv?: number;
  visitors?: number;
};

// Builds CSV body rows for the device / browser / OS distribution tables.
export function buildDeviceCsvRows(
  rows: DeviceMetricRow[] | null | undefined,
  field: 'device' | 'browser' | 'os' = 'device',
): any[][] {
  return (Array.isArray(rows) ? rows : []).map((row) => [
    displayDash(row ? (row as any)[field] : ''),
    Number(row?.pv) || 0,
    Number(row?.visitors) || 0,
  ]);
}

// Builds CSV body rows for the country / region / city tables.
export function buildGeoCsvRows(
  rows: GeoMetricRow[] | null | undefined,
  dimension: 'country' | 'region' | 'city' = 'country',
): any[][] {
  return (Array.isArray(rows) ? rows : []).map((row) => [
    displayDash(row ? (row as any)[dimension] : ''),
    Number(row?.pv) || 0,
    Number(row?.visitors) || 0,
  ]);
}

export const GOAL_MATCH_TYPES = ['event_match', 'url_match', 'pageview_event'];

export type GoalMatchType = 'event_match' | 'url_match' | 'pageview_event';

export type GoalRecord = {
  id?: number;
  name?: string;
  match_type?: string;
  pattern?: string;
  value?: number;
  active?: boolean;
  created_time?: number;
  updated_time?: number;
};

export type GoalSavePayload = {
  id?: number;
  name: string;
  match_type: GoalMatchType;
  pattern: string;
  value: number;
  active: boolean;
};

export type GoalReportRow = GoalRecord & {
  goal_id?: number;
  conversions?: number;
  visitors?: number;
  value_sum?: number;
};

export type GoalMergedRow = GoalRecord & {
  conversions: number;
  visitors: number;
  value_sum: number;
};

// Unknown match types fall back to event_match (same default as the backend).
export function normalizeGoalMatchType(raw: any): GoalMatchType {
  return GOAL_MATCH_TYPES.includes(raw) ? raw : 'event_match';
}

// Normalizes the create/edit goal form into the POST /statistic/goal/save body.
// id is only forwarded when positive (0/absent means create).
export function buildGoalSavePayload(values: any = {}): GoalSavePayload {
  const idRaw = Math.floor(Number(values?.id));
  const valueRaw = Number(values?.value);
  const payload: GoalSavePayload = {
    name: String(values?.name || '').trim(),
    match_type: normalizeGoalMatchType(values?.match_type),
    pattern: String(values?.pattern || '').trim(),
    value:
      Number.isFinite(valueRaw) && valueRaw > 0 ? Math.floor(valueRaw) : 0,
    active: values?.active === undefined ? true : !!values.active,
  };
  if (Number.isFinite(idRaw) && idRaw > 0) {
    payload.id = idRaw;
  }
  return payload;
}

// Joins the goal definitions with /statistic/goal/report by goal_id so one
// table can show value/status together with conversions/visitors/value_sum.
export function mergeGoalReport(
  goals: GoalRecord[] | null | undefined,
  report: GoalReportRow[] | null | undefined,
): GoalMergedRow[] {
  const list = Array.isArray(goals) ? goals : [];
  const rep = Array.isArray(report) ? report : [];
  const byId = new Map<number, GoalReportRow>();
  rep.forEach((row) => {
    const id = Number(row?.goal_id);
    if (Number.isFinite(id)) {
      byId.set(id, row);
    }
  });
  const seen = new Set<number>();
  const rows: GoalMergedRow[] = list.map((goal) => {
    const id = Number(goal?.id);
    const match = byId.get(id);
    if (Number.isFinite(id)) {
      seen.add(id);
    }
    return {
      ...goal,
      conversions: Number(match?.conversions) || 0,
      visitors: Number(match?.visitors) || 0,
      value_sum: Number(match?.value_sum) || 0,
    };
  });
  rep.forEach((row) => {
    const id = Number(row?.goal_id);
    if (!Number.isFinite(id) || seen.has(id)) {
      return;
    }
    seen.add(id);
    rows.push({
      id,
      name: row?.name || '',
      match_type: normalizeGoalMatchType(row?.match_type),
      pattern: row?.pattern || '',
      active: row?.active !== false,
      conversions: Number(row?.conversions) || 0,
      visitors: Number(row?.visitors) || 0,
      value_sum: Number(row?.value_sum) || 0,
    });
  });
  return rows;
}

// CSV body rows for the event detail table (event name, count, visitors, value).
// An optional labeler localizes the event name column; default keeps the raw name.
export function buildEventCsvRows(
  rows: any[] | null | undefined,
  labeler: (value: any) => string = displayDash,
): any[][] {
  return (Array.isArray(rows) ? rows : []).map((row) => [
    labeler(row?.event_name),
    Number(row?.count) || 0,
    Number(row?.visitors) || 0,
    Number(row?.value_sum) || 0,
  ]);
}

// CSV body rows for the merged goal report table.
export function buildGoalReportCsvRows(
  rows: GoalMergedRow[] | null | undefined,
): any[][] {
  return (Array.isArray(rows) ? rows : []).map((row) => [
    displayDash(row?.name),
    normalizeGoalMatchType(row?.match_type),
    displayDash(row?.pattern),
    row?.active === false ? 0 : 1,
    Number(row?.conversions) || 0,
    Number(row?.visitors) || 0,
    Number(row?.value_sum) || 0,
  ]);
}

export const REALTIME_MINUTE_OPTIONS = [5, 15, 30, 60];
export const REALTIME_DEFAULT_MINUTES = 5;
export const REALTIME_DEFAULT_LIMIT = 50;

export type RealtimeQuery = {
  minutes: number;
  limit: number;
};

// Only the four offered windows are accepted; anything else falls back to 5.
export function buildRealtimeQuery(input: any = {}): RealtimeQuery {
  const minutesRaw = Number(input?.minutes);
  const minutes = REALTIME_MINUTE_OPTIONS.includes(minutesRaw)
    ? minutesRaw
    : REALTIME_DEFAULT_MINUTES;
  const limitRaw = Math.floor(Number(input?.limit));
  const limit = Number.isFinite(limitRaw)
    ? Math.min(200, Math.max(1, limitRaw))
    : REALTIME_DEFAULT_LIMIT;
  return { minutes, limit };
}

export const CONTENT_SORT_FIELDS = ['pv', 'visitors', 'leads', 'orders'];

export type ContentReportQuery = {
  start_date: string;
  end_date: string;
  current: number;
  pageSize: number;
  keyword?: string;
  order_by: string;
  order: 'asc' | 'desc';
};

// Query object for GET /statistic/content (mirrors buildPageQuery but only
// accepts the four content sort keys pv / visitors / leads / orders).
export function buildContentQuery(input: any = {}): ContentReportQuery {
  const currentRaw = Math.floor(Number(input.current));
  const current = Number.isFinite(currentRaw) && currentRaw > 0 ? currentRaw : 1;
  const sizeRaw = Math.floor(Number(input.pageSize));
  const pageSize = Number.isFinite(sizeRaw)
    ? Math.min(200, Math.max(1, sizeRaw))
    : 20;

  const query: ContentReportQuery = {
    start_date: String(input.start_date || ''),
    end_date: String(input.end_date || ''),
    current,
    pageSize,
    order_by: 'pv',
    order: 'desc',
  };

  const keyword = String(input.keyword || '').trim();
  if (keyword) {
    query.keyword = keyword;
  }

  const sort = input.sort;
  if (sort && typeof sort === 'object') {
    const field = Object.keys(sort).find((key) =>
      CONTENT_SORT_FIELDS.includes(key),
    );
    const direction = field ? String(sort[field] || '') : '';
    if (field && (direction === 'ascend' || direction === 'descend')) {
      query.order_by = field;
      query.order = direction === 'ascend' ? 'asc' : 'desc';
    }
  }

  return query;
}

// Title falls back to url_path when the page has no title (then "-").
export function contentDisplayTitle(row: any): string {
  if (!row) {
    return EMPTY_CELL;
  }
  const title = String(row.title || '').trim();
  if (title) {
    return title;
  }
  const path = String(row.url_path || '').trim();
  return path || EMPTY_CELL;
}

export function buildContentCsvRows(rows: any[] | null | undefined): any[][] {
  return (Array.isArray(rows) ? rows : []).map((row) => [
    contentDisplayTitle(row),
    displayDash(row?.url_path),
    Number(row?.page_id) || 0,
    Number(row?.pv) || 0,
    Number(row?.visitors) || 0,
    Number(row?.leads) || 0,
    Number(row?.orders) || 0,
  ]);
}

export type VisitorLookupPayload = {
  visitor_id: string;
  visitor_hash: string;
  session_id: string;
  phone: string;
};

function lookupText(value: any): string {
  if (value === null || value === undefined) {
    return '';
  }
  return String(value).trim();
}

// Normalizes the "export / delete by visitor" form into the shared request
// body; every key is always present (empty string when not provided).
export function buildVisitorLookupPayload(
  values: any = {},
): VisitorLookupPayload {
  return {
    visitor_id: lookupText(values?.visitor_id),
    visitor_hash: lookupText(values?.visitor_hash),
    session_id: lookupText(values?.session_id),
    phone: lookupText(values?.phone),
  };
}

// At least one identifier is required before hitting the visitor endpoints.
export function hasVisitorLookup(values: any = {}): boolean {
  const payload = buildVisitorLookupPayload(values);
  return !!(
    payload.visitor_id ||
    payload.visitor_hash ||
    payload.session_id ||
    payload.phone
  );
}

export function formatVisitorExportJson(data: any): string {
  return JSON.stringify(data === undefined ? null : data, null, 2);
}

// Downloads the visitor export payload as a JSON file (no-op outside browser).
export function downloadJson(filename: string, data: any): boolean {
  if (typeof document === 'undefined' || typeof Blob === 'undefined') {
    return false;
  }
  const blob = new Blob([formatVisitorExportJson(data)], {
    type: 'application/json;charset=utf-8;',
  });
  return triggerBlobDownload(filename, blob);
}

export type StatisticGeoIpBackend = '' | 'ip2region' | 'geolite2';

export type StatisticSetting = {
  open: boolean;
  require_consent: boolean;
  require_cookie_consent: boolean;
  respect_gpc: boolean;
  ip_mode: 'full' | 'mask' | 'hash_only';
  retention_days: number;
  bot_filter: boolean;
  consent_banner: boolean;
  consent_banner_text: string;
  geo_ip_backend: StatisticGeoIpBackend;
  geo_ip_path: string;
  // P3 full consent-banner management.
  consent_banner_title: string;
  consent_banner_accept_text: string;
  consent_banner_deny_text: string;
  consent_banner_policy_url: string;
  consent_banner_policy_text: string;
  consent_banner_position: 'bottom' | 'top';
  // P3 cross-domain linker and scheduled email reports.
  linker_domains: string[];
  cookie_domain: string;
  report_mail_enable: boolean;
  report_mail_weekly: boolean;
};

export const STATISTIC_SETTING_DEFAULTS: StatisticSetting = {
  open: true,
  require_consent: false,
  require_cookie_consent: false,
  respect_gpc: false,
  ip_mode: 'mask',
  retention_days: 90,
  bot_filter: true,
  consent_banner: false,
  consent_banner_text: '',
  geo_ip_backend: '',
  geo_ip_path: '',
  consent_banner_title: '',
  consent_banner_accept_text: '',
  consent_banner_deny_text: '',
  consent_banner_policy_url: '',
  consent_banner_policy_text: '',
  consent_banner_position: 'bottom',
  linker_domains: [],
  cookie_domain: '',
  report_mail_enable: false,
  report_mail_weekly: false,
};

export const STATISTIC_GEO_IP_BACKENDS: StatisticGeoIpBackend[] = [
  '',
  'ip2region',
  'geolite2',
];

export const STATISTIC_IP_MODES = ['full', 'mask', 'hash_only'];

export const STATISTIC_CONSENT_BANNER_TEXT_MAX = 200;

function normalizeConsentBannerText(raw: any): string {
  if (typeof raw !== 'string') {
    return STATISTIC_SETTING_DEFAULTS.consent_banner_text;
  }
  const trimmed = raw.trim();
  // Count code points (not UTF-16 units) so CJK/emoji hit the same 200-char
  // limit the backend enforces with rune length.
  const chars = Array.from(trimmed);
  return chars.length > STATISTIC_CONSENT_BANNER_TEXT_MAX
    ? chars.slice(0, STATISTIC_CONSENT_BANNER_TEXT_MAX).join('')
    : trimmed;
}

function normalizeGeoIpBackend(raw: any): StatisticGeoIpBackend {
  const value = typeof raw === 'string' ? raw.trim() : '';
  return STATISTIC_GEO_IP_BACKENDS.includes(value as StatisticGeoIpBackend)
    ? (value as StatisticGeoIpBackend)
    : STATISTIC_SETTING_DEFAULTS.geo_ip_backend;
}

function normalizeGeoIpPath(raw: any): string {
  if (typeof raw !== 'string') {
    return STATISTIC_SETTING_DEFAULTS.geo_ip_path;
  }
  return raw.trim();
}

// P3: shared string cleaning for banner/domain/mail fields (trim + max runes).
function normalizeTrimmedString(raw: any, maxRunes: number, fallback = ''): string {
  if (typeof raw !== 'string') {
    return fallback;
  }
  const trimmed = raw.trim();
  if (trimmed === '') {
    return fallback;
  }
  const chars = Array.from(trimmed);
  return chars.length > maxRunes ? chars.slice(0, maxRunes).join('') : trimmed;
}

function normalizeLinkerDomains(raw: any): string[] {
  const list = Array.isArray(raw) ? raw : typeof raw === 'string' ? raw.split(',') : [];
  const seen: Record<string, boolean> = {};
  const out: string[] = [];
  for (const item of list) {
    const d = String(item || '').trim().toLowerCase();
    if (!d || seen[d]) {
      continue;
    }
    seen[d] = true;
    out.push(Array.from(d).slice(0, 253).join(''));
    if (out.length >= 10) {
      break;
    }
  }
  return out;
}

// Mirrors the backend defaults/normalization: ip_mode falls back to mask,
// retention_days is clamped to 1..365, consent_banner_text is trimmed to 200
// chars, missing switches fall back to defaults; geo_ip_backend only accepts
// '' | ip2region | geolite2 (anything else -> ''), geo_ip_path is trimmed.
export function normalizeStatisticSetting(raw: any): StatisticSetting {
  const value = raw && typeof raw === 'object' ? raw : {};
  const ipMode = STATISTIC_IP_MODES.includes(value.ip_mode)
    ? value.ip_mode
    : STATISTIC_SETTING_DEFAULTS.ip_mode;
  const days = Number(value.retention_days);
  const retentionDays = Number.isFinite(days)
    ? Math.min(365, Math.max(1, Math.floor(days)))
    : STATISTIC_SETTING_DEFAULTS.retention_days;
  return {
    open:
      value.open === undefined
        ? STATISTIC_SETTING_DEFAULTS.open
        : !!value.open,
    require_consent: !!value.require_consent,
    require_cookie_consent: !!value.require_cookie_consent,
    respect_gpc: !!value.respect_gpc,
    ip_mode: ipMode,
    retention_days: retentionDays,
    bot_filter:
      value.bot_filter === undefined
        ? STATISTIC_SETTING_DEFAULTS.bot_filter
        : !!value.bot_filter,
    consent_banner:
      value.consent_banner === undefined
        ? STATISTIC_SETTING_DEFAULTS.consent_banner
        : !!value.consent_banner,
    consent_banner_text: normalizeConsentBannerText(value.consent_banner_text),
    geo_ip_backend: normalizeGeoIpBackend(value.geo_ip_backend),
    geo_ip_path: normalizeGeoIpPath(value.geo_ip_path),
    // P3 banner fields: trimmed per field; empty text falls back to defaults.
    consent_banner_title: normalizeTrimmedString(value.consent_banner_title, 100),
    consent_banner_accept_text: normalizeTrimmedString(
      value.consent_banner_accept_text,
      24,
      STATISTIC_SETTING_DEFAULTS.consent_banner_accept_text,
    ),
    consent_banner_deny_text: normalizeTrimmedString(
      value.consent_banner_deny_text,
      24,
      STATISTIC_SETTING_DEFAULTS.consent_banner_deny_text,
    ),
    consent_banner_policy_url: normalizeTrimmedString(
      value.consent_banner_policy_url,
      500,
    ),
    consent_banner_policy_text: normalizeTrimmedString(
      value.consent_banner_policy_text,
      40,
      STATISTIC_SETTING_DEFAULTS.consent_banner_policy_text,
    ),
    consent_banner_position:
      value.consent_banner_position === 'top' ? 'top' : 'bottom',
    linker_domains: normalizeLinkerDomains(value.linker_domains),
    cookie_domain: normalizeTrimmedString(value.cookie_domain, 253).toLowerCase(),
    report_mail_enable: !!value.report_mail_enable,
    report_mail_weekly: !!value.report_mail_weekly,
  };
}

// Always returns all fields explicitly: POST /statistic/setting merges
// partially, but submitting the full payload keeps the form authoritative.
// Unknown keys (including any secret such as site_secret) are never forwarded.
export function buildStatisticSettingPayload(values: any): StatisticSetting {
  return normalizeStatisticSetting(values);
}
