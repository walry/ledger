package user

import (
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
)

// UserRegistered 用户已注册。
type UserRegistered struct {
	UserID   UserId
	Username string
	Occurred time.Time
}

// EventName 实现 ddd.DomainEvent。
func (UserRegistered) EventName() string { return "UserRegistered" }

// OccurredAt 实现 ddd.DomainEvent。
func (e UserRegistered) OccurredAt() time.Time { return e.Occurred }

var _ ddd.DomainEvent = UserRegistered{}
