package investor

import "time"

// RegisterStockCommand 是登记标的的输入。
//
// IndustryCode 为空表示暂不归类；Tags 为 nil 表示「没传」，与显式传空数组区分。
type RegisterStockCommand struct {
	StockCode    string
	CompanyName  string
	IndustryCode string
	Tags         []string
}

// RegisterStockResult 是登记标的的输出。
type RegisterStockResult struct {
	StockCode string
	// Created 为 false 表示这只股票之前就登记过，本次是更新。
	Created bool
}

// UpdateStockCommand 是修改标的的输入。
//
// 三个字段都是指针：nil 表示「这次不改」，空串/空数组表示「清空」。
// 用零值无法区分这两件事，而「取消行业归类」是真实需求。
type UpdateStockCommand struct {
	StockCode    string
	CompanyName  *string
	IndustryCode *string
	Tags         *[]string
}

// UpdateStockResult 是修改标的的输出。
type UpdateStockResult struct {
	StockCode string
}

// DeleteStockCommand 是删除标的的输入。
type DeleteStockCommand struct {
	StockCode string
}

// ListStocksCommand 是标的列表的输入。
type ListStocksCommand struct {
	IndustryCode string
	Keyword      string
	Offset       int
	Limit        int
}

// ListStocksResult 是标的列表。
type ListStocksResult struct {
	Stocks []StockDTO
	Total  int64
}

// StockDTO 是标的列表项（查询响应，字段名 PascalCase）。
type StockDTO struct {
	StockCode    string
	CompanyName  string
	IndustryCode string
	// IndustryName 是行业代码对应的中文名，未归类时为空。
	IndustryName string
	Currency     string
	Tags         []string
	// ReportCount 是报告库里归到这只股票的已上传报告数。
	ReportCount int
	// LatestPeriod 是报告库里出现的最近报告期，没有报告时为空。
	LatestPeriod string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ListUnassignedResult 是「有报告但未登记标的」的公司清单。
type ListUnassignedResult struct {
	Items []UnassignedDTO
	Total int
}

// UnassignedDTO 是未登记公司的一项。
type UnassignedDTO struct {
	StockCode    string
	CompanyName  string
	ReportCount  int
	LatestPeriod string
}

// ListIndustriesResult 是行业字典。
type ListIndustriesResult struct {
	Industries []IndustryDTO
}

// IndustryDTO 是行业字典项。
type IndustryDTO struct {
	Code       string
	Name       string
	ParentCode string
	Level      int
	Standard   string
	SortOrder  int
	// StockCount 是该用户归到这个行业下的标的数。
	StockCount int
}
