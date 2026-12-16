import { get, post } from './tools';

export async function getPlaces(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/list',
    params,
    options,
  });
}

export async function getPlaceInfo(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/detail',
    params,
    options,
  });
}

export async function savePlace(body: any, options?: { [key: string]: any }) {
  return post({
    url: '/plugin/place/detail',
    body,
    options,
  });
}

export async function deletePlace(body: any, options?: { [key: string]: any }) {
  return post({
    url: '/plugin/place/delete',
    body,
    options,
  });
}

export async function getPlaceSetting(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/setting',
    params,
    options,
  });
}

export async function savePlaceSetting(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/setting',
    body,
    options,
  });
}

export async function getRegions(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/regions',
    params,
    options,
  });
}

export async function getRegionCount(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/region-count',
    params,
    options,
  });
}

export async function saveGeoRegion(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/region/form',
    body,
    options,
  });
}

export async function deleteGeoRegion(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/region/delete',
    body,
    options,
  });
}

export async function getGeoBusinessList(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/business/list',
    params,
    options,
  });
}

export async function getGeoBusinessDetail(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/business/detail',
    params,
    options,
  });
}

export async function saveGeoBusiness(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/business/form',
    body,
    options,
  });
}

export async function deleteGeoBusiness(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/business/delete',
    body,
    options,
  });
}

export async function batchGeneratePlaces(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/batch-generate',
    body,
    options,
  });
}

export async function getBatchGenerateStatus(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/batch-generate/status',
    params,
    options,
  });
}

export async function batchDeletePlaces(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/batch-delete',
    body,
    options,
  });
}

export async function getPlaceTitlePool(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/title-pool',
    params,
    options,
  });
}

export async function allocatePlaceTitle(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/title/allocate',
    body,
    options,
  });
}

export async function getPlacePublishTasks(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/place/publish-task/list',
    params,
    options,
  });
}

export async function savePlacePublishTask(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/publish-task/form',
    body,
    options,
  });
}

export async function deletePlacePublishTask(
  body: any,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/place/publish-task/delete',
    body,
    options,
  });
}
