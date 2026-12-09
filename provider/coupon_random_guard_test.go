package provider

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// 券码属于「被猜中就能白拿钱」的值，不能再拿时间戳的 md5 当随机源。
// 旧写法 `library.Md5(strconv.FormatInt(time.Now().UnixNano(), 10))[8:24]`
// 的熵只来自 1µs 粒度的时间戳，批量发码时同一微秒内可重复。
func checkCouponCodeSource(src string) error {
	if strings.Contains(src, "Md5(strconv.FormatInt") {
		return errors.New("券码不得由时间戳 md5 生成；改用 library.CryptoRandHex")
	}
	if !strings.Contains(src, "CryptoRandHex(") {
		return errors.New("券码必须走 library.CryptoRandHex（crypto/rand）")
	}
	return nil
}

func TestCouponCodesUseCryptoRandom(t *testing.T) {
	src, err := os.ReadFile("coupon.go")
	if err != nil {
		t.Fatalf("读 coupon.go 失败：%v", err)
	}
	if err := checkCouponCodeSource(string(src)); err != nil {
		t.Fatalf("券码随机源护栏失败：%v", err)
	}
}

// 反向对照：合成旧写法必须被判红，否则上面那条永远绿。
func TestCouponCodeSourceGuardCatchesTimeSeed(t *testing.T) {
	bad := "package provider\nfunc f() { code := library.Md5(strconv.FormatInt(time.Now().UnixNano(), 10))[8:24] }"
	if err := checkCouponCodeSource(bad); err == nil {
		t.Fatal("反向对照失败：旧的时间戳 md5 写法未被识别")
	}
	good := "package provider\nfunc f() { code, err := library.CryptoRandHex(16) }"
	if err := checkCouponCodeSource(good); err != nil {
		t.Fatalf("反向对照失败：合规写法被误判：%v", err)
	}
}
