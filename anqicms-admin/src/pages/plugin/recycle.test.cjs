const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '../../..');
const routes = fs.readFileSync(path.join(root, 'config/routes.ts'), 'utf8');

// 需求 #3/#15：订单、客户都要有回收站页面，且前端路由必须登记。
test('recycle bin routes are registered', () => {
  assert.match(routes, /path: '\/order\/recycle'/);
  assert.match(routes, /path: '\/customer\/recycle'/);
});

for (const [name, file] of [
  ['order', 'src/pages/plugin/order/recycle.tsx'],
  ['customer', 'src/pages/plugin/user/recycle.tsx'],
]) {
  test(`${name} recycle page restores and purges`, () => {
    const src = fs.readFileSync(path.join(root, file), 'utf8');
    assert.match(src, /plugin.*Restore|restore/i, `${name} 回收站缺少恢复操作`);
    assert.match(src, /plugin.*Purge|purge/i, `${name} 回收站缺少彻底删除操作`);
    assert.match(src, /ProTable/, `${name} 回收站缺少列表`);
  });
}
