// Package investor provides the GORM persistence adapters for the investor
// bounded context. It implements investor.StockRepository,
// investor.IndustryRepository and investor.AnalysisRepository.
package investor

import (
	"encoding/json"
	"time"
)

// IndustryRow is the persistence model for the global industry dictionary.
//
// 没有 user_id：行业由分类标准决定，与用户无关，与 dim_period 同一性质。
// 外键自引用（parent_code → code）留到二级行业落地时再加：本版只有一级节点，
// parent_code 恒为空，加了也验证不到任何东西。
type IndustryRow struct {
	Code       string `gorm:"column:code;primaryKey;type:text"`
	Name       string `gorm:"column:name;type:text;not null"`
	ParentCode string `gorm:"column:parent_code;type:text;not null;default:''"`
	Level      int    `gorm:"column:level;not null;default:1"`
	Standard   string `gorm:"column:standard;type:text;not null;default:'sw'"`
	SortOrder  int    `gorm:"column:sort_order;not null;default:0"`
}

// TableName pins the physical table name.
func (IndustryRow) TableName() string { return "investor_industries" }

// StockRow is the persistence model for the investor.Stock aggregate.
//
// IndustryCode 用指针而不是空串：未归类必须是 NULL，否则外键约束会因为
// 找不到「空串」这个行业而拒绝整行写入。
type StockRow struct {
	ID           string    `gorm:"column:id;primaryKey;type:text"`
	UserID       string    `gorm:"column:user_id;type:text;not null;uniqueIndex:ux_investor_stocks_user_code,priority:1;index:idx_investor_stocks_industry,priority:1"`
	StockCode    string    `gorm:"column:stock_code;type:text;not null;uniqueIndex:ux_investor_stocks_user_code,priority:2"`
	CompanyName  string    `gorm:"column:company_name;type:text;not null;default:''"`
	IndustryCode *string   `gorm:"column:industry_code;type:text;index:idx_investor_stocks_industry,priority:2"`
	Currency     string    `gorm:"column:currency;type:text;not null;default:'CNY'"`
	Tags         []byte    `gorm:"column:tags;type:jsonb;not null;default:'[]'"`
	CreatedAt    time.Time `gorm:"column:created_at;not null"`
	UpdatedAt    time.Time `gorm:"column:updated_at;not null"`

	// Industry is only used by AutoMigrate to create the foreign key; the
	// repository never reads or writes it (IndustryCode carries the relation).
	Industry *IndustryRow `gorm:"foreignKey:IndustryCode;references:Code;constraint:OnDelete:RESTRICT"`
}

// TableName pins the physical table name.
func (StockRow) TableName() string { return "investor_stocks" }

// AnalysisRunRow is the persistence model for the investor.AnalysisRun aggregate.
//
// Payload 存 JSONB 而不是拆成事实长表：与 report_facts 相反，那边的数据是原始
// 事实、要被公式逐字段查询；这里的产物是派生结果，只按「标 + 版本」整取整存，
// 永远不会 where roe > 0.2。产物按「标 + 版本」整取整存，读回来是同一份 JSON 快照。
//
// 期间区间不单独存 from_label / to_label：payload 里的 FromYear / ToYear 是
// 唯一事实，多存一份列就有第二份会漂的真相，而列表本来就要读整行。
//
// 版本唯一键是 (user_id, kind, subject_key, revision)，对齐 report_parse_runs：
// 同一标的的产物只追加，不覆盖。
type AnalysisRunRow struct {
	ID            string `gorm:"column:id;primaryKey;type:text"`
	UserID        string `gorm:"column:user_id;type:text;not null;uniqueIndex:ux_investor_runs_user_subject_revision,priority:1;index:idx_investor_runs_fingerprint,priority:1;index:idx_investor_runs_subject,priority:1"`
	Kind          string `gorm:"column:kind;type:text;not null;uniqueIndex:ux_investor_runs_user_subject_revision,priority:2;index:idx_investor_runs_subject,priority:2"`
	SubjectKey    string `gorm:"column:subject_key;type:text;not null;uniqueIndex:ux_investor_runs_user_subject_revision,priority:3;index:idx_investor_runs_subject,priority:3"`
	Revision      int    `gorm:"column:revision;not null;uniqueIndex:ux_investor_runs_user_subject_revision,priority:4;index:idx_investor_runs_subject,priority:4,sort:desc"`
	Status        string `gorm:"column:status;type:text;not null;index:idx_investor_runs_status,priority:1"`
	Fingerprint   string `gorm:"column:fingerprint;type:text;not null;index:idx_investor_runs_fingerprint,priority:2"`
	Payload       []byte `gorm:"column:payload;type:jsonb;not null;default:'{}'"`
	Narrative     string `gorm:"column:narrative;type:text;not null;default:''"`
	NarrativeErr  string `gorm:"column:narrative_err;type:text;not null;default:''"`
	ModelConfigID string `gorm:"column:model_config_id;type:text;not null;default:''"`
	PromptVersion string `gorm:"column:prompt_version;type:text;not null;default:''"`
	// IncludeNarrative 的 default 刻意是 false：GORM 在 Create 时会省略等于零值的
	// 字段，让 DB 默认值生效。若 default 写成 true，用户明确不要解读时反而会被
	// 存成 true，worker 就会白调一次模型。
	IncludeNarrative bool       `gorm:"column:include_narrative;not null;default:false"`
	CreatedAt        time.Time  `gorm:"column:created_at;not null;index:idx_investor_runs_status,priority:2"`
	StartedAt        *time.Time `gorm:"column:started_at"`
	FinishedAt       *time.Time `gorm:"column:finished_at"`
}

// TableName pins the physical table name.
func (AnalysisRunRow) TableName() string { return "investor_analysis_runs" }

// MarshalTags 是 tags 列的 JSONB 线格式；空标签写成 [] 而不是 null。
func MarshalTags(tags []string) []byte {
	if tags == nil {
		tags = []string{}
	}
	b, err := json.Marshal(tags)
	if err != nil {
		return []byte("[]")
	}
	return b
}

// UnmarshalTags 解析 tags 列，损坏或为空时返回空切片。
func UnmarshalTags(b []byte) []string {
	if len(b) == 0 {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal(b, &out); err != nil {
		return []string{}
	}
	if out == nil {
		return []string{}
	}
	return out
}
