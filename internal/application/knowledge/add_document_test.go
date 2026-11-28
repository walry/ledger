package knowledge

import (
	"context"
	"errors"
	"testing"
	"time"

	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	"github.com/walry/ledger/pkg/clock"
)

// stubReader 是 DocumentReader 的测试替身，记录收到的来源引用。
type stubReader struct {
	text  string
	err   error
	calls int
	got   knowledgedomain.SourceRef
}

func (s *stubReader) Read(_ context.Context, ref knowledgedomain.SourceRef) (string, error) {
	s.calls++
	s.got = ref
	return s.text, s.err
}

// saveableKBRepo 在 fakeKBRepo 之上放开 Save（新增文档会回写知识库的文档引用）。
type saveableKBRepo struct{ *fakeKBRepo }

func (saveableKBRepo) Save(context.Context, *knowledgedomain.KnowledgeBase) error { return nil }

func newAddDocumentUseCase(reader *stubReader) *AddDocumentUseCase {
	return NewAddDocumentUseCase(
		saveableKBRepo{&fakeKBRepo{owned: map[string]bool{"kb-1": true}}},
		&fakeDocRepo{},
		oneChunkChunker{},
		fakeEmbedder{},
		&recordingRetriever{},
		reader,
		&seqIDs{},
		clock.Fixed(time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC)),
		nil,
	)
}

func TestAddDocumentReadsTextFromSource(t *testing.T) {
	reader := &stubReader{text: "链接里的财报正文"}
	uc := newAddDocumentUseCase(reader)

	res, err := uc.Execute(context.Background(), AddDocumentCommand{
		KnowledgeBaseID: "kb-1",
		Title:           "2024 年报",
		SourceKind:      knowledgedomain.SourceURL,
		SourceRefID:     "https://example.com/report",
	})
	if err != nil {
		t.Fatalf("add document: %v", err)
	}
	if reader.calls != 1 {
		t.Fatalf("expected reader to run once, got %d", reader.calls)
	}
	if reader.got.Kind != knowledgedomain.SourceURL || reader.got.RefID != "https://example.com/report" {
		t.Fatalf("unexpected source ref %+v", reader.got)
	}
	if res.ChunkCount != 1 {
		t.Fatalf("expected 1 chunk, got %d", res.ChunkCount)
	}
}

func TestAddDocumentKeepsProvidedText(t *testing.T) {
	reader := &stubReader{err: errors.New("reader must not be called")}
	uc := newAddDocumentUseCase(reader)

	if _, err := uc.Execute(context.Background(), AddDocumentCommand{
		KnowledgeBaseID: "kb-1",
		SourceKind:      knowledgedomain.SourceReport,
		SourceRefID:     "report-1",
		Text:            "调用方已持有原文",
	}); err != nil {
		t.Fatalf("add document: %v", err)
	}
	if reader.calls != 0 {
		t.Fatalf("reader should be skipped, got %d calls", reader.calls)
	}
}
