package geomonitor

import (
	"math"
	"testing"
)

func TestRound4AndRound1(t *testing.T) {
	if got := Round4(0.123456); math.Abs(got-0.1235) > 1e-9 {
		t.Errorf("Round4(0.123456) = %v, want 0.1235", got)
	}
	if got := Round1(0.26); math.Abs(got-0.3) > 1e-9 {
		t.Errorf("Round1(0.26) = %v, want 0.3", got)
	}
	if got := Round1(-0.26); math.Abs(got+0.3) > 1e-9 {
		t.Errorf("Round1(-0.26) = %v, want -0.3", got)
	}
}

func TestRatePtr(t *testing.T) {
	r := RatePtr(3, 4)
	if r == nil {
		t.Fatal("denominator>0 不应返回 nil")
	}
	if math.Abs(*r-0.75) > 1e-9 {
		t.Errorf("rate = %v, want 0.75", *r)
	}

	// 反向对照：分母 <= 0 必须返回 nil，不得用 0 伪装成 "0%"。
	for _, den := range []int{0, -1, -10} {
		if RatePtr(1, den) != nil {
			t.Errorf("denominator=%d 应返回 nil", den)
		}
	}
}

func ptr(f float64) *float64 { return &f }

// 反向对照：DeltaPP 单位是百分点（×100），不是比率差。
// 0.6 与 0.5 相差 10.0 个百分点；若去掉 ×100 会得到 0.1，测试应变红。
func TestDeltaPPInPercentagePoints(t *testing.T) {
	pp := DeltaPP(ptr(0.6), ptr(0.5))
	if pp == nil {
		t.Fatal("两端非 nil 不应返回 nil")
	}
	if math.Abs(*pp-10.0) > 1e-9 {
		t.Errorf("DeltaPP = %v, want 10.0（百分点）", *pp)
	}

	down := DeltaPP(ptr(0.3), ptr(0.5))
	if math.Abs(*down+20.0) > 1e-9 {
		t.Errorf("DeltaPP(下降) = %v, want -20.0", *down)
	}

	// 任一 nil 返回 nil。
	if DeltaPP(nil, ptr(0.5)) != nil || DeltaPP(ptr(0.6), nil) != nil {
		t.Error("任一 rate 为 nil 时 DeltaPP 应返回 nil")
	}
}
