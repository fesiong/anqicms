const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'statistics.tsx'), 'utf8');

// 只看 StatisticsRow 内的四个顶部指标卡，IncludeCountCard 用的是普通 Card。
function statisticsRowSource(source) {
  const start = source.indexOf('const StatisticsRow');
  assert.ok(start >= 0, 'statistics.tsx 缺少 StatisticsRow');
  return source.slice(start);
}

function assertConsistentCards(source) {
  const row = statisticsRowSource(source);
  const cards = row.split('<ChartCard').slice(1);
  assert.equal(cards.length, 4, '顶部指标卡应为 4 张');
  for (const [index, card] of cards.entries()) {
    assert.ok(/\btotal=/.test(card), `第 ${index + 1} 张卡缺少 total 主数值`);
    assert.ok(/\bfooter=/.test(card), `第 ${index + 1} 张卡缺少 footer 指标行`);
    assert.ok(
      !/<Statistic\b/.test(card),
      `第 ${index + 1} 张卡不应内嵌自定义 Statistic 网格（与其余卡片格式不一致）`,
    );
  }
}

test('four dashboard metric cards share the same total + footer structure', () => {
  assertConsistentCards(src);
});

test('negative control: dropping the AI card footer makes the guard fail', () => {
  const broken = src.replace(
    /title=\{intl\.formatMessage\(\{\s*id: 'dashboard\.component\.ai-observation',\s*\}\)\}[\s\S]*?footer=\{/,
    (match) => match.slice(0, -'footer={'.length) + 'footerBroken={',
  );
  assert.notEqual(broken, src, '反向对照未真正改动源码');
  assert.throws(() => assertConsistentCards(broken), /缺少 footer 指标行/);
});
