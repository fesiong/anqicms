package manageController

import (
	"strings"
	"testing"
)

func checkUserListEmailSearch(body string) []string {
	var errs []string
	if !strings.Contains(body, `email := ctx.URLParam("email")`) {
		errs = append(errs, "缺少 email 查询参数解析")
	}
	if n := strings.Count(body, "`email` like ?"); n != 2 {
		errs = append(errs, "email 模糊匹配应同时出现在 email 专属参数与综合搜索 q 中（共 2 处）")
	}
	if !strings.Contains(body, "tx = tx.Where(dialect.Like(tx, \"`email` like ?\"), \"%\"+email+\"%\")") {
		errs = append(errs, "email 参数未按模糊匹配过滤")
	}
	if !strings.Contains(body, "`user_name` like ? or `real_name` like ? or `phone` like ? or `email` like ?") {
		errs = append(errs, "综合搜索 q 的条件未包含邮箱")
	}
	if n := strings.Count(body, `"%"+q+"%"`); n != 4 {
		errs = append(errs, "综合搜索 q 的占位符与参数个数不一致（应为 4 个）")
	}
	return errs
}

// 用户列表支持按邮箱搜索：email 参数模糊匹配，综合搜索 q 也覆盖邮箱。
// 反向对照：去掉 email 解析 / 去掉 LIKE 过滤 / q 漏掉邮箱时护栏必须变红。
func TestPluginUserListEmailSearch(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PluginUserList"]
	if !ok {
		t.Fatal("PluginUserList 不存在")
	}
	if errs := checkUserListEmailSearch(body); len(errs) > 0 {
		t.Fatalf("PluginUserList 邮箱搜索实现不完整：\n- %s", strings.Join(errs, "\n- "))
	}

	mutations := []struct {
		name     string
		old, new string
	}{
		{
			"去掉 email 参数解析",
			`email := ctx.URLParam("email")`,
			`email := ""`,
		},
		{
			"去掉 email 模糊过滤",
			`tx = tx.Where(dialect.Like(tx, "` + "`email`" + ` like ?"), "%"+email+"%")`,
			`_ = email`,
		},
		{
			"q 漏掉邮箱条件",
			`or ` + "`email`" + ` like ?`,
			``,
		},
		{
			"q 漏掉邮箱参数",
			`"%"+q+"%", "%"+q+"%", "%"+q+"%", "%"+q+"%"`,
			`"%"+q+"%", "%"+q+"%", "%"+q+"%"`,
		},
	}
	for _, m := range mutations {
		t.Run("反向对照-"+m.name, func(t *testing.T) {
			bad := strings.Replace(body, m.old, m.new, 1)
			if bad == body {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段")
			}
			if errs := checkUserListEmailSearch(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}
