package user

import (
	"context"
	"errors"
)

// ErrNotFound 表示用户不存在。
var ErrNotFound = errors.New("user: not found")

// ErrUsernameTaken 表示用户名已被占用。
var ErrUsernameTaken = errors.New("user: username already taken")

// ErrInvalidCredentials 表示用户名或密码错误。
var ErrInvalidCredentials = errors.New("user: invalid username or password")

// Repository 是用户聚合的仓储接口。
type Repository interface {
	Save(ctx context.Context, u *User) error
	FindByID(ctx context.Context, id UserId) (*User, error)
	FindByUsername(ctx context.Context, username string) (*User, error)
	ExistsByUsername(ctx context.Context, username string) (bool, error)
}
