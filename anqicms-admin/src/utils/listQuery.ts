// 列表页筛选条件与 URL 查询串的双向转换。
//
// 后台列表进入编辑页后统一用 history.back() 返回，返回时列表组件会重新挂载。
// 如果筛选条件只存在组件 state / 模块级变量里，重新挂载后就读不回来，
// 默认退回「已发布」列表——用户编辑或发布一篇草稿后回来就被踢出草稿列表。
// 把筛选条件同步进 URL，返回、刷新、直接打开链接都能还原同一份列表视图。
export type ListQueryField = {
  key: string;
  // 数字字段解析为 number：antd Select 的选项值是 number，字符串匹配不上
  numeric?: boolean;
  defaultValue: string | number;
};

export function readListQuery(search: string, fields: ListQueryField[]) {
  const query = new URLSearchParams(search || '');
  const values: Record<string, any> = {};
  for (const field of fields) {
    const raw = query.get(field.key);
    if (raw === null || raw === '') {
      values[field.key] = field.defaultValue;
      continue;
    }
    if (field.numeric) {
      const num = Number(raw);
      values[field.key] = Number.isFinite(num) ? num : field.defaultValue;
    } else {
      values[field.key] = raw;
    }
  }
  return values;
}

export function buildListQuery(
  params: Record<string, any>,
  fields: ListQueryField[],
) {
  const query = new URLSearchParams();
  for (const field of fields) {
    let value = params?.[field.key];
    if (value === undefined || value === null || value === '') {
      continue;
    }
    if (field.numeric) {
      value = typeof value === 'number' ? value : Number(value);
      if (!Number.isFinite(value)) {
        continue;
      }
    }
    // 默认值不写进 URL，保持链接简洁；缺失时读取端用同一份默认值兜底
    if (value === field.defaultValue) {
      continue;
    }
    query.set(field.key, String(value));
  }
  const search = query.toString();
  return search ? `?${search}` : '';
}
