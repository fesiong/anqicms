import { request } from '@umijs/max';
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

export async function pluginGeoAuditReports(
  params?: any,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/audit/reports',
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

// ===== GEO 可见度监测 P0：类型定义（字段名与后端 response/geoMonitor.go 对齐） =====

export interface GeoPlatform {
  key: string;
  label: string;
  enabled: boolean;
}

export interface GeoFilterOption {
  id: number;
  label: string;
}

export interface GeoMonitorSetting {
  open: boolean;
  brand_names: string[];
  competitor_names: string[];
  owned_domains: string[];
  platforms: GeoPlatform[];
  default_locale: string;
  default_region: string;
  min_sample_n: number;
  effective_brand_names?: string[];
  effective_owned_domains?: string[];
  timezone?: string;
  now?: number;
  places?: GeoFilterOption[];
  businesses?: GeoFilterOption[];
  locales?: string[];
}

export interface GeoMetric {
  numerator: number;
  denominator: number;
  rate: number | null;
  delta_pp: number | null;
  insufficient: boolean;
}

export interface GeoCountMetric {
  value: number;
  insufficient: boolean;
}

export interface GeoImportError {
  row: number;
  field: string;
  message: string;
}

export interface GeoImportResult {
  total: number;
  created: number;
  duplicate: number;
  invalid: number;
  committed?: number;
  errors: GeoImportError[];
}

export interface GeoQuestionRow {
  id: number;
  question: string;
  intent_type: string;
  funnel_stage: string;
  locale: string;
  region_code: string;
  place_id: number;
  business_id: number;
  priority: number;
  status: number;
  tags: string[];
  target_urls: string[];
  owner_admin_id: number;
  notes: string;
  created_time: number;
  updated_time: number;
  valid_sample_count: number;
  pending_sample_count: number;
  platforms: string[];
  last_sampled_at: number;
  recent_mention_rate: GeoMetric | null;
}

export interface GeoCitationInput {
  url: string;
  title?: string;
}

export interface GeoAnalyzeCitation {
  url: string;
  normalized_url: string;
  domain: string;
  is_own: boolean;
}

export interface GeoAnalyzeResult {
  suggested_brand_mentioned: boolean;
  suggested_competitors: string[];
  suggested_citations: GeoAnalyzeCitation[];
  existing_citations: GeoAnalyzeCitation[];
}

export interface GeoSampleCitationView {
  id: number;
  url: string;
  title: string;
  domain: string;
  is_own: boolean;
  source_id: number;
  source_title: string;
}

export interface GeoSampleScreenshot {
  id: number;
  file_name: string;
  url: string;
}

export interface GeoSampleRow {
  id: number;
  question_id: number;
  question_text: string;
  platform: string;
  platform_label: string;
  sample_mode: string;
  sampled_at: number;
  sampled_date: string;
  recommendation_level: number;
  brand_mentioned: number;
  citation_observable: boolean;
  has_own_citation: boolean;
  accuracy_status: number;
  analysis_status: number;
  status: number;
  screenshot_count: number;
  created_time: number;
  updated_time: number;
}

export interface GeoSampleDetail extends GeoSampleRow {
  model_name: string;
  search_mode: string;
  locale: string;
  region: string;
  query_variant: string;
  answer_text: string;
  screenshot_ids: number[];
  screenshots: GeoSampleScreenshot[];
  citations: GeoSampleCitationView[];
  sentiment: number;
  competitors: string[];
  collector_admin_id: number;
  notes: string;
}

export interface GeoSourceRow {
  id: number;
  title: string;
  url: string;
  url_hash: string;
  source_type: string;
  publisher: string;
  published_at: number;
  publish_status: number;
  verified_at: number;
  next_review_at: number;
  owner_admin_id: number;
  notes: string;
  status: number;
  created_time: number;
  updated_time: number;
  linked_question_count: number;
  cited_sample_count: number;
  cited_question_count: number;
  last_cited_at: number;
  question_ids?: number[];
}

export interface GeoOverviewRange {
  date_from: string;
  date_to: string;
  compare_from: string;
  compare_to: string;
}

export interface GeoOverviewSummary {
  valid_samples: GeoCountMetric;
  pending_samples: GeoCountMetric;
  mention_rate: GeoMetric;
  candidate_rate: GeoMetric;
  recommendation_rate: GeoMetric;
  own_citation_rate: GeoMetric;
  citation_observable_samples: GeoCountMetric;
  accuracy_rate: GeoMetric;
  fact_error_samples: GeoCountMetric;
}

export interface GeoPlatformMetricRow {
  platform: string;
  label: string;
  enabled: boolean;
  valid_samples: number;
  mention_rate: GeoMetric;
  candidate_rate: GeoMetric;
  recommendation_rate: GeoMetric;
  own_citation_rate: GeoMetric;
  accuracy_rate: GeoMetric;
}

export interface GeoIntentMetricRow {
  intent_type: string;
  valid_samples: number;
  mention_rate: GeoMetric;
  candidate_rate: GeoMetric;
  recommendation_rate: GeoMetric;
}

export interface GeoTrendPoint {
  date: string;
  valid_samples: number;
  mention_rate: GeoMetric;
  recommendation_rate: GeoMetric;
}

export interface GeoCoverage {
  active_questions: number;
  sampled_questions: number;
  unsampled_questions: number;
  pending_samples: number;
}

export interface GeoLatestAudit {
  id: number;
  score: number;
  grade: string;
  veto_failed: number;
  status: number;
  fail_reason: string;
  check_version: string;
  created_time: number;
}

export interface GeoCrawlVendorSummary {
  vendor: string;
  kind: string;
  requests: number;
}

export interface GeoCrawl7d {
  requests: number;
  by_vendor: GeoCrawlVendorSummary[];
}

export interface GeoOverview {
  range: GeoOverviewRange;
  summary: GeoOverviewSummary;
  by_platform: GeoPlatformMetricRow[];
  by_intent: GeoIntentMetricRow[];
  trend: GeoTrendPoint[];
  coverage: GeoCoverage;
  latest_audit: GeoLatestAudit | null;
  crawl_7d: GeoCrawl7d;
}

// ===== 监测配置 =====

export async function getGeoMonitorSetting(
  params?: Record<string, any>,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/monitor/setting',
    params,
    options,
  });
}

export async function saveGeoMonitorSetting(
  body: Record<string, any>,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/monitor/setting',
    body,
    options,
  });
}

// ===== 可见度看板 =====

export async function getGeoOverview(
  params?: Record<string, any>,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/overview',
    params,
    options,
  });
}

// ===== 问题库 =====

export async function getGeoQuestions(
  params?: Record<string, any>,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/questions',
    params,
    options,
  });
}

export async function saveGeoQuestion(
  body: Record<string, any>,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/question/save',
    body,
    options,
  });
}

export async function setGeoQuestionStatus(
  body: { ids: number[]; status: number },
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/question/status',
    body,
    options,
  });
}

export async function importGeoQuestions(
  body: FormData,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/questions/import',
    body,
    options,
  });
}

// 导出为 CSV 流：需要拿到响应头（文件名 / 截断标记），故用 request 直连并取完整响应。
export async function exportGeoQuestions(params?: Record<string, any>) {
  return request('/plugin/geo/questions/export', {
    method: 'get',
    params,
    responseType: 'blob',
    getResponse: true,
  });
}

// ===== 样本库 =====

export async function getGeoSamples(
  params?: Record<string, any>,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/samples',
    params,
    options,
  });
}

export async function getGeoSampleDetail(
  id: number,
  options?: { [key: string]: any },
) {
  return get({
    url: `/plugin/geo/sample/${id}`,
    options,
  });
}

export async function saveGeoSample(
  body: Record<string, any>,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/sample/save',
    body,
    options,
  });
}

export async function analyzeGeoSample(
  body: Record<string, any>,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/sample/analyze',
    body,
    options,
  });
}

export async function confirmGeoSamples(
  body: { ids: number[] },
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/samples/confirm',
    body,
    options,
  });
}

export async function setGeoSampleStatus(
  body: { id: number; status: number },
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/sample/status',
    body,
    options,
  });
}

export async function importGeoSamples(
  body: FormData,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/samples/import',
    body,
    options,
  });
}

export async function exportGeoSamples(params?: Record<string, any>) {
  return request('/plugin/geo/samples/export', {
    method: 'get',
    params,
    responseType: 'blob',
    getResponse: true,
  });
}

// ===== 信源库 =====

export async function getGeoSources(
  params?: Record<string, any>,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/sources',
    params,
    options,
  });
}

export async function saveGeoSource(
  body: Record<string, any>,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/source/save',
    body,
    options,
  });
}

export async function setGeoSourceStatus(
  body: { ids: number[]; status: number },
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/source/status',
    body,
    options,
  });
}

export async function verifyGeoSource(
  body: { id: number; publish_status?: number },
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/source/verify',
    body,
    options,
  });
}

// ===== 信源库 CSV 导入导出（P1） =====

export async function exportGeoSources(params?: Record<string, any>) {
  return request('/plugin/geo/sources/export', {
    method: 'get',
    params,
    responseType: 'blob',
    getResponse: true,
  });
}

export async function importGeoSources(
  body: FormData,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/sources/import',
    body,
    options,
  });
}

// ===== 整改任务（P1） =====

export type GeoActionSourceType =
  | 'audit'
  | 'question'
  | 'sample'
  | 'source'
  | 'manual';

export interface GeoActionItem {
  id: number;
  source_type: GeoActionSourceType;
  audit_id: number;
  check_id: string;
  question_id: number;
  sample_id: number;
  source_id: number;
  title: string;
  detail: string;
  suggestion: string;
  priority: number;
  status: number;
  owner_admin_id: number;
  due_at: number;
  done_at: number;
  result_note: string;
  created_time: number;
  updated_time: number;
}

export interface GeoActionFilters {
  current?: number;
  pageSize?: number;
  status?: number;
  priority?: number;
  source_type?: string;
  owner_admin_id?: number;
  audit_id?: number;
  question_id?: number;
  sample_id?: number;
  source_id?: number;
  due?: number;
  keyword?: string;
  order_by?: string;
  order?: string;
}

export async function getGeoActions(
  params?: Record<string, any>,
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/actions',
    params,
    options,
  });
}

export async function saveGeoAction(
  body: Record<string, any>,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/action/save',
    body,
    options,
  });
}

export async function setGeoActionStatus(
  body: { id?: number; ids?: number[]; status: number },
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/action/status',
    body,
    options,
  });
}

// ===== 问题内容片段生成（只生成不保存，复用站点 AI 引擎） =====

export interface GeoQuestionBriefResult {
  kind: string;
  text: string;
  html?: string;
  items?: string[];
  verified?: boolean;
  warnings?: string[];
  warning?: string;
}

export interface GeoQuestionBriefParams {
  question_id: number;
  kind: 'answer_block' | 'key_points' | 'faq' | 'sources';
  title?: string;
  content?: string;
}

export async function generateGeoQuestionBrief(
  body: GeoQuestionBriefParams,
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/question/brief',
    body,
    options,
  });
}

// ===== 审计报告 / 人工建议 / 种子迁移 =====

export interface GeoAuditCheck {
  id: string;
  title: string;
  dimension?: string;
  status: string;
  score: number;
  weight: number;
  veto?: boolean;
  manual?: boolean;
  evidence: string[] | string;
  suggestion: string;
  basis?: string;
  candidate?: string;
}

export interface GeoAuditDimension {
  key: string;
  name: string;
  score: number;
  weight: number;
  earned: number;
  pass: number;
  partial: number;
  fail: number;
  unknown: number;
}

export interface GeoAuditSample {
  url: string;
  kind: string;
  status: number;
  title: string;
  bytes: number;
}

export interface GeoAuditSummary {
  id: number;
  score: number;
  grade: string;
  status: number | string;
  created_time: number;
  fail_reason: string;
  veto_failed?: number;
  duration_ms?: number;
  check_version?: string;
  base_url?: string;
}

export interface GeoAuditReport extends GeoAuditSummary {
  dimensions?: GeoAuditDimension[];
  results: GeoAuditCheck[];
  samples?: GeoAuditSample[];
}

export interface GeoManualReview {
  verdict: string;
  note: string;
  updated_at?: number;
}

export interface GeoSetting {
  manual?: Record<string, GeoManualReview>;
  [key: string]: any;
}

export interface GeoSeedCandidate {
  field: string;
  sources: Record<string, string>;
  current: string;
  recommended_source: string;
  recommended: string;
}

export interface GeoSeedData {
  resolved: boolean;
  resolved_at: number;
  seed_source: string;
  choices?: Record<string, string>;
  skipped?: string[];
  fields: GeoSeedCandidate[];
}

export interface GeoApplySeedResult {
  skipped: string[];
  resolved: boolean;
}

export async function getGeoSeedData(
  options?: { [key: string]: any },
) {
  return get({
    url: '/plugin/geo/seed',
    options,
  });
}

export async function applyGeoSeed(
  body: { choices: Record<string, string> },
  options?: { [key: string]: any },
) {
  return post({
    url: '/plugin/geo/seed',
    body,
    options,
  });
}
