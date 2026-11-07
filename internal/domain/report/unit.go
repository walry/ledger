package report

import "strings"

// UnitFactor 把报表声明的披露单位换算成「元」的系数。
//
// 单位是报表级的属性，不是指标计算时的临时推断：同一份报告里三张表
// 可能各写各的单位（万元 / 元 / 千元），换算系数必须跟着报表走，
// 否则跨表勾稽会以「看起来差了一万倍」的形式失败。
//
// 无法识别单位时按 1 处理，与前端展示口径保持一致。
func UnitFactor(unit string) float64 {
	text := strings.TrimSpace(unit)
	switch {
	case strings.Contains(text, "亿元"):
		return 1e8
	case strings.Contains(text, "万元"):
		return 1e4
	case strings.Contains(text, "千元"):
		return 1e3
	default:
		return 1
	}
}

// nonScaledAccounts 是不随披露单位换算的科目。
//
// 每股收益、每股净资产本身就是「元/股」，不是金额：报表写「单位：万元」
// 时它们仍然是 1.23 元，跟着乘 1e4 会把每股收益放大成市值量级。
var nonScaledAccounts = map[string]bool{
	"IS.EPS.BASIC": true,
}

// ScalesWithUnit 判断某个科目的金额是否应随披露单位换算。
func ScalesWithUnit(code string) bool { return !nonScaledAccounts[code] }
