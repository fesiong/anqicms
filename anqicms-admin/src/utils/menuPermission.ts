/**
 * 后台菜单的递归权限判定（纯逻辑，app.tsx 与测试共用）。
 *
 * 背景：后端 config/menu.go 把权限项存成**叶子 path**（如 /plugin/seo/rewrite），
 * 而前端 routes.ts 的「功能」菜单是三层结构：
 *   /plugin → /plugin/seo → /plugin/seo/rewrite
 * 旧逻辑只拿二级节点 path（/plugin/seo）对权限数组做精确匹配，而它本身不是权限项，
 * 于是整棵「功能」菜单被判为无权限而隐藏。分组是否可见必须由其后代决定。
 */

export type PermissionMenuNode = {
  path?: string;
  children?: PermissionMenuNode[];
  unaccessible?: boolean;
};

/**
 * 权限项是否覆盖某个菜单 path。
 *
 * 后端 middleware/adminGroupAllows 用 strings.HasPrefix(front, permission)：
 * 「授权父 path」等价于授权其整棵子树。这里加 '/' 边界，
 * 避免 /plugin/s 这类前缀误命中 /plugin/seo/rewrite。
 */
export function permissionCoversPath(
  permission: string,
  path: string,
): boolean {
  if (!permission || !path) {
    return false;
  }
  return path === permission || path.startsWith(permission + '/');
}

/**
 * 递归把权限判定写回菜单树，返回该节点是否可见。
 *
 * 节点可见 = 自身 path 被某条权限覆盖（含父 path 授权其子树）
 *           或 任一后代可见（叶子授权后，祖先分组要展开才能点到它）。
 * unaccessible 直接写在节点上，供 ProLayout 的 menuDataRender 过滤。
 */
export function applyMenuPermission(
  node: PermissionMenuNode,
  permissions: string[],
): boolean {
  if (!node || typeof node !== 'object') {
    return false;
  }
  const list = Array.isArray(permissions) ? permissions : [];
  const path = typeof node.path === 'string' ? node.path : '';
  const selfAllowed =
    !!path &&
    list.some(
      (p) => typeof p === 'string' && permissionCoversPath(p, path),
    );

  let descendantAllowed = false;
  if (Array.isArray(node.children)) {
    for (const child of node.children) {
      if (applyMenuPermission(child, list)) {
        descendantAllowed = true;
      }
    }
  }

  const visible = selfAllowed || descendantAllowed;
  node.unaccessible = !visible;
  return visible;
}
