package knowledge

import (
	"context"
	"testing"

	knowledgedomain "github.com/walry/ledger/internal/domain/knowledge"
	knowledgesvc "github.com/walry/ledger/internal/domain/knowledge/service"
)

type oneChunkChunker struct{}

func (oneChunkChunker) Chunk(_ context.Context, text string, _ knowledgesvc.ChunkOptions) ([]knowledgesvc.RawChunk, error) {
	return []knowledgesvc.RawChunk{{Index: 0, Content: text, Tokens: 10}}, nil
}

type fakeEmbedder struct{}

func (fakeEmbedder) Embed(_ context.Context, texts []string) ([]knowledgedomain.Embedding, error) {
	out := make([]knowledgedomain.Embedding, len(texts))
	for i := range texts {
		emb, err := knowledgedomain.NewEmbedding("fake", []float32{1, 0})
		if err != nil {
			return nil, err
		}
		out[i] = emb
	}
	return out, nil
}

func (fakeEmbedder) Dimension() int { return 2 }
func (fakeEmbedder) Model() string  { return "fake" }

type seqIDs struct{ n int }

func (s *seqIDs) New() string {
	s.n++
	return string(rune('a' + s.n - 1))
}

func TestBuildChunksBySectionAddsMetadata(t *testing.T) {
	chunks, err := buildChunks(context.Background(), oneChunkChunker{}, fakeEmbedder{}, &seqIDs{}, "", []SectionInput{
		{ID: "s1", Title: "资产负债表", Type: "table", Order: 0, Text: "货币资金 100", Metadata: map[string]string{"report_id": "r1"}},
		{ID: "s2", Title: "附注", Type: "note", Order: 1, Text: "会计政策内容"},
	})
	if err != nil {
		t.Fatalf("build chunks: %v", err)
	}
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
	if chunks[0].Index() != 0 || chunks[1].Index() != 1 {
		t.Fatalf("expected global indexes, got %d and %d", chunks[0].Index(), chunks[1].Index())
	}
	if got := chunks[0].Metadata()["section_title"]; got != "资产负债表" {
		t.Fatalf("unexpected section title %q", got)
	}
	if got := chunks[0].Metadata()["report_id"]; got != "r1" {
		t.Fatalf("unexpected report id %q", got)
	}
	if chunks[0].Content() != "资产负债表\n货币资金 100" {
		t.Fatalf("expected title prefix, got %q", chunks[0].Content())
	}
	if chunks[0].Embedding().IsZero() {
		t.Fatal("expected embedding")
	}
}
