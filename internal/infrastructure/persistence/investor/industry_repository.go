package investor

import (
	"context"
	"errors"

	"gorm.io/gorm"

	domain "github.com/walry/ledger/internal/domain/investor"
)

// IndustryRepository is the GORM-backed implementation of
// investor.IndustryRepository.
//
// 行业字典全局共享、没有 user_id：分类标准与用户无关，
// 因此这里的查询不带归属过滤（与 dim_period 一致）。
type IndustryRepository struct {
	db *gorm.DB
}

// NewIndustryRepository constructs the repository.
func NewIndustryRepository(db *gorm.DB) *IndustryRepository {
	return &IndustryRepository{db: db}
}

var _ domain.IndustryRepository = (*IndustryRepository)(nil)

// List returns all industry nodes ordered by sort_order.
func (r *IndustryRepository) List(ctx context.Context) ([]domain.Industry, error) {
	var rows []IndustryRow
	if err := r.db.WithContext(ctx).
		Order("sort_order asc, code asc").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]domain.Industry, 0, len(rows))
	for i := range rows {
		items = append(items, industryFromRow(&rows[i]))
	}
	return items, nil
}

// Find loads one industry node, returning domain.ErrIndustryNotFound when absent.
func (r *IndustryRepository) Find(ctx context.Context, code string) (domain.Industry, error) {
	var row IndustryRow
	err := r.db.WithContext(ctx).Where("code = ?", code).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.Industry{}, domain.ErrIndustryNotFound
	}
	if err != nil {
		return domain.Industry{}, err
	}
	return industryFromRow(&row), nil
}

func industryFromRow(row *IndustryRow) domain.Industry {
	return domain.Industry{
		Code:       row.Code,
		Name:       row.Name,
		ParentCode: row.ParentCode,
		Level:      row.Level,
		Standard:   row.Standard,
		SortOrder:  row.SortOrder,
	}
}
