const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// 2026-12-28 全仓日期字段审计护栏：
// 后端时间戳为 Unix 秒，0 表示「未设置/不限制」。
// dayjs(0) 会渲染出 1970-01-01；ProFormDatePicker 清空时 transform 不运行，
// 若只在 transform 里改名归一，清空后 Object.assign 会保留旧时间戳。
const root = path.join(__dirname, '..');
const read = (rel) => fs.readFileSync(path.join(root, rel), 'utf8');

test('created_moment init guards unix 0 instead of showing 1970-01-01', () => {
  for (const rel of [
    'pages/content/archive/detail.tsx',
    'pages/content/archive/quickEdit.tsx',
    'pages/content/product/detail.tsx',
    'pages/content/product/quickEdit.tsx',
  ]) {
    const src = read(rel);
    assert.ok(
      /created_moment\s*=\s*[\s\S]{0,120}?created_time\)\s*>\s*0/.test(src),
      `${rel} 应在 created_time > 0 时才转 dayjs`,
    );
    assert.doesNotMatch(
      src,
      /created_moment\s*=\s*dayjs\([^;\n]*created_time\s*\*\s*1000\)/,
      `${rel} 不得把 0 直接交给 dayjs`,
    );
  }
});

test('coupon/activity start/end time columns render unix 0 as dash', () => {
  const rangeFiles = [
    'pages/sale/coupon.tsx',
    'pages/sale/activity.tsx',
    'pages/sale/sales.tsx',
  ];
  for (const rel of rangeFiles) {
    const src = read(rel);
    assert.match(
      src,
      /record\.start_time\s*>\s*0[\s\S]{0,120}?dayjs\(record\.start_time \* 1000\)/,
      `${rel} 的 start_time 必须判大于 0`,
    );
    assert.match(
      src,
      /record\.end_time\s*>\s*0[\s\S]{0,120}?dayjs\(record\.end_time \* 1000\)/,
      `${rel} 的 end_time 必须判大于 0`,
    );
    assert.doesNotMatch(
      src,
      /\{dayjs\(record\.(start_time|end_time) \* 1000\)\.format/,
      `${rel} 不得直接渲染未判空的 unix 秒`,
    );
  }

  const endFile = read('pages/sale/components/couponCodes.tsx');
  assert.match(
    endFile,
    /record\.end_time\s*>\s*0\s*\?\s*dayjs\(record\.end_time \* 1000\)/,
    'couponCodes 的 end_time 必须判大于 0',
  );
});

test('rename-transform date forms clear unix fields when picker is emptied', () => {
  const cases = [
    ['pages/content/place/detail.tsx', ['published_at', 'expire_at']],
    ['pages/sale/components/form.tsx', ['start_time', 'end_time']],
    ['pages/sale/components/activityForm.tsx', ['start_time', 'end_time']],
  ];
  for (const [rel, fields] of cases) {
    const src = read(rel);
    for (const field of fields) {
      assert.match(
        src,
        new RegExp(`${field}\\s*=\\s*values\\.${field}\\s*\\?\\?\\s*0`),
        `${rel} 清空日期选择器时必须把 ${field} 归零`,
      );
    }
  }
});
