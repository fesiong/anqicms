package manageController

import (
	"strings"
	"testing"
)

func checkUserListGroupFilter(body string) []string {
	var errs []string
	if !strings.Contains(body, `groupId := uint(ctx.URLParamIntDefault("group_id", 0))`) {
		errs = append(errs, "缺少 group_id 查询参数解析")
	}
	want := "if groupId > 0 {\n\t\t\ttx = tx.Where(dialect.Q(tx, \"`group_id` = ?\"), groupId)\n\t\t}"
	if !strings.Contains(body, want) {
		errs = append(errs, "group_id 筛选未使用 groupId 作为绑定参数")
	}
	return errs
}

// 用户列表按用户组筛选：曾经把 userId 误绑到 group_id 条件上，导致
// 「选用户组」实际是按「填的 id 值当用户组」过滤、且同时传 id 会查出错误结果。
// 反向对照：把绑定参数改回 userId 必须变红。
func TestPluginUserListGroupFilterBindsGroupId(t *testing.T) {
	src := loadControllerSources(t)
	body, ok := src["PluginUserList"]
	if !ok {
		t.Fatal("PluginUserList 不存在")
	}
	if errs := checkUserListGroupFilter(body); len(errs) > 0 {
		t.Fatalf("PluginUserList group_id 筛选实现有误：\n- %s", strings.Join(errs, "\n- "))
	}

	mutations := []struct {
		name     string
		old, new string
	}{
		{
			"group_id 绑定参数改回 userId",
			`tx = tx.Where(dialect.Q(tx, "` + "`group_id`" + ` = ?"), groupId)`,
			`tx = tx.Where(dialect.Q(tx, "` + "`group_id`" + ` = ?"), userId)`,
		},
		{
			"删掉 group_id 筛选",
			`tx = tx.Where(dialect.Q(tx, "` + "`group_id`" + ` = ?"), groupId)`,
			`_ = groupId`,
		},
	}
	for _, m := range mutations {
		t.Run("反向对照-"+m.name, func(t *testing.T) {
			bad := strings.Replace(body, m.old, m.new, 1)
			if bad == body {
				t.Fatal("反向对照锚点失效：源码里找不到可替换的片段")
			}
			if errs := checkUserListGroupFilter(bad); len(errs) == 0 {
				t.Fatal("反向对照失效：破坏实现后仍判定合格")
			}
		})
	}
}
