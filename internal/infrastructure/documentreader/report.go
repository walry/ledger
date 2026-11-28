// Package documentreader 实现「按来源类型读取文档原文」的各种来源读取器。
//
// 每个实现只负责一种来源类型（report / file / url），由领域层的
// service.ReaderRegistry 按 SourceKind 路由；新增来源类型时只要再实现
// service.Reader 并在装配层注册，用例层无需改动。
package documentreader

import (
	"context"
	"errors"
	"fmt"
	"strings"

	knowledge "github.com/walry/ledger/internal/domain/knowledge"
	reportdomain "github.com/walry/ledger/internal/domain/report"
)

// ReportReader 读取已入库财务报告的正文（来源类型 report，RefID 为报告 ID）。
//
// 报告属于业务数据，读取走报告仓库，因此同样受当前用户的数据隔离约束：
// 上下文缺少归属用户或报告不属于该用户时返回错误。
type ReportReader struct {
	reports reportdomain.Repository
}

// NewReportReader 创建报告读取器。
func NewReportReader(reports reportdomain.Repository) *ReportReader {
	return &ReportReader{reports: reports}
}

// Kind 返回支持的来源类型。
func (r *ReportReader) Kind() knowledge.SourceKind { return knowledge.SourceReport }

// Read 读取报告原文。
func (r *ReportReader) Read(ctx context.Context, ref knowledge.SourceRef) (string, error) {
	if r.reports == nil {
		return "", errors.New("documentreader: report repository is not configured")
	}
	report, err := r.reports.FindByID(ctx, reportdomain.NewReportId(ref.RefID))
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return "", fmt.Errorf("documentreader: report %s not found: %w", ref.RefID, err)
		}
		return "", fmt.Errorf("documentreader: load report %s: %w", ref.RefID, err)
	}
	if text := strings.TrimSpace(report.RawText()); text != "" {
		return text, nil
	}
	return joinReportSections(report), nil
}

// joinReportSections 用章节标题 + 正文拼出报告文本，供没有原始文本的历史报告兜底。
func joinReportSections(report *reportdomain.Report) string {
	var b strings.Builder
	for _, section := range report.Sections() {
		if section == nil {
			continue
		}
		title := strings.TrimSpace(section.Title())
		text := strings.TrimSpace(section.Text())
		if title == "" && text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		if title != "" {
			b.WriteString(title)
			b.WriteString("\n")
		}
		b.WriteString(text)
	}
	return b.String()
}
