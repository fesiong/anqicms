import { get, post } from './tools';

export async function getStatisticSpider(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/spider',
    params,
    options,
  });
}

export async function getStatisticTraffic(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/traffic',
    params,
    options,
  });
}

export async function getStatisticDates(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/dates',
    params,
    options,
  });
}

export async function getStatisticInfo(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/detail',
    params,
    options,
  });
}

export async function exportStatisticDetail(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/detail/export',
    body,
    options,
  });
}

export async function getStatisticInclude(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/include',
    params,
    options,
  });
}

export async function getStatisticIncludeInfo(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/include/detail',
    params,
    options,
  });
}

export async function getStatisticSummary(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/summary',
    params,
    options,
  });
}

export async function getDashboardInfo(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/dashboard',
    params,
    options,
  });
}

export async function getStatisticConversion(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/conversion',
    params,
    options,
  });
}

export async function getStatisticCoupon(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/coupon',
    params,
    options,
  });
}

export async function getStatisticCustomer(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/customer',
    params,
    options,
  });
}

export async function getStatisticLiveView(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/live',
    params,
    options,
  });
}

export async function getStatisticOrder(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/order',
    params,
    options,
  });
}

export async function getStatisticProduct(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/product',
    params,
    options,
  });
}

export async function getStatisticSearch(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/search',
    params,
    options,
  });
}

export async function getStatisticSearchDetail(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/search/detail',
    params,
    options,
  });
}

export async function getStatisticArchive(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/archive',
    params,
    options,
  });
}

export async function getGeoCrawlDaily(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/geo/crawl',
    params,
    options,
  });
}

export async function getGeoCrawlDetail(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/geo/crawl/detail',
    params,
    options,
  });
}

export async function getGeoReferrer(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/geo/referrer',
    params,
    options,
  });
}

export async function getOnboarding(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/onboarding',
    params,
    options,
  });
}

export async function setOnboardingDismissed(
  body: { dismissed: boolean },
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/onboarding/dismiss',
    body,
    options,
  });
}

export async function getStatisticSetting(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/setting',
    params,
    options,
  });
}

export async function saveStatisticSetting(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/setting',
    body,
    options,
  });
}

export async function getStatisticGeoIPStatus(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/geoip/status',
    params,
    options,
  });
}

export async function downloadStatisticGeoIP(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/geoip/download',
    body,
    options,
  });
}

export async function getStatisticOverview(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/overview',
    params,
    options,
  });
}

export async function getStatisticPageReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/page',
    params,
    options,
  });
}

export async function getStatisticSourceReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/source',
    params,
    options,
  });
}

export async function getStatisticCampaignReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/campaign',
    params,
    options,
  });
}

export async function getStatisticRealtimeReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/realtime',
    params,
    options,
  });
}

// 概览页实时区块专用别名：/statistic/overview 前缀归属 overview 菜单权限，
// 避免只有 overview 权限的非超管调用 /statistic/realtime 被 403。
export async function getStatisticOverviewRealtimeReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/overview/realtime',
    params,
    options,
  });
}

// ---------------------------------------------------------------------------
// Runtime event statistics P1 endpoints
// ---------------------------------------------------------------------------

export async function getStatisticDeviceReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/device',
    params,
    options,
  });
}

export async function getStatisticGeoReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/geo',
    params,
    options,
  });
}

export async function getStatisticEventReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/event',
    params,
    options,
  });
}

export async function getStatisticGoals(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/goal',
    params,
    options,
  });
}

export async function saveStatisticGoal(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/goal/save',
    body,
    options,
  });
}

export async function deleteStatisticGoal(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/goal/delete',
    body,
    options,
  });
}

export async function getStatisticGoalReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/goal/report',
    params,
    options,
  });
}

export async function getStatisticContentReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/content',
    params,
    options,
  });
}

// Alias dedicated to the realtime log page (same /statistic/realtime API as
// getStatisticRealtimeReport used by the overview page).
export async function getStatisticRealtime(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/realtime',
    params,
    options,
  });
}

export async function exportStatisticVisitor(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/visitor/export',
    body,
    options,
  });
}

export async function deleteStatisticVisitor(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/visitor/delete',
    body,
    options,
  });
}

export async function clearStatisticEvents(
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/events/clear',
    options,
  });
}

export async function exportStatisticReport(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/export',
    body,
    options,
  });
}

// 广告转化归因与回传（P2）
export async function getConversionSetting(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/conversion/setting',
    params,
    options,
  });
}

export async function saveConversionSetting(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/conversion/setting',
    body,
    options,
  });
}

export async function getConversionSummary(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/conversion/summary',
    params,
    options,
  });
}

export async function getConversionAttribution(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/conversion/attribution',
    params,
    options,
  });
}

export async function getConversionPostback(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/conversion/postback',
    params,
    options,
  });
}

export async function retryConversionPostback(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/conversion/postback/retry',
    body,
    options,
  });
}

export async function markConversionLead(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/conversion/lead/mark',
    body,
    options,
  });
}

export async function getConversionConsent(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/conversion/consent',
    params,
    options,
  });
}

// P3：预设细分、固定模板漏斗、跨站汇总、CDN 导入、请求权预览
export async function getStatisticSegmentReport(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/segment/report',
    params,
    options,
  });
}

export async function getStatisticSegmentOptions(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/segment/options',
    params,
    options,
  });
}

export async function getStatisticSegmentPresets(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/segment/presets',
    params,
    options,
  });
}

export async function getStatisticFunnelTemplates(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/funnel/templates',
    params,
    options,
  });
}

export async function getStatisticFunnel(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/funnel',
    params,
    options,
  });
}

export async function getStatisticSites(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/statistic/sites',
    params,
    options,
  });
}

export async function importStatisticCdnLog(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/cdn/import',
    body,
    options,
  });
}

export async function previewStatisticVisitor(
  body?: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/statistic/visitor/preview',
    body,
    options,
  });
}
