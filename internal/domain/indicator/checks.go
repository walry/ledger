package indicator

import (
	"fmt"
	"math"
)

// 勾稽校验的状态。
const (
	CheckPass    = "pass"
	CheckFail    = "fail"
	CheckSkipped = "skipped" // 依赖科目缺失，无法判断（不是通过）
)

// Check 是一条勾稽校验的结果。
//
// 校验失败的报告不进入自动分析：错误的地基上算出来的指标，
// 比算不出来更危险。
type Check struct {
	Code      string   `json:"code"`
	Name      string   `json:"name"`
	Status    string   `json:"status"`
	Left      *float64 `json:"left,omitempty"`
	Right     *float64 `json:"right,omitempty"`
	Diff      *float64 `json:"diff,omitempty"`
	Tolerance *float64 `json:"tolerance,omitempty"`
	Detail    string   `json:"detail,omitempty"`
}

// RunChecks 对一张报表执行勾稽校验。
//
// unitFactor 是报表的披露单位换算成元的系数（元=1、千元=1e3、万元=1e4、亿元=1e8）。
//
// 容差按「最小刻度 × 参与比较的行数」推导，而不是按金额的相对比例：
// 勾稽差额只可能来自「报表把每个数字四舍五入到了披露单位」，
// 与资产负债表有多大没有关系。用 0.01% 相对容差，会让 360 亿的报表
// 容忍 360 万的错误——那是真错误，不是舍入。
func RunChecks(src Source, unitFactor float64) []Check {
	if unitFactor <= 0 {
		unitFactor = 1
	}
	return []Check{
		checkBalanceSheetIdentity(src, unitFactor),
		checkCurrentAssetSplit(src, unitFactor),
		checkNetProfitSplit(src, unitFactor),
		checkCashReconciliation(src, unitFactor),
		checkProfitVsCashFlow(src, unitFactor),
		checkDetailSum(src, unitFactor),
	}
}

// Healthy 判断是否存在勾稽失败。
//
// skipped 不算失败：它表示「数据不足以判断」，而不是「数据错了」。
// 把它当失败会让所有报告永远不健康（例如 C5 依赖的科目尚未纳入）。
func Healthy(checks []Check) bool {
	for _, c := range checks {
		if c.Status == CheckFail {
			return false
		}
	}
	return true
}

// C1 资产 = 负债 + 权益
func checkBalanceSheetIdentity(src Source, unit float64) Check {
	const code, name = "C1", "资产 = 负债和所有者权益"
	asset := src.Value("BS.ASSET.TOTAL", PhaseCurrent)
	total := src.Value("BS.LIAB_EQ.TOTAL", PhaseCurrent)
	if asset == nil || total == nil {
		return skipped(code, name, "缺少资产总计或负债和所有者权益总计")
	}
	return compare(code, name, *asset, *total, 1, unit)
}

// C2 流动 + 非流动 = 总计
func checkCurrentAssetSplit(src Source, unit float64) Check {
	const code, name = "C2", "流动资产 + 非流动资产 = 资产总计"
	current := src.Value("BS.CA.TOTAL", PhaseCurrent)
	nonCurrent := src.Value("BS.NCA.TOTAL", PhaseCurrent)
	asset := src.Value("BS.ASSET.TOTAL", PhaseCurrent)
	if current == nil || nonCurrent == nil || asset == nil {
		return skipped(code, name, "缺少流动资产合计、非流动资产合计或资产总计")
	}
	return compare(code, name, *current+*nonCurrent, *asset, 2, unit)
}

// C3 归母 + 少数股东损益 = 净利润
func checkNetProfitSplit(src Source, unit float64) Check {
	const code, name = "C3", "归母净利润 + 少数股东损益 = 净利润"
	parent := src.Value("IS.PROFIT.NET_PARENT", PhaseCurrent)
	minority := src.Value("IS.PROFIT.NET_MINORITY", PhaseCurrent)
	net := src.Value("IS.PROFIT.NET", PhaseCurrent)
	if parent == nil || minority == nil || net == nil {
		return skipped(code, name, "缺少归母净利润、少数股东损益或净利润")
	}
	return compare(code, name, *parent+*minority, *net, 2, unit)
}

// C4 期初现金 + 现金净增加额 = 期末现金
func checkCashReconciliation(src Source, unit float64) Check {
	const code, name = "C4", "期初现金 + 现金净增加额 = 期末现金"
	opening := src.Value("BS.CA.CASH", PhaseOpening)
	increase := src.Value("CF.SUP.NET_INCREASE", PhaseCurrent)
	closing := src.Value("BS.CA.CASH", PhaseCurrent)
	if opening == nil || increase == nil || closing == nil {
		return skipped(code, name, "缺少期初/期末货币资金或现金净增加额")
	}
	return compare(code, name, *opening+*increase, *closing, 2, unit)
}

// C5 利润表净利润 = 现金流量表补充资料净利润
//
// 依赖「补充资料-净利润」科目（CF.SUP.NET_PROFIT）。该行来自现金流量表
// 附注的间接法部分，抽取器未识别到该行时返回 skipped，而不是假装通过。
func checkProfitVsCashFlow(src Source, unit float64) Check {
	const code, name = "C5", "利润表净利润 = 现金流量表补充资料净利润"
	income := src.Value("IS.PROFIT.NET", PhaseCurrent)
	cfNet := src.Value("CF.SUP.NET_PROFIT", PhaseCurrent)
	if income == nil || cfNet == nil {
		return skipped(code, name, "缺少利润表净利润或现金流量表补充资料净利润（CF.SUP.NET_PROFIT）")
	}
	return compare(code, name, *income, *cfNet, 1, unit)
}

// C6 流动资产明细之和不应超过流动资产合计
//
// 只判「超过」不判「不足」：未映射的明细行会让合计天然大于已映射明细之和，
// 不足是正常现象，超过则一定有问题（重复计入或错配）。
func checkDetailSum(src Source, unit float64) Check {
	const code, name = "C6", "流动资产明细之和 ≤ 流动资产合计"
	total := src.Value("BS.CA.TOTAL", PhaseCurrent)
	if total == nil {
		return skipped(code, name, "缺少流动资产合计")
	}
	var sum float64
	var counted int
	for _, detail := range currentAssetDetails {
		if v := src.Value(detail, PhaseCurrent); v != nil {
			sum += *v
			counted++
		}
	}
	if counted < 2 {
		return skipped(code, name, "已映射的流动资产明细不足 2 项，无法判断")
	}
	c := compare(code, name, sum, *total, counted, unit)
	c.Detail = fmt.Sprintf("已比对 %d 项明细；%s", counted, c.Detail)
	return c
}

// currentAssetDetails 是流动资产的明细科目（不含合计行），
// 与 accounts.yaml 中 BS.CA.* 保持一致。
var currentAssetDetails = []string{
	"BS.CA.CASH",
	"BS.CA.TRADING_FIN_ASSET",
	"BS.CA.NOTE_RECV",
	"BS.CA.AR",
	"BS.CA.RECEIVABLE_FIN",
	"BS.CA.PREPAY",
	"BS.CA.OTHER_RECV",
	"BS.CA.INVENTORY",
	"BS.CA.CONTRACT_ASSET",
	"BS.CA.NCA_DUE_1Y",
	"BS.CA.OTHER_CURRENT",
}

// compare 比较两个金额。
//
// tolerance = 单位 × (行数 + 1)：
//   - 每个披露数字的舍入误差不超过半个单位，行数越多累计越大；
//   - 额外留 1 个单位，吸收披露方自身的取整/尾差（真实年报里存在）。
//
// 下限固定 1 元，避免「元」口径下容差退化成 0 而被浮点误差误伤。
func compare(code, name string, left, right float64, lines int, unit float64) Check {
	diff := left - right
	tolerance := math.Max(1, unit*float64(lines+1))
	result := Check{
		Code:      code,
		Name:      name,
		Status:    CheckPass,
		Left:      ptr(left),
		Right:     ptr(right),
		Diff:      ptr(diff),
		Tolerance: ptr(tolerance),
		Detail:    fmt.Sprintf("容差 %.0f 元（%d 行 × 披露单位）", tolerance, lines),
	}
	if math.Abs(diff) > tolerance {
		result.Status = CheckFail
		result.Detail = fmt.Sprintf("差额 %.2f 元，超出容差 %.0f 元（%d 行 × 披露单位）", diff, tolerance, lines)
	}
	return result
}

func skipped(code, name, detail string) Check {
	return Check{Code: code, Name: name, Status: CheckSkipped, Detail: detail}
}

func ptr(v float64) *float64 { return &v }
