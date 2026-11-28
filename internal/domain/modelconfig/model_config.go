package modelconfig

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// ModelConfig 是模型连接配置聚合根（配置态）。
type ModelConfig struct {
	id        ModelConfigId
	ownerID   ddd.OwnerID
	name      string
	usage     Usage
	provider  ProviderType
	baseURL   string
	apiKey    string
	model     string
	dimension int
	params    ModelParameters
	enabled   bool
	active    bool
	createdAt time.Time
	updatedAt time.Time
	events    []ddd.DomainEvent
}

// NewModelConfig 创建模型配置。ownerID 为空表示系统默认配置，对所有用户可见但不可修改。
func NewModelConfig(
	id ModelConfigId, ownerID ddd.OwnerID, name string, usage Usage, provider ProviderType,
	baseURL, apiKey, model string, dimension int, params ModelParameters, now time.Time,
) (*ModelConfig, error) {
	if id.IsZero() {
		return nil, errors.New("modelconfig: id is required")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("modelconfig: name is required")
	}
	if err := validateConnection(usage, provider, model, dimension, params); err != nil {
		return nil, err
	}
	mc := &ModelConfig{
		id:        id,
		ownerID:   ownerID,
		name:      name,
		usage:     usage,
		provider:  provider,
		baseURL:   strings.TrimRight(baseURL, "/"),
		apiKey:    apiKey,
		model:     strings.TrimSpace(model),
		dimension: dimension,
		params:    params,
		enabled:   true,
		createdAt: now,
		updatedAt: now,
	}
	mc.record(ModelConfigCreated{ConfigID: id, Name: name, Usage: usage, Provider: provider, Occurred: now})
	return mc, nil
}

// RehydrateModelConfig 从持久化状态重建配置。
func RehydrateModelConfig(
	id ModelConfigId, ownerID ddd.OwnerID, name string, usage Usage, provider ProviderType,
	baseURL, apiKey, model string, dimension int, params ModelParameters,
	enabled, active bool, createdAt, updatedAt time.Time,
) *ModelConfig {
	return &ModelConfig{
		id: id, ownerID: ownerID, name: name, usage: usage, provider: provider,
		baseURL: baseURL, apiKey: apiKey, model: model, dimension: dimension, params: params,
		enabled: enabled, active: active, createdAt: createdAt, updatedAt: updatedAt,
	}
}

// validateConnection 校验连接信息与用途是否匹配。
func validateConnection(usage Usage, provider ProviderType, model string, dimension int, params ModelParameters) error {
	if !usage.Valid() {
		return errors.New("modelconfig: invalid usage")
	}
	if !provider.Valid() {
		return errors.New("modelconfig: invalid provider")
	}
	if !provider.Supports(usage) {
		return fmt.Errorf("modelconfig: provider %q does not support usage %q", provider, usage)
	}
	if strings.TrimSpace(model) == "" {
		return errors.New("modelconfig: model is required")
	}
	switch usage {
	case UsageEmbedding:
		if dimension <= 0 {
			return errors.New("modelconfig: embedding dimension must be positive")
		}
	default:
		if dimension != 0 {
			return fmt.Errorf("modelconfig: dimension is only allowed for embedding usage")
		}
	}
	if err := params.Valid(); err != nil {
		return err
	}
	return nil
}

// ID 返回聚合标识。
func (m *ModelConfig) ID() ModelConfigId { return m.id }

// OwnerID 返回归属用户；空值表示系统默认配置。
func (m *ModelConfig) OwnerID() ddd.OwnerID { return m.ownerID }

// Name 返回名称。
func (m *ModelConfig) Name() string { return m.name }

// Usage 返回模型用途。
func (m *ModelConfig) Usage() Usage { return m.usage }

// Provider 返回供应商类型。
func (m *ModelConfig) Provider() ProviderType { return m.provider }

// BaseURL 返回服务地址。
func (m *ModelConfig) BaseURL() string { return m.baseURL }

// APIKey 返回密钥（仅基础设施层构造客户端时使用）。
func (m *ModelConfig) APIKey() string { return m.apiKey }

// Model 返回模型名。
func (m *ModelConfig) Model() string { return m.model }

// Dimension 返回 embedding 维度；非 embedding 用途为 0。
func (m *ModelConfig) Dimension() int { return m.dimension }

// Parameters 返回调用参数。
func (m *ModelConfig) Parameters() ModelParameters { return m.params }

// Enabled 返回是否启用。
func (m *ModelConfig) Enabled() bool { return m.enabled }

// Active 返回是否为该用户该用途下当前生效的配置。
func (m *ModelConfig) Active() bool { return m.active }

// CreatedAt 返回创建时间。
func (m *ModelConfig) CreatedAt() time.Time { return m.createdAt }

// UpdatedAt 返回更新时间。
func (m *ModelConfig) UpdatedAt() time.Time { return m.updatedAt }

// Update 更新用途、连接与参数信息并记录事件。
func (m *ModelConfig) Update(usage Usage, baseURL, apiKey, model string, dimension int, params ModelParameters, now time.Time) error {
	if err := validateConnection(usage, m.provider, model, dimension, params); err != nil {
		return fmt.Errorf("modelconfig: update: %w", err)
	}
	m.usage = usage
	m.baseURL = strings.TrimRight(baseURL, "/")
	m.apiKey = apiKey
	m.model = strings.TrimSpace(model)
	m.dimension = dimension
	m.params = params
	m.updatedAt = now
	m.record(ModelConfigUpdated{ConfigID: m.id, Occurred: now})
	return nil
}

// Activate 把配置设为该用户该用途下的生效配置。
func (m *ModelConfig) Activate(now time.Time) {
	if m.active || !m.enabled {
		return
	}
	m.active = true
	m.updatedAt = now
	m.record(ModelConfigActivated{ConfigID: m.id, Usage: m.usage, Occurred: now})
}

// Deactivate 取消该配置的生效状态。
func (m *ModelConfig) Deactivate(now time.Time) {
	if !m.active {
		return
	}
	m.active = false
	m.updatedAt = now
	m.record(ModelConfigActivated{ConfigID: m.id, Usage: m.usage, Occurred: now})
}

// Enable 启用配置。
func (m *ModelConfig) Enable(now time.Time) {
	if m.enabled {
		return
	}
	m.enabled = true
	m.updatedAt = now
	m.record(ModelConfigEnabledChanged{ConfigID: m.id, Enabled: true, Occurred: now})
}

// Disable 停用配置。
func (m *ModelConfig) Disable(now time.Time) {
	if !m.enabled {
		return
	}
	m.enabled = false
	m.active = false
	m.updatedAt = now
	m.record(ModelConfigEnabledChanged{ConfigID: m.id, Enabled: false, Occurred: now})
}

// PullEvents 返回并清空领域事件。
func (m *ModelConfig) PullEvents() []ddd.DomainEvent {
	events := m.events
	m.events = nil
	return events
}

func (m *ModelConfig) record(e ddd.DomainEvent) { m.events = append(m.events, e) }
