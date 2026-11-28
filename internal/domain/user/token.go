package user

import (
	"errors"
	"time"
)

// ErrInvalidToken 表示令牌缺失、被篡改或已过期。
var ErrInvalidToken = errors.New("user: invalid token")

// Token 是签发后的访问令牌。
type Token struct {
	Value     string
	ExpiresAt time.Time
}

// TokenIssuer 是访问令牌端口，由基础设施层实现。
type TokenIssuer interface {
	// Issue 为用户签发令牌。
	Issue(userID UserId, now time.Time) (Token, error)
	// Verify 校验令牌并返回用户标识。
	Verify(value string, now time.Time) (UserId, error)
}
