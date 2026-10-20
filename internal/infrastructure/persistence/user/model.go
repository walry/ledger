// Package user provides the GORM persistence adapter for the user bounded
// context. It implements the domain port user.Repository.
package user

import (
	"time"

	domain "github.com/walry/ledger/internal/domain/user"
)

// UserRow is the persistence model for the User aggregate.
type UserRow struct {
	ID           string    `gorm:"column:id;primaryKey;type:text"`
	Username     string    `gorm:"column:username;type:text;not null;uniqueIndex:ux_users_username"`
	DisplayName  string    `gorm:"column:display_name;type:text;not null"`
	PasswordHash string    `gorm:"column:password_hash;type:text;not null"`
	CreatedAt    time.Time `gorm:"column:created_at;not null"`
	UpdatedAt    time.Time `gorm:"column:updated_at;not null"`
}

// TableName pins the physical table name.
func (UserRow) TableName() string { return "users" }

func userToRow(u *domain.User) *UserRow {
	return &UserRow{
		ID:           u.ID().String(),
		Username:     u.Username(),
		DisplayName:  u.DisplayName(),
		PasswordHash: u.PasswordHash(),
		CreatedAt:    u.CreatedAt(),
		UpdatedAt:    u.UpdatedAt(),
	}
}

func userFromRow(row *UserRow) *domain.User {
	return domain.RehydrateUser(
		domain.NewUserId(row.ID), row.Username, row.DisplayName, row.PasswordHash,
		row.CreatedAt, row.UpdatedAt,
	)
}
