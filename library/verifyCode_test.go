package library

import (
	"errors"
	"fmt"
	"regexp"
	"sync"
	"testing"
)

func newTestVerifyCodeCache() *verifyCodeCache {
	return &verifyCodeCache{list: map[string]*verifyCode{}}
}

// 6 位验证码被拿去反查用户（provider.LoginViaWechat → GetByCode），
// 两个 key 撞到同一个码就会解析成别人的账号。生成端必须保证「在有效期内唯一」。
func TestVerifyCodeGenerateUniqueAcrossKeys(t *testing.T) {
	v := newTestVerifyCodeCache()
	seen := make(map[string]string, 500)
	for i := 0; i < 500; i++ {
		key := fmt.Sprintf("key-%d", i)
		code := v.Generate(key)
		if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(code) {
			t.Fatalf("%s 生成的验证码格式不对：%q", key, code)
		}
		if other, ok := seen[code]; ok {
			t.Fatalf("%s 与 %s 拿到了同一个验证码 %s，GetByCode 会把登录解析到别人账号", key, other, code)
		}
		seen[code] = key
	}
}

func TestVerifyCodeGenerateRetriesOnCollision(t *testing.T) {
	v := newTestVerifyCodeCache()
	orig := verifyCodeRandom
	defer func() { verifyCodeRandom = orig }()

	seq := []string{"111111", "111111", "222222"}
	idx := 0
	verifyCodeRandom = func(n int) (string, error) {
		s := seq[idx]
		idx++
		return s, nil
	}
	v.list["taken"] = &verifyCode{code: "111111", Expire: 0}

	if code := v.Generate("fresh"); code != "222222" {
		t.Fatalf("撞码后必须重试，期望 222222，实际 %s", code)
	}
	if idx != 3 {
		t.Fatalf("应重试到第 3 次才拿到不重复的码，实际取了 %d 次", idx)
	}
}

func TestVerifyCodeGenerateFallsBackOnRandomError(t *testing.T) {
	v := newTestVerifyCodeCache()
	orig := verifyCodeRandom
	defer func() { verifyCodeRandom = orig }()
	verifyCodeRandom = func(n int) (string, error) { return "", errors.New("熵源不可用") }

	code := v.Generate("k")
	if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(code) {
		t.Fatalf("随机源失败时必须降级生成 6 位数字，而不是空串，实际 %q", code)
	}
}

func TestVerifyCodeConcurrentGenerateNoDuplicate(t *testing.T) {
	v := newTestVerifyCodeCache()
	var wg sync.WaitGroup
	codes := make([]string, 200)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = v.Generate(fmt.Sprintf("user-%d", i))
		}(i)
	}
	wg.Wait()

	seen := make(map[string]bool, len(codes))
	for i, c := range codes {
		if seen[c] {
			t.Fatalf("并发生成出现重复验证码 %s（第 %d 个）", c, i)
		}
		seen[c] = true
	}
}

func TestVerifyCodeGetByCodeAndClear(t *testing.T) {
	v := newTestVerifyCodeCache()
	v.Generate("alice")

	if v.GetByCode("000000", false) != "" {
		t.Fatal("不存在的验证码不应反查到 key")
	}
	v.list["bob"] = &verifyCode{code: "123456"}
	if got := v.GetByCode("123456", false); got != "bob" {
		t.Fatalf("应反查到 bob，实际 %q", got)
	}
	if got := v.GetByCode("123456", true); got != "bob" {
		t.Fatalf("应反查到 bob，实际 %q", got)
	}
	if v.Get("bob", false) != "" {
		t.Fatal("clear=true 后应已删除")
	}
}

// 未发码（缓存里没有该 key）时 Get 返回空串，请求空码必须被拒绝而不是「空==空」通过。
// v3.9.1 的 GET /api/verify/email 未授权登录漏洞就是本用例锁定的形态。
func TestVerifyCodeVerifyRejectsEmptyCode(t *testing.T) {
	v := newTestVerifyCodeCache()

	for _, clear := range []bool{false, true} {
		if v.Verify("victim@example.com", "", clear) {
			t.Fatalf("未发码时空码必须校验失败（clear=%v）", clear)
		}
	}

	// 即使已发码，空码也不能通过
	v.Generate("victim@example.com")
	if v.Verify("victim@example.com", "", true) {
		t.Fatal("已发码时空码也必须校验失败")
	}
	// 空码尝试不得把已发出的有效码打掉
	code := v.Get("victim@example.com", false)
	if code == "" {
		t.Fatal("空码尝试不应消费有效验证码")
	}
	if !v.Verify("victim@example.com", code, true) {
		t.Fatal("正确验证码应校验成功")
	}
}

// 错码不得消费有效验证码（否则一个错码请求就能让受害者待用的码失效），
// 且 clear=true 时正确码只能消费一次。
func TestVerifyCodeVerifyConsumesOnlyOnSuccess(t *testing.T) {
	v := newTestVerifyCodeCache()
	code := v.Generate("victim@example.com")

	if v.Verify("victim@example.com", "000000", true) {
		t.Fatal("错误验证码不应通过")
	}
	if v.Get("victim@example.com", false) != code {
		t.Fatal("错误验证码不应消费缓存中的有效验证码")
	}
	if !v.Verify("victim@example.com", code, true) {
		t.Fatal("正确验证码应通过")
	}
	if v.Verify("victim@example.com", code, true) {
		t.Fatal("clear=true 成功后同一验证码不得重复使用")
	}
}

// clear=false（state=reset 跳到重置页）校验通过但保留验证码，留给改密提交消费。
func TestVerifyCodeVerifyClearFalseKeepsCode(t *testing.T) {
	v := newTestVerifyCodeCache()
	code := v.Generate("victim@example.com")

	if !v.Verify("victim@example.com", code, false) {
		t.Fatal("clear=false 时正确验证码应通过")
	}
	if v.Get("victim@example.com", false) != code {
		t.Fatal("clear=false 不得消费验证码")
	}
}

// 空 key 也不能通过（防止调用方传空串时与空码组合出空==空）。
func TestVerifyCodeVerifyRejectsEmptyKey(t *testing.T) {
	v := newTestVerifyCodeCache()
	if v.Verify("", "", false) || v.Verify("", "", true) {
		t.Fatal("空 key + 空码必须校验失败")
	}
	if v.Verify("", "123456", true) {
		t.Fatal("空 key 不应匹配任何验证码")
	}
}
