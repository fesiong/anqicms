const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// 草稿发布默认取当前时间：草稿的 created_time 只是存草稿那一刻，编辑页打开草稿
// 时应把发布时间预填为当前时间，避免用户忘记修改导致发布成旧日期。
const files = [
  'pages/content/archive/detail.tsx',
  'pages/content/product/detail.tsx',
];

function checkDraftPublishTime(source) {
  const errors = [];
  const hasGuard = /archive\.status === 0[\s\S]{0,120}?created_moment\s*=\s*dayjs\(\)/.test(
    source,
  );
  if (!hasGuard) {
    errors.push('缺少草稿（status === 0）发布时间默认取当前时间的逻辑');
  }
  if (
    !/archive\.status === 0[\s\S]{0,160}?Number\(archive\.created_time\)\s*<=\s*dayjs\(\)\.unix\(\)/.test(
      source,
    )
  ) {
    errors.push('设置了未来时间的草稿（定时发布）必须保留原发布时间');
  }
  return errors;
}

test('draft editors default publish time to now', () => {
  for (const rel of files) {
    const source = fs.readFileSync(path.join(__dirname, '..', '..', '..', rel), 'utf8');
    assert.deepEqual(checkDraftPublishTime(source), [], `${rel} 草稿发布时间默认值缺失`);
  }
});

test('guard catches missing draft publish time default', () => {
  for (const rel of files) {
    const source = fs.readFileSync(path.join(__dirname, '..', '..', '..', rel), 'utf8');
    const broken = source.replace(/archive\.status === 0/g, 'archive.status === -1');
    assert.notEqual(broken, source, `${rel} 测试前提：源码里应存在草稿状态判断`);
    assert.ok(
      checkDraftPublishTime(broken).length > 0,
      `${rel} 反向对照：去掉草稿状态判断后护栏必须报错`,
    );
  }
});
