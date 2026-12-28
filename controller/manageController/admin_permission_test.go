package manageController

import (
	"os"
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 没有「管理员列表」权限的普通账号只能维护自己的资料：
// 新建/修改其它账号必须被拒绝。
func TestAdminSaveTargetAllowed(t *testing.T) {
	cases := []struct {
		name      string
		callerId  uint
		targetId  uint
		canManage bool
		want      bool
	}{
		{"有管理权限可新建", 2, 0, true, true},
		{"有管理权限可改他人", 2, 3, true, true},
		{"无管理权限可改自己", 2, 2, false, true},
		{"无管理权限不可新建", 2, 0, false, false},
		{"无管理权限不可改他人", 2, 3, false, false},
		{"超管恒可管理", 1, 0, false, true},
		{"未登录（id=0）不可新建", 0, 0, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := adminSaveTargetAllowed(tc.callerId, tc.targetId, tc.canManage); got != tc.want {
				t.Fatalf("adminSaveTargetAllowed(%d,%d,%v)=%v, want %v", tc.callerId, tc.targetId, tc.canManage, got, tc.want)
			}
		})
	}
}

// 自助改资料不能顺带把 group_id 改成 1 / status 改掉，否则等于直接提权。
func TestApplySelfAdminUpdateGuardBlocksPrivilegeEscalation(t *testing.T) {
	req := &request.AdminInfoRequest{Id: 2, UserName: "staff", GroupId: 1, Status: 0}
	existing := &model.Admin{Id: 2, GroupId: 5, Status: 1}
	applySelfAdminUpdateGuard(2, existing, req, false)
	if req.GroupId != 5 || req.Status != 1 {
		t.Fatalf("普通管理员自助更新后 group/status 被放宽：group=%d status=%d", req.GroupId, req.Status)
	}

	// 有管理权限时保留请求值（由权限本身决定）
	req2 := &request.AdminInfoRequest{Id: 3, UserName: "other", GroupId: 1, Status: 1}
	applySelfAdminUpdateGuard(2, &model.Admin{Id: 3, GroupId: 5}, req2, true)
	if req2.GroupId != 1 {
		t.Fatalf("有管理员管理权限时不应改写请求 group：%d", req2.GroupId)
	}

	// 非本人目标不应被这个守卫放行（调用方已先拒绝；这里确保不会误改）
	req3 := &request.AdminInfoRequest{Id: 3, GroupId: 5}
	applySelfAdminUpdateGuard(2, &model.Admin{Id: 3, GroupId: 7}, req3, false)
	if req3.GroupId != 5 {
		t.Fatalf("守卫只应作用在本人目标上：%d", req3.GroupId)
	}
}

// 源码级护栏：三个 handler 都必须先过账号权限判断，且守卫在落库之前。
// 反向对照：删掉任一判断调用，本测试立即失败。
func TestAdminAccountHandlersEnforceManagePermission(t *testing.T) {
	raw, err := os.ReadFile("admin.go")
	if err != nil {
		t.Fatalf("读取 admin.go 失败：%v", err)
	}
	src := string(raw)

	funcBody := func(name string) string {
		start := strings.Index(src, "func "+name+"(")
		if start < 0 {
			t.Fatalf("未找到 %s", name)
		}
		body := src[start:]
		if end := strings.Index(body[1:], "\nfunc "); end > 0 {
			body = body[:end+1]
		}
		return body
	}

	detail := funcBody("AdminDetail")
	if !strings.Contains(detail, "adminCanManageAccounts(") {
		t.Fatal("AdminDetail 读取他人资料前必须校验管理员管理权限")
	}
	if strings.Index(detail, "adminCanManageAccounts(") > strings.Index(detail, "GetAdminInfoById(queryId)") {
		t.Fatal("AdminDetail 权限校验必须在读取目标账号之前")
	}

	form := funcBody("AdminDetailForm")
	if !strings.Contains(form, "adminSaveTargetAllowed(") {
		t.Fatal("AdminDetailForm 必须校验新建/修改目标是否被允许")
	}
	if !strings.Contains(form, "applySelfAdminUpdateGuard(") {
		t.Fatal("AdminDetailForm 必须限制普通管理员自助更新不能改用户组")
	}
	saveIdx := strings.Index(form, "currentSite.DB.Save(admin)")
	if saveIdx < 0 {
		t.Fatal("未找到 AdminDetailForm 落库锚点，测试失效")
	}
	if i := strings.Index(form, "adminSaveTargetAllowed("); i < 0 || i > saveIdx {
		t.Fatal("AdminDetailForm 的目标权限校验必须发生在落库之前")
	}
	if i := strings.Index(form, "applySelfAdminUpdateGuard("); i < 0 || i > saveIdx {
		t.Fatal("AdminDetailForm 的自助更新守卫必须发生在落库之前")
	}

	del := funcBody("AdminDetailDelete")
	if !strings.Contains(del, "adminCanManageAccounts(") {
		t.Fatal("AdminDetailDelete 必须校验管理员管理权限")
	}
	if i := strings.Index(del, "adminCanManageAccounts("); i < 0 || i > strings.Index(del, "DeleteAdminInfo(") {
		t.Fatal("AdminDetailDelete 权限校验必须在删除之前")
	}
}
