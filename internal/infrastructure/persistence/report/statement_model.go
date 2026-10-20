package report

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// StatementRow 是 report_statements 的持久化模型。
type StatementRow struct {
	ID        string    `gorm:"column:id;primaryKey;type:text"`
	ReportID  string    `gorm:"column:report_id;type:text;not null;uniqueIndex:ux_report_statements_report_kind_scope,priority:1;index:idx_report_statements_report"`
	UserID    string    `gorm:"column:user_id;type:text;not null;index:idx_report_statements_user"`
	Kind      string    `gorm:"column:kind;type:text;not null;uniqueIndex:ux_report_statements_report_kind_scope,priority:2"`
	Scope     string    `gorm:"column:scope;type:text;not null;default:'consolidated';uniqueIndex:ux_report_statements_report_kind_scope,priority:3"`
	Title     string    `gorm:"column:title;type:text"`
	Period    string    `gorm:"column:period;type:text"`
	Currency  string    `gorm:"column:currency;type:text"`
	Unit      string    `gorm:"column:unit;type:text"`
	Columns   []byte    `gorm:"column:columns;type:jsonb"`
	Method    string    `gorm:"column:extraction_method;type:text"`
	Extracted time.Time `gorm:"column:extracted_at"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`

	Report ReportRow `gorm:"foreignKey:ReportID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (StatementRow) TableName() string { return "report_statements" }

// StatementItemRow 是 report_statement_items 的持久化模型。
type StatementItemRow struct {
	ID           string   `gorm:"column:id;primaryKey;type:text"`
	StatementID  string   `gorm:"column:statement_id;type:text;not null;index:idx_report_statement_items_statement"`
	ReportID     string   `gorm:"column:report_id;type:text;not null;index:idx_report_statement_items_report"`
	Label        string   `gorm:"column:label;type:text;not null"`
	Section      string   `gorm:"column:section;type:text"`
	Level        int      `gorm:"column:level;not null;default:0"`
	SortOrder    int      `gorm:"column:sort_order;not null;default:0"`
	CurrentText  string   `gorm:"column:current_text;type:text"`
	PriorText    string   `gorm:"column:prior_text;type:text"`
	CurrentValue *float64 `gorm:"column:current_value;type:numeric(24,4)"`
	PriorValue   *float64 `gorm:"column:prior_value;type:numeric(24,4)"`
	IsTotal      bool     `gorm:"column:is_total;not null;default:false"`

	Statement StatementRow `gorm:"foreignKey:StatementID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (StatementItemRow) TableName() string { return "report_statement_items" }

// NoteRow 是 report_notes 的持久化模型。
type NoteRow struct {
	ID        string    `gorm:"column:id;primaryKey;type:text"`
	ReportID  string    `gorm:"column:report_id;type:text;not null;index:idx_report_notes_report"`
	UserID    string    `gorm:"column:user_id;type:text;not null;index:idx_report_notes_user"`
	NoteNo    string    `gorm:"column:note_no;type:text"`
	NoteType  string    `gorm:"column:note_type;type:text"`
	Title     string    `gorm:"column:title;type:text"`
	Content   string    `gorm:"column:content;type:text"`
	SortOrder int       `gorm:"column:sort_order;not null;default:0"`
	Method    string    `gorm:"column:extraction_method;type:text"`
	CreatedAt time.Time `gorm:"column:created_at"`
	UpdatedAt time.Time `gorm:"column:updated_at"`

	Report ReportRow `gorm:"foreignKey:ReportID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (NoteRow) TableName() string { return "report_notes" }

func columnsToJSON(columns []string) []byte {
	b, err := json.Marshal(columns)
	if err != nil {
		return []byte("[]")
	}
	return b
}

func columnsFromJSON(b []byte) []string {
	if len(b) == 0 {
		return make([]string, 0)
	}
	var out []string
	if err := json.Unmarshal(b, &out); err != nil {
		return make([]string, 0)
	}
	return out
}

func statementToRow(s *domain.Statement) *StatementRow {
	return &StatementRow{
		ID:        s.ID().String(),
		ReportID:  s.ReportID().String(),
		UserID:    s.OwnerID().String(),
		Kind:      s.Kind().String(),
		Scope:     s.Scope().String(),
		Title:     s.Title(),
		Period:    s.Period(),
		Currency:  s.Currency(),
		Unit:      s.Unit(),
		Columns:   columnsToJSON(s.Columns()),
		Method:    s.Method(),
		Extracted: s.ExtractedAt(),
	}
}

func statementItemRows(s *domain.Statement) []StatementItemRow {
	items := s.Items()
	rows := make([]StatementItemRow, 0, len(items))
	for i, item := range items {
		rows = append(rows, StatementItemRow{
			ID:           fmt.Sprintf("%s-i%d", s.ID().String(), i),
			StatementID:  s.ID().String(),
			ReportID:     s.ReportID().String(),
			Label:        item.Label(),
			Section:      item.Section(),
			Level:        item.Level(),
			SortOrder:    item.SortOrder(),
			CurrentText:  item.CurrentText(),
			PriorText:    item.PriorText(),
			CurrentValue: item.Current(),
			PriorValue:   item.Prior(),
			IsTotal:      item.IsTotal(),
		})
	}
	return rows
}

func statementFromRows(row *StatementRow, items []StatementItemRow) *domain.Statement {
	parsed := make([]*domain.StatementItem, 0, len(items))
	for i := range items {
		item, err := domain.NewStatementItem(
			items[i].Label, items[i].Section, items[i].Level, items[i].SortOrder,
			items[i].CurrentValue, items[i].PriorValue,
			items[i].CurrentText, items[i].PriorText, items[i].IsTotal,
		)
		if err != nil {
			continue
		}
		parsed = append(parsed, item)
	}
	return domain.RehydrateStatement(
		domain.StatementId(row.ID),
		domain.ReportId(row.ReportID),
		dddOwner(row.UserID),
		domain.StatementKind(row.Kind),
		domain.StatementScope(row.Scope),
		row.Title, row.Period, row.Currency, row.Unit,
		columnsFromJSON(row.Columns), parsed, row.Method, row.Extracted,
	)
}

func noteToRow(n *domain.Note) *NoteRow {
	return &NoteRow{
		ID:        n.ID().String(),
		ReportID:  n.ReportID().String(),
		UserID:    n.OwnerID().String(),
		NoteNo:    n.NoteNo(),
		NoteType:  n.NoteType(),
		Title:     n.Title(),
		Content:   n.Content(),
		SortOrder: n.SortOrder(),
		Method:    n.Method(),
	}
}

func noteFromRow(row *NoteRow) *domain.Note {
	return domain.RehydrateNote(
		domain.NoteId(row.ID),
		domain.ReportId(row.ReportID),
		dddOwner(row.UserID),
		row.NoteNo, row.NoteType, row.Title, row.Content,
		row.SortOrder, row.Method, row.CreatedAt,
	)
}

// dddOwner 避免在模型文件里重复导入 ddd。
func dddOwner(v string) ddd.OwnerID { return ddd.OwnerID(v) }
