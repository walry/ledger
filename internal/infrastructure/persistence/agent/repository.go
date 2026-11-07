package agent

import (
	"context"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	domain "github.com/walry/ledger/internal/domain/agent"
	"github.com/walry/ledger/internal/domain/ddd"
)

// Repository is the GORM-backed implementation of agent.Repository.
type Repository struct {
	db *gorm.DB
}

// NewRepository constructs the repository.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

var _ domain.Repository = (*Repository)(nil)

// Save upserts the agent aggregate root.
//
// 带用户上下文时只允许写入自己的智能体；无用户上下文时用于装配层播种系统内置智能体。
func (r *Repository) Save(ctx context.Context, a *domain.Agent) error {
	if a == nil {
		return errors.New("agent: nil aggregate")
	}
	if owner, ok := ddd.OwnerFrom(ctx); ok && a.OwnerID() != owner {
		return errors.New("agent: owner mismatch")
	}
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{UpdateAll: true}).
		Create(agentToRow(a)).Error
}

// agentVisibilityClause 定义智能体可见性：自己的智能体 + 系统内置智能体（user_id 为空）。
const agentVisibilityClause = "(user_id = ? OR user_id = '')"

// applyAgentVisibility 按上下文用户过滤；无用户上下文时只返回系统内置智能体。
func applyAgentVisibility(q *gorm.DB, ctx context.Context) *gorm.DB {
	if owner, ok := ddd.OwnerFrom(ctx); ok {
		return q.Where(agentVisibilityClause, owner.String())
	}
	return q.Where("user_id = ''")
}

// FindByID loads an agent visible to the current user (own or system built-in),
// returning domain.ErrNotFound when absent.
func (r *Repository) FindByID(ctx context.Context, id domain.AgentId) (*domain.Agent, error) {
	q := applyAgentVisibility(r.db.WithContext(ctx).Where("id = ?", id.String()), ctx)
	var row AgentRow
	err := q.First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return agentFromRow(&row), nil
}

// FindPublished returns the latest published version of the agent family that
// the given id belongs to. The family is identified by the agent name (new
// versions derive from a base agent and keep the same name, with version
// increasing). Returns domain.ErrNotFound when the id or any published version
// is missing.
func (r *Repository) FindPublished(ctx context.Context, id domain.AgentId) (*domain.Agent, error) {
	var seed AgentRow
	q := applyAgentVisibility(
		r.db.WithContext(ctx).Select("name", "user_id").Where("id = ?", id.String()), ctx,
	)
	if err := q.First(&seed).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}

	var row AgentRow
	q2 := applyAgentVisibility(
		r.db.WithContext(ctx).Where("name = ? AND status = ?", seed.Name, string(domain.StatusPublished)), ctx,
	).Where("user_id = ?", seed.UserID)
	if err := q2.Order("version desc, updated_at desc").First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrNotFound
		}
		return nil, err
	}
	return agentFromRow(&row), nil
}

// List returns agents plus the total count.
func (r *Repository) List(ctx context.Context, offset, limit int) ([]*domain.Agent, int64, error) {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return nil, 0, err
	}
	// 列表同时展示系统内置智能体，方便用户直接选用
	scope := r.db.WithContext(ctx).Model(&AgentRow{}).
		Where("user_id = ? OR user_id = ''", owner.String())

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

	var rows []AgentRow
	if err := tx.Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]*domain.Agent, 0, len(rows))
	for i := range rows {
		items = append(items, agentFromRow(&rows[i]))
	}
	return items, total, nil
}

// Delete removes an agent by id.
func (r *Repository) Delete(ctx context.Context, id domain.AgentId) error {
	owner, err := ddd.RequireOwner(ctx)
	if err != nil {
		return err
	}
	return r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id.String(), owner.String()).
		Delete(&AgentRow{}).Error
}
