package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
)

type User struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	ParentId    uint   `json:"parent_id" gorm:"column:parent_id;type:int(10);unsigned;not null;default:0"`
	UserName    string `json:"user_name" gorm:"column:user_name;type:varchar(64) not null;default:''"`
	UrlToken    string `json:"url_token" gorm:"column:url_token;type:varchar(190) not null;default:'';index"`
	RealName    string `json:"real_name" gorm:"column:real_name;type:varchar(64) not null;default:''"`
	FirstName   string `json:"first_name" gorm:"column:first_name;type:varchar(32) not null;default:''"`
	LastName    string `json:"last_name" gorm:"column:last_name;type:varchar(32) not null;default:''"`
	Birthday    int64  `json:"birthday" gorm:"column:birthday;type:bigint(20);default:0"` // 生日
	AvatarURL   string `json:"avatar_url" gorm:"column:avatar_url;type:varchar(255) not null;default:''"`
	Introduce   string `json:"introduce" gorm:"column:introduce;type:varchar(1000) not null;default:''"` // 介绍
	// Remark 是后台管理员给用户写的备注（用于核对用户），前台不展示、本人不可改。
	// 列本身用 json:"-" 避免登录/注册/前台详情等接口顺带把内部备注吐出去；
	// 后台接口通过 AdminRemark 投影成 JSON 的 remark 字段。
	Remark string `json:"-" gorm:"column:remark;type:varchar(500) not null;default:''"`
	// AdminRemark 只在后台用户接口填充（仅用于 JSON 输出）。
	AdminRemark string `json:"remark,omitempty" gorm:"-"`
	// JobTitle / Credentials / SocialProfiles 三者都进结构化数据的作者节点
	// （author.jobTitle / hasCredential / sameAs），是 E-E-A-T 的资质信号。
	// 后两列存「每行一条」的纯文本而不是 JSON 数组：前端 textarea 直传、
	// 后端零解析、老库空串天然兼容，管理员写错格式也只丢一条而不会整篇保存失败。
	JobTitle       string `json:"job_title" gorm:"column:job_title;type:varchar(64) not null;default:''"`               // 职务，用于结构化数据作者资质
	Credentials    string `json:"credentials" gorm:"column:credentials;type:varchar(500) not null;default:''"`          // 资质，每行一条
	SocialProfiles string `json:"social_profiles" gorm:"column:social_profiles;type:varchar(1000) not null;default:''"` // 社交账号，每行一个 URL
	Email          string `json:"email" gorm:"column:email;type:varchar(100) not null;default:'';index:idx_email"`
	EmailVerified  bool   `json:"email_verified" gorm:"column:email_verified;type:tinyint(1) not null;default:0"`
	Phone          string `json:"phone" gorm:"column:phone;type:varchar(20) not null;default:'';index"`
	// PhoneVerified 记录手机号是否经过短信验证码验证（短信登录自动注册 / 短信注册 / 短信换绑），
	// 后台手动填写的手机号默认未验证。与 email_verified 同口径，供后台用户管理核对。
	PhoneVerified  bool   `json:"phone_verified" gorm:"column:phone_verified;type:tinyint(1) not null;default:0"`
	PhoneCountry   string `json:"phone_country" gorm:"column:phone_country;type:varchar(8);not null;default:'86'"`
	GroupId        uint   `json:"group_id" gorm:"column:group_id;type:int(10) unsigned not null;default:0"`
	GoogleId       string `json:"google_id" gorm:"column:google_id;type:varchar(255) not null;default:''"`
	Password       string `json:"-" gorm:"column:password;type:varchar(255) not null;default:''"`
	ResetPassword  bool   `json:"reset_password" gorm:"column:reset_password;type:tinyint(1) not null;default:0"` // 是否需要重置密码，重置密码可以不用旧密码，因为tauth2登录，没有密码
	Status         int    `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0"`                 // 1 正常，0 待审核，-1 禁止
	IsRetailer     int    `json:"is_retailer" gorm:"column:is_retailer;type:tinyint(1) not null;default:0"`       // 是否是分销员
	Balance        int64  `json:"balance" gorm:"column:balance;type:bigint(20) not null;default:0;comment:'用户余额'"`
	Integral       int64  `json:"integral" gorm:"column:integral;type:int(10) not null;default:0;comment:用户积分"`                 // 用户积分：整数积分，不与余额（分）互换
	FrozenIntegral int64  `json:"frozen_integral" gorm:"column:frozen_integral;type:int(10) not null;default:0;comment:用户冻结积分"` // 用户冻结积分：可用积分 = integral - frozen_integral
	TotalReward    int64  `json:"total_reward" gorm:"column:total_reward;type:bigint(20) not null;default:0;comment:''"`        // 分销员累计收益
	InviteCode     string `json:"invite_code" gorm:"column:invite_code;type:varchar(100) not null;default:'';index:idx_invite_code"`
	LastLogin      int64  `json:"last_login" gorm:"column:last_login;type:bigint(20);default:0"`
	ExpireTime     int64  `json:"expire_time" gorm:"column:expire_time;type:bigint(20);default:0"`
	BrevoId        int64  `json:"brevo_id" gorm:"column:brevo_id;type:bigint(20);defaul:0;index"` // brevo contact's id
	// 是否订阅
	Subscribed bool `json:"subscribed" gorm:"column:subscribed;type:tinyint(1) not null;default:0"`
	// 注册协议同意记录（G#6）：同意时间 Unix 秒（0=未同意/历史用户）与当时协议版本。
	AgreedTermsAt      int64  `json:"agreed_terms_at" gorm:"column:agreed_terms_at;type:bigint(20) not null;default:0"`
	AgreedTermsVersion string `json:"agreed_terms_version" gorm:"column:agreed_terms_version;type:varchar(64) not null;default:''"`
	OrderCount         int64  `json:"order_count" gorm:"column:order_count;type:bigint(20) not null;default:0"`
	// RecycledAt 为回收站软删时间，0 表示未删除。不用 gorm.DeletedAt，
	// 也不叫 deleted_at（迁移清领会删掉所有模型的 deleted_at 列）：
	// 它会给所有查询自动加条件，导致登录/注册查重看不到软删账号，无法「禁重注册」。
	RecycledAt int64 `json:"recycled_at" gorm:"column:recycled_at;type:bigint(20) not null;default:0;index:idx_recycled_at"`

	Extra         map[string]*config.CustomField `json:"extra" gorm:"-"`
	Token         string                         `json:"token" gorm:"-"`
	Group         *UserGroup                     `json:"group" gorm:"-"`
	FullAvatarURL string                         `json:"full_avatar_url" gorm:"-"`
	Link          string                         `json:"link" gorm:"-"`
}

type UserGroup struct {
	Id             uint             `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime    int64            `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime    int64            `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	Title          string           `json:"title" gorm:"column:title;type:varchar(32) not null;default:''"`
	Description    string           `json:"description" gorm:"column:description;type:varchar(1000) not null;default:''"`
	Level          int              `json:"level" gorm:"column:level;type:int(10) not null;default:0"` // group level
	Status         int              `json:"status" gorm:"column:status;type:tinyint(1) not null;default:0"`
	Price          int64            `json:"price" gorm:"column:price;type:bigint(20) not null;default:0"`
	Setting        UserGroupSetting `json:"setting" gorm:"setting;type:text DEFAULT NULL; COMMENT '配置信息'"` //配置
	FavorablePrice int64            `json:"favorable_price" gorm:"-"`

	// PublishCategoryIds 该用户组被授权「前台投稿」的栏目 ID。
	//
	// 不是 user_groups 表的列（`gorm:"-"`），而是关系表 user_group_categories 的投影，
	// 由 Website.AttachUserGroupPublishCategories 在读接口里批量填充。
	// 不做成 Setting 里的 JSON：栏目被删除时要能清理授权、也要能按栏目反查用户组，
	// JSON 列两件都做不到。
	//
	// 空切片 = 该用户组不能在前台投稿（fail closed，产品要求「默认不选中」）。
	PublishCategoryIds []uint `json:"publish_category_ids" gorm:"-"`
}

// UserGroupCategory 用户组 ↔ 可投稿栏目 的授权关系（多对多）。
//
// 与 model.ArchiveCategory 同构：唯一键保证同一对关系不会重复，删除用户组/
// 栏目时按 group_id / category_id 清理。
type UserGroupCategory struct {
	Id         uint `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	GroupId    uint `json:"group_id" gorm:"column:group_id;type:int(10) unsigned not null;default:0;uniqueIndex:uk_group_category,priority:1"`
	CategoryId uint `json:"category_id" gorm:"column:category_id;type:int(10) unsigned not null;default:0;uniqueIndex:uk_group_category,priority:2;index:idx_category_id"`
}

type LoginLog struct {
	Id          uint   `json:"id" gorm:"column:id;type:int(10) unsigned not null AUTO_INCREMENT;primaryKey"`
	CreatedTime int64  `json:"created_time" gorm:"column:created_time;type:bigint(20);autoCreateTime;index:idx_created_time"`
	UpdatedTime int64  `json:"updated_time" gorm:"column:updated_time;type:bigint(20);autoUpdateTime;index:idx_updated_time"`
	UserId      uint   `json:"user_id" gorm:"column:user_id;type:int(10) unsigned not null;default:0;index:idx_user_id"`
	Ip          string `json:"ip" gorm:"column:ip;type:varchar(32) not null;default:''"`
	Status      uint   `json:"status" gorm:"column:status;type:tinyint(1) unsigned not null;default:0"` // 0 = false,1=true
	UserName    string `json:"user_name" gorm:"column:user_name;type:varchar(128) not null;default:''"`
	Password    string `json:"password" gorm:"column:password;type:varchar(128) not null;default:''"`
}

type UserGroupSetting struct {
	//setting
	ShareReward      int64 `json:"share_reward"`      // 用户分享佣金比例（一级）：建议设置1-20
	ParentReward     int64 `json:"parent_reward"`     // 邀请奖励比例（二级）：建议设置1-5
	ShareDiscount    int64 `json:"share_discount"`    // 通过分享链接下单优惠折扣：建议设置90-100
	Discount         int64 `json:"discount"`          // 用户组购买优惠折扣：建议设置90-100
	ShippingDiscount int64 `json:"shipping_discount"` // 用户组运费优惠折扣：建议设置90-100
	ExpireDay        int   `json:"expire_day"`        // 用户组有效天数，365=1年，30=一个月

	ContentNoVerify  bool `json:"content_no_verify"`  // 评论/内容发布是否不需要审核
	ContentNoCaptcha bool `json:"content_no_captcha"` // 评论/内容发布是否不需要验证码
}

// Value implements the driver.Valuer interface.
func (s UserGroupSetting) Value() (driver.Value, error) {
	return json.Marshal(s)
}

// Scan implements the sql.Scanner interface.
func (s *UserGroupSetting) Scan(src interface{}) error {
	switch src := src.(type) {
	case []byte:
		return json.Unmarshal(src, &s)
	case string:
		return json.Unmarshal([]byte(src), &s)
	case nil:
		*s = UserGroupSetting{}
		return nil
	}

	return fmt.Errorf("pq: cannot convert %T", src)
}

func (u *User) BeforeCreate(tx *gorm.DB) (err error) {
	if u.UrlToken == "" {
		u.UrlToken = library.GetPinyin(u.UserName, false)
	}

	return
}

func (u *User) AfterCreate(tx *gorm.DB) (err error) {
	if u.InviteCode == "" {
		id := crc32.ChecksumIEEE([]byte(strconv.Itoa(int(u.Id))))
		result := library.DecimalToAny(int64(id), 36)
		u.InviteCode = result
		tx.Save(u)
	}

	return
}

func (u *User) GetThumb(storageUrl string) string {
	u.FullAvatarURL = u.AvatarURL
	//取第一张
	if u.FullAvatarURL != "" {
		if !strings.HasPrefix(u.FullAvatarURL, "http") && !strings.HasPrefix(u.FullAvatarURL, "//") {
			u.FullAvatarURL = storageUrl + "/" + strings.TrimPrefix(u.FullAvatarURL, "/")
		}
	}

	return u.FullAvatarURL
}

func (u *User) CheckPassword(password string) bool {
	if password == "" {
		return false
	}

	byteHash := []byte(u.Password)
	bytePass := []byte(password)
	err := bcrypt.CompareHashAndPassword(byteHash, bytePass)
	if err != nil {
		return false
	}

	return true
}

func (u *User) EncryptPassword(password string) error {
	if password == "" {
		return errors.New("密码为空")
	}
	pass := []byte(password)
	hash, err := bcrypt.GenerateFromPassword(pass, BcryptCost)
	if err != nil {
		return err
	}

	u.Password = string(hash)

	return nil
}

func (u *User) LogLogin(tx *gorm.DB) error {
	u.LastLogin = time.Now().Unix()
	tx.Model(u).UpdateColumn("last_login", u.LastLogin)

	return nil
}
