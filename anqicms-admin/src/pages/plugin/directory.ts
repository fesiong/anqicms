/**
 * 功能总目录（/plugin/index）的展示数据构建（纯函数，可单测）。
 *
 * - 不修改导入的 routes 对象：每次按账号/模式重新计算一份副本，切换账号不残留状态；
 * - 权限语义与侧栏/搜索一致（permissionCoversPath）：父级授权覆盖其下子卡片；
 * - 超管只跳过权限过滤，不跳过站点模式过滤（普通模式仍隐藏商城卡片）。
 */
import { permissionCoversPath } from '@/utils/menuPermission';
import { isShopMenuPath } from '@/utils/shopMode';

export type PluginCard = {
  path: string;
  name: string;
  icon?: string;
  type?: string;
  labelKey: string;
};

export type PluginCategory = {
  name: string;
  type?: string;
  labelKey: string;
  cards: PluginCard[];
};

export type PluginDirectory = {
  categories: PluginCategory[];
  cards: PluginCard[];
};

export type PluginDirectoryContext = {
  superAdmin?: boolean;
  /** null/undefined 表示没有权限数据：不展示任何卡片 */
  permissions?: string[] | null;
  shopMode?: boolean;
};

export const buildPluginDirectory = (
  routeList: any[],
  ctx?: PluginDirectoryContext,
): PluginDirectory => {
  const superAdmin = Boolean(ctx?.superAdmin);
  const permissions = Array.isArray(ctx?.permissions) ? ctx!.permissions! : null;
  const shopMode = Boolean(ctx?.shopMode);

  const categories: PluginCategory[] = [];
  const allCards: PluginCard[] = [];
  const pluginRoot = (routeList || []).find(
    (route) => route && route.path === '/plugin',
  );
  if (!pluginRoot || !Array.isArray(pluginRoot.routes)) {
    return { categories, cards: allCards };
  }

  for (const inner of pluginRoot.routes) {
    if (!inner || inner.hideInMenu || !inner.name) continue;
    const cards: PluginCard[] = [];
    for (const leaf of inner.routes || []) {
      if (!leaf || !leaf.name || leaf.hideInMenu || !leaf.path) continue;
      if (!shopMode && isShopMenuPath(leaf.path)) continue;
      const allowed =
        superAdmin ||
        Boolean(
          permissions &&
            permissions.some(
              (p) =>
                typeof p === 'string' && permissionCoversPath(p, leaf.path),
            ),
        );
      if (!allowed) continue;
      const card: PluginCard = {
        path: leaf.path,
        name: leaf.name,
        icon: leaf.icon,
        type: leaf.type,
        labelKey: `menu.plugin.${inner.name}.${leaf.name}`,
      };
      cards.push(card);
      allCards.push(card);
    }
    if (cards.length) {
      categories.push({
        name: inner.name,
        type: inner.type,
        labelKey: `menu.plugin.${inner.name}`,
        cards,
      });
    }
  }

  return { categories, cards: allCards };
};
