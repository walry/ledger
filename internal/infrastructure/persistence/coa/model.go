package coa

import "time"

// AccountRow 是 coa_accounts 的持久化模型：标准科目表。
//
// 这是系统级配置（不按用户隔离、不打 user_id），由 accounts.yaml 种子数据
// 在启动时按 code 幂等 upsert 维护，人工不直接改库。
type AccountRow struct {
	Code         string    `gorm:"column:code;primaryKey;type:text"`
	Name         string    `gorm:"column:name;type:text;not null"`
	Statement    string    `gorm:"column:statement;type:text;not null;index:idx_coa_accounts_statement"`
	Category     string    `gorm:"column:category;type:text;not null"`
	PeriodType   string    `gorm:"column:period_type;type:text;not null"`
	Direction    string    `gorm:"column:direction;type:text;not null"`
	SignFactor   int       `gorm:"column:sign_factor;not null;default:1"`
	IsTotal      bool      `gorm:"column:is_total;not null"`
	Aggregatable bool      `gorm:"column:aggregatable;not null"`
	Required     string    `gorm:"column:required;type:text;not null;default:'extended'"`
	Industries   []byte    `gorm:"column:industries;type:jsonb"`
	Decimals     int       `gorm:"column:decimals;not null;default:2"`
	COAVersion   string    `gorm:"column:coa_version;type:text;not null"`
	CreatedAt    time.Time `gorm:"column:created_at"`
	UpdatedAt    time.Time `gorm:"column:updated_at"`
}

// TableName pins the physical table name.
func (AccountRow) TableName() string { return "coa_accounts" }

// AliasRow 是 coa_account_aliases：报表原文名称 → 标准科目编码。
//
// 别名全局唯一（同一别名不允许指向两个科目），映射器依赖这一点做精确匹配。
type AliasRow struct {
	Code  string `gorm:"column:code;primaryKey;type:text"`
	Alias string `gorm:"column:alias;primaryKey;type:text;index:idx_coa_aliases_alias"`
}

// TableName pins the physical table name.
func (AliasRow) TableName() string { return "coa_account_aliases" }
