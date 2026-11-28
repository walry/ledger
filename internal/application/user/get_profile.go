package user

import (
	"context"
	"errors"
	"fmt"

	userdomain "github.com/walry/ledger/internal/domain/user"
)

// GetProfileUseCase 查询当前登录用户信息。
type GetProfileUseCase struct {
	repo userdomain.Repository
}

// NewGetProfileUseCase 创建当前用户查询用例。
func NewGetProfileUseCase(repo userdomain.Repository) *GetProfileUseCase {
	return &GetProfileUseCase{repo: repo}
}

// Execute 执行查询。
func (uc *GetProfileUseCase) Execute(ctx context.Context, q GetProfileQuery) (UserDTO, error) {
	u, err := uc.repo.FindByID(ctx, userdomain.NewUserId(q.UserID))
	if err != nil {
		if errors.Is(err, userdomain.ErrNotFound) {
			return UserDTO{}, fmt.Errorf("user: %s not found: %w", q.UserID, err)
		}
		return UserDTO{}, fmt.Errorf("user: load user: %w", err)
	}
	return toUserDTO(u), nil
}
