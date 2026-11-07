package indicator

import indicatordomain "github.com/walry/ledger/internal/domain/indicator"

// ComputeCommand 是计算指标的入参。
type ComputeCommand struct {
	ReportID string
	Scope    string   // consolidated（默认）/ parent
	Codes    []string // 可选，只算指定指标
}

// Coverage 描述 12 个强制执行科目在这份报告里的映射情况。
//
// 它是「这份报告能不能用来做分析」的直接信号：
// 覆盖率不足时，指标算不出来不是 bug，而是数据还没准备好。
type Coverage struct {
	MustTotal   int      `json:"mustTotal"`
	MustMapped  int      `json:"mustMapped"`
	MissingMust []string `json:"missingMust,omitempty"`
}

// ComputeResult 是指标计算结果。
type ComputeResult struct {
	ReportID   string                   `json:"reportId"`
	Scope      string                   `json:"scope"`
	Period     string                   `json:"period"`
	Indicators []indicatordomain.Result `json:"indicators"`
	Checks     []indicatordomain.Check  `json:"checks"`
	Healthy    bool                     `json:"healthy"`
	Coverage   Coverage                 `json:"coverage"`
	Unmapped   []string                 `json:"unmapped,omitempty"`
	Warnings   []string                 `json:"warnings,omitempty"`
}

// DefinitionDTO 是指标字典条目。
type DefinitionDTO struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	Category   string  `json:"category"`
	Unit       string  `json:"unit"`
	Scale      float64 `json:"scale"`
	Decimals   int     `json:"decimals"`
	Expression string  `json:"expression"`
	Note       string  `json:"note,omitempty"`
}
