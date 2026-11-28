package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/walry/ledger/internal/domain/knowledge"
)

// ErrUnsupportedSource 表示没有实现支持该来源类型。
var ErrUnsupportedSource = errors.New("knowledge: unsupported source kind")

// Reader 是「按来源类型读取原文」的端口，每种来源类型（report/file/url）
// 各有一个实现。实现放在基础设施层，领域层只声明能力。
//
// 读取是只读操作：不得修改来源数据，只返回纯文本正文供切片与向量化。
type Reader interface {
	// Kind 返回该实现支持的来源类型。
	Kind() knowledge.SourceKind
	// Read 读取来源的纯文本正文。
	Read(ctx context.Context, ref knowledge.SourceRef) (string, error)
}

// DocumentReader 是应用层依赖的端口：按来源引用的类型路由到对应实现。
type DocumentReader interface {
	Read(ctx context.Context, ref knowledge.SourceRef) (string, error)
}

// ReaderRegistry 按来源类型把读取请求路由到注册的实现。
//
// 注册顺序无关；同一来源类型重复注册时后者覆盖前者。
type ReaderRegistry struct {
	readers map[knowledge.SourceKind]Reader
}

// NewReaderRegistry 用给定实现构建注册表。
func NewReaderRegistry(readers ...Reader) *ReaderRegistry {
	registry := &ReaderRegistry{readers: make(map[knowledge.SourceKind]Reader, len(readers))}
	for _, r := range readers {
		if r == nil {
			continue
		}
		registry.readers[r.Kind()] = r
	}
	return registry
}

// Read 按来源类型读取原文；缺失实现或读取结果为空都视为错误。
func (r *ReaderRegistry) Read(ctx context.Context, ref knowledge.SourceRef) (string, error) {
	reader, ok := r.readers[ref.Kind]
	if !ok {
		return "", fmt.Errorf("knowledge: no reader for source kind %q: %w", ref.Kind, ErrUnsupportedSource)
	}
	text, err := reader.Read(ctx, ref)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("knowledge: source %s/%s yields no text", ref.Kind, ref.RefID)
	}
	return text, nil
}
