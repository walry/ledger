// Package report provides the GORM persistence adapter for the report bounded
// context. It implements the domain port report.Repository.
package report

import (
	"encoding/json"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/report"
)

// ReportRow is the persistence model for the FinancialReport aggregate root.
type ReportRow struct {
	ID                string `gorm:"column:id;primaryKey;type:text"`
	UserID            string `gorm:"column:user_id;type:text;not null;default:'';index;uniqueIndex:ux_report_reports_user_checksum,priority:1;index:idx_report_reports_user_stock,priority:1"`
	Name              string `gorm:"column:name;type:text;not null"`
	SourceFilename    string `gorm:"column:source_filename;type:text"`
	SourceContentType string `gorm:"column:source_content_type;type:text"`
	SourceSize        int64  `gorm:"column:source_size;not null;default:0"`
	SourceStoragePath string `gorm:"column:source_storage_path;type:text"`
	// SourceChecksum 是文件内容的 SHA-256 指纹，(user_id, source_checksum) 唯一。
	//
	// 唯一索引带 WHERE：旧报告没有指纹（空串），若让空串参与唯一性判定，
	// 同一个用户的历史报告会在 '' 上彼此冲突，一条都存不进去。
	SourceChecksum string `gorm:"column:source_checksum;type:text;not null;default:'';uniqueIndex:ux_report_reports_user_checksum,priority:2,where:source_checksum <> ''"`
	StockCode      string `gorm:"column:stock_code;type:text"`
	// StockKey 是归一化后的股票代码（如 600519.SH），由 Save 时按 ddd.StockCode 计算。
	//
	// 它存在的唯一理由是「按标的精确取报告」：报告中出现的是 600519 / sh600519 /
	// 600519.XSHG 等各种写法，用 LIKE 匹配会把两家公司拼进同一条序列。
	// 解析不出代码的报告保持空串，空串不代表同一只股票。
	StockKey      string     `gorm:"column:stock_key;type:text;not null;default:'';index:idx_report_reports_user_stock,priority:2"`
	CompanyName   string     `gorm:"column:company_name;type:text"`
	ReportPeriod  string     `gorm:"column:report_period;type:text"`
	Currency      string     `gorm:"column:currency;type:text"`
	CompanySource string     `gorm:"column:company_source;type:text"`
	Status        string     `gorm:"column:status;type:text;not null;index"`
	RawText       string     `gorm:"column:raw_text;type:text"`
	FailureReason string     `gorm:"column:failure_reason;type:text"`
	UploadedAt    time.Time  `gorm:"column:uploaded_at;not null"`
	ParsedAt      *time.Time `gorm:"column:parsed_at"`
	ArchivedAt    *time.Time `gorm:"column:archived_at"`
}

// TableName pins the physical table name.
func (ReportRow) TableName() string { return "report_reports" }

// SectionRow is the persistence model for the Section entity inside the
// report aggregate. It is stored as a child table with an ON DELETE CASCADE
// foreign key to report_reports.
type SectionRow struct {
	ID       string `gorm:"column:id;primaryKey;type:text"`
	ReportID string `gorm:"column:report_id;type:text;not null;index"`
	Type     string `gorm:"column:type;type:text;not null"`
	Title    string `gorm:"column:title;type:text"`
	Level    int    `gorm:"column:level;not null;default:0"`
	Content  string `gorm:"column:content;type:text"`
	Order    int    `gorm:"column:sort_order;not null;default:0"`
	Tables   []byte `gorm:"column:tables;type:jsonb"`

	// Report is only used by AutoMigrate to create the cascade FK; it is never
	// read or written by the repository (ReportID carries the relation).
	Report ReportRow `gorm:"foreignKey:ReportID;references:ID;constraint:OnDelete:CASCADE"`
}

// TableName pins the physical table name.
func (SectionRow) TableName() string { return "report_sections" }

// tableJSON is the JSONB wire form for report.Table.
//
// page 记录表格所在页码：抽取出的行要能回溯到源文件，页码只能在这里随表格
// 一起落库，事后再推算是推不出来的。旧数据没有这个字段，反序列化为 0。
type tableJSON struct {
	Caption string     `json:"caption"`
	Page    int        `json:"page,omitempty"`
	Headers []string   `json:"headers"`
	Rows    [][]string `json:"rows"`
}

func tablesToJSON(tables []domain.Table) []byte {
	out := make([]tableJSON, 0, len(tables))
	for _, t := range tables {
		out = append(out, tableJSON{Caption: t.Caption(), Page: t.Page(), Headers: t.Headers(), Rows: t.Rows()})
	}
	b, err := json.Marshal(out)
	if err != nil {
		return []byte("[]")
	}
	return b
}

func tablesFromJSON(b []byte) []domain.Table {
	if len(b) == 0 {
		return make([]domain.Table, 0)
	}
	var in []tableJSON
	if err := json.Unmarshal(b, &in); err != nil {
		return make([]domain.Table, 0)
	}
	out := make([]domain.Table, 0, len(in))
	for _, t := range in {
		out = append(out, domain.NewTableAt(t.Page, t.Caption, t.Headers, t.Rows))
	}
	return out
}

func reportToRow(r *domain.Report) *ReportRow {
	src := r.Source()
	company := r.Company()
	return &ReportRow{
		ID:                r.ID().String(),
		UserID:            r.OwnerID().String(),
		Name:              r.Name(),
		SourceFilename:    src.Filename,
		SourceContentType: src.ContentType,
		SourceSize:        src.Size,
		SourceStoragePath: src.StoragePath,
		SourceChecksum:    src.Checksum,
		StockCode:         company.StockCode,
		StockKey:          stockKey(company.StockCode),
		CompanyName:       company.CompanyName,
		ReportPeriod:      company.Period,
		Currency:          company.Currency,
		CompanySource:     company.Source,
		Status:            string(r.Status()),
		RawText:           r.RawText(),
		FailureReason:     r.FailureReason(),
		UploadedAt:        r.UploadedAt(),
		ParsedAt:          r.ParsedAt(),
		ArchivedAt:        r.ArchivedAt(),
	}
}

// stockKey 把报告里的原始代码归一化；解析不出来就留空，绝不猜。
func stockKey(raw string) string {
	code, err := ddd.ParseStockCode(raw)
	if err != nil {
		return ""
	}
	return code.String()
}

func sectionToRow(reportID string, s *domain.Section) *SectionRow {
	return &SectionRow{
		ID:       s.ID().String(),
		ReportID: reportID,
		Type:     string(s.Type()),
		Title:    s.Title(),
		Level:    s.Level(),
		Content:  s.Content(),
		Order:    s.Order(),
		Tables:   tablesToJSON(s.Tables()),
	}
}

func sectionFromRow(row *SectionRow) (*domain.Section, error) {
	s := domain.NewSection(domain.SectionId(row.ID), domain.SectionType(row.Type), row.Title, row.Level, row.Order)
	if row.Content != "" {
		s.SetContent(row.Content)
	}
	for _, t := range tablesFromJSON(row.Tables) {
		s.AddTable(t)
	}
	return s, nil
}

// dddOwner 避免在模型文件里重复导入 ddd。
func dddOwner(v string) ddd.OwnerID { return ddd.OwnerID(v) }

func reportFromRow(row *ReportRow, sections []*domain.Section) (*domain.Report, error) {
	src := domain.Source{
		Filename:    row.SourceFilename,
		ContentType: row.SourceContentType,
		Size:        row.SourceSize,
		StoragePath: row.SourceStoragePath,
		Checksum:    row.SourceChecksum,
	}
	company := domain.CompanyInfo{
		StockCode:   row.StockCode,
		CompanyName: row.CompanyName,
		Period:      row.ReportPeriod,
		Currency:    row.Currency,
		Source:      row.CompanySource,
	}
	return domain.Rehydrate(
		domain.ReportId(row.ID), ddd.OwnerID(row.UserID), row.Name, src, company, domain.Status(row.Status),
		sections, row.RawText, row.FailureReason,
		row.UploadedAt, row.ParsedAt, row.ArchivedAt,
	)
}
