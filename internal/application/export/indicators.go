// Package export 把分析结果导出成可交付文件（Excel）。
//
// 应用层只负责「摆数据」：产出与格式无关的工作簿结构；
// 具体怎么渲染成 xlsx 由基础设施层实现。这样后续加 PDF/CSV
// 不需要改业务逻辑。
package export

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	mappingapp "github.com/walry/ledger/internal/application/coa"
	indicatorapp "github.com/walry/ledger/internal/application/indicator"
	indicatordomain "github.com/walry/ledger/internal/domain/indicator"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// Cell 是工作簿里的一个单元格。
//
// 数值单独用 Number 承载，而不是统统转成字符串：
// 导出的表要能被分析师直接拉透视表、写公式，字符串会让 Excel 全部退化为文本。
type Cell struct {
	Text   string
	Number *float64
}

// TextCell 构造文本单元格。
func TextCell(s string) Cell { return Cell{Text: s} }

// NumberCell 构造数值单元格；nil 表示「无值」，落成占位符。
func NumberCell(v *float64) Cell {
	if v == nil {
		return Cell{Text: "—"}
	}
	return Cell{Number: v}
}

// Sheet 是一张工作表。
type Sheet struct {
	Name   string
	Header []string
	Rows   [][]Cell
	Widths []float64
	// FreezeRows 冻结的表头行数（从第 1 行起）
	FreezeRows int
}

// Workbook 是待写出的工作簿。
type Workbook struct {
	Sheets []Sheet
}

// Writer 是工作簿写出端口，实现放在基础设施层。
type Writer interface {
	Write(wb Workbook) ([]byte, error)
}

// File 是导出结果。
type File struct {
	Name        string
	ContentType string
	Data        []byte
}

// XLSXContentType 是 xlsx 的 MIME 类型。
const XLSXContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

// IndicatorsCommand 是导出指标的入参。
type IndicatorsCommand struct {
	ReportID string
	Scope    string
}

// IndicatorsUseCase 导出一份报告的指标分析结果。
//
// 导出内容刻意不止「指标表」：还附带勾稽校验与科目映射，
// 让拿到文件的人在不登录系统的情况下也能判断这些数字可不可信。
type IndicatorsUseCase struct {
	reports  reportdomain.Repository
	compute  *indicatorapp.ComputeUseCase
	mappings *mappingapp.ListMappingsUseCase
	writer   Writer
}

// NewIndicatorsUseCase 创建导出用例。
func NewIndicatorsUseCase(
	reports reportdomain.Repository,
	compute *indicatorapp.ComputeUseCase,
	mappings *mappingapp.ListMappingsUseCase,
	writer Writer,
) *IndicatorsUseCase {
	return &IndicatorsUseCase{reports: reports, compute: compute, mappings: mappings, writer: writer}
}

// Execute 生成文件。
func (uc *IndicatorsUseCase) Execute(ctx context.Context, cmd IndicatorsCommand) (File, error) {
	if strings.TrimSpace(cmd.ReportID) == "" {
		return File{}, errors.New("export: report id is required")
	}
	report, err := uc.reports.FindByID(ctx, reportdomain.NewReportId(cmd.ReportID))
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return File{}, fmt.Errorf("report: %s not found: %w", cmd.ReportID, reportdomain.ErrNotFound)
		}
		return File{}, fmt.Errorf("export: load report: %w", err)
	}

	computed, err := uc.compute.Execute(ctx, indicatorapp.ComputeCommand{
		ReportID: cmd.ReportID,
		Scope:    cmd.Scope,
	})
	if err != nil {
		return File{}, err
	}
	mappings, err := uc.mappings.Execute(ctx, mappingapp.ListMappingsCommand{
		ReportID: cmd.ReportID,
		Scope:    cmd.Scope,
	})
	if err != nil {
		return File{}, err
	}

	wb := Workbook{Sheets: []Sheet{
		summarySheet(report.Name(), computed),
		indicatorSheet(computed),
		checkSheet(computed),
		mappingSheet(mappings),
	}}
	data, err := uc.writer.Write(wb)
	if err != nil {
		return File{}, fmt.Errorf("export: render workbook: %w", err)
	}
	return File{
		Name:        fileName(report.Name(), computed.Period),
		ContentType: XLSXContentType,
		Data:        data,
	}, nil
}

func summarySheet(reportName string, r indicatorapp.ComputeResult) Sheet {
	scope := "合并报表"
	if r.Scope == "parent" {
		scope = "母公司报表"
	}
	health := "未通过"
	if r.Healthy {
		health = "通过"
	}
	failed := 0
	skipped := 0
	for _, c := range r.Checks {
		switch c.Status {
		case indicatordomain.CheckFail:
			failed++
		case indicatordomain.CheckSkipped:
			skipped++
		}
	}
	rows := [][]Cell{
		{TextCell("报告名称"), TextCell(reportName)},
		{TextCell("报告期间"), TextCell(orDash(r.Period))},
		{TextCell("报表口径"), TextCell(scope)},
		{TextCell("强制科目映射"), TextCell(fmt.Sprintf("%d / %d", r.Coverage.MustMapped, r.Coverage.MustTotal))},
		{TextCell("勾稽校验"), TextCell(fmt.Sprintf("%s（失败 %d 项，未执行 %d 项）", health, failed, skipped))},
		{TextCell("导出时间"), TextCell(time.Now().Format("2006-01-02 15:04:05"))},
		{TextCell("口径提示"), TextCell("百分比指标已按百分数展示；金额类指标单位为元，卡片视图中的亿元/万元仅为展示换算")},
	}
	if len(r.Warnings) > 0 {
		rows = append(rows, []Cell{TextCell("警告"), TextCell(strings.Join(r.Warnings, "；"))})
	}
	return Sheet{
		Name:       "报告信息",
		Header:     []string{"项目", "内容"},
		Rows:       rows,
		Widths:     []float64{18, 80},
		FreezeRows: 1,
	}
}

func indicatorSheet(r indicatorapp.ComputeResult) Sheet {
	rows := make([][]Cell, 0, len(r.Indicators))
	for _, item := range r.Indicators {
		status := "有值"
		if item.Status != indicatordomain.StatusOK {
			status = "无法计算"
		}
		detail := item.Note
		if item.Status != indicatordomain.StatusOK {
			detail = reasonText(item.Reason)
			if len(item.Missing) > 0 {
				detail += "（缺：" + strings.Join(item.Missing, "、") + "）"
			}
		}
		rows = append(rows, []Cell{
			TextCell(item.Category),
			TextCell(item.Name),
			TextCell(item.Code),
			NumberCell(item.Value),
			TextCell(item.Unit),
			TextCell(status),
			TextCell(detail),
			TextCell(item.Expression),
		})
	}
	return Sheet{
		Name:       "指标",
		Header:     []string{"分类", "指标", "编码", "数值", "单位", "状态", "说明", "表达式"},
		Rows:       rows,
		Widths:     []float64{12, 20, 20, 14, 8, 10, 46, 52},
		FreezeRows: 1,
	}
}

func checkSheet(r indicatorapp.ComputeResult) Sheet {
	rows := make([][]Cell, 0, len(r.Checks))
	for _, c := range r.Checks {
		status := "未执行"
		switch c.Status {
		case indicatordomain.CheckPass:
			status = "通过"
		case indicatordomain.CheckFail:
			status = "未通过"
		}
		rows = append(rows, []Cell{
			TextCell(c.Code),
			TextCell(c.Name),
			TextCell(status),
			NumberCell(c.Left),
			NumberCell(c.Right),
			NumberCell(c.Diff),
			NumberCell(c.Tolerance),
			TextCell(c.Detail),
		})
	}
	return Sheet{
		Name:       "勾稽校验",
		Header:     []string{"编号", "校验项", "结果", "左值", "右值", "差额", "容差", "说明"},
		Rows:       rows,
		Widths:     []float64{8, 42, 10, 18, 18, 14, 12, 44},
		FreezeRows: 1,
	}
}

func mappingSheet(m mappingapp.ListMappingsResult) Sheet {
	rows := make([][]Cell, 0, len(m.Items))
	for _, item := range m.Items {
		rows = append(rows, []Cell{
			TextCell(item.Label),
			NumberCell(item.Current),
			NumberCell(item.Prior),
			TextCell(item.Unit),
			TextCell(item.Code),
			TextCell(sourceText(item.Source)),
		})
	}
	return Sheet{
		Name:       "科目映射",
		Header:     []string{"报表科目", "本期", "上期", "单位", "映射到", "来源"},
		Rows:       rows,
		Widths:     []float64{40, 16, 16, 8, 22, 12},
		FreezeRows: 1,
	}
}

func sourceText(source string) string {
	switch source {
	case "auto":
		return "自动"
	case "confirmed":
		return "已确认"
	case "manual":
		return "人工指定"
	case "rejected":
		return "已否决"
	case "section":
		return "标题行"
	default:
		return "未匹配"
	}
}

func reasonText(reason string) string {
	switch reason {
	case indicatordomain.ReasonMissingAccount:
		return "缺少科目"
	case indicatordomain.ReasonDivZero:
		return "分母为 0"
	case indicatordomain.ReasonNoPrior:
		return "缺少上期数"
	case indicatordomain.ReasonNegativeBase:
		return "基期为负"
	case indicatordomain.ReasonOpeningMissing:
		return "期初缺失"
	case indicatordomain.ReasonInsufficientHistory:
		return "历史期数不足"
	default:
		return "无法计算"
	}
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// fileName 生成安全的文件名：去掉路径分隔符等非法字符，避免下载失败。
func fileName(reportName, period string) string {
	base := strings.TrimSpace(reportName)
	if base == "" {
		base = "财务报告"
	}
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "-", "\"", "'", "<", "-", ">", "-", "|", "-")
	base = replacer.Replace(base)
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
	}
	if period != "" {
		return fmt.Sprintf("%s-%s-指标.xlsx", base, period)
	}
	return fmt.Sprintf("%s-指标.xlsx", base)
}
