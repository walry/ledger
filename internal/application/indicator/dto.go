package indicator

import indicatordomain "github.com/walry/ledger/internal/domain/indicator"

// ComputeCommand 是计算指标的入参。
type ComputeCommand struct {
	ReportID string
	Scope    string   // consolidated（默认）/ parent
	Codes    []string // 可选，只算指定指标
}

// ComputeResult 是指标计算结果。
//
// Coverage 直接复用领域类型：它描述的是「快照里映射到多少强制科目」这件领域事实，
// 在应用层再复制一份只会多一次没有意义的字段搬运。
type ComputeResult struct {
	ReportID   string                   `json:"reportId"`
	Scope      string                   `json:"scope"`
	Period     string                   `json:"period"`
	Indicators []indicatordomain.Result `json:"indicators"`
	Checks     []indicatordomain.Check  `json:"checks"`
	Healthy    bool                     `json:"healthy"`
	Coverage   indicatordomain.Coverage `json:"coverage"`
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
