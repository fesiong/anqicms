/**
 * 顶部搜索的索引构建、匹配排序与权限/模式过滤（纯函数，便于 node:test）。
 *
 * 与旧版 menuSearch.ts 的区别：
 * - 除菜单标题外，还收录任务入口（隐藏落地的页面，如 /archive/detail、/plugin/index）
 *   与 locale 中的同义词/任务词（搜索别名表在 src/locales/<locale>/search.ts）。
 * - 权限与站点模式过滤在构建候选项之前完成，搜不到无权/当前模式不可达的功能。
 * - authOnly 特殊入口（/plugin/index）登录即可见，目录页内部卡片再按权限过滤。
 */
import { permissionCoversPath } from '../../utils/menuPermission';
import { isShopMenuPath } from '../../utils/shopMode';
import type { SearchItem } from './menuSearch';

export type SearchEntry = {
  path: string;
  title: string;
  parents: string[];
  aliases: string[];
  /** 登录即可见、不参与菜单权限过滤（如功能总目录） */
  authOnly?: boolean;
};

export type SearchMatch = SearchEntry & {
  score: number;
};

export type SearchFilterContext = {
  superAdmin?: boolean;
  /** null/undefined 表示未登录 / 没有权限数据：仅保留 authOnly 入口 */
  permissions?: string[] | null;
  /** true = 商城模式；false/缺省 = 普通内容模式 */
  shopMode?: boolean;
};

export type TaskEntry = {
  path: string;
  titleKey: string;
  authOnly?: boolean;
};

/** 进入索引的非菜单入口（hideInMenu 的落地页） */
export const TASK_ENTRIES: TaskEntry[] = [
  { path: '/archive/detail', titleKey: 'search.task.archive_detail' },
  {
    path: '/plugin/index',
    titleKey: 'search.task.plugin_index',
    authOnly: true,
  },
];

/** 内容模式空搜索态的推荐任务（顺序即展示顺序） */
export const RECOMMENDED_CONTENT_PATHS = [
  '/archive/detail',
  '/setting/tdk',
  '/setting/system',
  '/plugin/index',
];

export const MAX_SEARCH_RESULTS = 12;

export const searchAliasKey = (path: string): string =>
  'search.alias.' + (path || '').replace(/^\/+/, '').replace(/\//g, '.');

export const parseSearchAliases = (raw?: string): string[] => {
  if (typeof raw !== 'string' || !raw.trim()) return [];
  return raw
    .split(/[,，|]/)
    .map((word) => word.trim())
    .filter(Boolean);
};

/** 归一化：trim + lower + 去掉空白与常见分隔符（空格、/、-、_） */
export const normalizeSearchText = (text?: string): string =>
  (text || '').trim().toLowerCase().replace(/[\s\-_/]+/g, '');

export type ResolveMessage = (id: string) => string | undefined;

const resolveOptionalMessage = (
  resolveMessage: ResolveMessage | undefined,
  id: string,
): string | undefined => {
  if (!resolveMessage) return undefined;
  try {
    const text = resolveMessage(id);
    if (typeof text === 'string' && text.trim() && text !== id) {
      return text;
    }
  } catch (e) {
    // i18n 缺键或调用失败按无别名处理
  }
  return undefined;
};

/**
 * 合并菜单叶子与任务入口，生成搜索索引（未过滤）。
 * 调用方传入 isLoading 之外的当前语言解析函数，语言切换时重建。
 */
export const buildSearchEntries = (params: {
  items: SearchItem[];
  resolveMessage?: ResolveMessage;
}): SearchEntry[] => {
  const { items, resolveMessage } = params || ({} as any);
  const entries: SearchEntry[] = [];
  const seen = new Set<string>();

  const add = (entry: SearchEntry) => {
    if (!entry.path || seen.has(entry.path)) return;
    seen.add(entry.path);
    entries.push(entry);
  };

  for (const item of items || []) {
    if (!item || !item.path) continue;
    const rawAliases = resolveOptionalMessage(
      resolveMessage,
      searchAliasKey(item.path),
    );
    add({
      path: item.path,
      title: item.title || item.path,
      parents: Array.isArray(item.parents) ? item.parents.slice() : [],
      aliases: parseSearchAliases(rawAliases),
    });
  }

  for (const task of TASK_ENTRIES) {
    if (seen.has(task.path)) continue;
    const title =
      resolveOptionalMessage(resolveMessage, task.titleKey) || task.path;
    const rawAliases = resolveOptionalMessage(
      resolveMessage,
      searchAliasKey(task.path),
    );
    add({
      path: task.path,
      title,
      parents: [],
      aliases: parseSearchAliases(rawAliases),
      authOnly: task.authOnly,
    });
  }

  return entries;
};

const scoreEntry = (entry: SearchEntry, keyword: string): number => {
  const kw = normalizeSearchText(keyword);
  if (!kw) return 0;
  const title = normalizeSearchText(entry.title);
  const aliases = (entry.aliases || [])
    .map((alias) => normalizeSearchText(alias))
    .filter(Boolean);
  const parents = (entry.parents || [])
    .map((parent) => normalizeSearchText(parent))
    .filter(Boolean);
  const path = normalizeSearchText(entry.path);

  let score = 0;
  const max = (value: number) => {
    if (value > score) score = value;
  };

  if (title === kw) max(100);
  if (aliases.some((alias) => alias === kw)) max(95);
  if (title.startsWith(kw)) max(90);
  if (aliases.some((alias) => alias.startsWith(kw))) max(85);
  if (title.includes(kw)) max(80);
  if (aliases.some((alias) => alias.includes(kw))) max(75);
  if (parents.some((parent) => parent.includes(kw))) max(50);
  if (path.includes(kw)) max(40);
  return score;
};

/**
 * 按关键词匹配并排序：
 * 同一 entry 取最高分；同分按标题长度升序、再按 path 字典序；去重后最多 12 条。
 * 空关键词返回空数组（空态由前端显示推荐任务/最近访问）。
 */
export const matchSearchEntries = (
  entries: SearchEntry[],
  keyword?: string,
): SearchMatch[] => {
  const kw = (keyword || '').trim();
  if (!kw) return [];
  const hits: SearchMatch[] = [];
  const seen = new Set<string>();
  for (const entry of entries || []) {
    if (!entry || !entry.path || seen.has(entry.path)) continue;
    const score = scoreEntry(entry, kw);
    if (score <= 0) continue;
    seen.add(entry.path);
    hits.push({ ...entry, score });
  }
  hits.sort((a, b) => {
    if (b.score !== a.score) return b.score - a.score;
    if (a.title.length !== b.title.length) {
      return a.title.length - b.title.length;
    }
    if (a.path < b.path) return -1;
    if (a.path > b.path) return 1;
    return 0;
  });
  return hits.slice(0, MAX_SEARCH_RESULTS);
};

/**
 * 权限 + 站点模式过滤：
 * - 普通模式下，商城路径（含顶级分组后代、/plugin/commerce/*、/plugin/channel/wechat|weapp）一律剔除；
 * - authOnly 入口跳过权限过滤（登录即可见），但同样受模式过滤；
 * - 非超管：存在权限 p 使 permissionCoversPath(p, entry.path) 才保留；
 *   permissions 为空/缺失时只保留 authOnly。
 */
export const filterSearchEntries = (
  entries: SearchEntry[],
  ctx?: SearchFilterContext,
): SearchEntry[] => {
  const superAdmin = Boolean(ctx?.superAdmin);
  const permissions = Array.isArray(ctx?.permissions) ? ctx!.permissions! : null;
  const shopMode = Boolean(ctx?.shopMode);

  return (entries || []).filter((entry) => {
    if (!entry || !entry.path) return false;
    if (!shopMode && isShopMenuPath(entry.path)) return false;
    if (entry.authOnly) return true;
    if (superAdmin) return true;
    if (!permissions) return false;
    return permissions.some(
      (p) => typeof p === 'string' && permissionCoversPath(p, entry.path),
    );
  });
};

/** 选项 value 一律是 path，必须从过滤后的 entries 解析（不再回退未过滤集合） */
export const resolveSearchOption = (
  value: string | undefined,
  entries: SearchEntry[],
): SearchEntry | undefined => {
  if (!value) return undefined;
  return (entries || []).find((entry) => entry && entry.path === value);
};

/** 空态推荐任务：内容模式按列表过滤；商城模式首版不配推荐 */
export const getRecommendedEntries = (
  entries: SearchEntry[],
  ctx?: SearchFilterContext,
): SearchEntry[] => {
  if (ctx?.shopMode) return [];
  const filtered = filterSearchEntries(entries, {
    ...ctx,
    shopMode: false,
  });
  const byPath = new Map(filtered.map((entry) => [entry.path, entry]));
  const out: SearchEntry[] = [];
  for (const path of RECOMMENDED_CONTENT_PATHS) {
    const entry = byPath.get(path);
    if (entry) out.push(entry);
  }
  return out;
};

/** 最近访问：按当前权限/模式再过滤一次，已不在索引中的忽略 */
export const getRecentEntries = (
  recentPaths: string[],
  entries: SearchEntry[],
  ctx?: SearchFilterContext,
): SearchEntry[] => {
  const filtered = filterSearchEntries(entries, ctx);
  const byPath = new Map(filtered.map((entry) => [entry.path, entry]));
  const out: SearchEntry[] = [];
  for (const path of recentPaths || []) {
    const entry = byPath.get(path);
    if (entry && !out.some((item) => item.path === path)) {
      out.push(entry);
    }
  }
  return out;
};
