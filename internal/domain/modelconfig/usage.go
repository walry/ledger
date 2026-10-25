package modelconfig

import (
	"errors"
	"strings"
)

// Usage 是模型用途。
type Usage string

const (
	// UsageChat 对话/推理。
	UsageChat Usage = "chat"
	// UsageEmbedding 文本向量化。
	UsageEmbedding Usage = "embedding"
	// UsageRerank 检索结果重排。
	UsageRerank Usage = "rerank"
)

// Valid 判断用途是否为已知值。
func (u Usage) Valid() bool {
	switch u {
	case UsageChat, UsageEmbedding, UsageRerank:
		return true
	default:
		return false
	}
}

// String 返回字符串形式。
func (u Usage) String() string { return string(u) }

// ParseUsage 解析用途，空值按对话处理。
func ParseUsage(v string) (Usage, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return UsageChat, nil
	}
	u := Usage(v)
	if !u.Valid() {
		return "", errors.New("modelconfig: invalid usage")
	}
	return u, nil
}
