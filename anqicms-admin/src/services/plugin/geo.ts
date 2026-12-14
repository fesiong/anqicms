import { get, post } from '../tools';

export async function pluginGetGeoSetting(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/setting',
    params,
    options,
  });
}

export async function pluginSaveGeoSetting(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/setting',
    body,
    options,
  });
}

export async function pluginGetGeoSeed(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/seed',
    params,
    options,
  });
}

export async function pluginApplyGeoSeed(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/seed',
    body,
    options,
  });
}

export async function pluginGeoAi(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/ai',
    body,
    options,
  });
}

export async function pluginGeoAudit(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/audit',
    body,
    options,
  });
}

export async function pluginGeoAuditStatus(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/audit/status',
    params,
    options,
  });
}

export async function pluginGeoAuditLatest(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/audit/latest',
    params,
    options,
  });
}

export async function pluginGeoReport(
  id: number,
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: `/plugin/geo/report/${id}`,
    params,
    options,
  });
}
