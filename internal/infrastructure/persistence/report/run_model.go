package report

import (
	"encoding/json"
	"fmt"
	"time"

	domain "github.com/walry/ledger/internal/domain/report"
)

// ParseRunRow 是 report_parse_runs 的持久化模型：一次解析的产物容器。
//
// 与旧的 report_statements 的根本区别：一张报表不再是「可覆盖的一行」，
// 而是「第 N 次解析的一个切片」。revision 在同一报告内递增，
// (report_id, revision) 唯一，旧版本永久保留。
//
// coa_version / matcher_version 与 revision 一起构成「为什么这次算出来不一样」
// 的完整答案：是抽取变了、匹配变了，还是科目表本身变了。
type ParseRunRow struct {
	ID     string `gorm:"column:id;primaryKey;type:text"`
	UserID string `gorm:"column:user_id;type:text;not null;index:idx_report_parse_runs_user"`
	// report_id 只挂唯一索引：它的最左前缀已经能服务「按报告查 run」，
	// 再建一条普通索引纯属让每次插入多维护一棵树。
	ReportID       string     `gorm:"column:report_id;type:text;not null;uniqueIndex:ux_report_parse_runs_report_revision,priority:1"`
	Revision       int        `gorm:"column:revision;not null;uniqueIndex:ux_report_parse_runs_report_revision,priority:2"`
	Method         string     `gorm:"column:method;type:text"`
	CoaVersion     string     `gorm:"column:coa_version;type:text;not null"`
	MatcherVersion string     `gorm:"column:matcher_version;type:text;not null"`
	Status         string     `gorm:"column:status;type:text;not null;index:idx_report_parse_runs_status"`
	StartedAt      time.Time  `gorm:"column:started_at;not null"`
	FinishedAt     *time.Time `gorm:"column:finished_at"`
	FailureReason  string     `gorm:"column:failure_reason;type:text"`

	// Report 只用于 AutoMigrate 建立级联外键，仓储不读写它（ReportID 承载关联）。
	Report ReportRow `gorm:"foreignKey:ReportID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (ParseRunRow) TableName() string { return "report_parse_runs" }

// StatementHeaderRow 是 report_statement_headers 的持久化模型：列 → 期间的映射。
//
// periods 存的是「第几列对应哪个期间」，而不是「本期值 / 上期值」两个槽位。
// 季报里利润表会同时印「本季度」和「年初至今」，两列都属本期数据，
// 只有两个槽位时其中一列必然被静默丢弃。
type StatementHeaderRow struct {
	RunID        string  `gorm:"column:run_id;type:text;primaryKey"`
	Kind         string  `gorm:"column:kind;type:text;not null;primaryKey"`
	Scope        string  `gorm:"column:scope;type:text;not null;primaryKey"`
	Title        string  `gorm:"column:title;type:text"`
	Currency     string  `gorm:"column:currency;type:text;not null;default:'CNY'"`
	Unit         string  `gorm:"column:unit;type:text"`
	UnitFactor   float64 `gorm:"column:unit_factor;type:numeric(20,6);not null;default:1"`
	SourcePeriod string  `gorm:"column:source_period;type:text"`
	Periods      []byte  `gorm:"column:periods;type:jsonb;not null"`
	ExtraColumns []byte  `gorm:"column:extra_columns;type:jsonb"`

	Run ParseRunRow `gorm:"foreignKey:RunID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (StatementHeaderRow) TableName() string { return "report_statement_headers" }

// FactDirRow 是 report_fact_rows 的持久化模型：原文行目录 + 映射结果。
//
// 它替代 coa_mapping_overrides：自动匹配的结果也落库，人工确认直接改这一行。
// 未映射的行同样保留，「还有多少行没识别」才是可数的。
//
// sort_order 是同一科目多行命中时的取值优先级（取最小的非空值），
// 与旧实现 matrix.setCurrent 的「先到先得」逐字节等价。
type FactDirRow struct {
	RunID         string     `gorm:"column:run_id;type:text;primaryKey"`
	Kind          string     `gorm:"column:kind;type:text;not null;primaryKey"`
	Scope         string     `gorm:"column:scope;type:text;not null;primaryKey"`
	SortOrder     int        `gorm:"column:sort_order;not null;primaryKey"`
	Label         string     `gorm:"column:label;type:text;not null"`
	Section       string     `gorm:"column:section;type:text"`
	Level         int        `gorm:"column:level;not null;default:0"`
	IsTotal       bool       `gorm:"column:is_total;not null;default:false"`
	MappingCode   *string    `gorm:"column:mapping_code;type:text;index:idx_report_fact_rows_code"`
	MappingStatus string     `gorm:"column:mapping_status;type:text;not null;default:'unmapped'"`
	MappingConf   *float64   `gorm:"column:mapping_conf;type:numeric(3,2)"`
	MappingBy     string     `gorm:"column:mapping_by;type:text"`
	MappingAt     *time.Time `gorm:"column:mapping_at"`

	// 来源四列是这一行金额的证据：详情页要能回答「这个数字是从第几页、
	// 哪张表、第几行读来的」。它随行一起落库而不是事后补齐——重跑解析后
	// 版面变了，旧结论的来源就再也找不回来了。
	SourcePage  int    `gorm:"column:source_page;not null;default:0"`
	SourceTable string `gorm:"column:source_table;type:text"`
	SourceRow   int    `gorm:"column:source_row;not null;default:0"`
	SourceText  string `gorm:"column:source_text;type:text"`

	Run ParseRunRow `gorm:"foreignKey:RunID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (FactDirRow) TableName() string { return "report_fact_rows" }

// FactRow 是 report_facts 的持久化模型：长表事实（科目 × 期间 × 口径）。
//
// 主键含 sort_order：同一科目可能被多行命中（主科目 + 「其中项」），
// 事实全部保留、不互相覆盖，读取时按 sort_order 升序取第一条非空值。
//
// report_id 冗余存一份：按报告删除与按报告扫描都走这个索引，
// 不必为了拿 report_id 再联一次 run 表。
type FactRow struct {
	RunID       string   `gorm:"column:run_id;type:text;primaryKey"`
	ReportID    string   `gorm:"column:report_id;type:text;not null;index:idx_report_facts_report"`
	Kind        string   `gorm:"column:kind;type:text;not null"`
	Scope       string   `gorm:"column:scope;type:text;not null;primaryKey"`
	SortOrder   int      `gorm:"column:sort_order;not null;primaryKey"`
	AccountCode string   `gorm:"column:account_code;type:text;not null;primaryKey;index:idx_report_facts_lookup,priority:1"`
	PeriodID    int64    `gorm:"column:period_id;not null;primaryKey;index:idx_report_facts_lookup,priority:2"`
	Value       *float64 `gorm:"column:value;type:numeric(24,6)"`
	RawValue    *float64 `gorm:"column:raw_value;type:numeric(24,6)"`
	RawText     string   `gorm:"column:raw_text;type:text"`
	NullReason  string   `gorm:"column:null_reason;type:text"`
	Origin      string   `gorm:"column:origin;type:text;not null;default:'extract'"`
	Confidence  *float64 `gorm:"column:confidence;type:numeric(3,2)"`

	// Run 只用于 AutoMigrate 建立「删除 run 即删除事实」的级联外键；
	// 仓储不读写它（RunID 承载关联）。没有这条外键，删除报告时
	// report_facts 会留下孤儿行——它只有冗余的 report_id，没有指向报告的外键。
	Run ParseRunRow `gorm:"foreignKey:RunID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (FactRow) TableName() string { return "report_facts" }

// CheckRow 是 report_checks 的持久化模型：勾稽结果。
//
// 落库后勾稽不再只是算指标时的副产物：列表页能按「是否通过」筛选，
// 分析任务可以在不健康的报告上直接拒绝运行。
type CheckRow struct {
	RunID      string   `gorm:"column:run_id;type:text;primaryKey"`
	Scope      string   `gorm:"column:scope;type:text;not null;primaryKey"`
	CheckCode  string   `gorm:"column:check_code;type:text;not null;primaryKey"`
	Status     string   `gorm:"column:status;type:text;not null"`
	LeftValue  *float64 `gorm:"column:left_value;type:numeric(24,6)"`
	RightValue *float64 `gorm:"column:right_value;type:numeric(24,6)"`
	DiffValue  *float64 `gorm:"column:diff_value;type:numeric(24,6)"`
	Tolerance  *float64 `gorm:"column:tolerance;type:numeric(24,6)"`
	Detail     string   `gorm:"column:detail;type:text"`

	Run ParseRunRow `gorm:"foreignKey:RunID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (CheckRow) TableName() string { return "report_checks" }

// FactOverrideRow 是 report_fact_overrides 的持久化模型：人工校对值。
//
// 键是 (报告, 口径, 科目, 期间)——**故意不含 run_id**：
// 人工值不随重新解析丢失。旧模型把校对结果挂在 report_statements 的行上，
// 重解析时 Replace 是 delete + insert，校对结果跟着级联删除，
// 分析师校完再点一次「重新解析」等于白干。
type FactOverrideRow struct {
	ReportID    string    `gorm:"column:report_id;type:text;not null;primaryKey"`
	Scope       string    `gorm:"column:scope;type:text;not null;primaryKey"`
	AccountCode string    `gorm:"column:account_code;type:text;not null;primaryKey"`
	PeriodID    int64     `gorm:"column:period_id;not null;primaryKey;index:idx_report_fact_overrides_period"`
	UserID      string    `gorm:"column:user_id;type:text;not null;index:idx_report_fact_overrides_user"`
	Value       *float64  `gorm:"column:value;type:numeric(24,6)"`
	RawText     string    `gorm:"column:raw_text;type:text"`
	Confirmed   bool      `gorm:"column:confirmed;not null;default:true"`
	ModifiedBy  string    `gorm:"column:modified_by;type:text"`
	ModifiedAt  time.Time `gorm:"column:modified_at;not null"`

	Report ReportRow `gorm:"foreignKey:ReportID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (FactOverrideRow) TableName() string { return "report_fact_overrides" }

// periodRefJSON 是 periods 列在库中的单项形态。
//
// 只存 ordinal / periodId / label：期间的日历边界在 dim_period 里有一次定义，
// 这里再存一份 start/end 就会出现两个真相。
type periodRefJSON struct {
	Ordinal  int    `json:"ordinal"`
	PeriodID int64  `json:"periodId"`
	Label    string `json:"label"`
}

func periodsToJSON(refs []domain.PeriodRef) ([]byte, error) {
	items := make([]periodRefJSON, 0, len(refs))
	for _, ref := range refs {
		items = append(items, periodRefJSON{Ordinal: ref.Ordinal(), PeriodID: ref.ID(), Label: ref.Label()})
	}
	b, err := json.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("report: marshal statement periods: %w", err)
	}
	return b, nil
}

func periodsFromJSON(raw []byte) ([]periodRefJSON, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var items []periodRefJSON
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("report: unmarshal statement periods: %w", err)
	}
	return items, nil
}

func stringsToJSON(values []string) []byte {
	if len(values) == 0 {
		return nil
	}
	b, err := json.Marshal(values)
	if err != nil {
		return nil
	}
	return b
}

func stringsFromJSON(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// runToRow 把解析头映射为待写入的行。
func runToRow(run *domain.ParseRun) *ParseRunRow {
	return &ParseRunRow{
		ID:             run.ID().String(),
		UserID:         run.OwnerID().String(),
		ReportID:       run.ReportID().String(),
		Revision:       run.Revision(),
		Method:         run.Method(),
		CoaVersion:     run.CoaVersion(),
		MatcherVersion: run.MatcherVersion(),
		Status:         run.Status().String(),
		StartedAt:      run.StartedAt(),
		FinishedAt:     run.FinishedAt(),
		FailureReason:  run.FailureReason(),
	}
}

// runFromRow 把解析头还原为领域对象（子表由调用方补齐）。
func runFromRow(row *ParseRunRow) (*domain.ParseRun, error) {
	return domain.RehydrateParseRun(
		domain.RunId(row.ID),
		domain.ReportId(row.ReportID),
		dddOwner(row.UserID),
		row.Revision,
		row.Method,
		row.CoaVersion,
		row.MatcherVersion,
		domain.RunStatus(row.Status),
		row.StartedAt,
		row.FinishedAt,
		row.FailureReason,
	)
}

// headerToRow 把一张报表的表头映射为待写入的行。
func headerToRow(runID string, s *domain.ParsedStatement) (*StatementHeaderRow, error) {
	periods, err := periodsToJSON(s.Periods())
	if err != nil {
		return nil, err
	}
	return &StatementHeaderRow{
		RunID:        runID,
		Kind:         s.Kind().String(),
		Scope:        s.Scope().String(),
		Title:        s.Title(),
		Currency:     s.Currency(),
		Unit:         s.Unit(),
		UnitFactor:   s.UnitFactor(),
		SourcePeriod: s.SourcePeriod(),
		Periods:      periods,
		ExtraColumns: stringsToJSON(s.ExtraColumns()),
	}, nil
}

// factDirToRow 把一行原文映射为待写入的行。
func factDirToRow(runID string, kind domain.StatementKind, scope domain.StatementScope, row *domain.Row) *FactDirRow {
	m := row.Mapping()
	status := m.Status()
	if status == "" {
		status = domain.MappingUnmapped
	}
	var code *string
	if m.Code() != "" {
		c := m.Code()
		code = &c
	}
	by := m.By()
	src := row.Source()
	return &FactDirRow{
		RunID:         runID,
		Kind:          kind.String(),
		Scope:         scope.String(),
		SortOrder:     row.SortOrder(),
		Label:         row.Label(),
		Section:       row.Section(),
		Level:         row.Level(),
		IsTotal:       row.IsTotal(),
		MappingCode:   code,
		MappingStatus: status.String(),
		MappingConf:   m.Confidence(),
		MappingBy:     by,
		MappingAt:     m.At(),
		SourcePage:    src.Page(),
		SourceTable:   src.Table(),
		SourceRow:     src.RowIndex(),
		SourceText:    src.Text(),
	}
}

// factDirFromRow 把行目录还原为领域对象。
func factDirFromRow(row *FactDirRow) *domain.Row {
	code := ""
	if row.MappingCode != nil {
		code = *row.MappingCode
	}
	mapping := domain.RehydrateMapping(code, domain.MappingStatus(row.MappingStatus), row.MappingConf, row.MappingBy, row.MappingAt)
	out := domain.RehydrateRow(row.Label, row.Section, row.Level, row.SortOrder, row.IsTotal, mapping)
	out.SetSource(domain.NewRowSource(row.SourcePage, row.SourceTable, row.SourceRow, row.SourceText))
	return out
}

// factToRow 把一条事实映射为待写入的行。
func factToRow(runID, reportID string, kind domain.StatementKind, scope domain.StatementScope, f domain.Fact) *FactRow {
	return &FactRow{
		RunID:       runID,
		ReportID:    reportID,
		Kind:        kind.String(),
		Scope:       scope.String(),
		SortOrder:   f.SortOrder(),
		AccountCode: f.AccountCode(),
		PeriodID:    f.PeriodID(),
		Value:       f.Value(),
		RawValue:    f.RawValue(),
		RawText:     f.RawText(),
		NullReason:  f.NullReason().String(),
		Origin:      f.Origin().String(),
		Confidence:  f.Confidence(),
	}
}

// factFromRow 把事实还原为领域对象。
func factFromRow(row *FactRow) domain.Fact {
	origin := domain.FactOrigin(row.Origin)
	if origin == "" {
		origin = domain.OriginExtract
	}
	return domain.RehydrateFact(
		row.AccountCode, row.PeriodID, row.SortOrder,
		row.Value, row.RawValue, row.RawText,
		domain.NullReason(row.NullReason), origin, row.Confidence,
	)
}

// checkToRow 把勾稽结果映射为待写入的行。
func checkToRow(runID string, c domain.CheckRecord) *CheckRow {
	return &CheckRow{
		RunID:      runID,
		Scope:      c.Scope().String(),
		CheckCode:  c.Code(),
		Status:     c.Status().String(),
		LeftValue:  c.Left(),
		RightValue: c.Right(),
		DiffValue:  c.Diff(),
		Tolerance:  c.Tolerance(),
		Detail:     c.Detail(),
	}
}

// checkFromRow 把勾稽结果还原为领域对象。丢弃不合法的一行而不是让整次读取失败：
// 一条校验记录坏掉，不该让整份报告打不开。
func checkFromRow(row *CheckRow) (domain.CheckRecord, bool) {
	rec, err := domain.NewCheckRecord(
		domain.StatementScope(row.Scope), row.CheckCode, domain.CheckStatus(row.Status),
		row.LeftValue, row.RightValue, row.DiffValue, row.Tolerance, row.Detail,
	)
	if err != nil {
		return domain.CheckRecord{}, false
	}
	return rec, true
}

// overrideRowToDomain 把校对行还原为领域对象。
func overrideRowToDomain(row *FactOverrideRow) domain.FactOverride {
	return domain.RehydrateFactOverride(
		domain.ReportId(row.ReportID), domain.StatementScope(row.Scope), row.AccountCode, row.PeriodID,
		row.Value, row.RawText, row.Confirmed, row.ModifiedBy, row.ModifiedAt,
	)
}

// NoteRow 是 report_notes 的持久化模型：财务报表附注。
//
// 主键仍是自带的随机的 id，但 run_id 是它真正的归属：重解析产生新 run，
// 旧 run 的附注原样留着，可以对着两次解析比「这条附注是新抽的还是之前就有」。
// report_id 冗余存一份，删除报告与按报告扫描都走它，不必为了拿 report_id 联 run 表。
type NoteRow struct {
	ID        string    `gorm:"column:id;primaryKey;type:text"`
	RunID     string    `gorm:"column:run_id;type:text;not null;index:idx_report_notes_run"`
	ReportID  string    `gorm:"column:report_id;type:text;not null;index:idx_report_notes_report"`
	UserID    string    `gorm:"column:user_id;type:text;not null;index:idx_report_notes_user"`
	NoteNo    string    `gorm:"column:note_no;type:text"`
	NoteType  string    `gorm:"column:note_type;type:text"`
	Title     string    `gorm:"column:title;type:text"`
	Content   string    `gorm:"column:content;type:text"`
	SortOrder int       `gorm:"column:sort_order;not null;default:0"`
	Method    string    `gorm:"column:extraction_method;type:text"`
	CreatedAt time.Time `gorm:"column:created_at;not null"`

	// Run 只用于 AutoMigrate 建立「删除 run 即删除附注」的级联外键；
	// 仓储不读写它（RunID 承载关联）。
	Run ParseRunRow `gorm:"foreignKey:RunID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (NoteRow) TableName() string { return "report_notes" }

func noteToRow(n *domain.Note) *NoteRow {
	return &NoteRow{
		ID:        n.ID().String(),
		RunID:     n.RunID().String(),
		ReportID:  n.ReportID().String(),
		UserID:    n.OwnerID().String(),
		NoteNo:    n.NoteNo(),
		NoteType:  n.NoteType(),
		Title:     n.Title(),
		Content:   n.Content(),
		SortOrder: n.SortOrder(),
		Method:    n.Method(),
		CreatedAt: n.CreatedAt(),
	}
}

func noteFromRow(row *NoteRow) *domain.Note {
	return domain.RehydrateNote(
		domain.NoteId(row.ID),
		domain.ReportId(row.ReportID),
		domain.RunId(row.RunID),
		dddOwner(row.UserID),
		row.NoteNo, row.NoteType, row.Title, row.Content,
		row.SortOrder, row.Method, row.CreatedAt,
	)
}
