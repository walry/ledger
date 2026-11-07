package report

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// NullReason 说明一个事实为什么没有数值。
//
// 空值必须能区分「报表上印的是 -」「这一格是空白」「原文写的是 不适用」
// 与「读到了内容但解析失败」。前三种是报表作者的表达，第四种是抽取缺陷；
// 压成一个 nil 之后，抽取质量无从度量，人工校对也不知道该补哪一格。
type NullReason string

const (
	// NullDash 原文是省略号代替符：- / — / － / --。
	NullDash NullReason = "dash"
	// NullBlank 原文空白。
	NullBlank NullReason = "blank"
	// NullNA 原文写明不适用：不适用 / N/A / 无。
	NullNA NullReason = "na"
	// NullParseError 单元格有内容但解析失败。
	NullParseError NullReason = "parse_error"
)

// Valid 判断空值原因是否已知。
func (r NullReason) Valid() bool {
	switch r {
	case NullDash, NullBlank, NullNA, NullParseError:
		return true
	default:
		return false
	}
}

// String 返回字符串形式。
func (r NullReason) String() string { return string(r) }

// FactOrigin 说明一个事实的来源。
type FactOrigin string

const (
	// OriginExtract 解析抽取（可能经过自动映射）。
	OriginExtract FactOrigin = "extract"
	// OriginManual 人工校对覆盖。
	OriginManual FactOrigin = "manual"
)

// Valid 判断来源是否已知。
func (o FactOrigin) Valid() bool { return o == OriginExtract || o == OriginManual }

// String 返回字符串形式。
func (o FactOrigin) String() string { return string(o) }

// Fact 是一个「标准科目 × 期间 × 口径」的金额事实（值对象）。
//
// 它对应 report_facts 一行：不再有「本期/上期」两列，期间是独立维度。
// value 是换算到「元」后的机器值，raw_value / raw_text 保留报表上印的原样，
// 三者一起才能回答「这个 1 亿是 10000 万元换算来的」。
//
// sortOrder 是来源行在报表中的顺序，也进主键：同一科目可能被多行命中
// （主科目 + 其中项），事实全部保留，读取时按 sortOrder 升序取第一条非空值。
type Fact struct {
	accountCode string
	periodID    int64
	sortOrder   int
	value       *float64
	rawValue    *float64
	rawText     string
	nullReason  NullReason
	origin      FactOrigin
	confidence  *float64
}

// NewFact 创建一个抽取得到的事实。
//
// value 为 nil 且 nullReason 为空表示「不知道这一格是什么」——允许存在，
// 但不能与「明确是空」混为一谈。value 非空时不允许再带 nullReason：
// 有值又说它是空白，属于调用方逻辑错误，当场报错比落库后才发现好。
func NewFact(accountCode string, periodID int64, sortOrder int, value, rawValue *float64, rawText string, nullReason NullReason, confidence *float64) (Fact, error) {
	accountCode = strings.TrimSpace(accountCode)
	if accountCode == "" {
		return Fact{}, errors.New("report: fact account code is required")
	}
	if periodID <= 0 {
		return Fact{}, errors.New("report: fact period id must be persisted")
	}
	if sortOrder < 0 {
		return Fact{}, fmt.Errorf("report: fact sort order %d is negative", sortOrder)
	}
	if nullReason != "" && !nullReason.Valid() {
		return Fact{}, fmt.Errorf("report: unknown null reason %q", nullReason)
	}
	if value != nil && nullReason != "" {
		return Fact{}, fmt.Errorf("report: fact has a value and a null reason %q", nullReason)
	}
	if confidence != nil && (*confidence < 0 || *confidence > 1) {
		return Fact{}, fmt.Errorf("report: fact confidence %v out of range [0,1]", *confidence)
	}
	return Fact{
		accountCode: accountCode,
		periodID:    periodID,
		sortOrder:   sortOrder,
		value:       value,
		rawValue:    rawValue,
		rawText:     strings.TrimSpace(rawText),
		nullReason:  nullReason,
		origin:      OriginExtract,
		confidence:  confidence,
	}, nil
}

// RehydrateFact 从持久化状态重建事实（含来源）。
func RehydrateFact(accountCode string, periodID int64, sortOrder int, value, rawValue *float64, rawText string, nullReason NullReason, origin FactOrigin, confidence *float64) Fact {
	if origin == "" {
		origin = OriginExtract
	}
	return Fact{
		accountCode: accountCode,
		periodID:    periodID,
		sortOrder:   sortOrder,
		value:       value,
		rawValue:    rawValue,
		rawText:     rawText,
		nullReason:  nullReason,
		origin:      origin,
		confidence:  confidence,
	}
}

// AccountCode 返回标准科目代码。
func (f Fact) AccountCode() string { return f.accountCode }

// PeriodID 返回期间维度主键。
func (f Fact) PeriodID() int64 { return f.periodID }

// SortOrder 返回来源行序号（同一科目的取值优先级）。
func (f Fact) SortOrder() int { return f.sortOrder }

// Value 返回换算到元的金额，nil 表示无值。
func (f Fact) Value() *float64 { return f.value }

// RawValue 返回报表上印的金额（未做单位换算）。
func (f Fact) RawValue() *float64 { return f.rawValue }

// RawText 返回报表单元格原文（用于区分 - 与空白）。
func (f Fact) RawText() string { return f.rawText }

// NullReason 返回无值原因，空表示未标注。
func (f Fact) NullReason() NullReason { return f.nullReason }

// Origin 返回事实来源。
func (f Fact) Origin() FactOrigin { return f.origin }

// Confidence 返回抽取置信度，nil 表示未知。
func (f Fact) Confidence() *float64 { return f.confidence }

// HasValue 判断是否取到了数值。
func (f Fact) HasValue() bool { return f.value != nil }

// IsZero 判断是否为零值（未构造）。
func (f Fact) IsZero() bool { return f.accountCode == "" && f.periodID == 0 }

// RowPlaceholderCode 返回「这一行还没映射到科目」时事实的占位科目代码。
//
// 事实的价值不止参与指标：详情页要回显原文数值，映射面板要先看到数、
// 再决定映射到哪个科目。没有科目代码时用一个绝不会与标准科目冲突的前缀占位，
// 有效事实视图把占位事实排除在指标之外；人工确认映射后原地改成真科目，
// 指标立刻跟着变，不必等下一次解析。
func RowPlaceholderCode(kind StatementKind, sortOrder int) string {
	return fmt.Sprintf("@row:%s:%d", kind.String(), sortOrder)
}

// IsRowPlaceholderCode 判断科目代码是否只是占位（未映射行的数值）。
func IsRowPlaceholderCode(code string) bool { return strings.HasPrefix(code, "@row:") }

// FactOverride 是人工校对后的金额（对应 report_fact_overrides 一行）。
//
// 键是 (报告, 口径, 科目, 期间)——**故意不带 run**：
// 人工值不随重新解析丢失。旧模型里校对结果挂在报表行上，重解析一次
// 就跟着级联删除，分析师校完再点「重新解析」等于白干。
//
// 重解析后若该科目已不存在，这条记录成为孤儿，被有效视图自然忽略。
type FactOverride struct {
	reportID    ReportId
	scope       StatementScope
	accountCode string
	periodID    int64
	value       *float64
	rawText     string
	confirmed   bool
	modifiedBy  string
	modifiedAt  time.Time
}

// NewFactOverride 创建一条人工校对记录。
//
// value 以「元」为单位，与 Fact.value 同一量纲——有效事实视图把两者放在
// 同一个 coalesce 里比较，量纲一旦不同，差额就是四个数量级，而且不会报错。
// 界面上收的是披露单位，换算由应用层（scaleToYuan）负责。
//
// value 为 nil 表示人工确认「这里确实没有数」，用来压掉抽取误读出来的值。
func NewFactOverride(reportID ReportId, scope StatementScope, accountCode string, periodID int64, value *float64, rawText, modifiedBy string, confirmed bool, at time.Time) (FactOverride, error) {
	if reportID.IsZero() {
		return FactOverride{}, errors.New("report: override report id is required")
	}
	if !scope.Valid() {
		return FactOverride{}, fmt.Errorf("report: invalid override scope %q", scope)
	}
	accountCode = strings.TrimSpace(accountCode)
	if accountCode == "" {
		return FactOverride{}, errors.New("report: override account code is required")
	}
	if periodID <= 0 {
		return FactOverride{}, errors.New("report: override period id must be persisted")
	}
	t := at.UTC()
	return FactOverride{
		reportID:    reportID,
		scope:       scope,
		accountCode: accountCode,
		periodID:    periodID,
		value:       value,
		rawText:     strings.TrimSpace(rawText),
		confirmed:   confirmed,
		modifiedBy:  strings.TrimSpace(modifiedBy),
		modifiedAt:  t,
	}, nil
}

// RehydrateFactOverride 从持久化状态重建校对记录。
func RehydrateFactOverride(reportID ReportId, scope StatementScope, accountCode string, periodID int64, value *float64, rawText string, confirmed bool, modifiedBy string, at time.Time) FactOverride {
	return FactOverride{
		reportID: reportID, scope: scope, accountCode: accountCode, periodID: periodID,
		value: value, rawText: rawText, confirmed: confirmed, modifiedBy: modifiedBy, modifiedAt: at,
	}
}

// ReportID 返回所属报告。
func (o FactOverride) ReportID() ReportId { return o.reportID }

// Scope 返回报表口径。
func (o FactOverride) Scope() StatementScope { return o.scope }

// AccountCode 返回标准科目代码。
func (o FactOverride) AccountCode() string { return o.accountCode }

// PeriodID 返回期间维度主键。
func (o FactOverride) PeriodID() int64 { return o.periodID }

// Value 返回人工值，nil 表示人工确认无值。
func (o FactOverride) Value() *float64 { return o.value }

// RawText 返回人工填写的原文。
func (o FactOverride) RawText() string { return o.rawText }

// Confirmed 判断是否已确认。
func (o FactOverride) Confirmed() bool { return o.confirmed }

// ModifiedBy 返回修改者。
func (o FactOverride) ModifiedBy() string { return o.modifiedBy }

// ModifiedAt 返回修改时间。
func (o FactOverride) ModifiedAt() time.Time { return o.modifiedAt }

// Key 返回该记录在有效事实视图里的连接键（科目 + 期间）。
func (o FactOverride) Key() string {
	return fmt.Sprintf("%s|%d", o.accountCode, o.periodID)
}
