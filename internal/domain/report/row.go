package report

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// MappingStatus 是一行原文到标准科目的映射状态。
//
// 关键区别在 auto 与 confirmed / manual：auto 是机器猜的，可以随 matcher
// 升级而变；confirmed / manual 是人给的，必须一直压过机器结果。
// 旧模型只把人工覆盖落库、自动匹配每次重算，导致「同一份报告、不同时间
// 看，指标不一样」，而且没人能说清是哪一步变了。
type MappingStatus string

const (
	// MappingUnmapped 未匹配到任何科目。
	MappingUnmapped MappingStatus = "unmapped"
	// MappingAuto 自动匹配（可被后续人工操作覆盖）。
	MappingAuto MappingStatus = "auto"
	// MappingConfirmed 人工确认了自动匹配的结果。
	MappingConfirmed MappingStatus = "confirmed"
	// MappingManual 人工指定了另一个科目。
	MappingManual MappingStatus = "manual"
	// MappingRejected 人工否决：这一行不应映射到任何科目。
	MappingRejected MappingStatus = "rejected"
	// MappingSection 标题/分组行，不参与映射。
	MappingSection MappingStatus = "section"
)

// Valid 判断状态是否已知。
func (s MappingStatus) Valid() bool {
	switch s {
	case MappingUnmapped, MappingAuto, MappingConfirmed, MappingManual, MappingRejected, MappingSection:
		return true
	default:
		return false
	}
}

// String 返回字符串形式。
func (s MappingStatus) String() string { return string(s) }

// HumanConfirmed 判断是否由人工确定（不会被重算覆盖）。
func (s MappingStatus) HumanConfirmed() bool {
	return s == MappingConfirmed || s == MappingManual || s == MappingRejected
}

// Mapping 是一行的映射结果（值对象）。
type Mapping struct {
	code       string
	status     MappingStatus
	confidence *float64
	by         string
	at         *time.Time
}

// Unmapped 返回「未映射」的零状态映射。
func Unmapped() Mapping { return Mapping{status: MappingUnmapped} }

// SectionMapping 返回「标题/分组行」的映射状态。
//
// 「流动资产：」这类行是报表结构而不是科目。给它单独的状态，是为了让
// 「还有多少行没映射」这个数字有意义：分母里不该混进本来就没有金额的行，
// 否则覆盖率永远到不了 100%，分析师只能学会忽略这个指标。
func SectionMapping() Mapping { return Mapping{status: MappingSection} }

// NewAutoMapping 创建自动匹配结果。
func NewAutoMapping(code string, confidence *float64, at time.Time) (Mapping, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return Mapping{}, errors.New("report: auto mapping code is required")
	}
	if confidence != nil && (*confidence < 0 || *confidence > 1) {
		return Mapping{}, fmt.Errorf("report: mapping confidence %v out of range [0,1]", *confidence)
	}
	t := at.UTC()
	return Mapping{code: code, status: MappingAuto, confidence: confidence, at: &t}, nil
}

// RehydrateMapping 从持久化状态重建映射。
func RehydrateMapping(code string, status MappingStatus, confidence *float64, by string, at *time.Time) Mapping {
	if status == "" {
		status = MappingUnmapped
	}
	return Mapping{code: code, status: status, confidence: confidence, by: by, at: at}
}

// Code 返回科目代码，空表示未映射。
func (m Mapping) Code() string { return m.code }

// Status 返回映射状态。
func (m Mapping) Status() MappingStatus { return m.status }

// Confidence 返回置信度，nil 表示未知。
func (m Mapping) Confidence() *float64 { return m.confidence }

// By 返回最后操作人。
func (m Mapping) By() string { return m.by }

// At 返回最后操作时间。
func (m Mapping) At() *time.Time { return m.at }

// IsMapped 判断是否已映射到某个科目。
func (m Mapping) IsMapped() bool {
	return m.code != "" && m.status != MappingUnmapped && m.status != MappingRejected
}

// IsZero 判断是否为零值（未构造）。
func (m Mapping) IsZero() bool { return m.code == "" && m.status == "" }

// Confirmed 返回人工确认后的映射。
//
// 保留自动匹配时的置信度：它仍然是「机器当年有多确定」的历史事实。
func (m Mapping) Confirmed(by string, at time.Time) Mapping {
	if m.code == "" {
		return m
	}
	cp := m
	cp.status = MappingConfirmed
	cp.by = strings.TrimSpace(by)
	t := at.UTC()
	cp.at = &t
	return cp
}

// Manual 返回人工改派的映射。
func (m Mapping) Manual(code, by string, at time.Time) (Mapping, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return Mapping{}, errors.New("report: manual mapping code is required")
	}
	t := at.UTC()
	return Mapping{code: code, status: MappingManual, by: strings.TrimSpace(by), at: &t}, nil
}

// Rejected 返回人工否决后的映射（清空科目，保留操作痕迹）。
func (m Mapping) Rejected(by string, at time.Time) Mapping {
	t := at.UTC()
	return Mapping{code: "", status: MappingRejected, by: strings.TrimSpace(by), at: &t}
}

// Row 是报表里的一行原文（值对象，对应 report_fact_rows 一行）。
//
// 它只描述「报表上印了什么」，以及这一行被映射到哪个标准科目；
// 金额不在这里，在 Fact 里按期间展开。未映射的行同样保留——
// 这样「还有多少行没识别」才是可数的，而不是只能靠日志猜。
type Row struct {
	label     string
	section   string
	level     int
	sortOrder int
	isTotal   bool
	mapping   Mapping
	source    RowSource
}

// NewRow 创建一行原文。
func NewRow(label, section string, level, sortOrder int, isTotal bool) (*Row, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, errors.New("report: row label is required")
	}
	if level < 0 {
		level = 0
	}
	return &Row{
		label:     label,
		section:   strings.TrimSpace(section),
		level:     level,
		sortOrder: sortOrder,
		isTotal:   isTotal,
		mapping:   Unmapped(),
	}, nil
}

// RehydrateRow 从持久化状态重建行。
func RehydrateRow(label, section string, level, sortOrder int, isTotal bool, mapping Mapping) *Row {
	if mapping.IsZero() {
		mapping = Unmapped()
	}
	return &Row{
		label: label, section: section, level: level,
		sortOrder: sortOrder, isTotal: isTotal, mapping: mapping,
	}
}

// RowSource 说明一行原文是从哪里读出来的（值对象）。
//
// 只存「机器值 + 科目代码」时，详情页上的一个数字无法回答「它是从哪一页、
// 哪张表、哪一行读来的」，人工校对只能凭记忆去翻 PDF。来源必须和值一起落库：
// 它是抽取结论的证据，重跑一次解析就会变，事后补齐不了。
//
// page 是源文件页码（PDF 从 1 起；Excel/Word 没有页码，记 0）；
// table 是源表格的名称（PDF 的报表标题 / Excel 的 sheet 名 / Word 的表标题）；
// rowIndex 是该行在源表格数据行里的序号（从 1 起，便于人对照）；
// text 是原始行文本，各单元格用「 | 」拼接，人工一眼就能看出列有没有错位。
type RowSource struct {
	page     int
	table    string
	rowIndex int
	text     string
}

// NewRowSource 创建一个来源描述。负页码与负数行号按 0 处理，不做校验：
// 来源是辅助信息，缺失不该让一整次解析失败。
func NewRowSource(page int, table string, rowIndex int, text string) RowSource {
	if page < 0 {
		page = 0
	}
	if rowIndex < 0 {
		rowIndex = 0
	}
	return RowSource{
		page:     page,
		table:    strings.TrimSpace(table),
		rowIndex: rowIndex,
		text:     strings.TrimSpace(text),
	}
}

// Page 返回源文件页码，0 表示该格式没有页码。
func (s RowSource) Page() int { return s.page }

// Table 返回源表格名称，空表示不是从表格读出来的。
func (s RowSource) Table() string { return s.table }

// RowIndex 返回该行在源表格数据行里的序号（从 1 起）。
func (s RowSource) RowIndex() int { return s.rowIndex }

// Text 返回原始行文本。
func (s RowSource) Text() string { return s.text }

// IsZero 判断来源是否缺失。
func (s RowSource) IsZero() bool {
	return s.page == 0 && s.table == "" && s.rowIndex == 0 && s.text == ""
}

// Source 返回这一行的来源，零值表示来源未知（如纯文本兜底抽取）。
func (r *Row) Source() RowSource { return r.source }

// SetSource 记录这一行的来源。
func (r *Row) SetSource(src RowSource) { r.source = src }

// Label 返回原文项目名称。
func (r *Row) Label() string { return r.label }

// Section 返回所属分组。
func (r *Row) Section() string { return r.section }

// Level 返回层级（原文缩进）。
func (r *Row) Level() int { return r.level }

// SortOrder 返回在报表中的顺序，也是同一科目多行命中时的取值优先级。
func (r *Row) SortOrder() int { return r.sortOrder }

// IsTotal 判断是否为合计行。
func (r *Row) IsTotal() bool { return r.isTotal }

// Mapping 返回映射结果。
func (r *Row) Mapping() Mapping { return r.mapping }

// AutoMatch 写入自动匹配结果。
func (r *Row) AutoMatch(code string, confidence *float64, at time.Time) error {
	m, err := NewAutoMapping(code, confidence, at)
	if err != nil {
		return err
	}
	r.mapping = m
	return nil
}

// Confirm 人工确认当前映射。未映射的行确认无意义，返回错误。
func (r *Row) Confirm(by string, at time.Time) error {
	if r.mapping.code == "" {
		return errors.New("report: cannot confirm a row with no mapped account")
	}
	r.mapping = r.mapping.Confirmed(by, at)
	return nil
}

// AssignManually 人工改派科目。
func (r *Row) AssignManually(code, by string, at time.Time) error {
	m, err := r.mapping.Manual(code, by, at)
	if err != nil {
		return err
	}
	r.mapping = m
	return nil
}

// RejectMapping 人工否决该行的映射。
func (r *Row) RejectMapping(by string, at time.Time) {
	r.mapping = r.mapping.Rejected(by, at)
}
