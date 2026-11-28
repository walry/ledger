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
	snapshots  reportdomain.SnapshotRepository
	notes      reportdomain.NoteRepository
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
	snapshots reportdomain.SnapshotRepository,
	notes reportdomain.NoteRepository,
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
		reports: reports, snapshots: snapshots, notes: notes, docs: docs, kbs: kbs,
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
			Text:       r.RawText(),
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

	if uc.snapshots != nil {
		snapshot, err := uc.snapshots.Load(ctx, r.ID())
		if err != nil {
			return nil, fmt.Errorf("knowledge: load report snapshot: %w", err)
		}
		for _, stmt := range snapshot.Statements() {
			if statementSections[stmt.Kind()] {
				continue
			}
			text := statementMarkdown(stmt)
			if strings.TrimSpace(text) == "" {
				continue
			}
			sections = append(sections, SectionInput{
				ID:    sectionID(r.ID(), stmt.Kind(), stmt.Scope()),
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
	}

	if uc.notes != nil {
		notes, err := uc.notes.ListByReport(ctx, r.ID())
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

func statementMarkdown(stmt *reportdomain.StatementSnapshot) string {
	if stmt == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString(stmt.Title())
	if stmt.Unit() != "" {
		fmt.Fprintf(&b, "（单位：%s）", stmt.Unit())
	}
	b.WriteString("\n")
	// 列头用期间标签，而不是「本期/上期」：季报有三列时，
	// 「本期」到底是本季度还是年初至今说不清，模型读到这样的表只会猜。
	headers := make([]string, 0, len(stmt.Periods()))
	for _, ref := range stmt.Periods() {
		headers = append(headers, ref.Label())
	}
	if len(headers) == 0 {
		headers = []string{"本期金额", "上期金额"}
	}
	b.WriteString("| 项目 | ")
	b.WriteString(strings.Join(headers, " | "))
	b.WriteString(" |\n| --- |")
	for range headers {
		b.WriteString(" --- |")
	}
	b.WriteString("\n")
	for _, row := range stmt.Rows() {
		if row == nil || row.Label() == "" {
			continue
		}
		b.WriteString("| ")
		b.WriteString(row.Label())
		for i := range headers {
			b.WriteString(" | ")
			b.WriteString(firstNonEmptyText(stmt.RawText(row, i), amountString(stmt.RawValue(row, i))))
		}
		b.WriteString(" |\n")
	}
	return b.String()
}

// sectionID 给报表段落一个稳定 id。
//
// 旧实现直接用 Statement 的主键，但新模型里一张表不再有独立 id——
// 它只是某个 run 的一个切片。用「报告 + 种类 + 口径」拼出确定性 id，
// 重复向量化时同一段落仍然落在同一个 id 上。
func sectionID(reportID reportdomain.ReportId, kind reportdomain.StatementKind, scope reportdomain.StatementScope) string {
	return reportID.String() + ":stmt:" + kind.String() + ":" + scope.String()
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
