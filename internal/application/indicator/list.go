package indicator

import indicatordomain "github.com/walry/ledger/internal/domain/indicator"

// ListDefinitionsUseCase 返回指标字典（辅助指标不对外暴露）。
type ListDefinitionsUseCase struct {
	registry *indicatordomain.Registry
}

// NewListDefinitionsUseCase 创建查询用例。
func NewListDefinitionsUseCase(registry *indicatordomain.Registry) *ListDefinitionsUseCase {
	return &ListDefinitionsUseCase{registry: registry}
}

// Execute 返回全部可展示指标定义。
func (uc *ListDefinitionsUseCase) Execute() []DefinitionDTO {
	defs := uc.registry.Visible()
	out := make([]DefinitionDTO, 0, len(defs))
	for _, d := range defs {
		out = append(out, DefinitionDTO{
			Code:       d.Code,
			Name:       d.Name,
			Category:   d.Category,
			Unit:       d.Unit,
			Scale:      d.Scale,
			Decimals:   d.Decimals,
			Expression: d.Expression,
			Note:       d.Note,
		})
	}
	return out
}
