// 城市分站数量可能很大，后台所有分站下拉统一走分页 + 关键词远程搜索。
export const PLACE_SEARCH_PAGE_SIZE = 50;

export type PlaceSearchRecord = {
  id: number;
  title: string;
  status?: number;
  parents?: Array<{ id?: number; title?: string }>;
  [key: string]: any;
};

export function buildPlaceSearchParams(keyword?: string) {
  const params: Record<string, any> = {
    page: 1,
    page_size: PLACE_SEARCH_PAGE_SIZE,
    show_type: 2,
  };
  const kw = String(keyword ?? '').trim();
  if (kw) {
    params.title = kw;
  }
  return params;
}

export function buildPlaceLookupParams(placeId: number) {
  return {
    id: placeId,
    page: 1,
    page_size: 1,
    show_type: 2,
  };
}

// 搜索/翻页后仍把已选分站保留在选项里，避免 Select 回显成原始 ID。
export function mergeSelectedPlace(
  places: PlaceSearchRecord[],
  selected?: PlaceSearchRecord | null,
) {
  const list = Array.isArray(places) ? places : [];
  if (!selected || !(selected.id > 0)) {
    return list;
  }
  if (list.some((item) => item && item.id === selected.id)) {
    return list;
  }
  return [selected, ...list];
}
