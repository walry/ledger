package documentreader

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"path/filepath"
	"strings"

	knowledge "github.com/walry/ledger/internal/domain/knowledge"
	reportdomain "github.com/walry/ledger/internal/domain/report"
	reportservice "github.com/walry/ledger/internal/domain/report/service"
)

// FileLoader 是读取已上传文件所需的最小能力（由 filestore 实现）。
type FileLoader interface {
	Load(ctx context.Context, path string) ([]byte, error)
}

// FileReader 从文件存储读取上传文件并解析成纯文本
// （来源类型 file，RefID 为文件存储路径）。
//
// 复用报告解析端口，因此 PDF / Excel / Word / 纯文本的能力与报告解析一致。
type FileReader struct {
	files  FileLoader
	parser reportservice.Parser
}

// NewFileReader 创建文件读取器。
func NewFileReader(files FileLoader, parser reportservice.Parser) *FileReader {
	return &FileReader{files: files, parser: parser}
}

// Kind 返回支持的来源类型。
func (r *FileReader) Kind() knowledge.SourceKind { return knowledge.SourceFile }

// Read 读取文件并按格式解析为文本。
func (r *FileReader) Read(ctx context.Context, ref knowledge.SourceRef) (string, error) {
	if r.files == nil || r.parser == nil {
		return "", errors.New("documentreader: file reader is not fully configured")
	}
	data, err := r.files.Load(ctx, ref.RefID)
	if err != nil {
		return "", fmt.Errorf("documentreader: load file %s: %w", ref.RefID, err)
	}
	name := filepath.Base(ref.RefID)
	doc, err := r.parser.Parse(ctx, reportservice.ParseInput{
		Data:        data,
		Filename:    name,
		ContentType: mime.TypeByExtension(strings.ToLower(filepath.Ext(name))),
	})
	if err != nil {
		return "", fmt.Errorf("documentreader: parse file %s: %w", ref.RefID, err)
	}
	if text := strings.TrimSpace(doc.RawText); text != "" {
		return text, nil
	}
	var b strings.Builder
	for _, section := range doc.Sections {
		title := strings.TrimSpace(section.Title)
		content := strings.TrimSpace(section.Content)
		if title == "" && content == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		if title != "" {
			b.WriteString(title)
			b.WriteString("\n")
		}
		b.WriteString(content)
	}
	_ = reportdomain.ParsedDocument{}
	return b.String(), nil
}
