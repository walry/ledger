// Package modelconfig provides the GORM persistence adapter for the
// modelconfig bounded context. It implements the domain port
// modelconfig.Repository.
package modelconfig

import (
	"encoding/json"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/modelconfig"
)

// ModelConfigRow is the persistence model for the ModelConfig aggregate.
type ModelConfigRow struct {
	ID        string    `gorm:"column:id;primaryKey;type:text"`
	UserID    string    `gorm:"column:user_id;type:text;not null;default:'';uniqueIndex:ux_model_configs_user_name,priority:1;index:ix_model_configs_user_usage_active,priority:1"`
	Name      string    `gorm:"column:name;type:text;not null;uniqueIndex:ux_model_configs_user_name,priority:2"`
	Usage     string    `gorm:"column:usage;type:text;not null;default:'chat';index:ix_model_configs_user_usage_active,priority:2"`
	Provider  string    `gorm:"column:provider;type:text;not null"`
	BaseURL   string    `gorm:"column:base_url;type:text"`
	APIKey    string    `gorm:"column:api_key;type:text"`
	Model     string    `gorm:"column:model;type:text"`
	Dimension int       `gorm:"column:dimension;not null;default:0"`
	Params    []byte    `gorm:"column:parameters;type:jsonb"`
	Enabled   bool      `gorm:"column:enabled;not null;default:true"`
	Active    bool      `gorm:"column:is_active;not null;default:false;index:ix_model_configs_user_usage_active,priority:3"`
	CreatedAt time.Time `gorm:"column:created_at;not null"`
	UpdatedAt time.Time `gorm:"column:updated_at;not null"`
}

// TableName pins the physical table name.
func (ModelConfigRow) TableName() string { return "model_configs" }

func paramsToJSON(p domain.ModelParameters) []byte {
	b, err := json.Marshal(p)
	if err != nil {
		return []byte("{}")
	}
	return b
}

func paramsFromJSON(b []byte) domain.ModelParameters {
	var p domain.ModelParameters
	if len(b) == 0 {
		return p
	}
	if err := json.Unmarshal(b, &p); err != nil {
		return domain.ModelParameters{}
	}
	return p
}

func modelConfigToRow(m *domain.ModelConfig) *ModelConfigRow {
	return &ModelConfigRow{
		ID:        m.ID().String(),
		UserID:    m.OwnerID().String(),
		Name:      m.Name(),
		Usage:     string(m.Usage()),
		Provider:  string(m.Provider()),
		BaseURL:   m.BaseURL(),
		APIKey:    m.APIKey(),
		Model:     m.Model(),
		Dimension: m.Dimension(),
		Params:    paramsToJSON(m.Parameters()),
		Enabled:   m.Enabled(),
		Active:    m.Active(),
		CreatedAt: m.CreatedAt(),
		UpdatedAt: m.UpdatedAt(),
	}
}

func modelConfigFromRow(row *ModelConfigRow) *domain.ModelConfig {
	usage := domain.Usage(row.Usage)
	if usage == "" {
		usage = domain.UsageChat
	}
	return domain.RehydrateModelConfig(
		domain.ModelConfigId(row.ID), ddd.OwnerID(row.UserID), row.Name, usage, domain.ProviderType(row.Provider),
		row.BaseURL, row.APIKey, row.Model, row.Dimension, paramsFromJSON(row.Params),
		row.Enabled, row.Active, row.CreatedAt, row.UpdatedAt,
	)
}
