package investor

// StockId 是标的聚合根的标识。
type StockId string

// NewStockId 由原始字符串构造标识。
func NewStockId(v string) StockId { return StockId(v) }

// String 返回字符串形式。
func (id StockId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id StockId) IsZero() bool { return id == "" }

// AnalysisRunId 是分析产物聚合根的标识。
type AnalysisRunId string

// NewAnalysisRunId 由原始字符串构造标识。
func NewAnalysisRunId(v string) AnalysisRunId { return AnalysisRunId(v) }

// String 返回字符串形式。
func (id AnalysisRunId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id AnalysisRunId) IsZero() bool { return id == "" }
