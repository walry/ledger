package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/walry/ledger/internal/domain/knowledge"
)

type stubReader struct {
	kind  knowledge.SourceKind
	text  string
	err   error
	calls int
	got   knowledge.SourceRef
}

func (s *stubReader) Kind() knowledge.SourceKind { return s.kind }

func (s *stubReader) Read(_ context.Context, ref knowledge.SourceRef) (string, error) {
	s.calls++
	s.got = ref
	return s.text, s.err
}

func TestReaderRegistryRoutesBySourceKind(t *testing.T) {
	reportReader := &stubReader{kind: knowledge.SourceReport, text: "报告正文"}
	urlReader := &stubReader{kind: knowledge.SourceURL, text: "链接正文"}
	registry := NewReaderRegistry(reportReader, urlReader)

	text, err := registry.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: "https://example.com"})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if text != "链接正文" {
		t.Fatalf("unexpected text %q", text)
	}
	if urlReader.calls != 1 || reportReader.calls != 0 {
		t.Fatalf("expected only url reader to run, got report=%d url=%d", reportReader.calls, urlReader.calls)
	}
	if urlReader.got.RefID != "https://example.com" {
		t.Fatalf("reader received %+v", urlReader.got)
	}
}

func TestReaderRegistryRejectsUnknownKind(t *testing.T) {
	registry := NewReaderRegistry(&stubReader{kind: knowledge.SourceFile, text: "x"})

	_, err := registry.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceKind("s3"), RefID: "key"})
	if !errors.Is(err, ErrUnsupportedSource) {
		t.Fatalf("expected unsupported source error, got %v", err)
	}
}

func TestReaderRegistryRejectsEmptyText(t *testing.T) {
	registry := NewReaderRegistry(&stubReader{kind: knowledge.SourceURL, text: "   "})

	_, err := registry.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: "https://example.com"})
	if err == nil || !strings.Contains(err.Error(), "yields no text") {
		t.Fatalf("expected empty text error, got %v", err)
	}
}

func TestReaderRegistryReturnsReaderError(t *testing.T) {
	boom := errors.New("boom")
	registry := NewReaderRegistry(&stubReader{kind: knowledge.SourceURL, err: boom})

	_, err := registry.Read(context.Background(), knowledge.SourceRef{Kind: knowledge.SourceURL, RefID: "https://example.com"})
	if !errors.Is(err, boom) {
		t.Fatalf("expected reader error, got %v", err)
	}
}
