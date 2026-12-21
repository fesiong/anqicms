export interface TimezoneOption {
  label: string;
  value: string;
}

// 浏览器不支持 Intl.supportedValuesOf('timeZone') 时的兜底列表（常用 IANA 时区）。
const FALLBACK_TIMEZONES = [
  'UTC',
  'Asia/Shanghai',
  'Asia/Hong_Kong',
  'Asia/Macau',
  'Asia/Taipei',
  'Asia/Tokyo',
  'Asia/Seoul',
  'Asia/Singapore',
  'Asia/Kuala_Lumpur',
  'Asia/Bangkok',
  'Asia/Ho_Chi_Minh',
  'Asia/Jakarta',
  'Asia/Manila',
  'Asia/Kolkata',
  'Asia/Karachi',
  'Asia/Dhaka',
  'Asia/Dubai',
  'Asia/Riyadh',
  'Asia/Jerusalem',
  'Europe/London',
  'Europe/Paris',
  'Europe/Berlin',
  'Europe/Madrid',
  'Europe/Rome',
  'Europe/Amsterdam',
  'Europe/Moscow',
  'Europe/Istanbul',
  'Africa/Cairo',
  'Africa/Johannesburg',
  'Africa/Lagos',
  'America/New_York',
  'America/Chicago',
  'America/Denver',
  'America/Phoenix',
  'America/Los_Angeles',
  'America/Toronto',
  'America/Vancouver',
  'America/Mexico_City',
  'America/Bogota',
  'America/Lima',
  'America/Sao_Paulo',
  'America/Buenos_Aires',
  'Australia/Sydney',
  'Australia/Melbourne',
  'Australia/Brisbane',
  'Australia/Perth',
  'Pacific/Auckland',
];

/**
 * 计算指定时区当前的 UTC 偏移，返回形如 "+08:00" / "-05:00" / "+00:00"。
 * 浏览器不支持时返回空串（标签退化为仅显示 IANA 名称）。
 */
export function formatTimezoneOffset(tz: string, date: Date = new Date()): string {
  try {
    const parts = new Intl.DateTimeFormat('en-US', {
      timeZone: tz,
      timeZoneName: 'longOffset',
    }).formatToParts(date);
    const name = parts.find((p) => p.type === 'timeZoneName')?.value || '';
    if (!name) return '';
    if (name === 'GMT' || name === 'UTC') return '+00:00';
    const matched = name.match(/^(?:GMT|UTC)([+-]\d{2}:\d{2})$/);
    return matched ? matched[1] : '';
  } catch (e) {
    return '';
  }
}

function offsetToMinutes(offset: string): number {
  const matched = /^([+-])(\d{2}):(\d{2})$/.exec(offset);
  if (!matched) return 0;
  const sign = matched[1] === '-' ? -1 : 1;
  return sign * (parseInt(matched[2], 10) * 60 + parseInt(matched[3], 10));
}

let cachedZones: string[] | undefined;

function listZones(): string[] {
  if (cachedZones) return cachedZones;
  let zones: string[] = [];
  try {
    const supported = (Intl as any).supportedValuesOf;
    if (typeof supported === 'function') {
      const list = supported.call(Intl, 'timeZone');
      if (Array.isArray(list)) {
        zones = list.filter((item) => typeof item === 'string');
      }
    }
  } catch (e) {
    zones = [];
  }
  if (zones.length === 0) {
    zones = [...FALLBACK_TIMEZONES];
  }
  if (!zones.includes('UTC')) {
    zones.unshift('UTC');
  }
  cachedZones = zones;
  return zones;
}

/**
 * 构建时区下拉选项：按 UTC 偏移从小到大排序，当前值不在列表里时补到最前，
 * 避免历史配置了冷门时区后下拉框回显成空白。
 */
export function getTimezoneOptions(current?: string): TimezoneOption[] {
  const zones = [...listZones()];
  if (current && !zones.includes(current)) {
    zones.unshift(current);
  }
  const withOffset = zones.map((tz) => {
    const offset = formatTimezoneOffset(tz);
    const label = offset ? `(UTC${offset}) ${tz}` : tz;
    return { tz, offset, label, minutes: offsetToMinutes(offset) };
  });
  withOffset.sort((a, b) => {
    if (a.tz === current && b.tz !== current) return -1;
    if (b.tz === current && a.tz !== current) return 1;
    if (a.minutes !== b.minutes) return a.minutes - b.minutes;
    return a.tz.localeCompare(b.tz);
  });
  return withOffset.map((item) => ({ label: item.label, value: item.tz }));
}
