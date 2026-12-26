/**
 * 顶部搜索空态里的「最近访问」。
 *
 * 只作便利数据，不参与任何完成状态判断（建站清单的完成事实只在服务端）。
 * 存储沿用 store.ts 的 localStorage 封装（key 前缀 anqi-）。
 */
import { getStore, setStore } from './store';

export const RECENT_VISITS_KEY = 'recent_visits';
export const MAX_RECENT_VISITS = 8;

/** 去重、去空、限制条数；最新在前 */
export const normalizeRecentVisits = (
  list: unknown,
  max = MAX_RECENT_VISITS,
): string[] => {
  if (!Array.isArray(list)) return [];
  const out: string[] = [];
  for (const item of list) {
    if (typeof item !== 'string') continue;
    const path = item.trim();
    if (!path || out.indexOf(path) !== -1) continue;
    out.push(path);
    if (out.length >= max) break;
  }
  return out;
};

/** 把 path 放到最前，保留其余（超长截断） */
export const pushRecentVisit = (list: unknown, path: string): string[] => {
  const current = normalizeRecentVisits(list);
  const target = (path || '').trim();
  if (!target) return current;
  const rest = current.filter((item) => item !== target);
  return normalizeRecentVisits([target, ...rest]);
};

export const getRecentVisits = (): string[] =>
  normalizeRecentVisits(getStore(RECENT_VISITS_KEY));

export const recordRecentVisit = (path: string): string[] => {
  const target = (path || '').trim();
  if (!target) return getRecentVisits();
  const next = pushRecentVisit(getRecentVisits(), target);
  setStore(RECENT_VISITS_KEY, next);
  return next;
};
