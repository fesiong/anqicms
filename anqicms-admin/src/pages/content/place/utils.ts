// Pure helpers for the place admin pages. Kept separate from React components
// so the node test runner can load them through esbuild without umi runtime.

export type PlaceBatchItemLike = {
  region_id?: number;
  biz_id?: number;
  url_token?: string;
  level?: number;
  frozen?: boolean;
  published?: boolean;
  place_id?: number;
};

export type PlaceBatchResultLike = {
  task_id?: string;
  will_create?: number;
  items?: PlaceBatchItemLike[];
  created?: number;
  deleted?: number;
  skipped?: number;
  failed?: PlaceBatchItemLike[];
  warnings?: string[];
};

export type BatchGenerateParams = {
  regions: number[];
  biz_ids: number[];
  theme?: string;
  publish?: boolean;
  dry_run: boolean;
  domain_mode?: string;
};

export function buildBatchGeneratePayload(params: {
  regions: number[];
  bizIds: number[];
  theme?: string;
  publish?: boolean;
  dryRun: boolean;
  domainMode?: string;
}): BatchGenerateParams {
  const payload: BatchGenerateParams = {
    regions: [...params.regions],
    biz_ids: [...params.bizIds],
    theme: (params.theme || '').trim(),
    publish: !!params.publish,
    dry_run: !!params.dryRun,
  };
  const mode = (params.domainMode || '').trim();
  if (mode) {
    payload.domain_mode = mode;
  }
  return payload;
}

export function buildBatchDeletePayload(params: {
  regions: number[];
  bizIds: number[];
  confirm: boolean;
}) {
  return {
    regions: [...params.regions],
    biz_ids: [...params.bizIds],
    confirm: !!params.confirm,
  };
}

// The backend returns the same result shape for sync (<=100) and async (>100)
// runs. Async runs have a task_id plus an empty created/failed/skipped result
// because the work has only been queued; sync runs already report the totals.
export function isAsyncBatchResult(result?: PlaceBatchResultLike | null): boolean {
  if (!result || !result.task_id) {
    return false;
  }
  if (!result.will_create || result.will_create <= 0) {
    return false;
  }
  const created = result.created || 0;
  const failed = (result.failed || []).length;
  return created === 0 && failed === 0 && !result.deleted;
}

export function countFrozenItems(items?: PlaceBatchItemLike[] | null): number {
  return (items || []).filter((item) => !!item?.frozen).length;
}

export function isBatchTaskTerminal(status?: string): boolean {
  return status === 'done' || status === 'failed';
}

// Batch preview / delete tables: a site without a business line has biz_id=0
// and biz_name="", which must render as "-" rather than "#0".
export function formatBatchBizLabel(record?: {
  biz_id?: number;
  biz_name?: string;
} | null): string {
  if (!record || !record.biz_id) {
    return '-';
  }
  return record.biz_name || `#${record.biz_id}`;
}

export type PlaceDeleteResultLike = {
  code?: number;
  msg?: string;
  data?: {
    require_confirm?: boolean;
    frozen_count?: number;
  } | null;
};

// R-323: frozen places require an explicit confirm=true on single delete.
export function buildDeletePlacePayload(id: any, confirm: boolean) {
  return { id, confirm: !!confirm };
}

export function isFrozenDeleteRequiresConfirm(
  result?: PlaceDeleteResultLike | null,
): boolean {
  if (!result || result.code === 0) {
    return false;
  }
  const data = result.data || {};
  return !!data.require_confirm || Number(data.frozen_count || 0) > 0;
}

// Setting pages merge all fetched fields with the complete antd form snapshot
// (getFieldsValue(true)) so switching/unmounted fields never wipe values.
export function mergePlaceSettingPayload(
  setting: Record<string, any> | undefined | null,
  formValues: Record<string, any> | undefined | null,
  values?: Record<string, any> | undefined | null,
) {
  const merged = {
    ...(setting || {}),
    ...(formValues || {}),
    ...(values || {}),
  };
  // 自定义字段表格不在 antd Form 内：getFieldsValue(true) 会带回
  // setFieldsValue(setting) 时写入的旧 fields 快照，覆盖掉弹窗内新增/删除/编辑后的结果。
  // 自定义字段始终以 setting.fields 这份最新状态为准。
  if (setting && Object.prototype.hasOwnProperty.call(setting, 'fields')) {
    merged.fields = Array.isArray(setting.fields) ? setting.fields : [];
  }
  return merged;
}

// Filter fields that the place list ProTable forwards to the backend list
// endpoint. Pagination fields are mapped separately (current -> page,
// pageSize -> page_size); show_type forces the backend list mode.
export const PLACE_LIST_FILTER_FIELDS = [
  'title',
  'biz_id',
  'region_id',
  'level',
  'status',
  'published',
  'parent_id',
] as const;

export const PLACE_LIST_DEFAULT_PAGE_SIZE = 20;

// Map ProTable request params onto the backend list contract. Empty strings
// are dropped so the request never carries unrelated undefined/blank values.
export function buildPlaceListRequest(
  params?: Record<string, any> | null,
  exact?: boolean,
): Record<string, any> {
  const source = params || {};
  const request: Record<string, any> = {
    page: Number(source.current || 1),
    page_size: Number(source.pageSize || PLACE_LIST_DEFAULT_PAGE_SIZE),
    show_type: 2,
  };
  for (const field of PLACE_LIST_FILTER_FIELDS) {
    const value = source[field];
    if (value !== undefined && value !== null && value !== '') {
      request[field] = value;
    }
  }
  // Only send exact=true when the user explicitly asked for an exact count;
  // omitting it keeps the backend default (estimated total, exact=false).
  if (exact === true) {
    request.exact = true;
  }
  return request;
}

// Normalize the backend list response into the ProTable data source shape.
// `data` is always an array; total falls back to 0 on non-array payloads;
// success mirrors the backend business code; exact mirrors the backend
// estimate flag (true only when the total is an exact count).
export function normalizePlaceListResponse(res?: {
  code?: number;
  data?: any[] | null;
  total?: number;
  exact?: boolean;
} | null): { data: any[]; total: number; success: boolean; exact: boolean } {
  const data = Array.isArray(res?.data) ? res.data : [];
  const total = Number(res?.total || 0);
  const success = res?.code === 0;
  const exact = res?.exact === true;
  return { data, total, success, exact };
}

// Place list source used when the place feature is not enabled: an empty
// success result keeps ProTable's pagination/type contract intact.
export function emptyPlaceListResult(): {
  data: any[];
  total: number;
  success: boolean;
  exact: boolean;
} {
  return { data: [], total: 0, success: true, exact: true };
}
