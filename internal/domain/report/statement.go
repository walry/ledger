package report

// StatementKind 是财务报表种类。
type StatementKind string

const (
	// StatementBalanceSheet 资产负债表。
	StatementBalanceSheet StatementKind = "balance_sheet"
	// StatementIncome 利润表。
	StatementIncome StatementKind = "income_statement"
	// StatementCashFlow 现金流量表。
	StatementCashFlow StatementKind = "cash_flow_statement"
)

// Valid 判断报表种类是否已知。
func (k StatementKind) Valid() bool {
	switch k {
	case StatementBalanceSheet, StatementIncome, StatementCashFlow:
		return true
	default:
		return false
	}
}

// String 返回字符串形式。
func (k StatementKind) String() string { return string(k) }

// DefaultTitle 返回报表的默认中文标题。
func (k StatementKind) DefaultTitle() string {
	switch k {
	case StatementBalanceSheet:
		return "资产负债表"
	case StatementIncome:
		return "利润表"
	case StatementCashFlow:
		return "现金流量表"
	default:
		return string(k)
	}
}

// StatementScope 是报表口径：合并报表或母公司报表。
type StatementScope string

const (
	// ScopeConsolidated 合并报表。
	ScopeConsolidated StatementScope = "consolidated"
	// ScopeParent 母公司报表。
	ScopeParent StatementScope = "parent"
)

// Valid 判断口径是否已知。
func (s StatementScope) Valid() bool {
	return s == ScopeConsolidated || s == ScopeParent
}

// String 返回字符串形式。
func (s StatementScope) String() string { return string(s) }

// 报表的结构化形态见 run.go（ParsedStatement：表头 + 期间 + 行 + 事实）。
//
// 这里只留种类与口径两个枚举：它们是被表头、事实、勾稽、指标共同引用的
// 词汇表，与「一张报表怎么存」无关。M7 之前本文件还挂着 Statement /
// StatementItem 两个聚合，那是「一张可覆盖的报表」，与新模型的 run 语义
// 冲突，已随旧表一并删除。
