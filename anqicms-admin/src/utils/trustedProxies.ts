// 「内容安全设置 → 可信代理网段」的纯函数校验与归一化。
// 访问日志统计（/api/log）与短信 IP 限额共用这份配置；后端 provider.ClientIP
// 对非法项是静默跳过的，所以必须在前端拦住写错的项，否则站长只会看到
// 「IP 统计/限额好像没生效」或「莫名被限流」，排查成本极高。

// IPv4 段：与 Go 的 netip.ParseAddr 同口径——不接受前导零（01.2.3.4 在服务端会被
// 静默跳过），也不接受 >255。
function parseIPv4(addr: string): number[] | null {
  const parts = addr.split('.');
  if (parts.length !== 4) {
    return null;
  }
  const nums: number[] = [];
  for (const part of parts) {
    if (!/^(0|[1-9]\d{0,2})$/.test(part)) {
      return null;
    }
    const num = Number(part);
    if (num > 255) {
      return null;
    }
    nums.push(num);
  }
  return nums;
}

// 数 IPv6 的 16 位组个数（合法返回 1..8，非法返回 null）。允许末尾嵌入 IPv4
// （如 ::ffff:1.2.3.4，占两组）；'::' 必须压缩掉至少一组，与非压缩写法的 8 组互斥。
function ipv6GroupCount(addr: string): number | null {
  if (addr === '' || !/^[0-9a-fA-F:.]+$/.test(addr)) {
    return null;
  }
  const halves = addr.split('::');
  if (halves.length > 2) {
    return null;
  }
  const groups: string[] = [];
  halves.forEach((half) => {
    if (half === '') {
      return;
    }
    half.split(':').forEach((seg) => groups.push(seg));
  });
  if (groups.some((seg) => seg === '')) {
    return null;
  }
  let count = 0;
  for (let i = 0; i < groups.length; i += 1) {
    const seg = groups[i];
    const isLast = i === groups.length - 1;
    if (isLast && seg.includes('.')) {
      if (parseIPv4(seg) === null) {
        return null;
      }
      count += 2;
    } else if (/^[0-9a-fA-F]{1,4}$/.test(seg)) {
      count += 1;
    } else {
      return null;
    }
  }
  if (halves.length === 2) {
    return count < 8 ? count : null;
  }
  return count === 8 ? count : null;
}

/** 校验 `trusted_proxies` 的一项：单个 IP 或 CIDR（IPv4 / IPv6）。 */
export function isValidProxyEntry(raw: any): boolean {
  const entry = String(raw ?? '').trim();
  if (entry === '' || entry.includes(' ')) {
    return false;
  }
  const slash = entry.indexOf('/');
  const addr = slash === -1 ? entry : entry.slice(0, slash);
  if (slash !== -1 && entry.indexOf('/', slash + 1) !== -1) {
    return false;
  }
  let maxPrefix: number;
  if (addr.includes(':')) {
    if (ipv6GroupCount(addr) === null) {
      return false;
    }
    maxPrefix = 128;
  } else if (parseIPv4(addr) !== null) {
    maxPrefix = 32;
  } else {
    return false;
  }
  if (slash === -1) {
    return true;
  }
  const prefixText = entry.slice(slash + 1);
  // 前导零同样与 netip.ParsePrefix 不一致（/08 服务端会跳过），一并拒掉。
  if (!/^(0|[1-9]\d{0,2})$/.test(prefixText)) {
    return false;
  }
  const prefix = Number(prefixText);
  return prefix >= 0 && prefix <= maxPrefix;
}

// /0 等于「信任全世界」：任意客户端自带 X-Forwarded-For 都会被采信，正是这个功能
// 要堵的漏洞。后端不做白名单校验，只在前端拦一道。
export function isOverBroadProxyEntry(raw: any): boolean {
  const entry = String(raw ?? '').trim();
  const slash = entry.lastIndexOf('/');
  return slash !== -1 && Number(entry.slice(slash + 1)) === 0;
}

/** 返回第一个格式非法的项（用于给用户指出是哪一项错了），全部合法返回 null。 */
export function findInvalidProxyEntry(list: any): string | null {
  const items = Array.isArray(list) ? list : [];
  for (const item of items) {
    const entry = String(item ?? '').trim();
    if (entry !== '' && !isValidProxyEntry(entry)) {
      return entry;
    }
  }
  return null;
}

/** 返回第一个 /0 项（信任全部来源），没有返回 null。 */
export function findOverBroadProxyEntry(list: any): string | null {
  const items = Array.isArray(list) ? list : [];
  for (const item of items) {
    const entry = String(item ?? '').trim();
    if (entry !== '' && isValidProxyEntry(entry) && isOverBroadProxyEntry(entry)) {
      return entry;
    }
  }
  return null;
}

/** 归一化 `trusted_proxies`：去空白、丢空项、去重（保持输入顺序）。 */
export function normalizeTrustedProxies(value: any): string[] | undefined {
  if (value === undefined || value === null) {
    return undefined;
  }
  const list: any[] = Array.isArray(value)
    ? value
    : String(value).split(/[\s,，]+/);
  const out: string[] = [];
  list.forEach((item) => {
    const entry = String(item ?? '').trim();
    if (entry === '' || out.includes(entry)) {
      return;
    }
    out.push(entry);
  });
  return out;
}
