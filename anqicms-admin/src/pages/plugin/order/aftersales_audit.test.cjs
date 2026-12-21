const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '../../../..');
const read = (rel) => fs.readFileSync(path.join(root, rel), 'utf8');

// 复查 32 个未推送提交时发现的缺口：
// 后端 AuditAftersales(id, status, remark) 一直收审核意见，但页面只传
// {id, status}，remark 永远落空串 —— 驳回原因无从记录，且不报错。
// 这条断言钉住「请求里必须真带 remark」。
test('aftersales audit submits the review remark', () => {
  const src = read('src/pages/plugin/order/aftersales.tsx');
  assert.match(src, /remark:\s*values\.remark/, '审核请求没带 remark，后端只能存空串');
  assert.match(src, /ModalForm/, '审核弹窗没有输入框（Modal.confirm 无法收集意见）');
  assert.match(src, /name="remark"/, '缺少审核意见输入项');
});

// 本批行为变化：llms.txt 超过 10KB 会按行裁剪。站长如果把「每类篇数」调大
// 却不知道会裁剪，会以为全量都进索引。文案缺失时这里要红。
test('llms page explains the 10KB index budget', () => {
  const src = read('src/pages/plugin/llms/index.tsx');
  assert.match(src, /plugin\.llms\.budget\.tips'/, 'llms 页面缺少索引体积上限说明');
});

// 本批行为变化：robots.txt 在文件不存在时按蜘蛛类别开关自动生成并写入 Sitemap。
// 手写内容会覆盖自动生成，二者关系必须写在页面上。
test('robots page explains auto generation', () => {
  const src = read('src/pages/plugin/robots/index.tsx');
  assert.match(src, /plugin\.robots\.auto\.tips'/, 'robots 页面缺少自动生成说明');
});

// 三语穷举：上面三处引用的文案键必须三语齐全，漏一个就会在英文/繁中界面
// 直接露出 id 原文（存量就有一例 content.subscription.delete.confirm）。
test('new copy keys exist in all three locales', () => {
  const keys = [
    'plugin.aftersales.audit.remark',
    'plugin.aftersales.audit.remark.description',
    'plugin.robots.auto.tips',
    'plugin.llms.budget.tips',
    'content.subscription.delete.confirm',
  ];
  for (const loc of ['zh-CN', 'zh-TW', 'en-US']) {
    const src = read(`src/locales/${loc}/plugin.ts`);
    for (const key of keys) {
      assert.ok(
        src.includes(`'${key}':`),
        `${loc} 缺少文案键 ${key}（界面会显示 id 原文）`,
      );
    }
  }
});

// 后台部署在 /system/ 基路径下，绝对路径 window.location.href = '/setting/contact'
// 会跳出后台落到域名根（404/前台），必须走 umi history 才能拼上基路径。
test('return address button navigates within admin history', () => {
  const src = read('src/pages/plugin/order/aftersales.tsx');
  assert.match(src, /history\.push\('\/setting\/contact'\)/, '寄回地址入口应通过 history.push 跳转');
  assert.ok(
    !/window\.location\.href\s*=\s*['"]\/setting/.test(src),
    '不得用 window.location.href 跳绝对路径（会丢掉 /system/ 基路径）',
  );
  assert.match(src, /import\s*\{[^}]*\bhistory\b[^}]*\}\s*from\s*'@umijs\/max'/, '需从 @umijs/max 引入 history');
});

// 内容编辑页「新增作者」入口同样不能残留路由迁移前的 /plugin/user。
test('product detail author shortcut targets commerce user route', () => {
  const src = read('src/pages/content/product/detail.tsx');
  assert.match(src, /history\.push\('\/plugin\/commerce\/user'\)/);
  assert.ok(
    !/history\.push\(['"]\/plugin\/user['"]\)/.test(src),
    '旧路由 /plugin/user 已失效，应跳 /plugin/commerce/user',
  );
});
