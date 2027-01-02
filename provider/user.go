package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"mime/multipart"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/medivhzhan/weapp/v3"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/image/webp"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

func (w *Website) GetUserList(ops func(tx *gorm.DB) *gorm.DB, page, pageSize int) ([]*model.User, int64) {
	var users []*model.User
	var total int64
	offset := (page - 1) * pageSize
	tx := w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`recycled_at` = 0"))
	if ops != nil {
		tx = ops(tx)
	} else {
		tx = tx.Order("users.id desc")
	}
	tx.Count(&total).Limit(pageSize).Offset(offset).Find(&users)
	if len(users) > 0 {
		groups := w.GetUserGroups()
		for i := range users {
			users[i].GetThumb(w.PluginStorage.StorageUrl)
			for g := range groups {
				if users[i].GroupId == groups[g].Id {
					users[i].Group = groups[g]
				}
			}
		}
	}

	return users, total
}

func (w *Website) GetUserByFunc(ops func(tx *gorm.DB) *gorm.DB) (*model.User, error) {
	var user model.User
	err := ops(w.DB).Take(&user).Error
	if err != nil {
		return nil, err
	}
	user.GetThumb(w.PluginStorage.StorageUrl)
	user.Link = w.GetUrl(PatternPeople, &user, 0)
	user.Extra = w.GetUserExtra(user.Id)
	return &user, nil
}

func (w *Website) GetUserInfoById(userId uint) (*model.User, error) {
	if userId == 0 {
		return nil, errors.New("no user")
	}
	return w.GetUserByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`id` = ?"), userId)
	})
}

func (w *Website) GetUserInfoByUrlToken(urlToken string) (*model.User, error) {
	return w.GetUserByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`url_token` = ?"), urlToken)
	})
}

func (w *Website) GetUserInfoByUserName(userName string) (*model.User, error) {
	return w.GetUserByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`user_name` = ?"), userName)
	})
}

// normalizeEmail 统一邮箱的存储与查重口径：去首尾空格 + 转小写。
// 邮箱本身大小写不敏感；不归一化会让 " A@x.com " 与 "a@x.com" 落成两个账号。
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// NormalizeEmail 导出给其它包复用同一邮箱归一化口径（如 controller 里
// 以邮箱为 key 的验证码缓存）。发码端与校验端必须用同一个归一化结果作 key。
func NormalizeEmail(email string) string {
	return normalizeEmail(email)
}

func (w *Website) GetUserInfoByEmail(email string) (*model.User, error) {
	return w.GetUserByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`email` = ?"), normalizeEmail(email))
	})
}

// defaultPhoneCountry 是手机号默认区号，与 model.User.PhoneCountry 的列默认值一致。
const defaultPhoneCountry = "86"

// phoneCountryPattern 与短信模块 provider/sms 的区号规则保持一致：
// 1-4 位数字且首位非 0（86、852、1、81 等）。
var phoneCountryPattern = regexp.MustCompile(`^[1-9]\d{0,3}$`)

// normalizePhoneCountry 把空区号按默认区号 86 处理。
// GetUserInfoByPhoneCountry 与 createUserWithPhoneGuard 共用，避免两处各自硬编码 86。
func normalizePhoneCountry(country string) string {
	if country == "" {
		return defaultPhoneCountry
	}
	return country
}

// GetUserInfoByPhoneCountry 按 (区号, 手机号) 查用户（规格 §6.6）。
// country == "" 按默认区号 86 处理，兼容未带区号的旧调用与存量数据。
func (w *Website) GetUserInfoByPhoneCountry(country, phone string) (*model.User, error) {
	country = normalizePhoneCountry(country)
	return w.GetUserByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`phone_country` = ? AND `phone` = ?"), country, phone)
	})
}

// createUserWithPhoneGuard 把「查重 + 插入用户」收进同一事务，堵住并发双写（规格 §4.4）。
//
// 依赖 REPEATABLE READ：RR 下 InnoDB 对非唯一二级索引 idx_users_phone 的
// FOR UPDATE 取 next-key / gap lock，即使没命中行也锁住间隙，能挡住并发插同号。
// 若生产库是 READ COMMITTED，这个保证不成立（无间隙锁，两个事务都查不到、都插入），
// 上线前必须核对生产库隔离级别；若是 RC 需另行决策，不得默认已解决。
//
// 三条不可改的约束：
//  1. WHERE 只用 phone 单列——写成双列会用不上 idx_users_phone、退化成锁全表；区号在应用层比对。
//  2. phone == "" 跳过查重——66 行空串若参与 FOR UPDATE 会锁住一大片间隙，把无关注册串行化。
//  3. 仅此函数内持锁；extra 字段、ProcessNewUser、发验证邮件一律留在事务外，不能把 SMTP 圈进事务。
func (w *Website) createUserWithPhoneGuard(user *model.User) error {
	// 规格 §4.4 的代码块默认「调用方已给区号」，但这不是所有调用方的事实：
	// ApiRegisterRequest 虽已新增 PhoneCountry（任务 10），历史注册路径（用户名/
	// 邮箱注册）仍不传，空区号若不规范化，会与库里回填的 86 永远比对不等，
	// 同号可无限重复注册。
	// 规范化发生在比对之前并写回 user，保证 tx.Save 落库的区号与比对所用一致。
	user.PhoneCountry = normalizePhoneCountry(user.PhoneCountry)
	// 与发码事务同源：并发注册同一号码时，FOR UPDATE 的 next-key lock 与插入
	// 也可能互等出 1213。业务错误（查重命中）不是 *mysql.MySQLError，重试助手
	// 会立即原样返回，不会被重试包成通用错误。
	return smsRunTxWithRetry(w.DB, "createUserWithPhoneGuard", func(tx *gorm.DB) error {
		if user.Phone != "" {
			var existing []model.User
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("phone = ?", user.Phone).Find(&existing).Error; err != nil {
				return err
			}
			for _, u := range existing {
				if normalizePhoneCountry(u.PhoneCountry) == user.PhoneCountry {
					return errors.New(w.Tr("TheMobilePhoneNumberHasBeenRegistered"))
				}
			}
		}
		return mapUserEmailUniqueErr(w, SaveUserWithoutIntegral(tx, user).Error)
	})
}

func (w *Website) CheckUserInviteCode(inviteCode string) (*model.User, error) {
	return w.GetUserByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`invite_code` = ?"), inviteCode)
	})
}

func (w *Website) GetUsersInfoByIds(userIds []uint) []*model.User {
	var users []*model.User
	if len(userIds) == 0 {
		return users
	}
	w.DB.Where(dialect.Q(w.DB, "`id` IN(?)"), userIds).Find(&users)

	return users
}

// authorLines 把「每行一条」的作者文本拆成非空行。
//
// 资质与社交账号都存成这种文本（见 model.User.Credentials）：前端是 textarea，
// 库里是纯文本，只有要进 JSON-LD 时才拆成数组。CRLF 也要吃掉——Windows 下
// 粘贴进来的行尾 \r 会带进 sameAs 的 URL，输出成一条带 \r 的假链接。
func authorLines(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	v = strings.ReplaceAll(v, "\r\n", "\n")
	v = strings.ReplaceAll(v, "\r", "\n")
	return nonEmptyStrings(strings.Split(v, "\n"))
}

// normalizeAuthorLines 落库前归一：去空行、裁每行首尾空白，用 \n 重新拼接。
// 返回空串表示「一条都没有」，前端再从空串读回来就是空 textarea。
func normalizeAuthorLines(v string) string {
	return strings.Join(authorLines(v), "\n")
}

func (w *Website) SaveUserInfo(req *request.UserRequest) (*model.User, error) {
	var user *model.User
	var err error
	// 用户名唯一性校验：user_name 是「按用户名登录」的凭据，重名会串号。
	// 创建时重名直接拒绝（调用方自己填的名字，改一下就行）；
	// 第三方自动注册不经过这里，那条路径用 uniqueUserName 加后缀而不是拒绝。
	req.UserName = strings.TrimSpace(req.UserName)
	if req.Id > 0 {
		user, err = w.GetUserInfoById(req.Id)
		if err != nil {
			// 用户不存在
			return nil, err
		}
		// 改名也不能撞上别人（与 UpdateUserInfo 同一口径）；开启「邮箱唯一登录」后允许重名。
		if req.UserName != "" && !w.PluginUser.EmailUniqueLogin && w.userNameTaken(req.UserName, user.Id) {
			return nil, errors.New(w.Tr("TheUsernameHasBeenRegistered"))
		}
	} else {
		if req.UserName == "" {
			return nil, errors.New(w.Tr("PleaseEnterUsername"))
		}
		if !w.PluginUser.EmailUniqueLogin && w.userNameTaken(req.UserName, 0) {
			return nil, errors.New(w.Tr("TheUsernameHasBeenRegistered"))
		}
		user = &model.User{}
	}
	oldGroupId := user.GroupId
	oldPhone, oldPhoneCountry := user.Phone, user.PhoneCountry
	oldEmail := user.Email
	oldEmailVerified := user.EmailVerified

	// 指针字段的归一：nil 表示调用方没提这个字段，保持库里原值；
	// UpdateAll（表单全量提交）时才把「没提」当成「清空」。
	// 不能再用 `req.X != ""` / `req.X > 0` 判断——那会把「显式传空/传 0」也当成没传。
	// job_title 会原样进 JSON-LD 的 author.jobTitle，先裁掉表单带来的首尾空格。
	if req.JobTitle != nil {
		v := strings.TrimSpace(*req.JobTitle)
		req.JobTitle = &v
	}
	// 资质与社交账号是「每行一条」的文本，直接进 JSON-LD 的 hasCredential / sameAs：
	// 不归一的话空行会变成一条空的资质、行尾 \r 会带进 URL，结构化数据里就是脏数据，
	// 而且校验器只会报「无效值」不会告诉你是哪一行。
	if req.Credentials != nil {
		v := normalizeAuthorLines(*req.Credentials)
		req.Credentials = &v
	}
	if req.SocialProfiles != nil {
		v := normalizeAuthorLines(*req.SocialProfiles)
		req.SocialProfiles = &v
	}
	if req.Remark != nil {
		v := strings.TrimSpace(*req.Remark)
		req.Remark = &v
	}
	// 手机区号（国家/地区码）：允许调用方带 + 号，落库只存纯数字；
	// 格式与短信模块 NormalizePhone 共用同一规则（1-4 位数字、不以 0 开头），
	// 否则存进去的脏值会让短信登录/发码整条链路报错。
	if req.PhoneCountry != nil {
		v := strings.TrimPrefix(strings.TrimSpace(*req.PhoneCountry), "+")
		if v != "" && !phoneCountryPattern.MatchString(v) {
			return nil, errors.New(w.Tr("IncorrectMobilePhoneNumber"))
		}
		req.PhoneCountry = &v
	}
	if req.UpdateAll || req.UserName != "" {
		user.UserName = req.UserName
	}
	library.Assign(&user.RealName, req.RealName, req.UpdateAll)
	library.Assign(&user.FirstName, req.FirstName, req.UpdateAll)
	library.Assign(&user.LastName, req.LastName, req.UpdateAll)
	library.Assign(&user.Introduce, req.Introduce, req.UpdateAll)
	library.Assign(&user.JobTitle, req.JobTitle, req.UpdateAll)
	library.Assign(&user.Credentials, req.Credentials, req.UpdateAll)
	library.Assign(&user.SocialProfiles, req.SocialProfiles, req.UpdateAll)
	library.Assign(&user.Remark, req.Remark, req.UpdateAll)
	library.Assign(&user.Phone, req.Phone, req.UpdateAll)
	library.Assign(&user.PhoneCountry, req.PhoneCountry, req.UpdateAll)
	// 空区号（含全量表单清空、新用户未传）统一回落 86，与列默认值一致。
	user.PhoneCountry = normalizePhoneCountry(strings.TrimSpace(user.PhoneCountry))
	// 后台改了手机号或区号：原来的验证状态失效，必须重新经短信验证码验证。
	// 未改号码时保留原状态（管理员只改备注/用户组不应把已验证号码打回未验证）。
	if user.Phone != oldPhone || user.PhoneCountry != normalizePhoneCountry(oldPhoneCountry) {
		user.PhoneVerified = false
	}
	library.Assign(&user.Email, req.Email, req.UpdateAll)
	// 管理员改了邮箱：原已验证状态不能继承，必须由用户重新验证新邮箱归属。
	// 未改邮箱时保留原状态（管理员只改备注/用户组不应把已验证邮箱打回未验证）。
	if user.Email != oldEmail {
		user.EmailVerified = false
	} else {
		user.EmailVerified = oldEmailVerified
	}
	library.Assign(&user.InviteCode, req.InviteCode, req.UpdateAll)
	library.Assign(&user.Birthday, req.Birthday, req.UpdateAll)
	if req.AvatarURL != nil {
		user.AvatarURL = strings.TrimPrefix(*req.AvatarURL, w.PluginStorage.StorageUrl)
	} else if req.UpdateAll {
		user.AvatarURL = ""
	}
	library.Assign(&user.IsRetailer, req.IsRetailer, req.UpdateAll)
	library.Assign(&user.ParentId, req.ParentId, req.UpdateAll)
	library.Assign(&user.ExpireTime, req.ExpireTime, req.UpdateAll)
	// Status 的 0=待审核、-1=禁用 都是合法业务值，必须走指针才能写进去。
	library.Assign(&user.Status, req.Status, req.UpdateAll)
	library.Assign(&user.GroupId, req.GroupId, req.UpdateAll)
	// 用户组为空时落到默认组（原来是只挂在 GroupId>0 / Status>0 分支里，
	// 现在统一在末尾校正，语义不变但不会再漏）。
	if user.GroupId == 0 {
		user.GroupId = w.PluginUser.DefaultGroupId
	}

	req.Password = strings.TrimSpace(req.Password)
	if req.Password != "" {
		user.EncryptPassword(req.Password)
	}

	// 积分只能走 ChangeUserIntegral / FreezeUserIntegral 记账入口：Omit("integral", "frozen_integral")
	// 防止整行保存用请求开始时的旧值覆盖并发调整后的积分/冻结积分（新建用户则由列默认值 0 落库）。
	err = SaveUserWithoutIntegral(w.DB, user).Error
	if err != nil {
		return nil, mapUserEmailUniqueErr(w, err)
	}
	if req.Id == 0 {
		w.ProcessNewUser(user)
	}
	// 判断订阅
	// 用合并后的 user.Email 而不是 req.Email：PATCH 时 req.Email 是 nil。
	if user.Email != "" {
		subscriber, err2 := w.GetSubscriberByEmail(user.Email)
		if err2 == nil {
			// 添加订阅
			w.DB.Model(&model.Subscriber{}).Where("id = ?", subscriber.Id).UpdateColumn("user_id", int64(user.Id))
		}
	}
	//extra
	extraFields := map[string]interface{}{}
	if len(w.PluginUser.Fields) > 0 {
		for _, v := range w.PluginUser.Fields {
			if req.Extra[v.FieldName] != nil {
				extraValue, ok := req.Extra[v.FieldName].(map[string]interface{})
				if ok {
					if v.Type == config.CustomFieldTypeCheckbox {
						//只有这个类型的数据是数组,数组转成,分隔字符串
						if val, ok := extraValue["value"].([]interface{}); ok {
							var val2 []string
							for _, v2 := range val {
								v2s, _ := v2.(string)
								val2 = append(val2, v2s)
							}
							extraFields[v.FieldName] = strings.Join(val2, ",")
						} else if val, ok := extraValue["value"].([]string); ok {
							extraFields[v.FieldName] = strings.Join(val, ",")
						} else if extraValue["value"] != nil {
							extraFields[v.FieldName] = extraValue["value"]
						}
					} else if v.Type == config.CustomFieldTypeNumber || v.Type == config.CustomFieldTypeCategory {
						//只有这个类型的数据是数字，转成数字
						extraFields[v.FieldName], _ = strconv.ParseInt(fmt.Sprint(extraValue["value"]), 10, 64)
					} else if v.Type == config.CustomFieldTypeTexts {
						// 条目可能带自己的 type：先校验，再规整后存 JSON。
						if err := w.ValidateCustomFieldTexts(extraValue["value"], v); err != nil {
							return nil, err
						}
						extraFields[v.FieldName] = w.StringifyCustomFieldTexts(extraValue["value"])
					} else if v.Type == config.CustomFieldTypeImages || v.Type == config.CustomFieldTypeArchive {
						// 存 json
						if val, ok := extraValue["value"].([]interface{}); ok {
							for j, v2 := range val {
								v2s, ok2 := v2.(string)
								if ok2 {
									val[j] = w.ReplaceContentUrl(v2s, false)
								}
							}
							buf, _ := json.Marshal(val)
							extraFields[v.FieldName] = string(buf)
						}
					} else if v.Type == config.CustomFieldTypeTimeline {
						// 存 json
						buf, _ := json.Marshal(extraValue["value"])
						extraFields[v.FieldName] = string(buf)
					} else {
						value, ok := extraValue["value"].(string)
						if ok {
							if v.Type == config.CustomFieldTypeImage || v.Type == config.CustomFieldTypeFile || v.Type == config.CustomFieldTypeEditor {
								extraFields[v.FieldName] = w.ReplaceContentUrl(value, false)
							} else {
								extraFields[v.FieldName] = extraValue["value"]
							}
						} else {
							extraFields[v.FieldName] = extraValue["value"]
						}
					}
				}
			} else {
				// 自定义字段没出现在请求里：只有全量提交才按空值补齐。
				// PATCH（AI/MCP 改一个手机号）不能顺手把其它自定义字段清空。
				if req.UpdateAll {
					if v.Type == config.CustomFieldTypeNumber {
						//只有这个类型的数据是数字，转成数字
						extraFields[v.FieldName] = 0
					} else {
						extraFields[v.FieldName] = ""
					}
				}
			}
		}
	}

	//extra
	if len(extraFields) > 0 {
		//入库
		w.DB.Model(model.User{}).Where(dialect.Q(w.DB, "`id` = ?"), user.Id).Updates(extraFields)
	}

	// 发送用户组变更邮件
	if oldGroupId > 0 && oldGroupId != user.GroupId {
		oldGroup, err := w.GetUserGroupInfo(oldGroupId)
		if err == nil {
			newGroup, _ := w.GetUserGroupInfo(user.GroupId)
			user.Group = newGroup
			w.SendUserGroupChangeEmail(user, oldGroup)
		}
	}

	return user, err
}

// ── 用户名唯一性（2026-10-27）────────────────────────────────────────────
//
// user_name 不只是展示名：LoginViaPassword 有一条「按 user_name 登录」的分支，
// 两个同名账号会让人登进别人那里。所以：
//   - 后台/AI 创建（SaveUserInfo，用户名由调用方自选）→ 重名直接拒绝，不改写；
//   - 第三方自动注册（Google/公众号/小程序，用户名取自平台昵称，用户无法自选）
//     → 先查重，重复时追加数字后缀：张三、张三2、张三3……
//
// 之所以两条路径策略不同：前者用户能改，报错让他换一个就行；后者他改不了昵称，
// 拒绝注册等于把第三方登录整个堵死。
const (
	// userNameMaxLen 与 model.User.UserName 的 varchar(64) 对齐。
	// 后缀最多 4 位（2..9999），所以 base 压到 60 个字符即可保证总长不越界。
	userNameMaxLen = 60
	// defaultThirdPartyUserName 是平台没给昵称时的兜底名。
	// 允许空用户名会让「按用户名登录」命中任意一条空名记录，必须堵掉。
	defaultThirdPartyUserName = "用户"
)

// truncateRunes 按字符（不是字节）截断，避免切裂多字节字符。
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// nextUniqueUserName 生成不冲突的用户名。taken 判定「该名字已被占用」。
// 抽成纯函数是为了让后缀规则能脱库测试。
func nextUniqueUserName(base string, taken func(string) bool) string {
	base = strings.TrimSpace(base)
	if base == "" {
		base = defaultThirdPartyUserName
	}
	base = truncateRunes(base, userNameMaxLen)
	if !taken(base) {
		return base
	}
	for i := 2; i <= 9999; i++ {
		candidate := base + strconv.Itoa(i)
		if !taken(candidate) {
			return candidate
		}
	}
	// 极端兜底：base 的 9999 个后缀都被占。纳秒时间戳定长 19 位，
	// 先把 base 压到 41 字符再拼，保证总长不超过 60。
	return truncateRunes(base, userNameMaxLen-19) + strconv.FormatInt(time.Now().UnixNano(), 10)
}

// userNameTaken 判断用户名是否已被占用；excludeId > 0 时排除自身（更新场景）。
func (w *Website) userNameTaken(userName string, excludeId uint) bool {
	tx := w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`user_name` = ?"), userName)
	if excludeId > 0 {
		tx = tx.Where(dialect.Q(tx, "`id` <> ?"), excludeId)
	}
	var count int64
	tx.Count(&count)
	return count > 0
}

// uniqueUserName 供第三方自动注册使用：重名时加数字后缀而不是拒绝。
func (w *Website) uniqueUserName(base string, excludeId uint) string {
	return nextUniqueUserName(base, func(candidate string) bool {
		return w.userNameTaken(candidate, excludeId)
	})
}

func (w *Website) DeleteUserInfo(userId uint) error {
	var user model.User
	err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), userId).Take(&user).Error

	if err != nil {
		return err
	}

	err = w.DB.Delete(&user).Error

	return err
}

func (w *Website) UpdateUserBalance(req *request.ApiUserBalanceRequest) error {
	var user model.User
	err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.UserId).Take(&user).Error

	if err != nil {
		return err
	}

	tx := w.DB.Begin()
	//生成用户支付记录
	err = tx.Model(user).Where("id = ?", user.Id).UpdateColumn("balance", gorm.Expr(dialect.Q(tx, "`balance` + ?"), req.Amount)).Error
	if err != nil {
		tx.Rollback()
		return err
	}
	var userBalance int64
	tx.Model(&model.User{}).Where(dialect.Q(tx, "`id` = ?"), req.UserId).Pluck("balance", &userBalance)
	//状态更改了，增加一条记录到用户
	finance := model.Finance{
		UserId:      req.UserId,
		Direction:   config.FinanceIncome,
		Amount:      req.Amount,
		AfterAmount: userBalance,
		Action:      config.FinanceActionCharge,
		Remark:      req.Remark,
		Status:      1,
	}
	err = tx.Create(&finance).Error
	if err != nil {
		tx.Rollback()

		return err
	}
	tx.Commit()

	return nil
}

func (w *Website) GetUserGroups() []*model.UserGroup {
	var groups []*model.UserGroup

	w.DB.Order("level asc,id asc").Find(&groups)
	// 后台用户组列表就是编辑弹窗的数据源，授权栏目必须一起带出来才能回显。
	w.AttachUserGroupPublishCategories(groups...)

	return groups
}

func (w *Website) GetUserGroupInfo(groupId uint) (*model.UserGroup, error) {
	var group model.UserGroup

	err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), groupId).Take(&group).Error

	if err != nil {
		return nil, err
	}

	return &group, nil
}

func (w *Website) GetUserGroupInfoByLevel(level int) (*model.UserGroup, error) {
	var group model.UserGroup

	err := w.DB.Where(dialect.Q(w.DB, "`level` = ?"), level).Take(&group).Error

	if err != nil {
		return nil, err
	}

	return &group, nil
}

func (w *Website) SaveUserGroupInfo(req *request.UserGroupRequest) (*model.UserGroup, error) {
	// 这里原来是「用请求字段拼一个新对象再 Save」，GORM 的 Save 会写全列，
	// 于是没传的 Level/Price/Description 被清成零值，Status 更是硬编码成 1
	// ——用户组只要保存过一次就再也停不掉。改成先读库再按指针合并。
	var group *model.UserGroup
	if req.Id > 0 {
		exist, err := w.GetUserGroupInfo(req.Id)
		if err != nil {
			// 不存在
			return nil, err
		}
		group = exist
	} else {
		group = &model.UserGroup{Status: 1}
	}
	library.Assign(&group.Title, req.Title, req.UpdateAll)
	library.Assign(&group.Description, req.Description, req.UpdateAll)
	if req.Level != nil {
		group.Level = *req.Level
	} else if req.UpdateAll {
		group.Level = 0
	}
	if req.Price != nil {
		group.Price = *req.Price
	} else if req.UpdateAll {
		group.Price = 0
	}
	// Status 的 0 是「停用」，是合法值，不能用 >0 判断。
	if req.Status != nil {
		group.Status = *req.Status
	}
	if req.Setting != nil {
		group.Setting = *req.Setting
	}

	// 可投稿栏目（关系表 user_group_categories）：
	//   nil      —— 不动现有授权（PATCH / AI 调用）
	//   空数组    —— 清空授权，该用户组从此不能在前台投稿
	//   非空数组  —— 全量替换
	// 先校验再落库：栏目非法时连 user_groups 那一行都不该被改。
	var publishCategoryIds []uint
	if req.PublishCategoryIds != nil {
		publishCategoryIds = NormalizePublishCategoryIds(*req.PublishCategoryIds)
		if err := w.validatePublishCategories(publishCategoryIds); err != nil {
			return nil, err
		}
	}

	err := w.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(group).Error; err != nil {
			return err
		}
		if req.PublishCategoryIds != nil {
			return w.replaceUserGroupPublishCategories(tx, group.Id, publishCategoryIds)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// 回填授权，保存接口直接把 group 返回给前端，前端据此确认落库结果。
	if req.PublishCategoryIds != nil {
		group.PublishCategoryIds = publishCategoryIds
	} else {
		group.PublishCategoryIds = w.GetUserGroupPublishCategoryIds(group.Id)
	}

	return group, nil
}

func (w *Website) GetUserWechatByOpenid(openid string) (*model.UserWechat, error) {
	var userWechat model.UserWechat
	if err := w.DB.Where(dialect.Q(w.DB, "`openid` = ?"), openid).First(&userWechat).Error; err != nil {
		return nil, err
	}

	return &userWechat, nil
}

func (w *Website) GetUserByUnionId(unionId string) (*model.User, error) {
	var userWechat model.UserWechat
	if err := w.DB.Where(dialect.Q(w.DB, "`union_id` = ? AND user_id > 0"), unionId).First(&userWechat).Error; err != nil {
		return nil, err
	}

	user, err := w.GetUserInfoById(userWechat.UserId)
	if err != nil {
		return nil, err
	}
	return user, nil
}

func (w *Website) GetUserWechatByUserId(userId uint) (*model.UserWechat, error) {
	var userWechat model.UserWechat
	if err := w.DB.Where(dialect.Q(w.DB, "`user_id` = ?"), userId).First(&userWechat).Error; err != nil {
		return nil, err
	}

	return &userWechat, nil
}

func (w *Website) DeleteUserGroup(groupId uint) error {
	var group model.UserGroup
	err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), groupId).Take(&group).Error

	if err != nil {
		return err
	}

	err = w.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&group).Error; err != nil {
			return err
		}
		// 授权关系跟着用户组一起消失，别留孤儿行（重新建组时会拿到旧授权）。
		return tx.Where(dialect.Q(tx, "`group_id` = ?"), groupId).Delete(&model.UserGroupCategory{}).Error
	})

	return err
}

func (w *Website) RegisterUser(req *request.ApiRegisterRequest) (*model.User, error) {
	if req.UserName == "" || req.Password == "" {
		return nil, errors.New(w.Tr("PleaseFillInTheUsernameAndPasswordCorrectly"))
	}
	if len(req.Password) < 6 {
		return nil, errors.New(w.Tr("PleaseEnterAPasswordOfMoreThan6Digits"))
	}
	// 邮箱查重与落库统一口径：去空格 + 小写，避免同一邮箱的不同写法绕过唯一性。
	req.Email = normalizeEmail(req.Email)
	template, tplExist := w.GetEmailTemplateInfo("register")
	// #11/#19：开启“邮箱唯一登录”时，允许用户名重复，邮箱作为唯一标识。
	if w.PluginUser.EmailUniqueLogin {
		if req.Email == "" || !w.VerifyEmailFormat(req.Email) {
			return nil, errors.New(w.Tr("IncorrectEmail"))
		}
	} else {
		exist, err := w.GetUserInfoByUserName(req.UserName)
		if err == nil {
			// 回收站里的账号也占用用户名，禁止「删掉再注册」绕过唯一性。
			if exist.RecycledAt > 0 {
				return nil, errors.New(w.Tr("TheUsernameHasBeenRegistered"))
			}
			// 邮箱已存在，如果还没验证，则发送验证邮件
			if !exist.EmailVerified && tplExist && template.Open {
				_ = w.SendVerifyEmail(exist, "verify")
				return exist, nil
			}
			return nil, errors.New(w.Tr("TheUsernameHasBeenRegistered"))
		}
	}
	// 老正则 VerifyCellphoneFormat 只服务于历史邮箱/密码注册路径（宽匹配中国号），
	// 会误拒国际本地号。短信登录自动注册（LoginViaSms）已由 sms.NormalizePhone
	// 按规格 §6.2 六道闸门严格校验，并以 PhoneNormalized=true 标记，故此处跳过
	// 老正则（R85）。该标记是 json:"-" 内部字段，前台无法伪造。
	if req.Phone != "" && !req.PhoneNormalized {
		if !w.VerifyCellphoneFormat(req.Phone) {
			return nil, errors.New(w.Tr("IncorrectMobilePhoneNumber"))
		}
		// 手机号查重不再在这里裸读：收进 createUserWithPhoneGuard 的事务内（规格 §4.4）。
	}
	if req.Email != "" {
		if !w.VerifyEmailFormat(req.Email) {
			return nil, errors.New(w.Tr("IncorrectEmail"))
		}
		exist, err := w.GetUserInfoByEmail(req.Email)
		if err == nil {
			// 回收站里的账号同样占用邮箱：不能注册，也不能给它补发验证邮件。
			if exist.RecycledAt > 0 {
				return nil, errors.New(w.Tr("TheEmailHasBeenRegistered"))
			}
			// 邮箱已存在，如果还没验证，则发送验证邮件
			if !exist.EmailVerified && tplExist && template.Open {
				_ = w.SendVerifyEmail(exist, "verify")
				return exist, nil
			}
			return nil, errors.New(w.Tr("TheEmailHasBeenRegistered"))
		}
	}
	if req.Phone == "" && req.Email == "" {
		return nil, errors.New(w.Tr("FillInAtLeastOneOfTheEmailAndMobilePhoneNumber"))
	}

	// R86：把 req.PhoneCountry 写进 model.User，让 createUserWithPhoneGuard 在事务内
	// 用真实区号比对/落库，而不是留空回落 86。空值路径（邮箱注册）由 GORM
	// default:'86' + R55 规范化保持既有行为一字不变。
	user := model.User{
		UserName:           req.UserName,
		RealName:           req.RealName,
		AvatarURL:          req.AvatarURL,
		ParentId:           req.InviteId,
		FirstName:          req.FirstName,
		LastName:           req.LastName,
		Birthday:           req.Birthday,
		Introduce:          req.Introduce,
		Phone:              req.Phone,
		PhoneCountry:       req.PhoneCountry,
		PhoneVerified:      req.PhoneVerified && req.Phone != "",
		Email:              req.Email,
		GroupId:            w.PluginUser.DefaultGroupId,
		Status:             w.PluginUser.GetDefaultStatus(),
		AgreedTermsAt:      req.AgreedTermsAt,
		AgreedTermsVersion: req.AgreedTermsVersion,
	}
	user.AvatarURL = strings.TrimPrefix(user.AvatarURL, w.PluginStorage.StorageUrl)
	req.Password = strings.TrimSpace(req.Password)
	user.EncryptPassword(req.Password)
	if err := w.createUserWithPhoneGuard(&user); err != nil {
		return nil, err
	}

	//extra
	extraFields := map[string]interface{}{}
	if len(w.PluginUser.Fields) > 0 {
		for _, v := range w.PluginUser.Fields {
			if req.Extra[v.FieldName] != nil {
				extraValue, ok := req.Extra[v.FieldName]
				if ok {
					if v.Type == config.CustomFieldTypeCheckbox {
						//只有这个类型的数据是数组,数组转成,分隔字符串
						if val, ok := extraValue.([]interface{}); ok {
							var val2 []string
							for _, v2 := range val {
								v2s, _ := v2.(string)
								val2 = append(val2, v2s)
							}
							extraFields[v.FieldName] = strings.Join(val2, ",")
						} else if val, ok := extraValue.([]string); ok {
							extraFields[v.FieldName] = strings.Join(val, ",")
						} else if extraValue != nil {
							extraFields[v.FieldName] = extraValue
						}
					} else if v.Type == config.CustomFieldTypeNumber || v.Type == config.CustomFieldTypeCategory {
						//只有这个类型的数据是数字，转成数字
						extraFields[v.FieldName], _ = strconv.ParseInt(fmt.Sprint(extraValue), 10, 64)
					} else if v.Type == config.CustomFieldTypeTexts {
						// 条目可能带自己的 type：先校验，再规整后存 JSON。
						if err := w.ValidateCustomFieldTexts(extraValue, v); err != nil {
							return nil, err
						}
						extraFields[v.FieldName] = w.StringifyCustomFieldTexts(extraValue)
					} else if v.Type == config.CustomFieldTypeImages || v.Type == config.CustomFieldTypeArchive {
						// 存 json
						if val, ok := extraValue.([]interface{}); ok {
							for j, v2 := range val {
								v2s, ok2 := v2.(string)
								if ok2 {
									val[j] = w.ReplaceContentUrl(v2s, false)
								}
							}
							buf, _ := json.Marshal(val)
							extraFields[v.FieldName] = string(buf)
						}
					} else if v.Type == config.CustomFieldTypeTimeline {
						// 存 json
						buf, _ := json.Marshal(extraValue)
						extraFields[v.FieldName] = string(buf)
					} else {
						value, ok := extraValue.(string)
						if ok {
							if v.Type == config.CustomFieldTypeImage || v.Type == config.CustomFieldTypeFile || v.Type == config.CustomFieldTypeEditor {
								extraFields[v.FieldName] = w.ReplaceContentUrl(value, false)
							} else {
								extraFields[v.FieldName] = extraValue
							}
						} else {
							extraFields[v.FieldName] = extraValue
						}
					}
				}
			} else {
				if v.Type == config.CustomFieldTypeNumber || v.Type == config.CustomFieldTypeCategory {
					//只有这个类型的数据是数字，转成数字
					extraFields[v.FieldName] = 0
				} else {
					extraFields[v.FieldName] = ""
				}
			}
		}
	}

	//extra
	if len(extraFields) > 0 {
		//入库
		w.DB.Model(model.User{}).Where(dialect.Q(w.DB, "`id` = ?"), user.Id).Updates(extraFields)
	}

	w.ProcessNewUser(&user)

	if tplExist && template.Open && user.Email != "" {
		_ = w.SendVerifyEmail(&user, "verify")
		return &user, nil
	}
	// #11/#19：开关开启时，未验证邮箱不自动登录。
	if w.PluginUser.RequireEmailVerify && user.Email != "" && !user.EmailVerified {
		return &user, nil
	}

	user.Token = w.GetUserAuthToken(user.Id, true)
	_ = user.LogLogin(w.DB)

	return &user, nil
}

func (w *Website) LoginViaWeapp(req *request.ApiLoginRequest) (*model.User, error) {
	loginRs, err := w.GetWeappClient(false).Login(req.Code)
	if err != nil {
		return nil, err
	}
	//log.Printf("%#v", loginRs)
	if loginRs.OpenID == "" {
		//openid 不在？
		return nil, errors.New(w.Tr("UnableToObtainOpenid"))
	}

	var wecahtUserInfo *weapp.UserInfo
	wecahtUserInfo, err = w.GetWeappClient(false).DecryptUserInfo(loginRs.SessionKey, req.RawData, req.EncryptedData, req.Signature, req.Iv)
	if err != nil {
		wecahtUserInfo = &weapp.UserInfo{
			Avatar:   req.Avatar,
			Gender:   int(req.Gender),
			Country:  req.County,
			City:     req.City,
			Language: "",
			Nickname: req.NickName,
			Province: req.Province,
		}
	}
	// 拿到openid
	userWechat, userErr := w.GetUserWechatByOpenid(loginRs.OpenID)
	var user *model.User
	if userErr != nil {
		//系统没记录，则插入一条记录
		user = &model.User{
			// 昵称来自微信，用户改不了；撞名时加数字后缀而不是拒绝注册。
			UserName:      w.uniqueUserName(wecahtUserInfo.Nickname, 0),
			AvatarURL:     wecahtUserInfo.Avatar,
			ParentId:      req.InviteId,
			GroupId:       w.PluginUser.DefaultGroupId,
			ResetPassword: true,
			Status:        w.PluginUser.GetDefaultStatus(),
		}

		err = SaveUserWithoutIntegral(w.DB, user).Error
		if err != nil {
			return nil, mapUserEmailUniqueErr(w, err)
		}

		userWechat = &model.UserWechat{
			UserId:    user.Id,
			Nickname:  wecahtUserInfo.Nickname,
			AvatarURL: wecahtUserInfo.Avatar,
			Gender:    wecahtUserInfo.Gender,
			Openid:    loginRs.OpenID,
			UnionId:   loginRs.UnionID,
			Platform:  config.PlatformWeapp,
			Status:    1,
		}

		err = w.DB.Save(userWechat).Error
		if err != nil {
			//删掉
			w.DB.Delete(user)
			return nil, err
		}

		w.ProcessNewUser(user)

		go w.DownloadAvatar(userWechat.AvatarURL, user)
	} else {
		user, err = w.GetUserInfoById(userWechat.UserId)
		if err != nil {
			return nil, err
		}
		//更新信息
		if wecahtUserInfo.Nickname != "" && (userWechat.Nickname != wecahtUserInfo.Nickname || userWechat.AvatarURL != wecahtUserInfo.Avatar) {
			user.UserName = w.uniqueUserName(wecahtUserInfo.Nickname, user.Id)
			user.AvatarURL = wecahtUserInfo.Avatar
			err = SaveUserWithoutIntegral(w.DB, user).Error
			if err != nil {
				return nil, mapUserEmailUniqueErr(w, err)
			}

			userWechat.Nickname = wecahtUserInfo.Nickname
			userWechat.AvatarURL = wecahtUserInfo.Avatar
			err = w.DB.Save(userWechat).Error
			if err != nil {
				return nil, err
			}
		}
	}

	user.Token = w.GetUserAuthToken(user.Id, true)
	_ = user.LogLogin(w.DB)

	return user, nil
}

func (w *Website) LoginViaWechat(req *request.ApiLoginRequest) (*model.User, error) {
	openid := library.CodeCache.GetByCode(req.Code, false)
	if openid == "" {
		return nil, errors.New(w.Tr("VerificationCodeIsIncorrect"))
	}
	// auto register
	userWechat, err := w.GetUserWechatByOpenid(openid)
	if err != nil {
		return nil, errors.New(w.Tr("IncompleteUserInfo"))
	}
	var user *model.User
	if userWechat.UserId == 0 {
		user = &model.User{
			// 昵称来自公众号，用户改不了；撞名时加数字后缀而不是拒绝注册。
			UserName:      w.uniqueUserName(userWechat.Nickname, 0),
			AvatarURL:     userWechat.AvatarURL,
			GroupId:       w.PluginUser.DefaultGroupId,
			Password:      "",
			ResetPassword: true,
			Status:        w.PluginUser.GetDefaultStatus(),
		}
		if err := SaveUserWithoutIntegral(w.DB, user).Error; err != nil {
			return nil, mapUserEmailUniqueErr(w, err)
		}
		userWechat.UserId = user.Id
		w.DB.Save(userWechat)

		w.ProcessNewUser(user)
	} else {
		user, err = w.GetUserInfoById(userWechat.UserId)
		if err != nil {
			return nil, errors.New(w.Tr("IncompleteUserInfo"))
		}
	}
	if req.InviteId > 0 && user.ParentId == 0 {
		user.ParentId = req.InviteId
		if err := SaveUserWithoutIntegral(w.DB, user).Error; err != nil {
			return nil, mapUserEmailUniqueErr(w, err)
		}
	}

	user.Token = w.GetUserAuthToken(user.Id, true)
	_ = user.LogLogin(w.DB)

	return user, nil
}

func (w *Website) LoginViaGoogle(req *request.ApiLoginRequest) (*model.User, error) {
	googleCfg := w.GetGoogleAuthConfig(false)
	if googleCfg == nil {
		return nil, errors.New(w.Tr("GoogleAuthDisable"))
	}
	ctx, done := context.WithTimeout(context.Background(), 15*time.Second)
	defer done()
	tok, err := googleCfg.Exchange(ctx, req.Code)
	if err != nil {
		log.Println(err)
		return nil, err
	}
	// 用 REST API 获取用户信息，替代 google.golang.org/api/oauth2/v2
	client := googleCfg.Client(ctx, tok)
	resp, err := client.Get("https://www.googleapis.com/oauth2/v2/userinfo")
	if err != nil {
		log.Println(err)
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		log.Println(err)
		return nil, err
	}
	var googleUser GoogleUser
	if err := json.Unmarshal(body, &googleUser); err != nil {
		log.Println(err)
		return nil, err
	}
	// 直接对接 users 表的 email；与注册共用同一套归一化口径。
	googleUser.Email = normalizeEmail(googleUser.Email)
	user, err := w.GetUserInfoByEmail(googleUser.Email)
	if err != nil {
		// 用户不存在，新建
		user = &model.User{
			Email:         googleUser.Email,
			EmailVerified: googleUser.EmailVerified,
			UserName:      w.uniqueUserName(googleUser.Name, 0),
			AvatarURL:     googleUser.Picture,
			GoogleId:      googleUser.Sub,
			GroupId:       w.PluginUser.DefaultGroupId,
			Password:      "",
			ResetPassword: true,
			Status:        w.PluginUser.GetDefaultStatus(),
		}
		if googleUser.GivenName != "" {
			user.RealName = googleUser.GivenName + " " + googleUser.FamilyName
		}
		if err := SaveUserWithoutIntegral(w.DB, user).Error; err != nil {
			return nil, mapUserEmailUniqueErr(w, err)
		}
		w.ProcessNewUser(user)
	} else {
		user.GoogleId = googleUser.Sub
		if googleUser.Name != "" {
			// 老用户同步昵称时同样可能撞上别人的名字，排除自身后加后缀。
			user.UserName = w.uniqueUserName(googleUser.Name, user.Id)
		}
		if googleUser.GivenName != "" {
			user.RealName = googleUser.GivenName + " " + googleUser.FamilyName
		}
		if user.AvatarURL == "" {
			user.AvatarURL = googleUser.Picture
		}
		if err := SaveUserWithoutIntegral(w.DB, user).Error; err != nil {
			return nil, mapUserEmailUniqueErr(w, err)
		}
	}
	if req.InviteId > 0 && user.ParentId == 0 {
		user.ParentId = req.InviteId
		if err := SaveUserWithoutIntegral(w.DB, user).Error; err != nil {
			return nil, mapUserEmailUniqueErr(w, err)
		}
	}

	user.Token = w.GetUserAuthToken(user.Id, true)
	_ = user.LogLogin(w.DB)

	return user, nil
}

func (w *Website) LoginViaPassword(req *request.ApiLoginRequest) (*model.User, error) {
	var user model.User
	if w.VerifyEmailFormat(req.UserName) {
		//邮箱登录
		err := w.DB.Where("email = ?", req.UserName).First(&user).Error
		if err != nil {
			return nil, err
		}
	} else if w.VerifyCellphoneFormat(req.UserName) {
		//手机号登录
		err := w.DB.Where("phone = ?", req.UserName).First(&user).Error
		if err != nil {
			return nil, err
		}
	} else {
		//用户名登录
		err := w.DB.Where("user_name = ?", req.UserName).First(&user).Error
		if err != nil {
			return nil, err
		}
	}
	//验证密码
	ok := user.CheckPassword(req.Password)
	if !ok {
		return nil, errors.New(w.Tr("WrongPassword"))
	}

	// 密码成本因子升级：旧密码使用低成本因子时自动升级
	cost, _ := bcrypt.Cost([]byte(user.Password))
	if cost < model.BcryptCost {
		user.EncryptPassword(req.Password)
		w.DB.Model(&user).UpdateColumn("password", user.Password)
	}

	user.Token = w.GetUserAuthToken(user.Id, true)
	_ = user.LogLogin(w.DB)
	// 如果要验证邮箱，并且没完成验证，则发送验证邮件
	template, tplExist := w.GetEmailTemplateInfo("register")
	if user.Email != "" && !user.EmailVerified && tplExist && template.Open {
		_ = w.SendVerifyEmail(&user, "verify")
	}
	return &user, nil
}

func (w *Website) VerifyEmailFormat(email string) bool {
	pattern := `\w+([-+.]\w+)*@\w+([-.]\w+)*\.\w+([-.]\w+)*` //匹配电子邮箱
	reg := regexp.MustCompile(pattern)
	return reg.MatchString(email)
}

func (w *Website) VerifyCellphoneFormat(cellphone string) bool {
	pattern := `1[3-9][0-9]{9}` //宽匹配手机号
	reg := regexp.MustCompile(pattern)
	return reg.MatchString(cellphone)
}

func (w *Website) DownloadAvatar(avatarUrl string, userInfo *model.User) {
	if avatarUrl == "" || !strings.HasPrefix(avatarUrl, "http") {
		return
	}

	//生成用户文件
	tmpName := fmt.Sprintf("%010d.jpg", userInfo.Id)
	filePath := fmt.Sprintf("/uploads/avatar/%s/%s/%s", tmpName[:3], tmpName[3:6], tmpName[6:])
	attach, err := w.DownloadRemoteImage(avatarUrl, filePath, 0, "")
	if err != nil {
		return
	}
	//写入完成，更新数据库
	userInfo.AvatarURL = attach.FileLocation
	w.DB.Model(userInfo).UpdateColumn("avatar_url", userInfo.AvatarURL)
}

func (w *Website) GetRetailerMembers(retailerId uint, page, pageSize int) ([]*model.User, int64) {
	var users []*model.User
	var total int64
	offset := (page - 1) * pageSize
	tx := w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`parent_id` = ?"), retailerId)
	tx.Count(&total).Order("id desc").Limit(pageSize).Offset(offset).Find(&users)

	return users, total
}

func (w *Website) UpdateUserRealName(userId uint, realName string) error {
	// 同 SetRetailerInfo：影响 0 行要区分"值没变"和"用户不存在"。
	res := w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`id` = ?"), userId).UpdateColumn("real_name", realName)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := w.GetUserInfoById(userId); err != nil {
			return err
		}
	}
	return nil
}

func (w *Website) SetRetailerInfo(userId uint, isRetailer int) error {
	// 用户不存在时 UpdateColumn 影响 0 行且不报错，端点却回"配置已更新"。
	res := w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`id` = ?"), userId).UpdateColumn("is_retailer", isRetailer)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		if _, err := w.GetUserInfoById(userId); err != nil {
			return err
		}
	}
	return nil
}

func (w *Website) UpdateUserInfo(userId uint, req *request.UserRequest) error {
	user, err := w.GetUserInfoById(userId)
	if err != nil {
		return err
	}

	if req.UserName != "" && !w.PluginUser.EmailUniqueLogin {
		exist, err := w.GetUserInfoByUserName(req.UserName)
		if err == nil && exist.Id != user.Id {
			return errors.New(w.Tr("TheUsernameHasBeenRegistered"))
		}
	}

	// if user.Phone != "" {
	// 	req.Phone = ""
	// }
	// if user.Email != "" {
	// 	req.Email = ""
	// }
	// 手机号在本分支已升级为登录身份（短信登录按 (phone_country, phone) 查用户），
	// 因此「编辑资料」不允许直接改号：登录用户若能把手机号改成别人尚未注册的号码，
	// 该号码的真实主人日后走短信登录时，验证码发到他自己手机上，却会登进攻击者的
	// 账号；同时这个号码的注册也被攻击者永久占用。换绑必须走短信绑定流程
	// （校验旧号 + 新号双验证码），不能靠这里直写。
	//
	// 允许两种无安全影响的写法：原样回传（值未变，前端编辑资料会带上）与传空串
	// 主动解绑。传空串之后区号可以顺带更新（此时已无手机身份）。
	//
	// 语言键：locales 里没有「请通过手机号绑定流程更换」的既有键，本批又不改
	// locales（新增键需同步 9 个语言包，另批处理），故语义借用 SaveFailed。
	if req.Phone != nil {
		newPhone := *req.Phone
		if newPhone != "" && newPhone != user.Phone {
			return errors.New(w.Tr("SaveFailed"))
		}
		user.Phone = newPhone
	}
	if req.PhoneCountry != nil {
		// 空区号与 86 视为同值（兼容未回填的旧数据），避免编辑资料原样回传被误拒。
		if user.Phone != "" && normalizePhoneCountry(*req.PhoneCountry) != normalizePhoneCountry(user.PhoneCountry) {
			return errors.New(w.Tr("SaveFailed"))
		}
		user.PhoneCountry = *req.PhoneCountry
	}
	// 已填写邮箱不允许通过资料接口直接改绑或清空：换绑必须走「发验证码 -> 确认」两步
	// （POST /api/user/email/code、POST /api/user/email/confirm），新邮箱验证通过后
	// email_verified 才会置 true。比较统一用 normalizeEmail 归一化，兼容存量未归一化数据。
	if req.Email != nil {
		email := normalizeEmail(*req.Email)
		if email != normalizeEmail(user.Email) {
			return errors.New(w.Tr("EmailChangeRequiresVerification"))
		}
	}
	if req.UserName != "" {
		user.UserName = req.UserName
	}
	if req.RealName != nil {
		user.RealName = *req.RealName
	}
	if req.FirstName != nil {
		user.FirstName = *req.FirstName
	}
	if req.LastName != nil {
		user.LastName = *req.LastName
	}
	// 姓名是「姓 + 名」拼出来的展示名：只有当调用方真的传了这两项、
	// 且拼完后真实姓名仍为空时才补，不能因为 PATCH 没传就把已有的 RealName 冲掉。
	if req.FirstName != nil && req.LastName != nil && user.RealName == "" {
		user.RealName = *req.FirstName + " " + *req.LastName
	}
	if req.Introduce != nil {
		user.Introduce = *req.Introduce
	}
	if req.JobTitle != nil {
		user.JobTitle = strings.TrimSpace(*req.JobTitle)
	}
	if user.GroupId == 0 {
		user.GroupId = w.PluginUser.DefaultGroupId
	}

	// 同 SaveUserInfo：积分/冻结积分不在资料更新里写，避免整行保存覆盖管理员的积分调整。
	if err := SaveUserWithoutIntegral(w.DB, user).Error; err != nil {
		return mapUserEmailUniqueErr(w, err)
	}

	return nil
}

func (w *Website) CleanUserVip() {
	if w.DB == nil {
		return
	}
	var group model.UserGroup
	err := w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order("level asc").Take(&group).Error
	if err != nil {
		return
	}
	w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`status` = 1 and `group_id` != ? and `expire_time` < ?"), group.Id, time.Now().Unix()).UpdateColumn("group_id", group.Id)
	// todo
}

// GetUserDiscount 获取用户优惠比例， 优先级：用户组优惠比例 > 通过分享链接下单优惠比例
func (w *Website) GetUserDiscount(userId uint, user *model.User) (discount, shippingDiscount int64) {
	if user == nil && userId > 0 {
		user, _ = w.GetUserInfoById(userId)
	}
	if user != nil {
		group, err := w.GetUserGroupInfo(user.GroupId)
		if err == nil {
			if group.Setting.Discount > 0 {
				discount = group.Setting.Discount
			}
			if group.Setting.ShippingDiscount > 0 {
				shippingDiscount = group.Setting.ShippingDiscount
			}
		}
		if user.ParentId > 0 {
			parent, err := w.GetUserInfoById(user.ParentId)
			if err == nil {
				group, err := w.GetUserGroupInfo(parent.GroupId)
				if err == nil {
					if group.Setting.ShareDiscount > 0 && group.Setting.ShareDiscount > discount {
						discount = group.Setting.ShareDiscount
					}
				}
			}
		}
	}

	return discount, shippingDiscount
}

func (w *Website) GetUserFields() []*config.CustomField {
	//这里有默认的设置
	fields := w.PluginUser.Fields

	return fields
}

func (w *Website) MigrateUserTable(fields []*config.CustomField, focus bool) {
	tableName := "users"
	isPG := w.DB != nil && dialect.Of(w.DB).Kind() == dialect.Postgres
	// 根据表单字段，生成数据
	for _, field := range fields {
		field.CheckSetFilter()
		column := field.GetFieldColumn()
		if !w.DB.Migrator().HasColumn(model.User{}, field.FieldName) {
			if isPG {
				// PostgreSQL 不接受 ? 作为标识符占位符，列定义由方言翻译后补列。
				def := strings.TrimPrefix(column, "`"+field.FieldName+"` ")
				_ = dialect.AddColumnIfMissingMySQL(w.DB, tableName, field.FieldName, def)
			} else {
				//创建语句
				w.DB.Exec("ALTER TABLE ? ADD COLUMN ?", clause.Table{Name: tableName}, gorm.Expr(column))
			}
		} else if focus {
			if isPG {
				// PostgreSQL 没有 MODIFY COLUMN：拆出类型后走 ALTER COLUMN ... TYPE。
				if pgType := pgColumnTypeDef(column, field.FieldName); pgType != "" {
					d := dialect.Of(w.DB)
					_ = w.DB.Exec("ALTER TABLE " + d.QuoteIdent(tableName) + " ALTER COLUMN " + d.QuoteIdent(field.FieldName) + " TYPE " + pgType).Error
				}
			} else {
				//更新语句
				w.DB.Exec("ALTER TABLE ? MODIFY COLUMN ?", clause.Table{Name: tableName}, gorm.Expr(column))
			}
		}
	}
}

// pgColumnTypeDef 从 GetFieldColumn 生成的 MySQL 列定义（形如 "`x` varchar(190) DEFAULT NULL"）
// 中提取类型部分并翻译为 PostgreSQL 类型，供 ALTER COLUMN ... TYPE 使用。
func pgColumnTypeDef(column, fieldName string) string {
	def := strings.TrimPrefix(column, "`"+fieldName+"` ")
	upper := strings.ToUpper(def)
	if idx := strings.Index(upper, " DEFAULT "); idx >= 0 {
		def = def[:idx]
	}
	return dialect.TranslateMySQLType(strings.TrimSpace(def))
}

func (w *Website) DeleteUserField(fieldName string) error {
	for i, val := range w.PluginUser.Fields {
		if val.FieldName == fieldName {
			if w.DB.Migrator().HasColumn(model.User{}, val.FieldName) {
				w.DB.Migrator().DropColumn(model.User{}, val.FieldName)
			}

			w.PluginUser.Fields = append(w.PluginUser.Fields[:i], w.PluginUser.Fields[i+1:]...)
			break
		}
	}
	// 回写
	err := w.SaveSettingValue(UserSettingKey, w.PluginUser)
	return err
}

func (w *Website) GetUserExtra(id uint) map[string]*config.CustomField {
	//读取extra
	result := map[string]interface{}{}
	// 从数据库中取出来
	extraFields := map[string]*config.CustomField{}
	var fields []string
	for _, v := range w.PluginUser.Fields {
		fields = append(fields, dialect.Of(w.DB).QuoteIdent(v.FieldName))
	}
	//从数据库中取出来
	if len(fields) > 0 {
		w.DB.Model(model.User{}).Where(dialect.Q(w.DB, "`id` = ?"), id).Select(strings.Join(fields, ",")).Scan(&result)
		//extra的CheckBox的值
		for _, v := range w.PluginUser.Fields {
			value, ok := result[v.FieldName].(string)
			if ok {
				if v.Type == config.CustomFieldTypeImage || v.Type == config.CustomFieldTypeFile || v.Type == config.CustomFieldTypeEditor {
					result[v.FieldName] = w.ReplaceContentUrl(value, true)
				} else if v.Type == config.CustomFieldTypeImages {
					// json 还原
					var images []string
					err := json.Unmarshal([]byte(value), &images)
					if err == nil {
						for i := range images {
							images[i] = w.ReplaceContentUrl(images[i], true)
						}
						result[v.FieldName] = images
					}
				} else if v.Type == config.CustomFieldTypeTexts {
					// 条目可能带自己的 type，解析与规整统一走 FormatCustomFieldTexts
					result[v.FieldName] = w.FormatCustomFieldTexts(value, true)
				} else if v.Type == config.CustomFieldTypeTimeline {
					var val config.TimelineField
					_ = json.Unmarshal([]byte(value), &val)
					result[v.FieldName] = val
				} else if v.Type == config.CustomFieldTypeArchive {
					var arcIds []int64
					err := json.Unmarshal([]byte(value), &arcIds)
					if err == nil {
						result[v.FieldName] = arcIds
					}
				} else if v.Type == config.CustomFieldTypeCategory || v.Type == config.CustomFieldTypeNumber {
					result[v.FieldName], _ = strconv.ParseInt(value, 10, 64)
				}
			}
			extraFields[v.FieldName] = &config.CustomField{
				Name:        v.Name,
				Value:       result[v.FieldName],
				Default:     v.Content,
				FollowLevel: v.FollowLevel,
				Type:        v.Type,
				FieldName:   v.FieldName,
			}
		}
	}

	return extraFields
}

func (w *Website) GetUserAuthToken(userId uint, remember bool) string {
	// 默认24小时
	t := time.Now().Add(24 * time.Hour)
	// 记住会记住30天
	if remember {
		t = t.AddDate(0, 0, 29)
	}
	jwtToken := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"userId": fmt.Sprint(userId),
		"t":      fmt.Sprint(t.Unix()),
	})
	// 获取签名字符串
	tokenString, err := jwtToken.SignedString([]byte(w.TokenSecret + "-user-token"))
	if err != nil {
		return ""
	}

	return tokenString
}

func (w *Website) UploadUserAvatar(userId uint, file multipart.File) (avatarUrl string, err error) {
	var fileName string
	img, imgType, err := image.Decode(file)
	if err != nil {
		file.Seek(0, 0)
		img, err = webp.Decode(file)
		imgType = "webp"
		if err != nil {
			return "", errors.New(w.Tr("UnsupportedImageFormat"))
		}
	}
	if imgType == "jpeg" {
		imgType = "jpg"
	}
	if imgType != "jpg" && imgType != "gif" && imgType != "webp" {
		imgType = "png"
	}
	file.Seek(0, 0)
	fileName = "uploads/user/" + strconv.Itoa(int(userId)) + "." + imgType
	// 头像统一处理裁剪成正方形，256*256，并且不加水印
	newImg := library.ThumbnailCrop(256, 256, img, 2)
	buf, _, _ := encodeImage(newImg, imgType, w.Content.Quality)
	// 上传图片
	_, err = w.UploadFile(fileName, bytes.NewReader(buf))
	if err != nil {
		return "", err
	}

	// 更新用户头像地址
	w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`id` = ?"), userId).UpdateColumn("avatar_url", fileName)

	// 返回头像地址
	return w.PluginStorage.StorageUrl + "/" + fileName, nil
}

// 处理新用户
func (w *Website) ProcessNewUser(user *model.User) {
	// 记录日志
	_ = w.ShopCountLog.Write(&request.LogStatisticRequest{Action: request.LogActionUser, Type: request.LogTypeUserCreate, Id: int64(user.Id)})

	// 注册赠送积分（幂等，配置为 0 时不发放）
	w.grantRegisterIntegral(user)

	// 同步到brevo
	client := w.BrevoClient("")
	if client != nil {
		_ = client.CreateContact(user)
	}
	// 新用户欢迎邮件
	w.SendWelcomeEmail(user)
}
