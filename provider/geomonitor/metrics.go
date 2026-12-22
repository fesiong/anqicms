package geomonitor

import "math"

// Round4 四舍五入保留 4 位小数（half away from zero）。
func Round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}

// Round1 四舍五入保留 1 位小数（half away from zero）。
func Round1(v float64) float64 {
	return math.Round(v*10) / 10
}

// RatePtr 计算比率；denominator <= 0 返回 nil（不得用 0 伪装成 "0%"）。
// 返回值为 Round4(num/den)。
func RatePtr(numerator, denominator int) *float64 {
	if denominator <= 0 {
		return nil
	}
	rate := Round4(float64(numerator) / float64(denominator))
	return &rate
}

// DeltaPP 计算两期比率差（单位：百分点）：Round1((current - previous) * 100)。
// 使用未舍入的 rate 参与计算；任一为 nil 返回 nil。
func DeltaPP(currentRate, previousRate *float64) *float64 {
	if currentRate == nil || previousRate == nil {
		return nil
	}
	pp := Round1((*currentRate - *previousRate) * 100)
	return &pp
}
