package graphql

import (
	"database/sql/driver"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
)

// ---------------------------------------------------------------------------
// P0-1：user(id) 未认证 PII 泄漏
// ---------------------------------------------------------------------------

// 假用户行：一行带满隐私字段的会员记录。
func fakeUserRows(id int64, name, email, phone, inviteCode string, balance int64) *fakeRows {
	return &fakeRows{
		columns: []string{
			"id", "user_name", "email", "phone", "balance", "integral", "invite_code",
			"group_id", "status", "is_retailer", "total_reward", "last_login", "expire_time",
			"real_name", "email_verified", "phone_verified", "created_time", "url_token",
			"avatar_url", "introduce", "parent_id",
		},
		data: [][]driver.Value{{
			id, name, email, phone, balance, int64(7), inviteCode,
			int64(3), int64(1), int64(0), int64(11), int64(1700000000), int64(1800000000),
			"真实姓名", false, false, int64(1600000000), "url-token-" + name,
			"/avatar.png", "公开简介", int64(0),
		}},
	}
}

// newUserSite 造一个只会返回假用户的站点。
func newUserSite(t *testing.T) (*provider.Website, *fakeSQL) {
	t.Helper()
	d := &fakeSQL{lastInsertID: 1}
	d.rows = func(query string, _ []driver.NamedValue) (*fakeRows, error) {
		q := strings.ToLower(query)
		switch {
		case strings.HasPrefix(strings.TrimSpace(q), "explain"):
			return &fakeRows{columns: []string{"rows"}, data: [][]driver.Value{{"0"}}}, nil
		case strings.Contains(q, "from `users`"):
			// 用户自定义字段（extra）单独一条查询
			if strings.Contains(q, "select `wechat`") {
				return &fakeRows{columns: []string{"wechat"}, data: [][]driver.Value{{"wx-secret-id"}}}, nil
			}
			return fakeUserRows(46, "leaker", "leak@example.com", "13800000000", "INVITE-LEAK", 9999), nil
		default:
			return &fakeRows{}, nil
		}
	}
	site := newTestSite(t, d)
	// 给站点挂一个用户自定义字段，让 extra 里真的有内容可泄漏。
	site.PluginUser = &config.PluginUserConfig{
		Fields: []*config.CustomField{{FieldName: "wechat", Name: "微信号"}},
	}
	return site, d
}

// TestUserQueryDoesNotLeakPrivateFields 未登录读别人：只能拿到公开资料。
//
// 反向对照：把 resolveUser 里的 SanitizePublicUser 调用去掉（或改成 keepPrivate=true），
// 本用例立刻变红 —— 断言的是「真实 PII 值一个都不许出现」。
func TestUserQueryDoesNotLeakPrivateFields(t *testing.T) {
	site, _ := newUserSite(t)

	result := runGraphQL(t, site, `{user(id:46){id user_name phone email balance invite_code token extra}}`, 0)
	user := dataMap(t, result, "user")

	if user["user_name"] != "leaker" {
		t.Fatalf("公开资料里的 user_name 应当保留，实际 %#v", user["user_name"])
	}
	// 隐私字段必须全部是零值
	for _, field := range []string{"phone", "email", "invite_code", "token"} {
		if v, ok := user[field].(string); !ok || v != "" {
			t.Fatalf("未登录读别人时 %s 必须为空字符串，实际 %#v", field, user[field])
		}
	}
	if v, ok := user["balance"].(int); !ok || v != 0 {
		t.Fatalf("未登录读别人时 balance 必须为 0，实际 %#v", user["balance"])
	}
	if extra, ok := user["extra"].(map[string]*config.CustomField); !ok || len(extra) != 0 {
		t.Fatalf("未登录读别人时 extra 必须为空，实际 %#v", user["extra"])
	}

	// 兜底：整段响应里不允许出现任何真实 PII 值。
	raw := result.Data.(map[string]interface{})
	for _, secret := range []string{"leak@example.com", "13800000000", "INVITE-LEAK", "wx-secret-id"} {
		if strings.Contains(strings.ToLower(sprintJSON(raw)), strings.ToLower(secret)) {
			t.Fatalf("响应里出现了隐私值 %q", secret)
		}
	}
}

// TestUserQueryDoesNotLeakOtherUsersPrivateFields 已登录读别人：同样只给公开资料。
func TestUserQueryDoesNotLeakOtherUsersPrivateFields(t *testing.T) {
	site, _ := newUserSite(t)

	// 调用者是 46 号会员，但读的是别人（这里假库只有 46 号，行为一致：
	// 只要 targetId != callerId 就必须走公开资料分支）。
	result := runGraphQL(t, site, `{user(id:99){id user_name email phone balance}}`, 46)
	user := dataMap(t, result, "user")

	if user["email"] != "" || user["phone"] != "" {
		t.Fatalf("读别人时不得返回邮箱/手机号，实际 %#v", user)
	}
	if v, ok := user["balance"].(int); !ok || v != 0 {
		t.Fatalf("读别人时 balance 必须为 0，实际 %#v", user["balance"])
	}
}

// TestUserQueryReturnsOwnPrivateFields 已登录读自己：业务字段保留，但令牌不返回。
func TestUserQueryReturnsOwnPrivateFields(t *testing.T) {
	site, _ := newUserSite(t)

	result := runGraphQL(t, site, `{user{id user_name email phone balance invite_code token}}`, 46)
	user := dataMap(t, result, "user")

	if user["email"] != "leak@example.com" {
		t.Fatalf("读自己时邮箱应当保留，实际 %#v", user["email"])
	}
	if user["phone"] != "13800000000" {
		t.Fatalf("读自己时手机号应当保留，实际 %#v", user["phone"])
	}
	if v, ok := user["balance"].(int); !ok || v != 9999 {
		t.Fatalf("读自己时余额应当保留，实际 %#v", user["balance"])
	}
	// 令牌是会话凭据，任何情况下都不返回。
	if v, ok := user["token"].(string); !ok || v != "" {
		t.Fatalf("token 永远不该返回，实际 %#v", user["token"])
	}
}

// TestUserQueryWithoutIdNeedsLogin 没给 id 且未登录：返回 null，不泄露「有没有这个人」。
func TestUserQueryWithoutIdNeedsLogin(t *testing.T) {
	site, _ := newUserSite(t)

	result := runGraphQL(t, site, `{user{id user_name}}`, 0)
	if len(result.Errors) > 0 {
		t.Fatalf("未登录不带 id 不该报错：%v", result.Errors)
	}
	root := result.Data.(map[string]interface{})
	if v, ok := root["user"]; !ok || v != nil {
		t.Fatalf("未登录不带 id 时 user 应为 null，实际 %#v", root["user"])
	}
}

// TestSanitizePublicUserClearsPrivateFields 直接锁住 provider 侧的脱敏函数。
//
// 反向对照：把 keepPrivate=false 分支里的清空语句删掉，本用例立刻变红。
func TestSanitizePublicUserClearsPrivateFields(t *testing.T) {
	user := &model.User{
		Id:             46,
		UserName:       "leaker",
		Email:          "leak@example.com",
		EmailVerified:  true,
		Phone:          "13800000000",
		PhoneVerified:  true,
		PhoneCountry:   "86",
		RealName:       "真实姓名",
		FirstName:      "真",
		LastName:       "名",
		Birthday:       19900101,
		GoogleId:       "g-1",
		GroupId:        3,
		Status:         1,
		IsRetailer:     1,
		Balance:        9999,
		Integral:       7,
		FrozenIntegral: 2,
		TotalReward:    11,
		InviteCode:     "INVITE-LEAK",
		LastLogin:      1700000000,
		ExpireTime:     1800000000,
		JobTitle:       "工程师",
		Credentials:    "PMP",
		SocialProfiles: "https://example.com",
		Subscribed:     true,
		OrderCount:     12,
		Extra:          map[string]*config.CustomField{},
		Token:          "SESSION-TOKEN",
		Group:          &model.UserGroup{Id: 3},
	}

	out := provider.SanitizePublicUser(user, false)
	if out != user {
		t.Fatal("SanitizePublicUser 应就地修改并返回同一个指针")
	}

	checks := []struct {
		name string
		got  interface{}
		want interface{}
	}{
		{"email", out.Email, ""},
		{"email_verified", out.EmailVerified, false},
		{"phone", out.Phone, ""},
		{"phone_verified", out.PhoneVerified, false},
		{"phone_country", out.PhoneCountry, ""},
		{"real_name", out.RealName, ""},
		{"first_name", out.FirstName, ""},
		{"last_name", out.LastName, ""},
		{"birthday", out.Birthday, int64(0)},
		{"google_id", out.GoogleId, ""},
		{"group_id", out.GroupId, uint(0)},
		{"status", out.Status, 0},
		{"is_retailer", out.IsRetailer, 0},
		{"balance", out.Balance, int64(0)},
		{"integral", out.Integral, int64(0)},
		{"frozen_integral", out.FrozenIntegral, int64(0)},
		{"total_reward", out.TotalReward, int64(0)},
		{"invite_code", out.InviteCode, ""},
		{"last_login", out.LastLogin, int64(0)},
		{"expire_time", out.ExpireTime, int64(0)},
		{"job_title", out.JobTitle, ""},
		{"credentials", out.Credentials, ""},
		{"social_profiles", out.SocialProfiles, ""},
		{"subscribed", out.Subscribed, false},
		{"order_count", out.OrderCount, int64(0)},
		{"token", out.Token, ""},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("公开资料视图下 %s 应为 %#v，实际 %#v", c.name, c.want, c.got)
		}
	}
	if out.Extra != nil {
		t.Errorf("公开资料视图下 extra 应为空，实际 %#v", out.Extra)
	}
	if out.Group != nil {
		t.Errorf("公开资料视图下 group 应为空，实际 %#v", out.Group)
	}
	// 公开资料要保留的字段
	if out.Id != 46 || out.UserName != "leaker" {
		t.Errorf("公开资料视图下 id / user_name 应保留，实际 %d / %s", out.Id, out.UserName)
	}

	// 读自己：业务字段保留，但令牌永远不返回。
	self := &model.User{Id: 46, Email: "me@example.com", Balance: 5, Token: "SESSION-TOKEN"}
	outSelf := provider.SanitizePublicUser(self, true)
	if outSelf.Email != "me@example.com" || outSelf.Balance != 5 {
		t.Errorf("读自己时业务字段应保留，实际 %#v", outSelf)
	}
	if outSelf.Token != "" {
		t.Errorf("读自己时 token 也不该返回，实际 %q", outSelf.Token)
	}
}
