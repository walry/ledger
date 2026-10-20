package report

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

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

// StatementItem 是报表中的一行项目（值对象）。
type StatementItem struct {
	label       string
	section     string
	level       int
	sortOrder   int
	currentText string
	priorText   string
	current     *float64
	prior       *float64
	isTotal     bool
}

// NewStatementItem 创建报表行项目。
func NewStatementItem(label, section string, level, sortOrder int, current, prior *float64, currentText, priorText string, isTotal bool) (*StatementItem, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, errors.New("report: statement item label is required")
	}
	if level < 0 {
		level = 0
	}
	return &StatementItem{
		label:       label,
		section:     strings.TrimSpace(section),
		level:       level,
		sortOrder:   sortOrder,
		current:     current,
		prior:       prior,
		currentText: strings.TrimSpace(currentText),
		priorText:   strings.TrimSpace(priorText),
		isTotal:     isTotal,
	}, nil
}

// Label 返回项目名称。
func (i *StatementItem) Label() string { return i.label }

// Section 返回所属分组。
func (i *StatementItem) Section() string { return i.section }

// Level 返回层级。
func (i *StatementItem) Level() int { return i.level }

// SortOrder 返回排序序号。
func (i *StatementItem) SortOrder() int { return i.sortOrder }

// CurrentText 返回本期金额原文。
func (i *StatementItem) CurrentText() string { return i.currentText }

// PriorText 返回上期金额原文。
func (i *StatementItem) PriorText() string { return i.priorText }

// Current 返回本期金额。
func (i *StatementItem) Current() *float64 { return i.current }

// Prior 返回上期金额。
func (i *StatementItem) Prior() *float64 { return i.prior }

// IsTotal 判断是否为合计行。
func (i *StatementItem) IsTotal() bool { return i.isTotal }

// Statement 是财务报表聚合根。
type Statement struct {
	id          StatementId
	reportID    ReportId
	ownerID     ddd.OwnerID
	kind        StatementKind
	scope       StatementScope
	title       string
	period      string
	currency    string
	unit        string
	columns     []string
	items       []*StatementItem
	method      string
	extractedAt time.Time
}

// NewStatement 创建财务报表。
func NewStatement(
	id StatementId,
	reportID ReportId,
	ownerID ddd.OwnerID,
	kind StatementKind,
	scope StatementScope,
	title, period, currency, unit string,
	columns []string,
	method string,
	now time.Time,
) (*Statement, error) {
	if id.IsZero() {
		return nil, errors.New("report: statement id is required")
	}
	if reportID.IsZero() {
		return nil, errors.New("report: statement report id is required")
	}
	if ownerID.IsZero() {
		return nil, errors.New("report: statement owner is required")
	}
	if !kind.Valid() {
		return nil, fmt.Errorf("report: invalid statement kind %q", kind)
	}
	if scope == "" {
		scope = ScopeConsolidated
	}
	if !scope.Valid() {
		return nil, fmt.Errorf("report: invalid statement scope %q", scope)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = kind.DefaultTitle()
	}
	if currency == "" {
		currency = "CNY"
	}
	return &Statement{
		id:          id,
		reportID:    reportID,
		ownerID:     ownerID,
		kind:        kind,
		scope:       scope,
		title:       title,
		period:      strings.TrimSpace(period),
		currency:    strings.TrimSpace(currency),
		unit:        strings.TrimSpace(unit),
		columns:     append([]string{}, columns...),
		items:       make([]*StatementItem, 0),
		method:      strings.TrimSpace(method),
		extractedAt: now,
	}, nil
}

// RehydrateStatement 从持久化状态重建报表。
func RehydrateStatement(
	id StatementId,
	reportID ReportId,
	ownerID ddd.OwnerID,
	kind StatementKind,
	scope StatementScope,
	title, period, currency, unit string,
	columns []string,
	items []*StatementItem,
	method string,
	extractedAt time.Time,
) *Statement {
	if columns == nil {
		columns = make([]string, 0)
	}
	if items == nil {
		items = make([]*StatementItem, 0)
	}
	return &Statement{
		id: id, reportID: reportID, ownerID: ownerID, kind: kind, scope: scope,
		title: title, period: period, currency: currency, unit: unit,
		columns: columns, items: items, method: method, extractedAt: extractedAt,
	}
}

// ID 返回报表标识。
func (s *Statement) ID() StatementId { return s.id }

// ReportID 返回所属报告。
func (s *Statement) ReportID() ReportId { return s.reportID }

// OwnerID 返回归属用户。
func (s *Statement) OwnerID() ddd.OwnerID { return s.ownerID }

// Kind 返回报表种类。
func (s *Statement) Kind() StatementKind { return s.kind }

// Scope 返回报表口径。
func (s *Statement) Scope() StatementScope { return s.scope }

// Title 返回报表标题。
func (s *Statement) Title() string { return s.title }

// Period 返回报表期间。
func (s *Statement) Period() string { return s.period }

// Currency 返回币种。
func (s *Statement) Currency() string { return s.currency }

// Unit 返回金额单位。
func (s *Statement) Unit() string { return s.unit }

// Columns 返回金额列名。
func (s *Statement) Columns() []string { return append([]string{}, s.columns...) }

// Items 返回行项目（只读副本）。
func (s *Statement) Items() []*StatementItem { return append([]*StatementItem{}, s.items...) }

// Method 返回抽取方式。
func (s *Statement) Method() string { return s.method }

// ExtractedAt 返回抽取时间。
func (s *Statement) ExtractedAt() time.Time { return s.extractedAt }

// AddItem 追加行项目并递增排序。
func (s *Statement) AddItem(item *StatementItem) {
	if item == nil {
		return
	}
	s.items = append(s.items, item)
}
