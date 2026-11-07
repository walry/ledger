package report

import "strings"

// 公司信息的来源标识。
const (
	// CompanySourceUser 表示由用户在上传时填写。
	CompanySourceUser = "user"
	// CompanySourceExtracted 表示由解析器从报告中抽取。
	CompanySourceExtracted = "extracted"
	// CompanySourceMixed 表示用户填写与报告抽取各补齐了一部分。
	CompanySourceMixed = "user+extracted"
)

// CompanyInfo 描述报告所属公司的元信息（值对象）。
//
// 用户在上传时可直接填写；未填写的字段在解析完成后由抽取结果补齐，
// 语义是「用户值优先，提取值只补空」。
type CompanyInfo struct {
	StockCode   string
	CompanyName string
	Period      string // 报告期，如 2024-12-31 或 2024年度
	Currency    string // 币种，如 CNY
	Source      string // user / extracted / user+extracted
}

// IsEmpty 判断是否没有任何有效公司信息。
//
// 币种是派生字段，不参与判空：只有币种没有公司名/代码/期间时仍视为空。
func (c CompanyInfo) IsEmpty() bool {
	return strings.TrimSpace(c.StockCode) == "" &&
		strings.TrimSpace(c.CompanyName) == "" &&
		strings.TrimSpace(c.Period) == ""
}

// Merge 用 other 填充当前空字段（当前值优先），返回合并结果与是否有字段被填充。
func (c CompanyInfo) Merge(other CompanyInfo) (CompanyInfo, bool) {
	filled := false
	fill := func(dst *string, src string) {
		if strings.TrimSpace(*dst) == "" && strings.TrimSpace(src) != "" {
			*dst = strings.TrimSpace(src)
			filled = true
		}
	}
	fill(&c.StockCode, other.StockCode)
	fill(&c.CompanyName, other.CompanyName)
	fill(&c.Period, other.Period)
	fill(&c.Currency, other.Currency)
	return c, filled
}

// normalizeCompanyInfo 去除首尾空白。
func normalizeCompanyInfo(info CompanyInfo) CompanyInfo {
	info.StockCode = strings.TrimSpace(info.StockCode)
	info.CompanyName = strings.TrimSpace(info.CompanyName)
	info.Period = strings.TrimSpace(info.Period)
	info.Currency = strings.TrimSpace(info.Currency)
	info.Source = strings.TrimSpace(info.Source)
	return info
}

// defaultCurrency 在有公司信息但缺少币种时补 CNY。
func (c CompanyInfo) withDefaultCurrency() CompanyInfo {
	if !c.IsEmpty() && c.Currency == "" {
		c.Currency = "CNY"
	}
	return c
}
