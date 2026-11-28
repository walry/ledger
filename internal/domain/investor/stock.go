package investor

import (
	"errors"
	"strings"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// DefaultCurrency 是未显式指定币种时的默认值。
const DefaultCurrency = "CNY"

var (
	// ErrStockIDRequired 表示构造标的时缺少标识。
	ErrStockIDRequired = errors.New("investor: stock id is required")
	// ErrStockOwnerRequired 表示构造标的时缺少归属用户。
	ErrStockOwnerRequired = errors.New("investor: stock owner is required")
	// ErrStockCodeRequired 表示构造标的时缺少股票代码。
	ErrStockCodeRequired = errors.New("investor: stock code is required")
)

// Stock 是投资者分析里的标的聚合根：一只股票在本用户下的登记信息。
//
// 它不持有任何财务数据——报表属于 report 上下文，这里只记录
// 「这只股票归到哪个行业、叫什么、打了什么标签」，
// 因此报告重新解析不会影响标的，标的改名也不会影响报告。
type Stock struct {
	id           StockId
	ownerID      ddd.OwnerID
	code         ddd.StockCode
	name         string
	industryCode string // 空表示未归类
	currency     string
	tags         []string
	createdAt    time.Time
	updatedAt    time.Time
}

// NewStock 登记一只股票。
//
// 允许名称为空：标的可以由报告自动带出，而报告有时抽不到公司名；
// 这时先登记下来，让用户在列表里补，比拒绝登记更有用。
func NewStock(id StockId, owner ddd.OwnerID, code ddd.StockCode, name, industryCode string, tags []string, now time.Time) (*Stock, error) {
	if id.IsZero() {
		return nil, ErrStockIDRequired
	}
	if owner.IsZero() {
		return nil, ErrStockOwnerRequired
	}
	if code.IsZero() {
		return nil, ErrStockCodeRequired
	}
	return &Stock{
		id:           id,
		ownerID:      owner,
		code:         code,
		name:         strings.TrimSpace(name),
		industryCode: strings.TrimSpace(industryCode),
		currency:     DefaultCurrency,
		tags:         normalizeTags(tags),
		createdAt:    now,
		updatedAt:    now,
	}, nil
}

// RehydrateStock 从持久化状态重建标的。
func RehydrateStock(
	id StockId, owner ddd.OwnerID, code ddd.StockCode, name, industryCode, currency string,
	tags []string, createdAt, updatedAt time.Time,
) *Stock {
	if currency == "" {
		currency = DefaultCurrency
	}
	return &Stock{
		id:           id,
		ownerID:      owner,
		code:         code,
		name:         name,
		industryCode: industryCode,
		currency:     currency,
		tags:         normalizeTags(tags),
		createdAt:    createdAt,
		updatedAt:    updatedAt,
	}
}

// ID 返回聚合标识。
func (s *Stock) ID() StockId { return s.id }

// OwnerID 返回归属用户。
func (s *Stock) OwnerID() ddd.OwnerID { return s.ownerID }

// Code 返回归一化后的股票代码。
func (s *Stock) Code() ddd.StockCode { return s.code }

// Name 返回公司简称，可能为空。
func (s *Stock) Name() string { return s.name }

// IndustryCode 返回行业代码，空表示未归类。
func (s *Stock) IndustryCode() string { return s.industryCode }

// Currency 返回记账币种。
func (s *Stock) Currency() string { return s.currency }

// Tags 返回自选标签的副本。
func (s *Stock) Tags() []string {
	out := make([]string, len(s.tags))
	copy(out, s.tags)
	return out
}

// CreatedAt 返回登记时间。
func (s *Stock) CreatedAt() time.Time { return s.createdAt }

// UpdatedAt 返回最后修改时间。
func (s *Stock) UpdatedAt() time.Time { return s.updatedAt }

// Rename 更新公司简称。
func (s *Stock) Rename(name string, now time.Time) {
	s.name = strings.TrimSpace(name)
	s.updatedAt = now
}

// AssignIndustry 归类到行业；空串表示取消归类。
func (s *Stock) AssignIndustry(code string, now time.Time) {
	s.industryCode = strings.TrimSpace(code)
	s.updatedAt = now
}

// SetTags 覆盖自选标签。
func (s *Stock) SetTags(tags []string, now time.Time) {
	s.tags = normalizeTags(tags)
	s.updatedAt = now
}

// normalizeTags 去空白、去空项、去重，保持用户输入顺序。
func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]struct{}, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if _, dup := seen[tag]; dup {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
	}
	return out
}
