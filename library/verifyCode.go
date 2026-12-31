package library

import (
	"crypto/subtle"
	"log"
	"math/rand"
	"sync"
	"time"
)

type verifyCode struct {
	Expire int64
	key    string
	code   string
}

type verifyCodeCache struct {
	mu   sync.Mutex
	list map[string]*verifyCode
	size int
}

var CodeCache verifyCodeCache

const (
	verifyCodeDigits      = 6
	verifyCodeMaxAttempts = 8
)

// verifyCodeRandom 生成本次候选验证码。抽成变量是为了能在测试里注入
// 撞码 / 熵源失败，验证重试与降级路径真的走得到。
var verifyCodeRandom = func(length int) (string, error) {
	// 首位取 1-9，保持「6 位且无前导零」的既有格式（100000-999999）。
	first, err := CryptoRandString("123456789", 1)
	if err != nil {
		return "", err
	}
	rest, err := CryptoRandDigits(length - 1)
	if err != nil {
		return "", err
	}
	return first + rest, nil
}

// fallbackVerifyCode 在 crypto/rand 不可用时兜底，保证登录流程不中断。
// 用包级 math/rand（Go 1.20 起自动随机种子），仍然不要每次新建随机源。
func fallbackVerifyCode() string {
	buf := make([]byte, verifyCodeDigits)
	for i := range buf {
		buf[i] = byte('0' + rand.Intn(10))
	}
	return string(buf)
}

// Generate 生成或续期 key 对应的验证码。
//
// 码必须在本进程内唯一：provider.LoginViaWechat 是拿 code 反查 key 的
// （GetByCode），两个 key 撞到同一个码就会把登录解析成别人的账号。
func (v *verifyCodeCache) Generate(key string) string {
	expire := time.Now().Unix() + 1800

	v.mu.Lock()
	defer v.mu.Unlock()

	if tmpCode, ok := v.list[key]; ok {
		tmpCode.Expire = expire
		return tmpCode.code
	}

	code := ""
	for i := 0; i < verifyCodeMaxAttempts; i++ {
		candidate, err := verifyCodeRandom(verifyCodeDigits)
		if err != nil {
			// 熵源异常不能静默：留一条 ERROR 级线索，同时降级保证登录可用。
			log.Printf("验证码 crypto/rand 生成失败，降级 math/rand：%v", err)
			candidate = fallbackVerifyCode()
		}
		if !v.codeInUseLocked(candidate) {
			code = candidate
			break
		}
	}
	if code == "" {
		// 连续撞码只可能出现在测试注入的确定性源上；兜底而不是发空码。
		code = fallbackVerifyCode()
	}

	node := &verifyCode{
		Expire: expire,
		key:    key,
		code:   code,
	}
	v.list[key] = node
	v.size++

	return code
}

func (v *verifyCodeCache) codeInUseLocked(code string) bool {
	for _, item := range v.list {
		if item.code == code {
			return true
		}
	}
	return false
}

func (v *verifyCodeCache) Get(key string, clear bool) string {
	v.mu.Lock()
	defer v.mu.Unlock()

	item, ok := v.list[key]
	if !ok {
		//数据不存在
		return ""
	}
	if clear {
		delete(v.list, key)
		if v.size > 0 {
			v.size--
		}
	}

	return item.code
}

func (v *verifyCodeCache) GetByCode(code string, clear bool) (key string) {
	v.mu.Lock()
	defer v.mu.Unlock()

	for k, item := range v.list {
		if item.code == code {
			key = k
			if clear {
				delete(v.list, key)
				if v.size > 0 {
					v.size--
				}
			}
			return
		}
	}

	return
}

// Verify 校验 key 对应的验证码。
//
// ⚠️ 空码一律拒绝：缓存里不存在 key（未发码 / 已过期 / 已消费）时 Get 返回空串，
// 若请求也没带 code，`"" == ""` 会让校验直接通过（v3.9.1 的
// GET /api/verify/email 未授权登录漏洞正是这个形态）。空 key / 空码 /
// 缓存内空码都视为校验失败，且失败时不消费原来的有效码（避免一次错码请求把
// 受害者待用的验证码打掉）；仅 clear=true 且校验通过时原子消费。
func (v *verifyCodeCache) Verify(key, code string, clear bool) bool {
	if key == "" || code == "" {
		return false
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	item, ok := v.list[key]
	if !ok || item.code == "" || subtle.ConstantTimeCompare([]byte(item.code), []byte(code)) != 1 {
		return false
	}
	if clear {
		delete(v.list, key)
		if v.size > 0 {
			v.size--
		}
	}

	return true
}

func (v *verifyCodeCache) Delete(code string) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if _, ok := v.list[code]; !ok {
		//数据不存在
		return
	}
	delete(v.list, code)
	if v.size > 0 {
		v.size--
	}
}

func (v *verifyCodeCache) GC() {
	for {
		timestamp := time.Now().Unix()
		v.mu.Lock()
		for k, item := range v.list {
			if item.Expire < timestamp {
				delete(v.list, k)
				v.size--
			}
		}
		v.mu.Unlock()
		time.Sleep(5 * time.Second)
	}
}

func init() {
	CodeCache = verifyCodeCache{
		size: 0,
		list: map[string]*verifyCode{},
	}
	//执行回收
	go CodeCache.GC()
}
