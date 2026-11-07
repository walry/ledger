package report

// ReportId 是财务报告聚合根的标识。
type ReportId string

// NewReportId 由原始字符串构造标识。
func NewReportId(v string) ReportId { return ReportId(v) }

// String 返回字符串形式。
func (id ReportId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id ReportId) IsZero() bool { return id == "" }

// SectionId 是报告内章节实体（聚合内）的标识。
type SectionId string

// NewSectionId 由原始字符串构造标识。
func NewSectionId(v string) SectionId { return SectionId(v) }

// String 返回字符串形式。
func (id SectionId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id SectionId) IsZero() bool { return id == "" }

// StatementId 是财务报表聚合根的标识。
type StatementId string

// NewStatementId 由原始字符串构造标识。
func NewStatementId(v string) StatementId { return StatementId(v) }

// String 返回字符串形式。
func (id StatementId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id StatementId) IsZero() bool { return id == "" }

// NoteId 是报表附注的标识。
type NoteId string

// NewNoteId 由原始字符串构造标识。
func NewNoteId(v string) NoteId { return NoteId(v) }

// String 返回字符串形式。
func (id NoteId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id NoteId) IsZero() bool { return id == "" }

// RunId 是一次解析产物（ParseRun）的标识。
type RunId string

// NewRunId 由原始字符串构造标识。
func NewRunId(v string) RunId { return RunId(v) }

// String 返回字符串形式。
func (id RunId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id RunId) IsZero() bool { return id == "" }

// JobId 是报告处理任务的标识。
type JobId string

// NewJobId 由原始字符串构造标识。
func NewJobId(v string) JobId { return JobId(v) }

// String 返回字符串形式。
func (id JobId) String() string { return string(id) }

// IsZero 判断标识是否为空。
func (id JobId) IsZero() bool { return id == "" }
