/**
 * 新手建站清单的纯逻辑（不依赖 React / antd，方便 node:test 直接校验）。
 *
 * 完成状态一律由服务端 `GET /statistic/onboarding` 返回，前端只负责：
 * - 选主操作步骤（第一个未完成且当前账号可操作的必做步骤）
 * - 统计必做进度
 * - 按权限过滤 GEO 五步与最近访问
 */
import { permissionCoversPath } from './menuPermission';

export type OnboardingStep = {
  key: string;
  required: boolean;
  applicable: boolean;
  done: boolean;
  can_act: boolean;
  target: string;
  missing?: string[];
};

export type OnboardingStatus = {
  stage: 'setup' | 'operating' | string;
  eligible: boolean;
  dismissed: boolean;
  required_total: number;
  required_done: number;
  preview_url?: string;
  steps?: OnboardingStep[];
};

export type GeoBaselineStep = {
  path: string;
  labelId: string;
};

export type PermissionContext = {
  superAdmin?: boolean;
  permissions?: string[] | null;
};

/** 必做且适用的步骤才计入进度分母 */
export const isRequiredStep = (step?: OnboardingStep | null): boolean =>
  Boolean(step && step.required && step.applicable);

/** 只统计 required && applicable 的已完成与总数（以后端数字为准，缺失时按步骤兜底） */
export const countRequiredSteps = (
  steps: OnboardingStep[] = [],
  fallback?: Pick<OnboardingStatus, 'required_total' | 'required_done'>,
): { done: number; total: number } => {
  const required = (steps || []).filter(isRequiredStep);
  if (required.length === 0 && fallback) {
    return {
      done: Number(fallback.required_done) || 0,
      total: Number(fallback.required_total) || 0,
    };
  }
  return {
    done: required.filter((step) => step.done).length,
    total: required.length,
  };
};

/** 主操作：第一个未完成且可操作的必做步骤；没有则返回 null */
export const pickPrimaryStep = (
  steps?: OnboardingStep[] | null,
): OnboardingStep | null => {
  if (!Array.isArray(steps)) return null;
  return (
    steps.find(
      (step) =>
        isRequiredStep(step) && !step.done && step.can_act,
    ) || null
  );
};

/** 所有必做步骤完成（没有适用必做步骤时视为已完成） */
export const isOnboardingComplete = (steps?: OnboardingStep[] | null): boolean => {
  if (!Array.isArray(steps)) return false;
  const required = steps.filter(isRequiredStep);
  return required.length > 0 && required.every((step) => step.done);
};

/**
 * 首屏接口失败按 operating 处理（首页不空白、不误显示 0/5 清单）。
 */
export const resolveOnboardingStage = (
  status?: OnboardingStatus | null,
  failed = false,
): 'setup' | 'operating' => {
  if (failed || !status) return 'operating';
  return status.stage === 'setup' && status.eligible !== false
    ? 'setup'
    : 'operating';
};

/** operating 态页头「继续建站」入口：仅内容模式、窗口内、已被当前管理员收起 */
export const shouldShowContinueOnboarding = (
  status?: OnboardingStatus | null,
): boolean =>
  Boolean(
    status &&
      status.eligible === true &&
      status.dismissed === true &&
      status.stage !== 'setup',
  );

/** 剥离 query/hash，权限判定一律按 path 部分（如 /plugin/seo/geo?tab=setting） */
export const stripQueryAndHash = (path?: string): string => {
  if (!path) return '';
  const cut = path.search(/[?#]/);
  return cut === -1 ? path : path.slice(0, cut);
};

/**
 * 按当前管理员权限过滤 GEO 基线步骤。
 * 超管全部保留；其余管理员需有覆盖步骤路径（剥离 query 后）的权限。
 */
export const filterGeoBaselineSteps = (
  steps: GeoBaselineStep[],
  ctx?: PermissionContext,
): GeoBaselineStep[] => {
  if (!Array.isArray(steps)) return [];
  if (ctx?.superAdmin) return steps.slice();
  const permissions = Array.isArray(ctx?.permissions) ? ctx.permissions : [];
  return steps.filter((step) => {
    const path = stripQueryAndHash(step?.path);
    if (!path) return false;
    return permissions.some(
      (p) => typeof p === 'string' && permissionCoversPath(p, path),
    );
  });
};
