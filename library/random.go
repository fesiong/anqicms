package library

import (
	crand "crypto/rand"
	"math/big"
)

const randomHexCharset = "0123456789abcdef"

// CryptoRandString 用 crypto/rand 从 charset 中均匀取 length 个字符。
// 用于券码、验证码这类「猜到就有收益」的值，不用 math/rand。
func CryptoRandString(charset string, length int) (string, error) {
	if length <= 0 || charset == "" {
		return "", nil
	}
	max := big.NewInt(int64(len(charset)))
	out := make([]byte, length)
	for i := range out {
		n, err := crand.Int(crand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = charset[n.Int64()]
	}
	return string(out), nil
}

// CryptoRandDigits 生成定长纯数字串。
func CryptoRandDigits(length int) (string, error) {
	return CryptoRandString("0123456789", length)
}

// CryptoRandHex 生成定长小写十六进制串（每个字符 4 bit 熵）。
func CryptoRandHex(length int) (string, error) {
	return CryptoRandString(randomHexCharset, length)
}

// CryptoRandInt64n 返回 [0, n) 的均匀随机整数；n <= 0 时返回 0。
func CryptoRandInt64n(n int64) (int64, error) {
	if n <= 0 {
		return 0, nil
	}
	v, err := crand.Int(crand.Reader, big.NewInt(n))
	if err != nil {
		return 0, err
	}
	return v.Int64(), nil
}
