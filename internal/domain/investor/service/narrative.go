package service

import (
	"context"

	"github.com/walry/ledger/internal/domain/investor"
)

// Narrative 是一段解读及其溯源信息。
//
// 把 modelConfigID / promptVersion 与文本一起返回，而不是让实现自己写日志：
// 解读要能回答「这句话是哪版提示词、哪个模型写的」，这个信息必须随产物落库，
// 日志里查不到（产物可能几个月后才被翻出来）。
type Narrative struct {
	Text          string
	ModelConfigID string
	PromptVersion string
}

// NarrativeInput 是生成解读所需的全部输入。
//
// 直接用 Payload 而不是散着传指标：解读只允许引用产物里的数字，
// 输入面越小，「模型从哪里抄来的数」就越没有第二种可能。
// M4 的同业分位会作为新字段加在 Payload 上（payload 只增不改），
// 这个签名的形状不用跟着改。
type NarrativeInput struct {
	Payload investor.Payload
}

// NarrativeGenerator 是财务解读端口（实现在 infrastructure/narrative）。
//
// 刻意不接受工具与多轮循环：解读只做一次确定性补全。让模型能自己取数，
// 就等于允许解读里的数字绕过 payload——那样「每个数字都能在产物里找到」
// 这条验收就无从验证了。
type NarrativeGenerator interface {
	Generate(ctx context.Context, in NarrativeInput) (Narrative, error)
}
