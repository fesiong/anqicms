const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'review.tsx'), 'utf8');

// 商品评价管理页（/product/review）需要有「添加评价」入口：
// 订单评价是商城商品评分/评价的优先数据源（JSON-LD 优先读 order_reviews），
// 管理员必须能在后台手动补录。
test('review page has add button wired to create modal', () => {
  assert.match(
    src,
    /toolBarRender=\{\(\)\s*=>\s*\[[\s\S]*?onClick=\{handleCreateReview\}[\s\S]*?plugin\.review\.add/,
    '缺少添加评价按钮或未绑定 handleCreateReview',
  );
  assert.match(
    src,
    /const\s+handleCreateReview\s*=\s*\(\)\s*=>\s*\{[\s\S]*?setCurrentItem\(\{\s*status:\s*1,\s*images:\s*\[\]\s*\}\)[\s\S]*?setEditVisible\(true\)/,
    'handleCreateReview 必须初始化空评价并打开弹窗',
  );
  assert.match(
    src,
    /const\s+isCreate\s*=\s*!currentItem\?\.id;/,
    '必须以是否带 id 区分新建/编辑',
  );
});

test('create form asks for archive_id and user_name', () => {
  // 字段断言必须限定在该字段自身标签内，否则会跨字段匹配到后面字段的 rules。
  assert.match(
    src,
    /\{isCreate\s*&&\s*\(\s*<ProFormDigit\s+name="archive_id"/,
    '商品 ID 字段必须只在新建时显示',
  );
  const archiveMatch = src.match(
    /<ProFormDigit\s+name="archive_id"[\s\S]*?\/>/,
  );
  assert.ok(archiveMatch, '缺少新建评价的商品 ID 字段');
  assert.match(
    archiveMatch[0],
    /rules=\{\[\{\s*required:\s*true\s*\}\]\}/,
    '新建评价必须要求商品 ID（archive_id），否则订单评价挂不到商品上',
  );

  assert.match(
    src,
    /\{isCreate\s*&&\s*\(\s*<ProFormText\s+name="user_name"/,
    '用户名字段必须只在新建时显示',
  );
  const userMatch = src.match(/<ProFormText\s+name="user_name"[\s\S]*?\/>/);
  assert.ok(userMatch, '缺少新建评价的用户名字段');
  assert.match(
    userMatch[0],
    /rules=\{\[\{\s*required:\s*true\s*\}\]\}/,
    '新建评价必须要求用户名（user_name），JSON-LD Review.author 需要真实姓名',
  );

  assert.match(
    src,
    /title=\{[\s\S]*?plugin\.review\.add[\s\S]*?plugin\.review\.edit/,
    '弹窗标题需区分添加/编辑评价',
  );
});

// 现场 bug：原删除评价按钮误调 deleteArchive（删除的是文章的接口）。
test('delete review calls pluginDeleteOrderReview not deleteArchive', () => {
  assert.ok(
    !/\bdeleteArchive\b/.test(src),
    '删除评价不能调用 deleteArchive（那是删文章接口），必须走 pluginDeleteOrderReview',
  );
  assert.match(
    src,
    /pluginDeleteOrderReview\(\s*\{\s*id:\s*item\s*,?\s*\}/,
    '删除评价必须调用 pluginDeleteOrderReview 并传评价 id',
  );
  assert.match(
    src,
    /import\s*\{[^}]*pluginDeleteOrderReview/,
    '缺少 pluginDeleteOrderReview 导入',
  );
});

// 新建/编辑弹窗用到的 plugin.review.* 文案必须在三语 locale 里齐全且非空。
test('all plugin.review i18n keys exist in three locales', () => {
  const keys = [
    ...new Set(src.match(/plugin\.review\.[a-z0-9.-]+/g) || []),
  ];
  assert.ok(keys.length >= 10, `未提取到足够的 plugin.review key: ${keys.length}`);
  for (const locale of ['zh-CN', 'zh-TW', 'en-US']) {
    const file = path.join(__dirname, `../../../locales/${locale}/plugin.ts`);
    const localeSrc = fs.readFileSync(file, 'utf8');
    for (const key of keys) {
      const m = localeSrc.match(
        new RegExp(`['"]${key.replace(/\./g, '\\.')}['"]\\s*:\\s*['"]([^'"]*)['"]`),
      );
      assert.ok(m, `${locale} 缺少 ${key}`);
      assert.ok(m[1].trim().length > 0, `${locale} 的 ${key} 为空`);
      if (locale === 'en-US') {
        assert.ok(
          !/[\u4e00-\u9fff]/.test(m[1]),
          `en-US 的 ${key} 含中文: ${m[1]}`,
        );
      }
    }
  }
});
