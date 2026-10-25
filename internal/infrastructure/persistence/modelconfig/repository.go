package modelconfig

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/modelconfig"
)

// Repository is the GORM-backed implementation of modelconfig.Repository.
type Repository struct {
	db *gorm.DB
}

// NewRepository constructs the repository.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

var _ domain.Repository = (*Repository)(nil)

// Save upserts the model config aggregate root.
func (r *Repository) Save(ctx context.Context, m *domain.ModelConfig) error {
	if m == nil {
		return errors.New("modelconfig: nil aggregate")
	}
	// 带用户上下文时只允许写入自己的配置；系统默认配置由装配层在无 owner 时播种。
	if owner, ok := ddd.OwnerFrom(ctx); ok && m.OwnerID() != owner {
		return errors.New("modelconfig: owner mismatch")
	}
	row := modelConfigToRow(m)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 同一用户同一用途只允许一条生效配置。
		if m.Active() {
			if err := tx.Model(&ModelConfigRow{}).
				Where("user_id = ? AND usage = ? AND id <> ?", m.OwnerID().String(), string(m.Usage()), m.ID().String()).
				Update("is_active", false).Error; err != nil {
				return err
			}
		}
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(row).Error
	})
}

// FindByID loads a config visible to the current user (own or system default).
// 无用户上下文时（装配层播种）只访问系统默认配置。
func (r *Repository) FindByID(ctx context.Context, id domain.ModelConfigId) (*domain.ModelConfig, error) {
	owner, scoped := ddd.OwnerFrom(ctx)
	q := r.db.WithContext(ctx).Where("id = ?", id.String())
	if scoped {
		q = q.Where("(user_id = ? OR user_id = '')", owner.String())
	} else {
		q = q.Where("user_id = ''")
	}
	var row ModelConfigRow
	err := q.First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return modelConfigFromRow(&row), nil
}

// FindActive loads the active config for a usage visible to the current user.
// 用户自己的生效配置优先，其次回退到系统默认配置。
func (r *Repository) FindActive(ctx context.Context, usage domain.Usage) (*domain.ModelConfig, error) {
	owner, scoped := ddd.OwnerFrom(ctx)
	q := r.db.WithContext(ctx).
		Where("usage = ? AND is_active = ? AND enabled = ?", string(usage), true, true)
	if scoped {
		q = q.Where("(user_id = ? OR user_id = '')", owner.String()).
			Order(gorm.Expr("CASE WHEN user_id = ? THEN 0 ELSE 1 END", owner.String()))
	} else {
		q = q.Where("user_id = ''")
	}
	var row ModelConfigRow
	err := q.First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNoActive
	}
	if err != nil {
		return nil, err
	}
	return modelConfigFromRow(&row), nil
}

// List returns configs plus the total count.
// 无用户上下文时（装配层播种）统计系统默认配置。
func (r *Repository) List(ctx context.Context, usage domain.Usage, offset, limit int) ([]*domain.ModelConfig, int64, error) {
	owner, scoped := ddd.OwnerFrom(ctx)
	scope := r.db.WithContext(ctx).Model(&ModelConfigRow{})
	if scoped {
		scope = scope.Where("user_id = ? OR user_id = ''", owner.String())
	} else {
		scope = scope.Where("user_id = ''")
	}
	if usage != "" {
		scope = scope.Where("usage = ?", string(usage))
	}

	var total int64
	if err := scope.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	tx := scope.Order("created_at asc, id asc")
	if offset > 0 {
		tx = tx.Offset(offset)
	}
	if limit > 0 {
		tx = tx.Limit(limit)
	}

	var rows []ModelConfigRow
	if err := tx.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]*domain.ModelConfig, 0, len(rows))
	for i := range rows {
		items = append(items, modelConfigFromRow(&rows[i]))
	}
	return items, total, nil
}

// Delete removes a user-owned config by id.
func (r *Repository) Delete(ctx context.Context, id domain.ModelConfigId) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id.String(), owner.String()).
		Delete(&ModelConfigRow{}).Error
}
