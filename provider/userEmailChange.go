package provider

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

const (
	// changeEmailSendInterval 同一用户两次发送改绑验证码的最小间隔（秒）
	changeEmailSendInterval = 60
	// changeEmailMaxAttempts 单个验证码允许的最大错误尝试次数
	changeEmailMaxAttempts = 5
)

var changeEmailState = struct {
	mu       sync.Mutex
	lastSent map[uint]int64
	attempts map[string]int
}{
	lastSent: map[uint]int64{},
	attempts: map[string]int{},
}

func changeEmailCodeKey(userId uint, normalizedEmail string) string {
	return "change_email:" + strconv.FormatUint(uint64(userId), 10) + ":" + normalizedEmail
}

// resetChangeEmailStateForTest 仅测试使用：清空频控与尝试计数。
func resetChangeEmailStateForTest() {
	changeEmailState.mu.Lock()
	defer changeEmailState.mu.Unlock()
	changeEmailState.lastSent = map[uint]int64{}
	changeEmailState.attempts = map[string]int{}
}

// SendChangeEmailCode 向新邮箱发送改绑验证码（登录态）。已填写邮箱不允许清空，仅允许换绑。
func (w *Website) SendChangeEmailCode(userId uint, rawEmail string) error {
	if w == nil || w.DB == nil {
		return errors.New("database is not initialized")
	}
	user, err := w.GetUserInfoById(userId)
	if err != nil || user == nil {
		return errors.New(w.Tr("PleaseLogIn"))
	}
	email := normalizeEmail(rawEmail)
	if email == "" || !w.VerifyEmailFormat(email) {
		return errors.New(w.Tr("IncorrectEmail"))
	}
	if email == normalizeEmail(user.Email) {
		return errors.New(w.Tr("TheEmailIsSameAsCurrent"))
	}
	if exist, e := w.GetUserInfoByEmail(email); e == nil && exist != nil && exist.Id != user.Id {
		return errors.New(w.Tr("TheEmailHasBeenRegistered"))
	}
	template, exist := w.GetEmailTemplateInfo("register")
	if !exist || !template.Open {
		return errors.New(w.Tr("TemplateDoesNotExist"))
	}

	now := time.Now().Unix()
	changeEmailState.mu.Lock()
	if last := changeEmailState.lastSent[userId]; last > 0 && now-last < changeEmailSendInterval {
		changeEmailState.mu.Unlock()
		return errors.New(w.Tr("TooManyRequests"))
	}
	changeEmailState.lastSent[userId] = now
	changeEmailState.mu.Unlock()

	key := changeEmailCodeKey(userId, email)
	verifyCode := library.CodeCache.Generate(key)
	data := map[string]interface{}{
		"website": w,
		"user":    user,
		"code":    verifyCode,
		"url":     w.System.BaseUrl,
	}
	rendered, err := w.RenderEmailTemplate(template, data)
	if err != nil {
		library.CodeCache.Delete(key)
		changeEmailState.mu.Lock()
		if changeEmailState.lastSent[userId] == now {
			delete(changeEmailState.lastSent, userId)
		}
		changeEmailState.mu.Unlock()
		return err
	}
	if err := w.SendMail(rendered.Subject, rendered.Content, nil, email); err != nil {
		library.CodeCache.Delete(key)
		changeEmailState.mu.Lock()
		if changeEmailState.lastSent[userId] == now {
			delete(changeEmailState.lastSent, userId)
		}
		changeEmailState.mu.Unlock()
		return err
	}
	changeEmailState.mu.Lock()
	delete(changeEmailState.attempts, key)
	changeEmailState.mu.Unlock()
	return nil
}

// ConfirmChangeEmail 校验改绑邮箱验证码并写库：email=新邮箱、email_verified=true。
func (w *Website) ConfirmChangeEmail(userId uint, rawEmail, rawCode string) (*model.User, error) {
	if w == nil || w.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	email := normalizeEmail(rawEmail)
	if email == "" || !w.VerifyEmailFormat(email) {
		return nil, errors.New(w.Tr("IncorrectEmail"))
	}
	code := strings.TrimSpace(rawCode)
	if code == "" {
		return nil, errors.New(w.Tr("VerificationCodeIsIncorrect"))
	}
	key := changeEmailCodeKey(userId, email)

	changeEmailState.mu.Lock()
	attempts := changeEmailState.attempts[key]
	if attempts >= changeEmailMaxAttempts {
		delete(changeEmailState.attempts, key)
		changeEmailState.mu.Unlock()
		library.CodeCache.Delete(key)
		return nil, errors.New(w.Tr("VerificationCodeIsIncorrect"))
	}
	changeEmailState.mu.Unlock()

	expected := library.CodeCache.Get(key, false)
	if expected == "" || expected != code {
		changeEmailState.mu.Lock()
		changeEmailState.attempts[key]++
		reached := changeEmailState.attempts[key] >= changeEmailMaxAttempts
		if reached {
			delete(changeEmailState.attempts, key)
		}
		changeEmailState.mu.Unlock()
		if reached || expected == "" {
			// 尝试次数耗尽或验证码已过期/不存在：清除缓存，要求重新发码
			library.CodeCache.Delete(key)
		}
		return nil, errors.New(w.Tr("VerificationCodeIsIncorrect"))
	}

	library.CodeCache.Delete(key)
	changeEmailState.mu.Lock()
	delete(changeEmailState.attempts, key)
	changeEmailState.mu.Unlock()

	if _, err := w.GetUserInfoById(userId); err != nil {
		return nil, errors.New(w.Tr("PleaseLogIn"))
	}

	err := w.DB.Transaction(func(tx *gorm.DB) error {
		var exist model.User
		e := tx.Where(dialect.Q(tx, "`email` = ?"), email).Where(dialect.Q(tx, "`id` <> ?"), userId).Take(&exist).Error
		if e == nil {
			return errors.New(w.Tr("TheEmailHasBeenRegistered"))
		}
		if !errors.Is(e, gorm.ErrRecordNotFound) {
			return e
		}
		if e := tx.Model(&model.User{}).Where(dialect.Q(tx, "`id` = ?"), userId).UpdateColumns(map[string]interface{}{
			"email":          email,
			"email_verified": true,
		}).Error; e != nil {
			return mapUserEmailUniqueErr(w, e)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return w.GetUserInfoById(userId)
}
