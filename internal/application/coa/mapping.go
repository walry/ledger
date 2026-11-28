// Package coa 提供「报表行 → 标准科目」映射确认的应用用例。
package coa

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	coadomain "github.com/walry/ledger/internal/domain/coa"
	ddd "github.com/walry/ledger/internal/domain/ddd"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/pkg/clock"
)

const (
	scopeConsolidated = "consolidated"
	scopeParent       = "parent"
	requiredMustLevel = "must"
)

// MappingItem 是一行报表科目的映射全貌。
//
// M5 起它全部来自落库的映射结果（report_fact_rows.mapping_*），
// 不再在读的时候重跑一遍 matcher：自动匹配在解析时就算好并落库了，
// 读的时候再算一遍，等于「面板上看到的」和「指标用的」是两个时刻的答案。
type MappingItem struct {
	StatementID string `json:"statementId"`
	SortOrder   int    `json:"sortOrder"`
	Label       string `json:"label"`
	Section     string `json:"section,omitempty"`
	Level       int    `json:"level"`
	// Cells 按列序给出该行的金额（披露单位），列标签见 Periods。
	// 季报有三列（本季度 / 年初至今 / 上年同期），面板不能只认两列。
	Cells   []*float64 `json:"cells,omitempty"`
	Periods []string   `json:"periods,omitempty"`
	Unit    string     `json:"unit,omitempty"`
	// Current / Prior 是 Cells[0] / Cells[1] 的兼容投影。
	Current *float64 `json:"current,omitempty"`
	Prior   *float64 `json:"prior,omitempty"`

	SuggestedCode string  `json:"suggestedCode,omitempty"`
	Confidence    float64 `json:"confidence,omitempty"`
	Code          string  `json:"code,omitempty"`
	Source        string  `json:"source"`
}

// MappingSummary 是这份报告映射状态的一页纸。
type MappingSummary struct {
	Total      int `json:"total"`
	Mapped     int `json:"mapped"`
	Confirmed  int `json:"confirmed"`
	Manual     int `json:"manual"`
	Rejected   int `json:"rejected"`
	Unmapped   int `json:"unmapped"`
	Section    int `json:"section"`
	MustTotal  int `json:"mustTotal"`
	MustMapped int `json:"mustMapped"`
}

// ListMappingsCommand 是查询映射的入参。
type ListMappingsCommand struct {
	ReportID string
	Scope    string
}

// ListMappingsResult 是映射清单。
type ListMappingsResult struct {
	ReportID string         `json:"reportId"`
	Scope    string         `json:"scope"`
	Items    []MappingItem  `json:"items"`
	Summary  MappingSummary `json:"summary"`
}

// ListMappingsUseCase 查询一份报告的映射清单。
type ListMappingsUseCase struct {
	reports   reportdomain.Repository
	snapshots reportdomain.SnapshotRepository
	catalog   coadomain.Catalog
}

// NewListMappingsUseCase 创建查询用例。
func NewListMappingsUseCase(
	reports reportdomain.Repository,
	snapshots reportdomain.SnapshotRepository,
	catalog coadomain.Catalog,
) *ListMappingsUseCase {
	return &ListMappingsUseCase{reports: reports, snapshots: snapshots, catalog: catalog}
}

// Execute 返回该报告在指定口径下的全部映射行。
func (uc *ListMappingsUseCase) Execute(ctx context.Context, cmd ListMappingsCommand) (ListMappingsResult, error) {
	scope := normalizeScope(cmd.Scope)
	result := ListMappingsResult{ReportID: cmd.ReportID, Scope: scope, Items: make([]MappingItem, 0, 64)}
	snapshot, err := loadSnapshot(ctx, uc.reports, uc.snapshots, cmd.ReportID, "mapping")
	if err != nil {
		return ListMappingsResult{}, err
	}
	mappedMust := map[string]bool{}

	for _, stmt := range snapshot.Statements() {
		if stmt.Scope().String() != scope {
			continue
		}
		statementID := reportdomain.StatementKey(stmt.Kind(), stmt.Scope())
		for _, row := range stmt.Rows() {
			mapping := row.Mapping()
			if mapping.Status() == reportdomain.MappingSection {
				result.Items = append(result.Items, MappingItem{
					StatementID: statementID,
					SortOrder:   row.SortOrder(),
					Label:       row.Label(),
					Level:       row.Level(),
					Source:      mapping.Status().String(),
				})
				result.Summary.Total++
				result.Summary.Section++
				continue
			}
			cells, periods := mappingCells(snapshot, stmt, row)
			item := MappingItem{
				StatementID: statementID,
				SortOrder:   row.SortOrder(),
				Label:       row.Label(),
				Section:     row.Section(),
				Level:       row.Level(),
				Cells:       cells,
				Periods:     periods,
				Unit:        stmt.Unit(),
				Code:        mapping.Code(),
				Source:      mapping.Status().String(),
			}
			// 兼容投影：与 Cells 同源，不会各算一套。
			if len(cells) > 0 {
				item.Current = cells[0]
			}
			if len(cells) > 1 {
				item.Prior = cells[1]
			}
			if mapping.Status() == reportdomain.MappingAuto {
				item.SuggestedCode = mapping.Code()
				if c := mapping.Confidence(); c != nil {
					item.Confidence = *c
				}
			}
			result.Items = append(result.Items, item)
			tally(&result.Summary, item, mappedMust)
		}
	}

	for _, account := range uc.catalog.Accounts() {
		if account.Required != requiredMustLevel {
			continue
		}
		result.Summary.MustTotal++
		if mappedMust[account.Code] {
			result.Summary.MustMapped++
		}
	}
	return result, nil
}

func tally(summary *MappingSummary, row MappingItem, mappedMust map[string]bool) {
	summary.Total++
	switch reportdomain.MappingStatus(row.Source) {
	case reportdomain.MappingConfirmed:
		summary.Confirmed++
	case reportdomain.MappingManual:
		summary.Manual++
	case reportdomain.MappingRejected:
		summary.Rejected++
		return
	case reportdomain.MappingUnmapped:
		summary.Unmapped++
		return
	}
	if row.Code != "" {
		summary.Mapped++
		mappedMust[row.Code] = true
	}
}

// MappingUpdate 是一次人工决定。
type MappingUpdate struct {
	StatementID string `json:"statementId"`
	SortOrder   int    `json:"sortOrder"`
	Code        string `json:"code"`
	Status      string `json:"status"`
}

// UpdateMappingsCommand 是批量确认的入参。
type UpdateMappingsCommand struct {
	ReportID string
	Items    []MappingUpdate
}

// UpdateMappingsResult 返回写入结果。
type UpdateMappingsResult struct {
	Updated int `json:"updated"`
}

// UpdateMappingsUseCase 批量确认 / 修正 / 否决映射。
type UpdateMappingsUseCase struct {
	reports   reportdomain.Repository
	snapshots reportdomain.SnapshotRepository
	rows      reportdomain.RowMappingRepository
	catalog   coadomain.Catalog
	clk       clock.Clock
}

// NewUpdateMappingsUseCase 创建更新用例。
func NewUpdateMappingsUseCase(
	reports reportdomain.Repository,
	snapshots reportdomain.SnapshotRepository,
	rows reportdomain.RowMappingRepository,
	catalog coadomain.Catalog,
	clk clock.Clock,
) *UpdateMappingsUseCase {
	return &UpdateMappingsUseCase{reports: reports, snapshots: snapshots, rows: rows, catalog: catalog, clk: clk}
}

// Execute 校验并写入。
//
// 校验三件事：行确实属于这份报告、科目编码存在、状态合法。
// 任何一条不满足都整体拒绝，不做部分写入——半套映射比没有映射更难排查。
func (uc *UpdateMappingsUseCase) Execute(ctx context.Context, cmd UpdateMappingsCommand) (UpdateMappingsResult, error) {
	if len(cmd.Items) == 0 {
		return UpdateMappingsResult{}, errors.New("mapping: no items to update")
	}
	snapshot, err := loadSnapshot(ctx, uc.reports, uc.snapshots, cmd.ReportID, "mapping")
	if err != nil {
		return UpdateMappingsResult{}, err
	}
	rows := indexRows(snapshot)
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return UpdateMappingsResult{}, err
	}
	now := uc.clk.Now()

	changes := make([]reportdomain.RowMappingChange, 0, len(cmd.Items))
	for i, item := range cmd.Items {
		status := reportdomain.MappingStatus(strings.TrimSpace(item.Status))
		if !status.Valid() || status == reportdomain.MappingSection {
			return UpdateMappingsResult{}, fmt.Errorf("mapping: item %d: invalid status %q", i, item.Status)
		}
		row, ok := rows[key(item.StatementID, item.SortOrder)]
		if !ok {
			return UpdateMappingsResult{}, fmt.Errorf("mapping: item %d: row not found in report", i)
		}
		code := strings.TrimSpace(item.Code)
		if needsCode(status) {
			if code == "" {
				return UpdateMappingsResult{}, fmt.Errorf("mapping: item %d: code is required for status %s", i, status)
			}
			if _, exists := uc.catalog.Lookup(code); !exists {
				return UpdateMappingsResult{}, fmt.Errorf("mapping: item %d: unknown account %s", i, code)
			}
		} else {
			code = ""
		}
		mapping, err := decideMapping(row.mapping, status, code, owner.String(), now)
		if err != nil {
			return UpdateMappingsResult{}, fmt.Errorf("mapping: item %d: %w", i, err)
		}
		changes = append(changes, reportdomain.RowMappingChange{
			Kind: row.kind, Scope: row.scope, SortOrder: row.sortOrder, Mapping: mapping,
		})
	}
	if err := uc.rows.ApplyAll(ctx, reportdomain.NewReportId(cmd.ReportID), changes); err != nil {
		return UpdateMappingsResult{}, fmt.Errorf("mapping: save mappings: %w", err)
	}
	return UpdateMappingsResult{Updated: len(changes)}, nil
}

// needsCode 判断该状态是否必须带科目代码。
func needsCode(s reportdomain.MappingStatus) bool {
	switch s {
	case reportdomain.MappingAuto, reportdomain.MappingConfirmed, reportdomain.MappingManual:
		return true
	default:
		return false
	}
}

// decideMapping 把「想改成什么状态」翻译成映射值对象。
func decideMapping(current reportdomain.Mapping, status reportdomain.MappingStatus, code, by string, at time.Time) (reportdomain.Mapping, error) {
	switch status {
	case reportdomain.MappingAuto:
		return reportdomain.NewAutoMapping(code, current.Confidence(), at)
	case reportdomain.MappingConfirmed:
		if current.Code() != code {
			base, err := reportdomain.NewAutoMapping(code, nil, at)
			if err != nil {
				return reportdomain.Mapping{}, err
			}
			return base.Confirmed(by, at), nil
		}
		return current.Confirmed(by, at), nil
	case reportdomain.MappingManual:
		return current.Manual(code, by, at)
	case reportdomain.MappingRejected:
		return current.Rejected(by, at), nil
	case reportdomain.MappingUnmapped:
		return reportdomain.RehydrateMapping("", reportdomain.MappingUnmapped, nil, by, &at), nil
	default:
		return reportdomain.Mapping{}, fmt.Errorf("unsupported mapping status %q", status)
	}
}

// ResetMappingsUseCase 清空人工决定，回到纯自动匹配。
//
// 「恢复自动」不是删一行了事：自动结果现在也落库，必须用当前 matcher 重算
// 再写回去，否则面板上会停在「未映射」，而重新解析一次又变了。
type ResetMappingsUseCase struct {
	reports   reportdomain.Repository
	snapshots reportdomain.SnapshotRepository
	rows      reportdomain.RowMappingRepository
	matcher   *coadomain.Matcher
	clk       clock.Clock
}

// NewResetMappingsUseCase 创建重置用例。
func NewResetMappingsUseCase(
	reports reportdomain.Repository,
	snapshots reportdomain.SnapshotRepository,
	rows reportdomain.RowMappingRepository,
	catalog coadomain.Catalog,
	clk clock.Clock,
) *ResetMappingsUseCase {
	return &ResetMappingsUseCase{
		reports: reports, snapshots: snapshots, rows: rows,
		matcher: coadomain.NewMatcher(catalog), clk: clk,
	}
}

// Execute 把该报告的全部人工决定恢复成自动匹配。
func (uc *ResetMappingsUseCase) Execute(ctx context.Context, reportID string) error {
	if strings.TrimSpace(reportID) == "" {
		return errors.New("mapping: report id is required")
	}
	snapshot, err := loadSnapshot(ctx, uc.reports, uc.snapshots, reportID, "mapping")
	if err != nil {
		return err
	}
	now := uc.clk.Now()
	changes := make([]reportdomain.RowMappingChange, 0, 64)
	for _, stmt := range snapshot.Statements() {
		for _, row := range stmt.Rows() {
			change, ok := uc.autoChange(stmt, row, now)
			if ok {
				changes = append(changes, change)
			}
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return uc.rows.ApplyAll(ctx, reportdomain.NewReportId(reportID), changes)
}

// ResetRowCommand 把单行恢复成自动匹配。
type ResetRowCommand struct {
	ReportID    string
	StatementID string
	SortOrder   int
}

// ExecuteRow 恢复单行的自动匹配。
func (uc *ResetMappingsUseCase) ExecuteRow(ctx context.Context, cmd ResetRowCommand) error {
	if strings.TrimSpace(cmd.ReportID) == "" || strings.TrimSpace(cmd.StatementID) == "" {
		return errors.New("mapping: report id and statement id are required")
	}
	kind, scope, err := reportdomain.ParseStatementKey(cmd.StatementID)
	if err != nil {
		return err
	}
	snapshot, err := loadSnapshot(ctx, uc.reports, uc.snapshots, cmd.ReportID, "mapping")
	if err != nil {
		return err
	}
	stmt := snapshot.Statement(kind, scope)
	if stmt == nil {
		return fmt.Errorf("report: statement %s not found", cmd.StatementID)
	}
	row, ok := stmt.RowAt(cmd.SortOrder)
	if !ok {
		return fmt.Errorf("report: statement row %d not found", cmd.SortOrder)
	}
	change, ok := uc.autoChange(stmt, row, uc.clk.Now())
	if !ok {
		return nil
	}
	return uc.rows.ApplyAll(ctx, reportdomain.NewReportId(cmd.ReportID), []reportdomain.RowMappingChange{change})
}

// autoChange 用当前 matcher 重算一行的自动匹配；标题行不参与。
func (uc *ResetMappingsUseCase) autoChange(stmt *reportdomain.StatementSnapshot, row *reportdomain.Row, at time.Time) (reportdomain.RowMappingChange, bool) {
	if row.Mapping().Status() == reportdomain.MappingSection {
		return reportdomain.RowMappingChange{}, false
	}
	mapping := reportdomain.Unmapped()
	if suggestion, ok := uc.matcher.Suggest(row.Label()); ok {
		confidence := suggestion.Confidence
		auto, err := reportdomain.NewAutoMapping(suggestion.Code, &confidence, at)
		if err != nil {
			return reportdomain.RowMappingChange{}, false
		}
		mapping = auto
	}
	return reportdomain.RowMappingChange{
		Kind: stmt.Kind(), Scope: stmt.Scope(), SortOrder: row.SortOrder(), Mapping: mapping,
	}, true
}

// rowRef 是「行 → 所在报表」的索引项。
type rowRef struct {
	kind      reportdomain.StatementKind
	scope     reportdomain.StatementScope
	sortOrder int
	mapping   reportdomain.Mapping
}

// indexRows 建立 (statementId, sortOrder) → 行 的索引。
func indexRows(snapshot *reportdomain.ReportSnapshot) map[string]rowRef {
	index := make(map[string]rowRef, 64)
	for _, stmt := range snapshot.Statements() {
		statementID := reportdomain.StatementKey(stmt.Kind(), stmt.Scope())
		for _, row := range stmt.Rows() {
			index[key(statementID, row.SortOrder())] = rowRef{
				kind: stmt.Kind(), scope: stmt.Scope(), sortOrder: row.SortOrder(), mapping: row.Mapping(),
			}
		}
	}
	return index
}

// loadSnapshot 校验报告归属后读取快照。
func loadSnapshot(
	ctx context.Context,
	reports reportdomain.Repository,
	snapshots reportdomain.SnapshotRepository,
	rawReportID, operation string,
) (*reportdomain.ReportSnapshot, error) {
	reportID := reportdomain.NewReportId(rawReportID)
	if _, err := reports.FindByID(ctx, reportID); err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return nil, fmt.Errorf("report: %s not found: %w", rawReportID, reportdomain.ErrNotFound)
		}
		return nil, fmt.Errorf("%s: load report: %w", operation, err)
	}
	snapshot, err := snapshots.Load(ctx, reportID)
	if err != nil {
		return nil, fmt.Errorf("%s: load snapshot: %w", operation, err)
	}
	return snapshot, nil
}

func key(statementID string, sortOrder int) string {
	return fmt.Sprintf("%s#%d", statementID, sortOrder)
}

func normalizeScope(raw string) string {
	scope := strings.TrimSpace(raw)
	if scope == "" {
		return scopeConsolidated
	}
	if scope != scopeConsolidated && scope != scopeParent {
		return scopeConsolidated
	}
	return scope
}

// mappingCells 按列序展开一行的金额，并把列标签一并带出。
//
// 面板要能显示季报的三列（本季度 / 年初至今 / 上年同期），所以不再写死
// 0、1 两个列序：列数是这份报表自己声明的。
func mappingCells(
	snapshot *reportdomain.ReportSnapshot,
	stmt *reportdomain.StatementSnapshot,
	row *reportdomain.Row,
) ([]*float64, []string) {
	refs := stmt.Periods()
	cells := make([]*float64, 0, len(refs))
	labels := make([]string, 0, len(refs))
	for _, ref := range refs {
		cells = append(cells, snapshot.CellView(stmt, row, ref.Ordinal()).Value())
		labels = append(labels, ref.Label())
	}
	return cells, labels
}
