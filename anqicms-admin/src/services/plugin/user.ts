import { get, post } from '../tools';

export async function pluginGetUsers(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/user/list',
    params,
    options,
  });
}

export async function pluginGetUserInfo(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/user/detail',
    params,
    options,
  });
}

export async function pluginSaveUserInfo(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/detail',
    body,
    options,
  });
}

export async function pluginAddUserBalance(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/balance',
    body,
    options,
  });
}

// 积分按整数记，单位就是“积分”，amount 传正数增加、负数扣减，这里不做任何换算。
export async function pluginAddUserIntegral(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/integral',
    body,
    options,
  });
}

// 冻结/解冻积分：amount 正数冻结、负数解冻，单位就是“积分”，这里不做任何换算。
export async function pluginFreezeUserIntegral(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/integral/freeze',
    body,
    options,
  });
}

export async function pluginGetUserIntegralLogs(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/user/integral/logs',
    params,
    options,
  });
}

export async function pluginExportUserIntegralLogs(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/integral/logs/export',
    body,
    options,
  });
}

export async function pluginDeleteUserInfo(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/delete',
    body,
    options,
  });
}

export async function pluginGetUserGroups(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/user/group/list',
    params,
    options,
  });
}

export async function pluginGetUserGroupInfo(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/user/group/detail',
    params,
    options,
  });
}

export async function pluginSaveUserGroupInfo(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/group/detail',
    body,
    options,
  });
}

export async function pluginDeleteUserGroup(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/group/delete',
    body,
    options,
  });
}

export async function pluginGetUserFieldsSetting(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/user/fields',
    params,
    options,
  });
}

export async function pluginSaveUserFieldsSetting(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/fields',
    body,
    options,
  });
}

export async function pluginDeleteUserField(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/user/field/delete',
    body,
    options,
  });
}

// 客户回收站：/plugin/user/delete 已改为软删，这里补恢复与彻底删除
export async function pluginGetUserRecycle(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({ url: '/plugin/user/recycle', params, options });
}

export async function pluginRestoreUser(
  body: any,
  options?: { [key: string]: any },
) {
  return post({ url: '/plugin/user/restore', body, options });
}

export async function pluginPurgeUser(
  body: any,
  options?: { [key: string]: any },
) {
  return post({ url: '/plugin/user/purge', body, options });
}
