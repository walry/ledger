package indicator

import (
	"fmt"

	"github.com/walry/ledger/internal/domain/coa"
)

// Reason 说明指标为什么没有值。前端据此显示「为什么算不出来」，
// 而不是简单渲染一个破折号让分析师猜。
const (
	ReasonMissingAccount      = "missing_account"      // 依赖科目未映射/未披露
	ReasonDivZero             = "div_zero"             // 分母为 0
	ReasonNoPrior             = "no_prior"             // 缺少上期数，无法同比
	ReasonNegativeBase        = "negative_base"        // 基期 <= 0，比率无经济含义
	ReasonOpeningMissing      = "opening_missing"      // 期初缺失，平均余额退化为期末
	ReasonInsufficientHistory = "insufficient_history" // 历史期数不足（CAGR/TTM）
	ReasonUndefined           = "undefined"            // 其他未定义情形
)

// 指标分类，与 PRD/规范文档保持一致。
const (
	CategoryGrowth    = "成长性"
	CategoryProfit    = "盈利能力"
	CategoryOperation = "营运效率"
	CategorySolvency  = "偿债能力"
	CategoryCashFlow  = "现金流质量"
	CategoryStructure = "结构"
	CategoryPerShare  = "每股"
	CategoryHelper    = "辅助"
)

// Definition 是一个指标的可执行定义。
//
// Expression 是人可读的唯一真源，expr 是它的 AST；
// 两者必须同时存在，避免「文档写一套、代码跑另一套」。
type Definition struct {
	Code       string
	Name       string
	Category   string
	Unit       string  // %、倍、元、天、元/股
	Scale      float64 // 结果乘以该系数后才是展示值（% 类为 100）
	Decimals   int
	Expression string
	Note       string // 口径说明，展示在指标详情里
	Hidden     bool   // 辅助指标不进入指标字典

	expr node
}

// Registry 是全部指标定义的只读集合。
type Registry struct {
	defs  map[string]*Definition
	order []*Definition
}

// Get 按编码取定义。
func (r *Registry) Get(code string) (*Definition, bool) {
	if r == nil {
		return nil, false
	}
	d, ok := r.defs[code]
	return d, ok
}

// All 按声明顺序返回全部定义。
func (r *Registry) All() []*Definition {
	if r == nil {
		return nil
	}
	out := make([]*Definition, len(r.order))
	copy(out, r.order)
	return out
}

// Visible 返回可展示给用户的指标（排除辅助指标）。
func (r *Registry) Visible() []*Definition {
	if r == nil {
		return nil
	}
	out := make([]*Definition, 0, len(r.order))
	for _, d := range r.order {
		if !d.Hidden {
			out = append(out, d)
		}
	}
	return out
}

// NewRegistry 解析并校验一组指标定义。
//
// 校验包含：编码唯一、表达式可解析、指标间引用存在、依赖无环。
func NewRegistry(defs []*Definition) (*Registry, error) {
	r := &Registry{defs: make(map[string]*Definition, len(defs)), order: make([]*Definition, 0, len(defs))}
	for _, d := range defs {
		if d == nil || d.Code == "" {
			return nil, fmt.Errorf("indicator: definition without code")
		}
		if _, dup := r.defs[d.Code]; dup {
			return nil, fmt.Errorf("indicator: duplicate code %s", d.Code)
		}
		if d.Scale == 0 {
			d.Scale = 1
		}
		parsed, err := Parse(d.Expression)
		if err != nil {
			return nil, fmt.Errorf("indicator %s: %w", d.Code, err)
		}
		d.expr = parsed
		r.defs[d.Code] = d
		r.order = append(r.order, d)
	}
	// 指标之间的引用必须存在，且不能成环（CCC → AR_DAYS 这类依赖很常见）
	for _, d := range r.order {
		for _, ref := range indicatorRefs(d.expr) {
			if _, ok := r.defs[ref]; !ok {
				return nil, fmt.Errorf("indicator %s: references unknown indicator %s", d.Code, ref)
			}
		}
	}
	if err := r.checkCycles(); err != nil {
		return nil, err
	}
	return r, nil
}

// indicatorRefs 收集表达式里引用到的指标编码（科目编码带点，指标不带点）。
func indicatorRefs(n node) []string {
	var out []string
	var walk func(node)
	walk = func(cur node) {
		switch v := cur.(type) {
		case refNode:
			if !coa.IsAccountCode(v.name) {
				out = append(out, v.name)
			}
		case unaryNode:
			walk(v.x)
		case binaryNode:
			walk(v.l)
			walk(v.r)
		case callNode:
			for _, arg := range v.args {
				walk(arg)
			}
		}
	}
	walk(n)
	return out
}

func (r *Registry) checkCycles() error {
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := make(map[string]int, len(r.order))
	var visit func(code string, path []string) error
	visit = func(code string, path []string) error {
		switch color[code] {
		case gray:
			return fmt.Errorf("indicator: dependency cycle %v", append(path, code))
		case black:
			return nil
		}
		color[code] = gray
		d, ok := r.defs[code]
		if !ok {
			return nil
		}
		for _, ref := range indicatorRefs(d.expr) {
			if err := visit(ref, append(path, code)); err != nil {
				return err
			}
		}
		color[code] = black
		return nil
	}
	for _, d := range r.order {
		if err := visit(d.Code, nil); err != nil {
			return err
		}
	}
	return nil
}

// Builtins 返回内置指标：31 个可展示指标 + 4 个辅助指标（Hidden，只供表达式引用）。
func Builtins() (*Registry, error) {
	return NewRegistry(builtinDefinitions())
}

func builtinDefinitions() []*Definition {
	return []*Definition{
		// ---- 成长性 ----
		{
			Code: "REV_YOY", Name: "营业收入同比", Category: CategoryGrowth, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "yoy(IS.REV.OPERATING)",
			Note:       "基期为负或为零时不计算，同比无经济含义",
		},
		{
			Code: "NP_YOY", Name: "归母净利同比", Category: CategoryGrowth, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "yoy(IS.PROFIT.NET_PARENT)",
			Note:       "归母口径；基期为负时为「-」，不用绝对值凑数",
		},
		{
			Code: "DEDUCT_NP_YOY", Name: "扣非净利同比", Category: CategoryGrowth, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "yoy(IS.PROFIT.NET_DEDUCT)",
			Note:       "扣非数据来自「主要财务指标」章节，缺失时不给值，禁止用净利润替代",
		},
		{
			Code: "REV_CAGR3", Name: "营收三年复合增速", Category: CategoryGrowth, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "cagr(IS.REV.OPERATING, 3)",
			Note:       "需要三年前基期数据；单份报告只有本期/上期时返回「历史不足」",
		},

		// ---- 盈利能力 ----
		{
			Code: "GM", Name: "毛利率", Category: CategoryProfit, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(IS.REV.OPERATING - IS.COST.OPERATING, IS.REV.OPERATING)",
			Note:       "不扣税金及附加，与部分券商研报口径存在 0.5-2pct 差异",
		},
		{
			Code: "NPM", Name: "净利率", Category: CategoryProfit, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(IS.PROFIT.NET, IS.REV.OPERATING)",
			Note:       "分子为全部净利润（含少数股东），归母口径见 ROE",
		},
		{
			Code: "ROE", Name: "净资产收益率", Category: CategoryProfit, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(IS.PROFIT.NET_PARENT, avg(BS.EQ.TOTAL_PARENT))",
			Note:       "平均净资产；与年报披露的加权 ROE 存在差异",
		},
		{
			Code: "ROA", Name: "总资产收益率", Category: CategoryProfit, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(IS.PROFIT.NET, avg(BS.ASSET.TOTAL))",
			Note:       "全部净利润 / 平均总资产",
		},
		{
			Code: "ROIC", Name: "投入资本回报率", Category: CategoryProfit, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(EBIT * (1 - TAX_RATE), avg(INTEREST_DEBT + BS.EQ.TOTAL))",
			Note:       "实际税率缺省 25%；有息负债含一年内到期与租赁负债（偏保守）",
		},

		// ---- 营运效率 ----
		{
			Code: "AR_DAYS", Name: "应收账款周转天数", Category: CategoryOperation, Unit: "天", Decimals: 1,
			Expression: "safe_div(avg(BS.CA.AR + BS.CA.NOTE_RECV), IS.REV.OPERATING) * 365",
			Note:       "含应收票据、不含应收款项融资；分母为不含税收入",
		},
		{
			Code: "INV_DAYS", Name: "存货周转天数", Category: CategoryOperation, Unit: "天", Decimals: 1,
			Expression: "safe_div(avg(BS.CA.INVENTORY), IS.COST.OPERATING) * 365",
			Note:       "分母为营业成本",
		},
		{
			Code: "AP_DAYS", Name: "应付账款周转天数", Category: CategoryOperation, Unit: "天", Decimals: 1,
			Expression: "safe_div(avg(BS.CL.AP + BS.CL.NOTE_PAY), IS.COST.OPERATING) * 365",
			Note:       "分母为营业成本",
		},
		{
			Code: "CCC", Name: "现金转换周期", Category: CategoryOperation, Unit: "天", Decimals: 1,
			Expression: "AR_DAYS + INV_DAYS - AP_DAYS",
			Note:       "任一子项缺失则不计算",
		},

		// ---- 偿债能力 ----
		{
			Code: "DEBT_RATIO", Name: "资产负债率", Category: CategorySolvency, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(BS.LIAB.TOTAL, BS.ASSET.TOTAL)",
			Note:       "期末值，非平均",
		},
		{
			Code: "INTEREST_DEBT_EQ", Name: "有息负债/股东权益", Category: CategorySolvency, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(INTEREST_DEBT, BS.EQ.TOTAL)",
			Note:       "分子为有息负债（辅助指标 INTEREST_DEBT，含一年内到期与租赁负债）；分母含少数股东权益，与 ROIC 同源。债务科目全部未披露时分子按 0 计，此时会低估杠杆",
		},
		{
			Code: "CURRENT_RATIO", Name: "流动比率", Category: CategorySolvency, Unit: "倍", Decimals: 2,
			Expression: "safe_div(BS.CA.TOTAL, BS.CL.TOTAL)",
			Note:       "期末值",
		},
		{
			Code: "QUICK_RATIO", Name: "速动比率", Category: CategorySolvency, Unit: "倍", Decimals: 2,
			Expression: "safe_div(BS.CA.TOTAL - BS.CA.INVENTORY, BS.CL.TOTAL)",
			Note:       "简化口径：(流动资产 - 存货) / 流动负债，不扣预付",
		},
		{
			Code: "EBITDA", Name: "息税折旧摊销前利润", Category: CategorySolvency, Unit: "元", Decimals: 2,
			Expression: "IS.OP.PROFIT + coalesce(IS.EXP.INTEREST, 0) + coalesce(CF.SUP.DEP_AMORT, 0)",
			Note:       "以营业利润为起点（含投资收益），与「净利润倒推」口径不同",
		},
		{
			Code: "NET_DEBT_EBITDA", Name: "净负债/EBITDA", Category: CategorySolvency, Unit: "倍", Decimals: 2,
			Expression: "safe_div(INTEREST_DEBT - BS.CA.CASH, EBITDA)",
			Note:       "EBITDA 为负时无法解释，返回「-」",
		},
		{
			Code: "INT_COVER", Name: "利息保障倍数", Category: CategorySolvency, Unit: "倍", Decimals: 2,
			Expression: "safe_div(IS.PROFIT.TOTAL + coalesce(IS.EXP.INTEREST, 0), IS.EXP.INTEREST)",
			Note:       "利息费用为 0 或无披露时返回「-」，不显示无穷大",
		},

		// ---- 现金流质量 ----
		{
			Code: "OCF_NI", Name: "净现比", Category: CategoryCashFlow, Unit: "倍", Decimals: 2,
			Expression: "safe_div(CF.OP.NET, IS.PROFIT.NET)",
			Note:       "净利润 <= 0 时不计算，避免负负得正的误读",
		},
		{
			Code: "CASH_TO_REV", Name: "收现比", Category: CategoryCashFlow, Unit: "倍", Decimals: 2,
			Expression: "safe_div(CF.OP.SALES_CASH, IS.REV.OPERATING)",
			Note:       "分子含税、分母不含税，合理值略大于 1",
		},
		{
			Code: "FCF", Name: "自由现金流", Category: CategoryCashFlow, Unit: "元", Decimals: 2,
			Expression: "CF.OP.NET - CF.INV.CAPEX",
			Note:       "简化口径：经营现金流 - 资本开支，不含处置收回",
		},
		{
			Code: "FCF_MARGIN", Name: "自由现金流利润率", Category: CategoryCashFlow, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(FCF, IS.REV.OPERATING)",
			Note:       "自由现金流 / 营业收入",
		},
		{
			Code: "OCF_YOY", Name: "经营现金流同比", Category: CategoryCashFlow, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "yoy(CF.OP.NET)",
			Note:       "基期为负时不计算",
		},

		// ---- 结构 ----
		{
			Code: "EXP_RATIO", Name: "期间费用率", Category: CategoryStructure, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(IS.EXP.SELLING + IS.EXP.ADMIN + IS.EXP.RD + IS.EXP.FINANCE, IS.REV.OPERATING)",
			Note:       "含研发费用，否则 2018 年后跨年不可比",
		},
		{
			Code: "RD_RATIO", Name: "研发费用率", Category: CategoryStructure, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(IS.EXP.RD, IS.REV.OPERATING)",
			Note:       "无研发披露时返回「-」",
		},
		{
			Code: "GW_EQ", Name: "商誉/归母净资产", Category: CategoryStructure, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(coalesce(BS.NCA.GOODWILL, 0), BS.EQ.TOTAL_PARENT)",
			Note:       "无商誉视为 0（业务上「未披露」与「为零」等价）",
		},
		{
			Code: "CIP_FA", Name: "在建工程/固定资产", Category: CategoryStructure, Unit: "%", Scale: 100, Decimals: 2,
			Expression: "safe_div(BS.NCA.CIP, BS.NCA.FIXED_ASSET)",
			Note:       "固定资产为 0 时不计算",
		},

		// ---- 每股 ----
		{
			Code: "EPS", Name: "每股收益", Category: CategoryPerShare, Unit: "元/股", Decimals: 4,
			Expression: "coalesce(IS.EPS.BASIC, safe_div(IS.PROFIT.NET_PARENT, META.SHARES))",
			Note:       "优先取披露值（已按加权股数计算）",
		},
		{
			Code: "BPS", Name: "每股净资产", Category: CategoryPerShare, Unit: "元/股", Decimals: 4,
			Expression: "safe_div(BS.EQ.TOTAL_PARENT, META.SHARES)",
			Note:       "期末股本，不加权；缺股本时返回「-」",
		},

		// ---- 辅助指标（不进入指标字典，供其他指标引用）----
		{
			Code: "INTEREST_DEBT", Name: "有息负债", Category: CategoryHelper, Unit: "元", Hidden: true,
			Expression: "coalesce(BS.CL.SHORT_LOAN, 0) + coalesce(BS.CL.NCA_DUE_1Y, 0) + coalesce(BS.NCL.LT_LOAN, 0) + coalesce(BS.NCL.BOND_PAY, 0) + coalesce(BS.NCL.LEASE_LIAB, 0)",
			Note:       "简化定义：短期借款 + 一年内到期非流动负债 + 长期借款 + 应付债券 + 租赁负债",
		},
		{
			Code: "EBIT", Name: "息税前利润", Category: CategoryHelper, Unit: "元", Hidden: true,
			Expression: "IS.PROFIT.TOTAL + coalesce(IS.EXP.INTEREST, 0)",
			Note:       "利润总额 + 利息费用",
		},
		{
			Code: "TAX_RATE", Name: "实际税率", Category: CategoryHelper, Unit: "%", Scale: 100, Hidden: true,
			Expression: "coalesce(clamp(safe_div(IS.TAX.EXP, IS.PROFIT.TOTAL), 0, 0.5), 0.25)",
			Note:       "截断到 0-50%，缺失时取法定税率 25%",
		},
		{
			Code: "NET_ASSET", Name: "归母净资产", Category: CategoryHelper, Unit: "元", Hidden: true,
			Expression: "BS.EQ.TOTAL_PARENT",
			Note:       "BS.EQ.TOTAL_PARENT 的语义别名",
		},
	}
}
