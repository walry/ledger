package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/walry/ledger/internal/domain/ddd"
	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// EmbeddingInfoProvider 提供当前用户生效的 embedding 模型信息。
type EmbeddingInfoProvider interface {
	ActiveEmbedding(ctx context.Context) (model string, dimension int, err error)
}

// ReportIndexConfig 控制报告向量化使用的默认知识库。
type ReportIndexConfig struct {
	DefaultKBID   string
	DefaultKBName string
	EmbeddingInfo EmbeddingInfoProvider
}

// IndexReportUseCase 将已解析的报告按章节写入默认知识库。
type IndexReportUseCase struct {
	reports    reportdomain.Repository
	statements reportdomain.StatementRepository
	docs       knowledgedomain.DocumentRepository
	kbs        knowledgedomain.KnowledgeBaseRepository
	add        *AddDocumentUseCase
	reindex    *ReindexDocumentUseCase
	ids        idgen.Generator
	clk        clock.Clock
	cfg        ReportIndexConfig
}

// NewIndexReportUseCase 创建报告向量化用例。
func NewIndexReportUseCase(
	reports reportdomain.Repository,
	statements reportdomain.StatementRepository,
	docs knowledgedomain.DocumentRepository,
	kbs knowledgedomain.KnowledgeBaseRepository,
	add *AddDocumentUseCase,
	reindex *ReindexDocumentUseCase,
	ids idgen.Generator,
	clk clock.Clock,
	cfg ReportIndexConfig,
) *IndexReportUseCase {
	if cfg.DefaultKBName == "" {
		cfg.DefaultKBName = "财务报告知识库"
	}
	return &IndexReportUseCase{
		reports: reports, statements: statements, docs: docs, kbs: kbs,
		add: add, reindex: reindex, ids: ids, clk: clk, cfg: cfg,
	}
}

// IndexReportResult 是向量化结果。
type IndexReportResult struct {
	KnowledgeBaseID string
	DocumentID      string
	ChunkCount      int
}

// IndexReport 实现 report.ReportIndexer，仅返回错误。
func (uc *IndexReportUseCase) IndexReport(ctx context.Context, reportID string) error {
	_, err := uc.Execute(ctx, reportID)
	return err
}

// Execute 为报告创建或更新知识库文档。
func (uc *IndexReportUseCase) Execute(ctx context.Context, reportID string) (IndexReportResult, error) {
	r, err := uc.reports.FindByID(ctx, reportdomain.NewReportId(reportID))
	if err != nil {
		if errors.Is(err, reportdomain.ErrNotFound) {
			return IndexReportResult{}, fmt.Errorf("knowledge: report %s not found: %w", reportID, err)
		}
		return IndexReportResult{}, fmt.Errorf("knowledge: load report: %w", err)
	}

	kbID, err := uc.resolveKnowledgeBase(ctx)
	if err != nil {
		return IndexReportResult{}, err
	}

	sections, err := uc.buildSections(ctx, r)
	if err != nil {
		return IndexReportResult{}, err
	}

	existing, err := uc.docs.FindBySource(ctx, kbID, knowledgedomain.SourceReport, r.ID().String())
	if err != nil && !errors.Is(err, knowledgedomain.ErrNotFound) {
		return IndexReportResult{}, fmt.Errorf("knowledge: find existing document: %w", err)
	}

	if existing != nil {
		res, err := uc.reindex.Execute(ctx, ReindexDocumentCommand{
			DocumentID: existing.ID().String(),
			Sections:   sections,
		})
		if err != nil {
			return IndexReportResult{}, err
		}
		return IndexReportResult{
			KnowledgeBaseID: kbID.String(),
			DocumentID:      res.DocumentID,
			ChunkCount:      res.ChunkCount,
		}, nil
	}

	res, err := uc.add.Execute(ctx, AddDocumentCommand{
		KnowledgeBaseID: kbID.String(),
		Title:           r.Name(),
		SourceKind:      knowledgedomain.SourceReport,
		SourceRefID:     r.ID().String(),
		Text:            r.RawText(),
		Sections:        sections,
	})
	if err != nil {
		return IndexReportResult{}, err
	}
	return IndexReportResult{
		KnowledgeBaseID: kbID.String(),
		DocumentID:      res.DocumentID,
		ChunkCount:      res.ChunkCount,
	}, nil
}

func (uc *IndexReportUseCase) resolveKnowledgeBase(ctx context.Context) (knowledgedomain.KnowledgeBaseId, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return "", err
	}
	if uc.cfg.DefaultKBID != "" {
		kbID := knowledgedomain.NewKnowledgeBaseId(uc.cfg.DefaultKBID)
		if _, err := uc.kbs.FindByID(ctx, kbID); err != nil {
			return "", fmt.Errorf("knowledge: default knowledge base %s: %w", uc.cfg.DefaultKBID, err)
		}
		return kbID, nil
	}
	bases, _, err := uc.kbs.List(ctx, 0, 0)
	if err != nil {
		return "", fmt.Errorf("knowledge: list knowledge bases: %w", err)
	}
	for _, kb := range bases {
		if kb.Name() == uc.cfg.DefaultKBName {
			return kb.ID(), nil
		}
	}
	embeddingModel, dimension := "", 0
	if uc.cfg.EmbeddingInfo != nil {
		embeddingModel, dimension, err = uc.cfg.EmbeddingInfo.ActiveEmbedding(ctx)
		if err != nil {
			return "", fmt.Errorf("knowledge: resolve embedding config: %w", err)
		}
	}
	kb, err := knowledgedomain.NewKnowledgeBase(
		knowledgedomain.KnowledgeBaseId("kb-report-"+owner.String()),
		owner,
		uc.cfg.DefaultKBName,
		"财务报告自动建立的知识库",
		embeddingModel,
		dimension,
		uc.clk.Now(),
	)
	if err != nil {
		return "", fmt.Errorf("knowledge: create default knowledge base: %w", err)
	}
	if err := uc.kbs.Save(ctx, kb); err != nil {
		return "", fmt.Errorf("knowledge: save default knowledge base: %w", err)
	}
	return kb.ID(), nil
}

func (uc *IndexReportUseCase) buildSections(ctx context.Context, r *reportdomain.Report) ([]SectionInput, error) {
	sections := make([]SectionInput, 0, len(r.Sections())+4)
	for _, s := range r.Sections() {
		if s == nil {
			continue
		}
		text := strings.TrimSpace(s.Text())
		if text == "" || isNoteSection(s.Title()) {
			continue
		}
		sections = append(sections, SectionInput{
			ID:    s.ID().String(),
			Title: s.Title(),
			Type:  string(s.Type()),
			Order: s.Order(),
			Text:  text,
			Metadata: map[string]string{
				"report_id":   r.ID().String(),
				"report_name": r.Name(),
			},
		})
	}

	statementSections := make(map[reportdomain.StatementKind]bool)
	for _, s := range r.Sections() {
		if s == nil {
			continue
		}
		if kind, ok := statementKindInTitle(s.Title()); ok {
			statementSections[kind] = true
		}
	}

	if uc.statements != nil {
		statements, err := uc.statements.ListByReport(ctx, r.ID())
		if err != nil {
			return nil, fmt.Errorf("knowledge: load statements: %w", err)
		}
		for _, stmt := range statements {
			if stmt == nil || statementSections[stmt.Kind()] {
				continue
			}
			text := statementMarkdown(stmt)
			if strings.TrimSpace(text) == "" {
				continue
			}
			sections = append(sections, SectionInput{
				ID:    stmt.ID().String(),
				Title: stmt.Title(),
				Type:  "statement",
				Order: len(sections),
				Text:  text,
				Metadata: map[string]string{
					"report_id":       r.ID().String(),
					"report_name":     r.Name(),
					"statement_kind":  stmt.Kind().String(),
					"statement_scope": stmt.Scope().String(),
				},
			})
		}

		notes, err := uc.statements.ListNotes(ctx, r.ID())
		if err != nil {
			return nil, fmt.Errorf("knowledge: load notes: %w", err)
		}
		for i, note := range notes {
			if note == nil {
				continue
			}
			text := strings.TrimSpace(note.Content())
			if text == "" {
				continue
			}
			sections = append(sections, SectionInput{
				ID:    note.ID().String(),
				Title: note.Title(),
				Type:  "note",
				Order: len(sections) + i,
				Text:  text,
				Metadata: map[string]string{
					"report_id":   r.ID().String(),
					"report_name": r.Name(),
					"note_no":     note.NoteNo(),
					"note_type":   note.NoteType(),
				},
			})
		}
	}
	return sections, nil
}

func statementKindInTitle(title string) (reportdomain.StatementKind, bool) {
	t := normalizeIndexTitle(title)
	switch {
	case strings.Contains(t, "现金流量表"):
		return reportdomain.StatementCashFlow, true
	case strings.Contains(t, "资产负债表"):
		return reportdomain.StatementBalanceSheet, true
	case strings.Contains(t, "利润表"), strings.Contains(t, "损益表"):
		return reportdomain.StatementIncome, true
	default:
		return "", false
	}
}

func isNoteSection(title string) bool {
	t := normalizeIndexTitle(title)
	return strings.Contains(t, "附注") || strings.Contains(t, "重要会计政策")
}

func normalizeIndexTitle(s string) string {
	replacer := strings.NewReplacer(" ", "", "\t", "", "\n", "", "（", "(", "）", ")", "：", ":")
	return strings.ToLower(replacer.Replace(strings.TrimSpace(s)))
}

func statementMarkdown(stmt *reportdomain.Statement) string {
	if stmt == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(stmt.Title())
	if stmt.Unit() != "" {
		fmt.Fprintf(&b, "（单位：%s）", stmt.Unit())
	}
	b.WriteString("\n")
	columns := stmt.Columns()
	if len(columns) == 0 {
		columns = []string{"本期金额", "上期金额"}
	}
	b.WriteString("| 项目 | ")
	b.WriteString(strings.Join(columns, " | "))
	b.WriteString(" |\n| --- |")
	for range columns {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")
	for _, item := range stmt.Items() {
		if item == nil || item.Label() == "" {
			continue
		}
		b.WriteString("| ")
		b.WriteString(item.Label())
		b.WriteString(" | ")
		b.WriteString(firstNonEmptyText(item.CurrentText(), amountString(item.Current())))
		b.WriteString(" | ")
		b.WriteString(firstNonEmptyText(item.PriorText(), amountString(item.Prior())))
		b.WriteString(" |\n")
	}
	return b.String()
}

func firstNonEmptyText(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func amountString(v *float64) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", *v)
}
