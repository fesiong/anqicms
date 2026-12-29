/**
 * 站点模式（shop_mode）相关的菜单过滤规则。
 *
 * 单一来源：`app.tsx` 的 menuDataRender（侧栏）与 `headerContent` 的顶部导航
 * 共用同一份判定，避免侧栏和顶栏出现模式不一致。
 * 例外：功能（/plugin）整棵子树不按站点模式隐藏（包含用户/交易、微信等），
 * 与功能目录（pages/plugin/directory）展示的全部卡片保持一致。
 *
 * 新增商城顶级分组 / 组内商城子页时，只改这两个清单。
 */

/** 商城专属的顶级导航分组：普通模式整组隐藏 */
export const SHOP_TOP_GROUPS = [
  '/order',
  '/product',
  '/customer',
  '/promotion',
  '/sale',
];

/**
 * 挂在共享分组（如 /statistic、/setting、/plugin）下的商城子页：
 * 普通模式按路径前缀隐藏（覆盖其后代明细页）。
 */
export const SHOP_PATHS = [
  '/statistic/liveview',
  '/statistic/conversion',
  '/statistic/orders',
  '/statistic/products',
  '/statistic/customers',
  '/statistic/search',
  '/statistic/coupons',
  '/setting/currency',
  '/setting/pay',
  '/plugin/commerce',
  '/plugin/channel/wechat',
  '/plugin/channel/weapp',
];

/** 是否商城模式（只有显式 1 才算，其余一律按普通内容模式处理） */
export const isShopMode = (system?: { shop_mode?: number }): boolean =>
  system?.shop_mode === 1;

/**
 * 商城模式把「设置」「功能」收进了侧栏，顶栏不再显示；
 * 普通内容模式沿用主干，把两者放在顶栏。
 */
export const SHOP_MODE_HIDE_IN_TOP = ['/setting', '/plugin'];

/**
 * 运行期缓存：给无法使用 hooks 的类组件（archive/detail.tsx 等）读取。
 * 由 app.tsx 的 applyShopModeTheme 在 getInitialState 与 layout 运行期写入。
 */
let runtimeShopMode = false;

export const setRuntimeShopMode = (system?: {
  shop_mode?: number;
}): boolean => {
  runtimeShopMode = isShopMode(system);
  return runtimeShopMode;
};

export const getRuntimeShopMode = (): boolean => runtimeShopMode;

/** 去掉 query / hash，兼容带 ?tab= 的菜单与跳转路径 */
const stripQueryAndHash = (path: string): string => {
  const cut = path.search(/[?#]/);
  return cut === -1 ? path : path.slice(0, cut);
};

const matchesPathPrefix = (path: string, base: string): boolean =>
  path === base || path.startsWith(base + '/');

/**
 * 普通模式下某个路由是否属于商城菜单（顶级分组或商城子页）。
 * @param path 路由 path（可带 query/hash）
 * @param isTopLevel 是否顶级分组（顶级只看 SHOP_TOP_GROUPS 精确命中）
 */
export const isShopMenuPath = (path?: string, isTopLevel = false): boolean => {
  if (!path) return false;
  const normalized = stripQueryAndHash(path);
  if (!normalized) return false;
  if (SHOP_TOP_GROUPS.indexOf(normalized) !== -1) return true;
  if (isTopLevel) return false;
  if (SHOP_TOP_GROUPS.some((group) => matchesPathPrefix(normalized, group))) {
    return true;
  }
  return SHOP_PATHS.some((p) => matchesPathPrefix(normalized, p));
};

/** 功能菜单（/plugin）整棵子树不按站点模式隐藏 */
const MODE_AGNOSTIC_MENU_ROOT = '/plugin';

export type ShopMenuNode = {
  path?: string;
  children?: ShopMenuNode[];
  unaccessible?: boolean;
};

/**
 * 递归标记普通模式下要隐藏的商城菜单节点，但功能（/plugin）菜单除外。
 * 菜单可以是多层树（如 /plugin → /plugin/channel → /plugin/channel/wechat），
 * 只检查两层会漏掉共享分组下的三级商城子页。
 * @param isTopLevel 当前层是否顶级分组
 */
export const hideShopMenuNodes = <T extends ShopMenuNode>(
  nodes: T[] | undefined,
  isTopLevel = true,
): void => {
  for (const node of nodes || []) {
    if (!node) continue;
    if (
      matchesPathPrefix(
        stripQueryAndHash(node.path || ''),
        MODE_AGNOSTIC_MENU_ROOT,
      )
    ) {
      continue;
    }
    if (isShopMenuPath(node.path, isTopLevel)) {
      node.unaccessible = true;
      continue;
    }
    if (Array.isArray(node.children) && node.children.length) {
      hideShopMenuNodes(node.children, false);
    }
  }
};
