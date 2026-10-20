package user

import (
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/walry/ledger/internal/domain/ddd"
)

const (
	minPasswordLen = 8
	maxPasswordLen = 72 // bcrypt 只处理前 72 字节
	maxDisplayName = 64
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9_.-]{3,32}$`)

// User 是用户聚合根。密码只以哈希形式保存。
type User struct {
	id           UserId
	username     string
	displayName  string
	passwordHash string
	createdAt    time.Time
	updatedAt    time.Time
	events       []ddd.DomainEvent
}

// NewUser 创建用户并校验用户名、密码哈希与显示名。
func NewUser(id UserId, username, displayName, passwordHash string, now time.Time) (*User, error) {
	if id.IsZero() {
		return nil, errors.New("user: id is required")
	}
	username = NormalizeUsername(username)
	if !usernamePattern.MatchString(username) {
		return nil, errors.New("user: username must be 3-32 chars of letters, digits, '_', '.', '-'")
	}
	if strings.TrimSpace(passwordHash) == "" {
		return nil, errors.New("user: password hash is required")
	}
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = username
	}
	if utf8.RuneCountInString(displayName) > maxDisplayName {
		return nil, errors.New("user: display name is too long")
	}
	u := &User{
		id:           id,
		username:     username,
		displayName:  displayName,
		passwordHash: passwordHash,
		createdAt:    now,
		updatedAt:    now,
	}
	u.record(UserRegistered{UserID: id, Username: username, Occurred: now})
	return u, nil
}

// RehydrateUser 从持久化状态重建用户。
func RehydrateUser(id UserId, username, displayName, passwordHash string, createdAt, updatedAt time.Time) *User {
	return &User{
		id:           id,
		username:     username,
		displayName:  displayName,
		passwordHash: passwordHash,
		createdAt:    createdAt,
		updatedAt:    updatedAt,
	}
}

// NormalizeUsername 统一用户名格式（去空格、转小写）。
func NormalizeUsername(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

// ValidatePassword 校验明文密码是否满足注册要求。
func ValidatePassword(plain string) error {
	if utf8.RuneCountInString(plain) < minPasswordLen {
		return errors.New("user: password must be at least 8 characters")
	}
	if len(plain) > maxPasswordLen {
		return errors.New("user: password must be at most 72 bytes")
	}
	return nil
}

// ID 返回聚合标识。
func (u *User) ID() UserId { return u.id }

// Username 返回登录名（小写）。
func (u *User) Username() string { return u.username }

// DisplayName 返回展示名。
func (u *User) DisplayName() string { return u.displayName }

// PasswordHash 返回密码哈希（仅认证与持久化使用）。
func (u *User) PasswordHash() string { return u.passwordHash }

// CreatedAt 返回创建时间。
func (u *User) CreatedAt() time.Time { return u.createdAt }

// UpdatedAt 返回更新时间。
func (u *User) UpdatedAt() time.Time { return u.updatedAt }

// Rename 修改展示名。
func (u *User) Rename(displayName string, now time.Time) error {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return errors.New("user: display name is required")
	}
	if utf8.RuneCountInString(displayName) > maxDisplayName {
		return errors.New("user: display name is too long")
	}
	u.displayName = displayName
	u.updatedAt = now
	return nil
}

// PullEvents 返回并清空领域事件。
func (u *User) PullEvents() []ddd.DomainEvent {
	events := u.events
	u.events = nil
	return events
}

func (u *User) record(e ddd.DomainEvent) { u.events = append(u.events, e) }
