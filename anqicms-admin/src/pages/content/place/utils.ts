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

// Setting pages merge all fetched fields with the complete antd form snapshot
// (getFieldsValue(true)) so switching/unmounted fields never wipe values.
export function mergePlaceSettingPayload(
  setting: Record<string, any> | undefined | null,
  formValues: Record<string, any> | undefined | null,
  values?: Record<string, any> | undefined | null,
) {
  return {
    ...(setting || {}),
    ...(formValues || {}),
    ...(values || {}),
  };
}
