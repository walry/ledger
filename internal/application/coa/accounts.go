package coa

import coadomain "github.com/walry/ledger/internal/domain/coa"

// AccountDTO 是标准科目字典条目。
type AccountDTO struct {
	Code       string   `json:"code"`
	Name       string   `json:"name"`
	Statement  string   `json:"statement"`
	Category   string   `json:"category"`
	PeriodType string   `json:"periodType"`
	Direction  string   `json:"direction"`
	Required   string   `json:"required"`
	Decimals   int      `json:"decimals"`
	Aliases    []string `json:"aliases,omitempty"`
}

// ListAccountsUseCase 返回标准科目表，供映射确认时选择。
type ListAccountsUseCase struct {
	catalog coadomain.Catalog
}

// NewListAccountsUseCase 创建查询用例。
func NewListAccountsUseCase(catalog coadomain.Catalog) *ListAccountsUseCase {
	return &ListAccountsUseCase{catalog: catalog}
}

// Execute 返回全部科目（含别名，前端可据此搜索）。
func (uc *ListAccountsUseCase) Execute() []AccountDTO {
	accounts := uc.catalog.Accounts()
	out := make([]AccountDTO, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, AccountDTO{
			Code:       a.Code,
			Name:       a.Name,
			Statement:  a.Statement,
			Category:   a.Category,
			PeriodType: a.PeriodType,
			Direction:  a.Direction,
			Required:   a.Required,
			Decimals:   a.Decimals,
			Aliases:    a.Aliases,
		})
	}
	return out
}
