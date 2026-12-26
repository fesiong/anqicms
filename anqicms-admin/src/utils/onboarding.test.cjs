const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const { buildSync } = require('esbuild');

const bundle = buildSync({
  entryPoints: [path.join(__dirname, 'onboarding.ts')],
  bundle: true,
  write: false,
  platform: 'node',
  format: 'cjs',
}).outputFiles[0].text;
const mod = { exports: {} };
new Function('module', 'exports', 'require', bundle)(
  mod,
  mod.exports,
  require,
);
const {
  countRequiredSteps,
  pickPrimaryStep,
  isOnboardingComplete,
  resolveOnboardingStage,
  shouldShowContinueOnboarding,
  filterGeoBaselineSteps,
  stripQueryAndHash,
} = mod.exports;

const step = (key, overrides = {}) => ({
  key,
  required: true,
  applicable: true,
  done: false,
  can_act: true,
  target: `/${key}`,
  missing: [],
  ...overrides,
});

test('pickPrimaryStep skips done and non-actionable steps', () => {
  const steps = [
    step('site_basic', { done: true }),
    step('homepage_tdk', { can_act: false }),
    step('first_category'),
    step('first_archive'),
  ];
  assert.equal(pickPrimaryStep(steps).key, 'first_category');
});

test('pickPrimaryStep returns null when nothing actionable remains', () => {
  assert.equal(
    pickPrimaryStep([
      step('site_basic', { done: true }),
      step('homepage_tdk', { can_act: false }),
    ]),
    null,
  );
  assert.equal(pickPrimaryStep([]), null);
  assert.equal(pickPrimaryStep(undefined), null);
});

test('pickPrimaryStep ignores non-required or non-applicable steps', () => {
  const steps = [
    step('backup', { required: false }),
    step('first_category', { applicable: false }),
    step('navigation'),
  ];
  assert.equal(pickPrimaryStep(steps).key, 'navigation');
});

test('countRequiredSteps counts only required and applicable steps', () => {
  const steps = [
    step('site_basic', { done: true }),
    step('homepage_tdk', { done: false }),
    step('first_category', { applicable: false, done: false }),
    step('backup', { required: false, done: true }),
  ];
  assert.deepEqual(countRequiredSteps(steps), { done: 1, total: 2 });
  // 没有适用步骤时回退到服务端数字，不把 0/0 当成完成
  assert.deepEqual(
    countRequiredSteps([], { required_done: 2, required_total: 5 }),
    { done: 2, total: 5 },
  );
});

test('isOnboardingComplete requires all applicable required steps done', () => {
  assert.equal(
    isOnboardingComplete([
      step('site_basic', { done: true }),
      step('backup', { required: false }),
    ]),
    true,
  );
  assert.equal(
    isOnboardingComplete([
      step('site_basic', { done: true }),
      step('homepage_tdk'),
    ]),
    false,
  );
  assert.equal(isOnboardingComplete([]), false);
});

test('resolveOnboardingStage treats failures and non-setup as operating', () => {
  assert.equal(
    resolveOnboardingStage({ stage: 'setup', eligible: true, dismissed: false }),
    'setup',
  );
  assert.equal(
    resolveOnboardingStage({ stage: 'operating', eligible: false, dismissed: false }),
    'operating',
  );
  assert.equal(
    resolveOnboardingStage({ stage: 'setup', eligible: true }, true),
    'operating',
  );
  assert.equal(resolveOnboardingStage(null, false), 'operating');
});

test('shouldShowContinueOnboarding only when eligible, dismissed and not setup', () => {
  assert.equal(
    shouldShowContinueOnboarding({
      stage: 'operating',
      eligible: true,
      dismissed: true,
    }),
    true,
  );
  assert.equal(
    shouldShowContinueOnboarding({
      stage: 'operating',
      eligible: true,
      dismissed: false,
    }),
    false,
  );
  assert.equal(
    shouldShowContinueOnboarding({
      stage: 'operating',
      eligible: false,
      dismissed: false,
    }),
    false,
  );
  assert.equal(shouldShowContinueOnboarding(null), false);
});

test('stripQueryAndHash drops query and hash parts', () => {
  assert.equal(stripQueryAndHash('/plugin/seo/geo?tab=setting'), '/plugin/seo/geo');
  assert.equal(stripQueryAndHash('/setting/pay#x'), '/setting/pay');
  assert.equal(stripQueryAndHash(''), '');
});

test('filterGeoBaselineSteps checks permission against path without query', () => {
  const steps = [
    { path: '/plugin/seo/geo?tab=setting', labelId: 'a' },
    { path: '/plugin/seo/robots', labelId: 'b' },
    { path: '/plugin/seo/geo?tab=audit', labelId: 'c' },
  ];
  const geoOnly = filterGeoBaselineSteps(steps, {
    permissions: ['/plugin/seo/geo'],
  });
  assert.deepEqual(
    geoOnly.map((s) => s.path),
    ['/plugin/seo/geo?tab=setting', '/plugin/seo/geo?tab=audit'],
  );
  // 反向对照：不剥离 query 时，父级权限判断会漏掉这两步
  assert.equal('/plugin/seo/geo?tab=setting'.startsWith('/plugin/seo/geo/'), false);
  assert.equal(
    filterGeoBaselineSteps(steps, { permissions: ['/setting/system'] }).length,
    0,
  );
  assert.equal(
    filterGeoBaselineSteps(steps, { superAdmin: true }).length,
    3,
  );
  assert.equal(filterGeoBaselineSteps(steps, {}).length, 0);
});
