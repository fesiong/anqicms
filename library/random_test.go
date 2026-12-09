package library

import (
	"regexp"
	"testing"
)

// 安全类随机值统一走 crypto/rand 的入口，这里锁住格式与边界。
func TestCryptoRandDigits(t *testing.T) {
	code, err := CryptoRandDigits(6)
	if err != nil {
		t.Fatalf("CryptoRandDigits(6) 返回错误：%v", err)
	}
	if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(code) {
		t.Fatalf("应为 6 位数字，实际 %q", code)
	}
	if code, err = CryptoRandDigits(0); err != nil || code != "" {
		t.Fatalf("长度为 0 时应返回空串且无错误，实际 %q, %v", code, err)
	}
}

func TestCryptoRandHex(t *testing.T) {
	hexRe := regexp.MustCompile(`^[0-9a-f]{16}$`)
	seen := make(map[string]bool, 1000)
	for i := 0; i < 1000; i++ {
		code, err := CryptoRandHex(16)
		if err != nil {
			t.Fatalf("CryptoRandHex(16) 返回错误：%v", err)
		}
		if !hexRe.MatchString(code) {
			t.Fatalf("应为 16 位小写十六进制，实际 %q", code)
		}
		if seen[code] {
			// 64 位熵在 1000 次内撞值概率约 2.7e-14，撞到说明实现退化了。
			t.Fatalf("16 位十六进制券码在 1000 次内重复：%s", code)
		}
		seen[code] = true
	}
}

func TestCryptoRandInt64n(t *testing.T) {
	for i := 0; i < 1000; i++ {
		v, err := CryptoRandInt64n(10)
		if err != nil {
			t.Fatalf("CryptoRandInt64n(10) 返回错误：%v", err)
		}
		if v < 0 || v >= 10 {
			t.Fatalf("取值越界：%d", v)
		}
	}
	// 非正上界不应 panic，返回 0（调用方靠它处理空集）
	for _, n := range []int64{0, -1} {
		v, err := CryptoRandInt64n(n)
		if err != nil || v != 0 {
			t.Fatalf("n=%d 应返回 0, nil，实际 %d, %v", n, v, err)
		}
	}
}
