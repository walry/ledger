package user

import (
	"context"
	"time"

	"github.com/walry/ledger/internal/domain/ddd"
	userdomain "github.com/walry/ledger/internal/domain/user"
)

// RegisterUserCommand 是注册用户的输入。
type RegisterUserCommand struct {
	Username    string
	Password    string
	DisplayName string
}

// LoginUserCommand 是登录的输入。
type LoginUserCommand struct {
	Username string
	Password string
}

// GetProfileQuery 是查询当前用户的输入。
type GetProfileQuery struct {
	UserID string
}

// AuthResult 是注册/登录成功后返回的令牌与用户信息。
type AuthResult struct {
	Token     string
	ExpiresAt time.Time
	User      UserDTO
}

// UserDTO 是对外暴露的用户信息，不包含密码哈希。
type UserDTO struct {
	UserID      string
	Username    string
	DisplayName string
	CreatedAt   time.Time
}

func toUserDTO(u *userdomain.User) UserDTO {
	return UserDTO{
		UserID:      u.ID().String(),
		Username:    u.Username(),
		DisplayName: u.DisplayName(),
		CreatedAt:   u.CreatedAt(),
	}
}

// publishEvents 发布聚合累积的领域事件，bus 为空时安全跳过。
func publishEvents(ctx context.Context, bus ddd.EventBus, events []ddd.DomainEvent) error {
	if bus == nil || len(events) == 0 {
		return nil
	}
	return bus.Publish(ctx, events...)
}
