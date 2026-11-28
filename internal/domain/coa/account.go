// Package coa 定义标准科目表（Chart of Accounts）的领域模型与匹配规则。
//
// 这一层只关心「报表原文的一行叫什么 → 对应哪个标准科目」，
// 不关心科目存在哪里、有多少别名——那是基础设施与种子数据的事。
package coa

import (
	"strings"
)

// Account 是标准科目的只读视图。
type Account struct {
	Code       string
	Name       string
	Statement  string // balance_sheet / income_statement / cash_flow_statement
	Category   string
	PeriodType string // point / duration
	Direction  string
	Required   string // must / core / extended
	Decimals   int
	Aliases    []string
}

// Catalog 提供标准科目的只读访问。
type Catalog interface {
	Accounts() []Account
	Lookup(code string) (Account, bool)
}

// Matcher 把报表行名称映射到标准科目编码。
//
// 只做确定性匹配（标准名 → 别名），不做模糊或模型推断：
// 宁可返回 false 让上游标记 unmapped，也不要猜错科目污染指标。
type Matcher struct {
	byKey  map[string]suggestion // 规范化后的名称/别名 → 科目建议
	byCode map[string]Account
}

// Suggestion 是一次自动匹配的结果。
//
// Confidence 区分「标准名命中」与「别名命中」：两者都够高可以直接采信，
// 但别名的可靠性略低，前端可以据此提示复核。
type Suggestion struct {
	Code       string
	Confidence float64
	Via        string // name / alias
}

// NewMatcher 基于科目目录构建匹配器。
//
// 名称与别名共享一个命名空间：同一名称不允许指向两个科目，
// 种子数据加载时已保证这一点，这里若出现冲突则保留先出现的科目。
func NewMatcher(catalog Catalog) *Matcher {
	accounts := catalog.Accounts()
	m := &Matcher{
		byKey:  make(map[string]suggestion, len(accounts)*3),
		byCode: make(map[string]Account, len(accounts)),
	}
	for _, account := range accounts {
		m.byCode[account.Code] = account
		if key := NormalizeLabel(account.Name); key != "" {
			if _, exists := m.byKey[key]; !exists {
				m.byKey[key] = suggestion{code: account.Code, confidence: 1, via: "name"}
			}
		}
		for _, alias := range account.Aliases {
			if key := NormalizeLabel(alias); key != "" {
				if _, exists := m.byKey[key]; !exists {
					m.byKey[key] = suggestion{code: account.Code, confidence: 0.9, via: "alias"}
				}
			}
		}
	}
	return m
}

type suggestion struct {
	code       string
	confidence float64
	via        string
}

// Match 返回报表行对应的标准科目编码。第二返回值表示是否命中。
func (m *Matcher) Match(label string) (string, bool) {
	s, ok := m.Suggest(label)
	if !ok {
		return "", false
	}
	return s.Code, true
}

// Suggest 返回自动匹配的完整信息（编码、置信度、命中方式）。
func (m *Matcher) Suggest(label string) (Suggestion, bool) {
	if m == nil {
		return Suggestion{}, false
	}
	key := NormalizeLabel(label)
	if key == "" {
		return Suggestion{}, false
	}
	s, ok := m.byKey[key]
	if !ok {
		return Suggestion{}, false
	}
	return Suggestion{Code: s.code, Confidence: s.confidence, Via: s.via}, true
}

// Account 按编码取科目。
func (m *Matcher) Account(code string) (Account, bool) {
	if m == nil {
		return Account{}, false
	}
	a, ok := m.byCode[code]
	return a, ok
}

// NormalizeLabel 把报表行名称规范化为可比较的键。
//
// 处理三类真实存在的噪声：
//  1. 全角空格、零宽字符（PDF 抽取常见）
//  2. 「其中：」「减：」「加：」等行前缀，它们不是科目名的一部分
//  3. 首尾的括号补充说明保持原样（如「应收账款净额」不去括号内容）
func NormalizeLabel(label string) string {
	s := strings.TrimSpace(label)
	s = strings.ReplaceAll(s, "\u3000", " ")
	s = strings.ReplaceAll(s, "\u200b", "")
	s = strings.ReplaceAll(s, "\ufeff", "")
	for _, prefix := range []string{"其中：", "其中:", "减：", "减:", "加：", "加:"} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
			break
		}
	}
	// 名称内部的全角空格同样剔除（「货币 资金」→「货币资金」）
	s = strings.ReplaceAll(s, " ", "")
	return s
}

// IsAccountCode 判断标识符是否为标准科目编码（形如 BS.CA.AR）。
//
// 指标表达式里用「带点」区分科目与指标：科目必带报表域前缀，指标不带点。
func IsAccountCode(name string) bool {
	first, rest, ok := strings.Cut(name, ".")
	if !ok || rest == "" {
		return false
	}
	switch first {
	case "BS", "IS", "CF", "META":
		return true
	}
	return false
}
