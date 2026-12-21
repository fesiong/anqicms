const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const adminRoot = path.join(__dirname, '../../../..');
const integralPageSrc = fs.readFileSync(path.join(__dirname, 'integral.tsx'), 'utf8');
const logsSrc = fs.readFileSync(
  path.join(__dirname, 'components/integralLogs/index.tsx'),
  'utf8',
);
const userFormSrc = fs.readFileSync(
  path.join(__dirname, 'components/userForm/index.tsx'),
  'utf8',
);
const financeSrc = fs.readFileSync(
  path.join(__dirname, '../finance/index.tsx'),
  'utf8',
);
const userServiceSrc = fs.readFileSync(
  path.join(adminRoot, 'src/services/plugin/user.ts'),
  'utf8',
);

const langs = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];
const pluginLocaleSrc = {};
for (const lang of langs) {
  pluginLocaleSrc[lang] = fs.readFileSync(
    path.join(adminRoot, 'src/locales', lang, 'plugin.ts'),
    'utf8',
  );
}

function extractFunction(src, name) {
  const start = src.indexOf(`export async function ${name}`);
  assert.ok(start >= 0, `找不到函数 ${name}`);
  const end = src.indexOf('\n}', start);
  assert.ok(end > start, `函数 ${name} 未正常结束`);
  return src.slice(start, end + 2);
}

function extractBlock(src, needle, startNeedle, endNeedle) {
  const idx = src.indexOf(needle);
  assert.ok(idx >= 0, `找不到 ${needle}`);
  const start = src.lastIndexOf(startNeedle, idx);
  const end = src.indexOf(endNeedle, idx);
  assert.ok(start >= 0 && end > start, `无法截取 ${needle} 所在块`);
  return src.slice(start, end + endNeedle.length);
}

// 积分流水表格抽成共享组件：integral.tsx 与财务页都必须 import + 渲染成对出现。
// 反向对照：删掉任一 import 或渲染、或把共享组件再包一层 PageContainer 时变红。
test('shared integral logs component is imported and rendered by both pages', () => {
  assert.match(
    integralPageSrc,
    /import\s+PluginUserIntegralLogsTable\s+from\s+['"]\.\/components\/integralLogs['"]/,
    '积分记录页必须导入共享组件',
  );
  assert.match(
    integralPageSrc,
    /<PluginUserIntegralLogsTable\b/,
    '积分记录页必须渲染共享组件',
  );
  assert.match(
    integralPageSrc,
    /<PluginUserIntegralLogsTable[^>]*initialUserId=\{initialUserId\}/,
    '积分记录页应把 URL 里的 user_id 传给共享组件预填',
  );

  assert.match(
    financeSrc,
    /import\s+PluginUserIntegralLogsTable\s+from\s+['"]@\/pages\/plugin\/user\/components\/integralLogs['"]/,
    '财务页必须导入共享积分流水组件',
  );
  assert.match(
    financeSrc,
    /<PluginUserIntegralLogsTable\b/,
    '财务页必须渲染共享积分流水组件',
  );

  assert.doesNotMatch(
    logsSrc,
    /<PageContainer\b/,
    '共享组件不能自带 PageContainer，否则财务页 Tab 内会嵌套页面容器',
  );
});

// 流水页搜索要新增 order_id 筛选项，并随列表请求与导出一起提交。
// 反向对照：给 order_id 列加回 hideInSearch、删掉 query.order_id、或导出漏掉筛选时变红。
test('integral logs table filters by order_id in both list and export requests', () => {
  const orderColumn = extractBlock(logsSrc, "dataIndex: 'order_id'", '{', 'render:');
  assert.doesNotMatch(
    orderColumn,
    /hideInSearch:\s*true/,
    'order_id 列必须可作为搜索筛选项',
  );
  assert.match(
    orderColumn,
    /plugin\.user\.integral-log\.order-placeholder/,
    'order_id 搜索框应使用多语言 placeholder',
  );

  const queryFnStart = logsSrc.indexOf('const buildIntegralLogQuery =');
  assert.ok(queryFnStart >= 0, '缺少共享筛选转换函数 buildIntegralLogQuery');
  const queryFnEnd = logsSrc.indexOf('\n};', queryFnStart);
  assert.ok(queryFnEnd > queryFnStart, 'buildIntegralLogQuery 未正常结束');
  const queryFn = logsSrc.slice(queryFnStart, queryFnEnd);

  assert.match(queryFn, /params\?\.user_id/, '筛选应读取 user_id');
  assert.match(queryFn, /if\s*\([^)]*params\?\.user_id[^)]*\)\s*\{[\s\S]*?query\.user_id\s*=/, 'user_id 非空时才传');
  assert.match(queryFn, /params\?\.type/, '筛选应读取 type');
  assert.match(queryFn, /if\s*\([^)]*params\?\.type[^)]*\)\s*\{[\s\S]*?query\.type\s*=/, 'type 非空时才传');
  assert.match(queryFn, /params\?\.order_id/, '筛选应读取 order_id');
  assert.match(queryFn, /if\s*\([^)]*orderId[^)]*\)\s*\{[\s\S]*?query\.order_id\s*=/, 'order_id 非空时才传');
  assert.match(queryFn, /query\.start_time\s*=\s*dayjs\(params\.start_date\)/, '开始日期转 start_time');
  assert.match(queryFn, /query\.end_time\s*=\s*dayjs\(params\.end_date\)/, '结束日期转 end_time');

  assert.match(
    logsSrc,
    /\.\.\.buildIntegralLogQuery\(params\)/,
    '列表请求必须复用筛选转换结果',
  );
  assert.match(logsSrc, /pluginGetUserIntegralLogs\(query\)/, '列表请求应调用 pluginGetUserIntegralLogs');

  const exportStart = logsSrc.indexOf('const handleExport =');
  assert.ok(exportStart >= 0, '缺少导出处理函数 handleExport');
  const exportEnd = logsSrc.indexOf('\n  };', exportStart);
  assert.ok(exportEnd > exportStart, 'handleExport 未正常结束');
  const exportFn = logsSrc.slice(exportStart, exportEnd);
  assert.match(
    exportFn,
    /searchFormRef\.current\?\.getFieldsValue\(true\)/,
    '导出必须读取当前搜索表单值，不能写死空参数',
  );
  assert.match(
    exportFn,
    /const body = buildIntegralLogQuery\(values\)/,
    '导出请求体必须由当前筛选条件转换而来',
  );
  assert.match(
    exportFn,
    /pluginExportUserIntegralLogs\(body\)/,
    '导出必须调用 pluginExportUserIntegralLogs',
  );
  assert.match(
    exportFn,
    /res\.code === 0/,
    '导出应判断后端 code',
  );
  assert.match(
    exportFn,
    /exportFile\(res\.data\?\.header,\s*res\.data\?\.content,\s*'xlsx'\)/,
    '导出成功应调用 exportFile 生成 xlsx',
  );
  assert.match(
    exportFn,
    /message\.error\([\s\S]*plugin\.user\.integral-log\.export-failed/,
    '导出失败/异常应给出 message 提示',
  );
  assert.match(logsSrc, /plugin\.user\.integral-log\.export'/, '工具栏导出按钮应走多语言 key');
});

// 导出 service 必须是 POST /plugin/user/integral/logs/export。
// 反向对照：改 GET、改 URL、漏掉 body 时变红。
test('user service exposes integral logs export endpoint', () => {
  const fn = extractFunction(userServiceSrc, 'pluginExportUserIntegralLogs');
  assert.match(fn, /return post\(\{/, '导出必须是 POST');
  assert.match(
    fn,
    /url:\s*['"]\/plugin\/user\/integral\/logs\/export['"]/,
    '导出 URL 必须是 /plugin/user/integral/logs/export',
  );
  assert.match(fn, /body,/, '导出必须透传请求体');
});

// 财务页新增积分流水 Tab，同时保留原有 3 个 Tab 不回归。
// 反向对照：删掉新 Tab、写错 key 或误删原有 Tab 时变红。
test('finance page adds integral logs tab without breaking existing tabs', () => {
  for (const key of [
    'plugin.finance.flow',
    'plugin.finance.commission',
    'plugin.finance.withdraw.name',
    'plugin.finance.integral-logs',
  ]) {
    assert.match(
      financeSrc,
      new RegExp(`id:\\s*['"]${key.replace(/\./g, '\\.')}['"]`),
      `财务页缺少 Tab 文案 ${key}`,
    );
  }
  for (const component of [
    'PluginFinanceFlow',
    'PluginFinanceCommission',
    'PluginFinanceWithdraw',
    'PluginUserIntegralLogsTable',
  ]) {
    assert.match(
      financeSrc,
      new RegExp(`<${component}\\b`),
      `财务页缺少组件 ${component}`,
    );
  }
  for (const lang of langs) {
    assert.ok(
      pluginLocaleSrc[lang].includes("'plugin.finance.integral-logs':"),
      `${lang} plugin.ts 缺少键 plugin.finance.integral-logs`,
    );
  }
});

// 用户编辑弹窗只读展示积分原值（不 /100、不可编辑），保存时不提交 integral。
// 反向对照：加 /100、改成 name="integral" 可编辑字段、或去掉 delete data.integral 时变红。
test('user edit form shows integral read-only without dividing by 100', () => {
  const block = extractBlock(
    userFormSrc,
    'plugin.user.integral-current',
    '<ProFormText',
    '</ProFormText>',
  );
  assert.match(
    block,
    /plugin\.user\.integral-readonly-tip/,
    '积分展示应说明只读及调整入口',
  );
  assert.match(block, /user\.integral\s*\?\?\s*0/, '应展示详情返回的 integral 原值');
  assert.doesNotMatch(block, /\/\s*100\b/, '积分展示不得除以 100');
  assert.doesNotMatch(block, /name="integral"/, '积分展示字段不得作为可提交表单项');
  assert.doesNotMatch(block, /precision:\s*0/, '积分展示不需要数字输入框');

  assert.match(
    userFormSrc,
    /delete data\.integral/,
    '保存用户时不应提交 integral 覆盖后端积分',
  );
  assert.match(
    userFormSrc,
    /Object\.assign\(\{\}, user, values\)/,
    '原有保存逻辑应保留',
  );
});

// 新增的所有 UI 文案 key 必须在 4 份后台语言包中存在。
// 反向对照：删掉任意一份语言包里的任一 key 时变红。
test('all new P2-2 UI locale keys exist in four language packs', () => {
  const requiredKeys = [
    'plugin.user.integral-log.export',
    'plugin.user.integral-log.exporting',
    'plugin.user.integral-log.export-success',
    'plugin.user.integral-log.export-failed',
    'plugin.user.integral-log.order-placeholder',
    'plugin.user.integral-readonly-tip',
    'plugin.finance.integral-logs',
  ];
  for (const lang of langs) {
    for (const key of requiredKeys) {
      assert.ok(
        pluginLocaleSrc[lang].includes(`'${key}':`),
        `${lang} plugin.ts 缺少键 ${key}`,
      );
    }
  }

  const sources = [integralPageSrc, logsSrc, userFormSrc, financeSrc].join('\n');
  const referenced = [
    ...new Set(sources.match(/plugin\.[A-Za-z0-9._-]+/g) || []),
  ].filter(
    (id) =>
      id.startsWith('plugin.user.integral') ||
      id === 'plugin.finance.integral-logs',
  );
  assert.ok(
    referenced.length >= 20,
    `只解析出 ${referenced.length} 个积分相关键，正则可能失效`,
  );
  for (const id of referenced) {
    for (const lang of langs) {
      assert.ok(
        pluginLocaleSrc[lang].includes(`'${id}':`),
        `${lang} plugin.ts 缺少页面引用的键 ${id}`,
      );
    }
  }
});
