package user

import (
	"context"
	"errors"
	"fmt"

	userdomain "github.com/walry/ledger/internal/domain/user"
	"github.com/walry/ledger/pkg/clock"
)

// LoginUserUseCase 校验用户名密码并签发访问令牌。
type LoginUserUseCase struct {
	repo   userdomain.Repository
	hasher userdomain.PasswordHasher
	tokens userdomain.TokenIssuer
	clk    clock.Clock
}

// NewLoginUserUseCase 创建登录用例。
func NewLoginUserUseCase(
	repo userdomain.Repository,
	hasher userdomain.PasswordHasher,
	tokens userdomain.TokenIssuer,
	clk clock.Clock,
) *LoginUserUseCase {
	return &LoginUserUseCase{repo: repo, hasher: hasher, tokens: tokens, clk: clk}
}

// Execute 执行登录。
func (uc *LoginUserUseCase) Execute(ctx context.Context, cmd LoginUserCommand) (AuthResult, error) {
	u, err := uc.repo.FindByUsername(ctx, cmd.Username)
	if err != nil {
		if errors.Is(err, userdomain.ErrNotFound) {
			return AuthResult{}, userdomain.ErrInvalidCredentials
		}
		return AuthResult{}, fmt.Errorf("user: load user: %w", err)
	}
	if err := uc.hasher.Compare(u.PasswordHash(), cmd.Password); err != nil {
		return AuthResult{}, userdomain.ErrInvalidCredentials
	}

	token, err := uc.tokens.Issue(u.ID(), uc.clk.Now())
	if err != nil {
		return AuthResult{}, fmt.Errorf("user: issue token: %w", err)
	}
	return AuthResult{Token: token.Value, ExpiresAt: token.ExpiresAt, User: toUserDTO(u)}, nil
}
