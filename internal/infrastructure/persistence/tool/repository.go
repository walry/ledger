package tool

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walry/ledger/internal/domain/ddd"
	domain "github.com/walry/ledger/internal/domain/tool"
)

// Repository is the GORM-backed implementation of tool.Repository.
type Repository struct {
	db *gorm.DB
}

// NewRepository constructs the repository.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

var _ domain.Repository = (*Repository)(nil)

// Save upserts the tool aggregate root.
func (r *Repository) Save(ctx context.Context, t *domain.Tool) error {
	if t == nil {
		return errors.New("tool: nil aggregate")
	}
	// 带用户上下文时只允许写入自己的工具；系统内置工具由装配层在无 owner 时播种。
	if owner, ok := ddd.OwnerFrom(ctx); ok && t.OwnerID() != owner {
		return errors.New("tool: owner mismatch")
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{UpdateAll: true}).
		Create(toolToRow(t)).Error
}

// FindByID loads a tool visible to the current user, returning domain.ErrNotFound when absent.
// 无用户上下文时（装配层播种）只访问系统内置工具。
func (r *Repository) FindByID(ctx context.Context, id domain.ToolId) (*domain.Tool, error) {
	q := r.db.WithContext(ctx).Where("id = ?", id.String())
	q = applyToolVisibility(q, ctx)
	var row ToolRow
	err := q.First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return toolFromRow(&row), nil
}

// FindByName loads a tool by its unique name, returning domain.ErrNotFound when
// absent.
func (r *Repository) FindByName(ctx context.Context, name string) (*domain.Tool, error) {
	q := r.db.WithContext(ctx).Where("name = ?", name)
	q = applyToolVisibility(q, ctx)
	var row ToolRow
	err := q.First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return toolFromRow(&row), nil
}

// FindByIDs batch-loads tools; missing ids are silently skipped.
func (r *Repository) FindByIDs(ctx context.Context, ids []domain.ToolId) ([]*domain.Tool, error) {
	if len(ids) == 0 {
		return make([]*domain.Tool, 0), nil
	}
	raw := make([]string, 0, len(ids))
	for _, id := range ids {
		raw = append(raw, id.String())
	}
	q := r.db.WithContext(ctx).Where("id IN ?", raw)
	q = applyToolVisibility(q, ctx)
	var rows []ToolRow
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]*domain.Tool, 0, len(rows))
	for i := range rows {
		items = append(items, toolFromRow(&rows[i]))
	}
	return items, nil
}

// List returns tools plus the total count.
func (r *Repository) List(ctx context.Context, offset, limit int) ([]*domain.Tool, int64, error) {
	scope := applyToolVisibility(r.db.WithContext(ctx).Model(&ToolRow{}), ctx)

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

	var rows []ToolRow
	if err := tx.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]*domain.Tool, 0, len(rows))
	for i := range rows {
		items = append(items, toolFromRow(&rows[i]))
	}
	return items, total, nil
}

// Delete removes a user-owned tool by id. System builtin tools cannot be deleted.
func (r *Repository) Delete(ctx context.Context, id domain.ToolId) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id.String(), owner.String()).
		Delete(&ToolRow{}).Error
}

// toolVisibilityClause 定义单条工具的可见性：自己的工具 + 系统内置工具。
// 参数顺序：user_id, source_kind(builtin)。
const toolVisibilityClause = "(user_id = ? OR (user_id = '' AND source_kind = ?))"

// applyToolVisibility 按上下文用户过滤；无用户上下文时仅返回系统内置工具。
func applyToolVisibility(q *gorm.DB, ctx context.Context) *gorm.DB {
	if owner, ok := ddd.OwnerFrom(ctx); ok {
		return q.Where(toolVisibilityClause, owner.String(), string(domain.SourceBuiltin))
	}
	return q.Where("user_id = '' AND source_kind = ?", string(domain.SourceBuiltin))
}
