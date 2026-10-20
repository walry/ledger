// Package extractor 提供财务报告结构化抽取端口的基础设施实现。
package extractor

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// RuleExtractor 基于文档结构、表格和文本规则抽取三大报表与附注。
type RuleExtractor struct{}

// NewRuleExtractor 创建规则抽取器。
func NewRuleExtractor() *RuleExtractor { return &RuleExtractor{} }

var _ reportservice.Extractor = (*RuleExtractor)(nil)

var (
	reAmountToken = regexp.MustCompile(`^[（(]?-?[0-9][0-9,]*(?:\.[0-9]+)?[）)]?$|^--$|^—$|^-$`)
	rePeriod      = regexp.MustCompile(`\d{4}\s*年(?:\s*\d{1,2}\s*月(?:\s*\d{1,2}\s*日)?|度)?`)
	reUnit        = regexp.MustCompile(`单位\s*[：:]\s*([^\s，,；;、]+)`)
	reNoteNo      = regexp.MustCompile(`^\s*((?:[一二三四五六七八九十百]+、)|(?:（[一二三四五六七八九十百]+）)|(?:\d+[\.、]))\s*`)
	reSubNote     = regexp.MustCompile(`(?m)^\s*((?:[一二三四五六七八九十百]+、)|(?:（[一二三四五六七八九十百]+）)|(?:\d+[\.、]))\s*(.+)$`)
)

const maxTextExtractLines = 400

// Extract 执行规则抽取。
func (e *RuleExtractor) Extract(ctx context.Context, in reportservice.ExtractionInput) (reportservice.ExtractionResult, error) {
	if err := ctx.Err(); err != nil {
		return reportservice.ExtractionResult{}, err
	}

	byKey := make(map[string]*reportservice.ExtractedStatement)
	for _, section := range in.Sections {
		if section == nil {
			continue
		}
		tables := section.Tables()
		if len(tables) == 0 {
			continue
		}
		kind, ok := detectKind(section.Title())
		if !ok {
			for _, t := range tables {
				if k, found := detectKind(t.Caption()); found {
					kind, ok = k, true
					break
				}
			}
		}
		if !ok {
			continue
		}
		for _, table := range tables {
			if table.Empty() {
				continue
			}
			stmt := statementFromTable(kind, section.Title(), table, section.Text())
			if stmt == nil {
				continue
			}
			mergeStatement(byKey, stmt)
		}
	}

	for _, kind := range orderedKinds() {
		if hasKind(byKey, kind) {
			continue
		}
		stmt := statementFromText(kind, in.RawText)
		if stmt != nil {
			mergeStatement(byKey, stmt)
		}
	}

	statements := make([]reportservice.ExtractedStatement, 0, len(byKey))
	for _, kind := range orderedKinds() {
		for _, scope := range []report.StatementScope{report.ScopeConsolidated, report.ScopeParent} {
			if stmt, ok := byKey[statementKey(kind, scope)]; ok {
				statements = append(statements, *stmt)
			}
		}
	}

	return reportservice.ExtractionResult{
		Statements: statements,
		Notes:      extractNotes(in.Sections),
		Method:     "rule",
	}, nil
}

func orderedKinds() []report.StatementKind {
	return []report.StatementKind{
		report.StatementBalanceSheet,
		report.StatementIncome,
		report.StatementCashFlow,
	}
}

func statementKey(kind report.StatementKind, scope report.StatementScope) string {
	return kind.String() + "|" + scope.String()
}

func hasKind(m map[string]*reportservice.ExtractedStatement, kind report.StatementKind) bool {
	return m[statementKey(kind, report.ScopeConsolidated)] != nil ||
		m[statementKey(kind, report.ScopeParent)] != nil
}

func mergeStatement(m map[string]*reportservice.ExtractedStatement, stmt *reportservice.ExtractedStatement) {
	if stmt == nil {
		return
	}
	key := statementKey(stmt.Kind, stmt.Scope)
	existing, ok := m[key]
	if !ok || existing == nil {
		m[key] = stmt
		return
	}
	if len(stmt.Columns) > len(existing.Columns) {
		existing.Columns = stmt.Columns
	}
	existing.Items = append(existing.Items, stmt.Items...)
	for i := range existing.Items {
		existing.Items[i].SortOrder = i
	}
}

// ---- 表格抽取 ----

func statementFromTable(kind report.StatementKind, title string, table report.Table, contextText string) *reportservice.ExtractedStatement {
	headers := table.Headers()
	rows := table.Rows()
	if len(rows) == 0 {
		return nil
	}

	labelIdx := labelColumnIndex(headers)
	amountIdx := amountColumnIndexes(headers, labelIdx)
	if len(amountIdx) == 0 {
		for i := range headers {
			if i != labelIdx {
				amountIdx = append(amountIdx, i)
			}
		}
	}
	if len(amountIdx) == 0 {
		return nil
	}

	// 有些解析器会把首行数据当成表头，这里做一次纠正。
	if isDataRow(headers, labelIdx) {
		defaults := defaultColumns(kind)
		fixed := make([]string, 0, len(defaults)+1)
		fixed = append(fixed, "项目")
		fixed = append(fixed, defaults...)
		rows = append([][]string{headers}, rows...)
		headers = fixed
		labelIdx = 0
		amountIdx = amountIdx[:0]
		for i := 1; i < len(headers); i++ {
			amountIdx = append(amountIdx, i)
		}
	}

	columns := columnsFromHeaders(headers, amountIdx, kind)
	scope := detectScope(title)
	stmt := &reportservice.ExtractedStatement{
		Kind:     kind,
		Scope:    scope,
		Title:    firstNonEmpty(strings.TrimSpace(title), table.Caption(), kind.DefaultTitle()),
		Period:   detectPeriod(title + "\n" + contextText),
		Currency: "CNY",
		Unit:     detectUnit(contextText),
		Columns:  columns,
	}

	currentSection := ""
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		label := cell(row, labelIdx)
		if label == "" {
			label = firstNonEmptyCells(row, labelIdx)
		}
		label = cleanLabel(label)
		if label == "" || isHeaderLabel(label) {
			continue
		}

		var current, prior *float64
		var currentText, priorText string
		parsedCount := 0
		for _, idx := range amountIdx {
			raw := cell(row, idx)
			if strings.TrimSpace(raw) == "" {
				continue
			}
			value, ok := parseAmount(raw)
			if !ok {
				continue
			}
			switch parsedCount {
			case 0:
				current, currentText = value, strings.TrimSpace(raw)
			case 1:
				prior, priorText = value, strings.TrimSpace(raw)
			}
			parsedCount++
		}

		if parsedCount == 0 {
			if isSectionLabel(label) {
				currentSection = label
				stmt.Items = append(stmt.Items, reportservice.ExtractedItem{
					Label:     label,
					Level:     0,
					SortOrder: len(stmt.Items),
				})
			}
			continue
		}
		stmt.Items = append(stmt.Items, reportservice.ExtractedItem{
			Label:       label,
			Section:     currentSection,
			Level:       labelLevel(label),
			SortOrder:   len(stmt.Items),
			Current:     current,
			Prior:       prior,
			CurrentText: currentText,
			PriorText:   priorText,
			IsTotal:     isTotalLabel(label),
		})
	}
	if len(stmt.Items) == 0 {
		return nil
	}
	return stmt
}

// ---- 纯文本抽取 ----

func statementFromText(kind report.StatementKind, text string) *reportservice.ExtractedStatement {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	start := -1
	for i, line := range lines {
		if k, ok := detectKind(line); ok && k == kind {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}

	stmt := &reportservice.ExtractedStatement{
		Kind:     kind,
		Scope:    detectScope(lines[start]),
		Title:    strings.TrimSpace(lines[start]),
		Period:   detectPeriod(lines[start]),
		Currency: "CNY",
		Unit:     detectUnit(text),
		Columns:  defaultColumns(kind),
	}
	currentSection := ""
	end := start + maxTextExtractLines
	if end > len(lines) {
		end = len(lines)
	}
	for _, line := range lines[start+1 : end] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if k, ok := detectKind(trimmed); ok && k != kind {
			break
		}
		if strings.Contains(trimmed, "财务报表附注") || strings.Contains(trimmed, "重要会计政策") {
			break
		}
		label, amounts, section := parseTextLine(trimmed)
		if section {
			currentSection = label
			stmt.Items = append(stmt.Items, reportservice.ExtractedItem{
				Label:     label,
				SortOrder: len(stmt.Items),
			})
			continue
		}
		if label == "" || len(amounts) == 0 {
			continue
		}
		item := reportservice.ExtractedItem{
			Label:       label,
			Section:     currentSection,
			Level:       labelLevel(label),
			SortOrder:   len(stmt.Items),
			IsTotal:     isTotalLabel(label),
			CurrentText: amounts[0].text,
			Current:     amounts[0].value,
		}
		if len(amounts) > 1 {
			item.PriorText = amounts[1].text
			item.Prior = amounts[1].value
		}
		stmt.Items = append(stmt.Items, item)
	}
	if len(stmt.Items) == 0 {
		return nil
	}
	return stmt
}

type textAmount struct {
	text  string
	value *float64
}

func parseTextLine(line string) (string, []textAmount, bool) {
	cleaned := strings.TrimSpace(line)
	if cleaned == "" {
		return "", nil, false
	}
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		return "", nil, false
	}

	var amounts []textAmount
	i := len(fields)
	for i > 0 {
		raw := fields[i-1]
		value, ok := parseAmount(raw)
		if !ok && raw != "--" && raw != "-" && raw != "—" {
			break
		}
		if ok {
			amounts = append([]textAmount{{text: raw, value: value}}, amounts...)
		} else {
			amounts = append([]textAmount{{text: raw, value: nil}}, amounts...)
		}
		i--
		if len(amounts) >= 2 {
			break
		}
	}
	label := strings.TrimSpace(strings.Join(fields[:i], " "))
	if len(amounts) == 0 {
		if strings.HasSuffix(cleaned, "：") || strings.HasSuffix(cleaned, ":") || isSectionLabel(cleaned) {
			return strings.TrimRight(cleaned, "：:"), nil, true
		}
		return "", nil, false
	}
	if label == "" || isHeaderLabel(label) {
		return "", nil, false
	}
	return label, amounts, false
}

// ---- 附注抽取 ----

func extractNotes(sections []*report.Section) []reportservice.ExtractedNote {
	start := -1
	for i, section := range sections {
		if section == nil {
			continue
		}
		if isNoteHeading(section.Title()) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil
	}

	notes := make([]reportservice.ExtractedNote, 0)
	for _, section := range sections[start:] {
		if section == nil {
			continue
		}
		title := strings.TrimSpace(section.Title())
		content := strings.TrimSpace(section.Text())
		if title == "" && content == "" {
			continue
		}
		if title != "" && content == title {
			content = ""
		}
		notes = append(notes, splitSubNotes(title, content)...)
	}
	for i := range notes {
		notes[i].SortOrder = i
	}
	return notes
}

func splitSubNotes(title, content string) []reportservice.ExtractedNote {
	baseNo := ""
	if m := reNoteNo.FindStringSubmatch(title); len(m) > 0 {
		baseNo = strings.TrimSpace(m[1])
		title = strings.TrimSpace(title[len(m[0]):])
	}
	noteType := noteTypeFor(title)

	matches := reSubNote.FindAllStringSubmatchIndex(content, -1)
	if len(matches) == 0 {
		if strings.TrimSpace(title) == "" && strings.TrimSpace(content) == "" {
			return nil
		}
		return []reportservice.ExtractedNote{{
			NoteNo:   baseNo,
			NoteType: noteType,
			Title:    title,
			Content:  strings.TrimSpace(content),
		}}
	}

	out := make([]reportservice.ExtractedNote, 0, len(matches))
	for i, m := range matches {
		no := strings.TrimSpace(content[m[2]:m[3]])
		subTitle := strings.TrimSpace(content[m[4]:m[5]])
		end := len(content)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		body := strings.TrimSpace(content[m[1]:end])
		if body == subTitle {
			body = ""
		}
		out = append(out, reportservice.ExtractedNote{
			NoteNo:   no,
			NoteType: noteTypeFor(subTitle),
			Title:    subTitle,
			Content:  body,
		})
	}
	return out
}

func isNoteHeading(title string) bool {
	t := normalize(title)
	if t == "" {
		return false
	}
	for _, kw := range []string{"附注", "财务报表附注", "重要会计政策", "合并财务报表项目注释"} {
		if strings.Contains(t, normalize(kw)) {
			return true
		}
	}
	return false
}

func noteTypeFor(title string) string {
	t := normalize(title)
	switch {
	case strings.Contains(t, "会计政策"), strings.Contains(t, "会计估计"):
		return "accounting_policy"
	case strings.Contains(t, "注释"), strings.Contains(t, "附注"):
		return "account_note"
	default:
		return "other"
	}
}

// ---- 通用工具 ----

func detectKind(text string) (report.StatementKind, bool) {
	t := normalize(text)
	switch {
	case strings.Contains(t, "现金流量表"):
		return report.StatementCashFlow, true
	case strings.Contains(t, "资产负债表"):
		return report.StatementBalanceSheet, true
	case strings.Contains(t, "利润表"), strings.Contains(t, "损益表"):
		return report.StatementIncome, true
	default:
		return "", false
	}
}

func detectScope(text string) report.StatementScope {
	if strings.Contains(normalize(text), "母公司") {
		return report.ScopeParent
	}
	return report.ScopeConsolidated
}

func normalize(s string) string {
	replacer := strings.NewReplacer(
		" ", "", "\t", "", "\n", "", "\r", "",
		"（", "(", "）", ")", "：", ":", "，", ",",
	)
	return strings.ToLower(replacer.Replace(strings.TrimSpace(s)))
}

func labelColumnIndex(headers []string) int {
	if len(headers) == 0 {
		return 0
	}
	if strings.Contains(normalize(headers[0]), "行次") && len(headers) > 1 {
		return 1
	}
	return 0
}

func amountColumnIndexes(headers []string, labelIdx int) []int {
	out := make([]int, 0, len(headers))
	for i, h := range headers {
		if i == labelIdx {
			continue
		}
		n := normalize(h)
		if n == "" {
			continue
		}
		if strings.Contains(n, "附注") || strings.Contains(n, "行次") || strings.Contains(n, "项目") {
			continue
		}
		if strings.Contains(n, "期末") || strings.Contains(n, "期初") ||
			strings.Contains(n, "年初") || strings.Contains(n, "本期") ||
			strings.Contains(n, "上期") || strings.Contains(n, "本年") ||
			strings.Contains(n, "上年") || strings.Contains(n, "金额") ||
			strings.Contains(n, "余额") || strings.Contains(n, "value") {
			out = append(out, i)
		}
	}
	return out
}

func columnsFromHeaders(headers []string, amountIdx []int, kind report.StatementKind) []string {
	defaults := defaultColumns(kind)
	out := make([]string, 0, len(defaults))
	for i, idx := range amountIdx {
		if i >= len(defaults) {
			break
		}
		h := strings.TrimSpace(cell(headers, idx))
		if h == "" {
			h = defaults[i]
		}
		out = append(out, h)
	}
	for len(out) < len(defaults) {
		out = append(out, defaults[len(out)])
	}
	return out
}

func defaultColumns(kind report.StatementKind) []string {
	switch kind {
	case report.StatementBalanceSheet:
		return []string{"期末余额", "期初余额"}
	default:
		return []string{"本期金额", "上期金额"}
	}
}

func isDataRow(cells []string, labelIdx int) bool {
	for i, c := range cells {
		if i == labelIdx {
			continue
		}
		if _, ok := parseAmount(c); ok {
			return true
		}
	}
	return false
}

func isHeaderLabel(label string) bool {
	n := normalize(label)
	if n == "" || n == "项目" || n == "行次" || n == "附注" {
		return true
	}
	for _, kw := range []string{"期末余额", "期初余额", "年初余额", "本期金额", "上期金额", "本年金额", "上年金额"} {
		if n == normalize(kw) {
			return true
		}
	}
	return false
}

func isSectionLabel(label string) bool {
	trimmed := strings.TrimSpace(label)
	if trimmed == "" {
		return false
	}
	if isTotalLabel(trimmed) {
		return false
	}
	if strings.HasSuffix(trimmed, "：") || strings.HasSuffix(trimmed, ":") {
		return true
	}
	if regexp.MustCompile(`^[一二三四五六七八九十百]+、`).MatchString(trimmed) {
		return true
	}
	return strings.Contains(trimmed, "流动资产") || strings.Contains(trimmed, "非流动资产") ||
		strings.Contains(trimmed, "流动负债") || strings.Contains(trimmed, "非流动负债") ||
		strings.Contains(trimmed, "所有者权益") || strings.Contains(trimmed, "经营活动") ||
		strings.Contains(trimmed, "投资活动") || strings.Contains(trimmed, "筹资活动")
}

func isTotalLabel(label string) bool {
	n := normalize(label)
	return strings.Contains(n, "合计") || strings.Contains(n, "总计") || strings.Contains(n, "小计")
}

func labelLevel(label string) int {
	trimmed := label
	level := 0
	for strings.HasPrefix(trimmed, " ") || strings.HasPrefix(trimmed, "　") {
		level++
		if strings.HasPrefix(trimmed, " ") {
			trimmed = trimmed[1:]
		} else {
			trimmed = strings.TrimPrefix(trimmed, "　")
		}
	}
	for _, prefix := range []string{"（一）", "（二）", "(一)", "(二)"} {
		if strings.HasPrefix(trimmed, prefix) {
			level++
		}
	}
	return level
}

func cleanLabel(label string) string {
	label = strings.TrimSpace(label)
	label = strings.Trim(label, "|")
	return strings.TrimSpace(label)
}

func cell(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func firstNonEmptyCells(row []string, labelIdx int) string {
	for i, c := range row {
		if i == labelIdx {
			continue
		}
		if strings.TrimSpace(c) != "" {
			// 第一个非空单元格如果不是金额，则视为标签。
			if _, ok := parseAmount(c); !ok {
				return strings.TrimSpace(c)
			}
		}
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func detectPeriod(text string) string {
	if m := rePeriod.FindString(strings.TrimSpace(text)); m != "" {
		return strings.Join(strings.Fields(m), " ")
	}
	return ""
}

func detectUnit(text string) string {
	if m := reUnit.FindStringSubmatch(text); len(m) > 1 {
		return strings.TrimSpace(m[1])
	}
	n := normalize(text)
	switch {
	case strings.Contains(n, "万元"):
		return "万元"
	case strings.Contains(n, "亿元"):
		return "亿元"
	default:
		return "元"
	}
}

func parseAmount(raw string) (*float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, false
	}
	s = strings.ReplaceAll(s, ",", "")
	s = strings.ReplaceAll(s, "，", "")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.TrimPrefix(s, "¥")
	s = strings.TrimPrefix(s, "￥")
	if s == "" || s == "-" || s == "--" || s == "—" || s == "/" || s == "不适用" {
		return nil, false
	}
	negative := false
	if strings.HasPrefix(s, "(") && strings.HasSuffix(s, ")") {
		negative = true
		s = strings.TrimSuffix(strings.TrimPrefix(s, "("), ")")
	}
	if strings.HasPrefix(s, "（") && strings.HasSuffix(s, "）") {
		negative = true
		s = strings.TrimSuffix(strings.TrimPrefix(s, "（"), "）")
	}
	for _, unit := range []string{"万元", "亿元", "元"} {
		s = strings.TrimSuffix(s, unit)
	}
	if !reAmountToken.MatchString(strings.TrimSpace(raw)) {
		// 允许带货币符号或单位的金额，但拒绝明显非金额文本。
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return nil, false
		}
	}
	value, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, false
	}
	if negative {
		value = -value
	}
	return &value, true
}
