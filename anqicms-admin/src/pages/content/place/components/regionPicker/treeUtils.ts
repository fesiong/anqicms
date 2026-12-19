// 区域选择器的层级勾选计算（纯函数，便于用 node:test 直接验证）。
//
// 约定：一个内部节点（有下级）被选中 ⇔ 它的全部启用子级都被选中；
// 只选中部分子级时父级处于半选态、不进入 selected 集合。
// 这样「勾选上级自动带上全部子级」「取消一个子级自动回退父级」保持一致。

export type RegionItemLike = {
  id: number;
  parent_id?: number;
  name?: string;
  level?: number;
  [key: string]: any;
};

export type RegionIndex = {
  byId: Map<number, RegionItemLike>;
  childrenOf: Map<number, number[]>;
  parentOf: Map<number, number>;
  roots: number[];
};

export function buildRegionIndex(list: RegionItemLike[]): RegionIndex {
  const byId = new Map<number, RegionItemLike>();
  (list || []).forEach((item) => {
    const id = Number(item?.id || 0);
    if (id > 0) {
      byId.set(id, item);
    }
  });
  const childrenOf = new Map<number, number[]>();
  const parentOf = new Map<number, number>();
  byId.forEach((item, id) => {
    const parentId = Number(item.parent_id || 0);
    if (parentId > 0 && parentId !== id && byId.has(parentId)) {
      parentOf.set(id, parentId);
      const kids = childrenOf.get(parentId) || [];
      kids.push(id);
      childrenOf.set(parentId, kids);
    }
  });
  const roots: number[] = [];
  byId.forEach((_, id) => {
    if (!parentOf.has(id)) {
      roots.push(id);
    }
  });
  roots.sort((a, b) => a - b);
  return { byId, childrenOf, parentOf, roots };
}

// regionSubtreeIds 返回节点自身 + 全部后代（防脏数据成环）。
export function regionSubtreeIds(index: RegionIndex, id: number): number[] {
  if (!index.byId.has(id)) {
    return [];
  }
  const out: number[] = [];
  const seen = new Set<number>();
  const stack = [id];
  while (stack.length) {
    const current = stack.pop() as number;
    if (seen.has(current)) {
      continue;
    }
    seen.add(current);
    out.push(current);
    const kids = index.childrenOf.get(current) || [];
    kids.forEach((kid) => stack.push(kid));
  }
  return out;
}

// canonicalize 把任意选中集合归一成树口径：
// 内部节点「全子级选中则选中，否则取消」。
function canonicalize(index: RegionIndex, set: Set<number>): Set<number> {
  const visited = new Set<number>();
  const walk = (id: number): boolean => {
    if (visited.has(id)) {
      return set.has(id);
    }
    visited.add(id);
    const kids = index.childrenOf.get(id) || [];
    if (!kids.length) {
      return set.has(id);
    }
    let allSelected = true;
    for (const kid of kids) {
      if (!walk(kid)) {
        allSelected = false;
      }
    }
    if (allSelected) {
      set.add(id);
    } else {
      set.delete(id);
    }
    return allSelected;
  };
  index.roots.forEach((id) => walk(id));
  return set;
}

function toIdSet(index: RegionIndex, selected: Iterable<number>): Set<number> {
  const set = new Set<number>();
  for (const raw of selected || []) {
    const id = Number(raw);
    if (index.byId.has(id)) {
      set.add(id);
    }
  }
  return set;
}

function sortedIds(set: Set<number>): number[] {
  return Array.from(set).sort((a, b) => a - b);
}

// cascadeToggleRegion 勾选/取消一个区域：连同全部后代一起选中/取消，
// 父级按「是否全部子级选中」自动补选或回退。
export function cascadeToggleRegion(
  index: RegionIndex,
  selected: Iterable<number>,
  id: number,
  checked: boolean,
): number[] {
  const set = toIdSet(index, selected);
  const subtree = regionSubtreeIds(index, id);
  subtree.forEach((item) => {
    if (checked) {
      set.add(item);
    } else {
      set.delete(item);
    }
  });
  return sortedIds(canonicalize(index, set));
}

// selectRegions 选中给定区域及它们的全部后代（用于「全选」：
// 树模式下传全部区域 id，搜索模式下传当前搜索结果 id）。
export function selectRegions(
  index: RegionIndex,
  selected: Iterable<number>,
  ids: Iterable<number>,
): number[] {
  const set = toIdSet(index, selected);
  for (const raw of ids || []) {
    regionSubtreeIds(index, Number(raw)).forEach((item) => set.add(item));
  }
  return sortedIds(canonicalize(index, set));
}

// selectAllRegions 全选当前区域库的全部启用区域。
export function selectAllRegions(index: RegionIndex): number[] {
  return sortedIds(new Set(index.byId.keys()));
}

// invertRegions 在给定候选集合内反选（树模式传全部 id，搜索模式传搜索结果 id）。
export function invertRegions(
  index: RegionIndex,
  selected: Iterable<number>,
  ids: Iterable<number>,
): number[] {
  const set = toIdSet(index, selected);
  const snapshot = new Set(set);
  for (const raw of ids || []) {
    const id = Number(raw);
    if (!index.byId.has(id)) {
      continue;
    }
    const wasSelected = snapshot.has(id);
    regionSubtreeIds(index, id).forEach((item) => {
      if (wasSelected) {
        set.delete(item);
      } else {
        set.add(item);
      }
    });
  }
  return sortedIds(canonicalize(index, set));
}
