package user

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	domain "github.com/walry/ledger/internal/domain/user"
)

// Repository is the GORM-backed implementation of user.Repository.
type Repository struct {
	db *gorm.DB
}

// NewRepository constructs the repository.
func NewRepository(db *gorm.DB) *Repository { return &Repository{db: db} }

var _ domain.Repository = (*Repository)(nil)

// Save upserts the user aggregate root.
func (r *Repository) Save(ctx context.Context, u *domain.User) error {
	if u == nil {
		return errors.New("user: nil aggregate")
	}
	err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{UpdateAll: true}).
		Create(userToRow(u)).Error
	if isUniqueViolation(err) {
		return domain.ErrUsernameTaken
	}
	return err
}

// FindByID loads a user, returning domain.ErrNotFound when absent.
func (r *Repository) FindByID(ctx context.Context, id domain.UserId) (*domain.User, error) {
	var row UserRow
	err := r.db.WithContext(ctx).Where("id = ?", id.String()).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return userFromRow(&row), nil
}

// FindByUsername loads a user by normalized username.
func (r *Repository) FindByUsername(ctx context.Context, username string) (*domain.User, error) {
	var row UserRow
	err := r.db.WithContext(ctx).Where("username = ?", domain.NormalizeUsername(username)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, domain.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return userFromRow(&row), nil
}

// ExistsByUsername reports whether a username is already registered.
func (r *Repository) ExistsByUsername(ctx context.Context, username string) (bool, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&UserRow{}).
		Where("username = ?", domain.NormalizeUsername(username)).
		Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
