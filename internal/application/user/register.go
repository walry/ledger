package user

import (
	"context"
	"fmt"

	"github.com/walry/ledger/internal/domain/ddd"
	userdomain "github.com/walry/ledger/internal/domain/user"
	"github.com/walry/ledger/pkg/clock"
	"github.com/walry/ledger/pkg/idgen"
)

// RegisterUserUseCase 注册新用户并签发访问令牌。
type RegisterUserUseCase struct {
	repo   userdomain.Repository
	hasher userdomain.PasswordHasher
	tokens userdomain.TokenIssuer
	ids    idgen.Generator
	clk    clock.Clock
	bus    ddd.EventBus
}

// NewRegisterUserUseCase 创建注册用例。
func NewRegisterUserUseCase(
	repo userdomain.Repository,
	hasher userdomain.PasswordHasher,
	tokens userdomain.TokenIssuer,
	ids idgen.Generator,
	clk clock.Clock,
	bus ddd.EventBus,
) *RegisterUserUseCase {
	return &RegisterUserUseCase{repo: repo, hasher: hasher, tokens: tokens, ids: ids, clk: clk, bus: bus}
}

// Execute 执行注册。
func (uc *RegisterUserUseCase) Execute(ctx context.Context, cmd RegisterUserCommand) (AuthResult, error) {
	if err := userdomain.ValidatePassword(cmd.Password); err != nil {
		return AuthResult{}, err
	}
	username := userdomain.NormalizeUsername(cmd.Username)

	taken, err := uc.repo.ExistsByUsername(ctx, username)
	if err != nil {
		return AuthResult{}, fmt.Errorf("user: check username: %w", err)
	}
	if taken {
		return AuthResult{}, userdomain.ErrUsernameTaken
	}

	hash, err := uc.hasher.Hash(cmd.Password)
	if err != nil {
		return AuthResult{}, fmt.Errorf("user: hash password: %w", err)
	}

	u, err := userdomain.NewUser(userdomain.NewUserId(uc.ids.New()), username, cmd.DisplayName, hash, uc.clk.Now())
	if err != nil {
		return AuthResult{}, fmt.Errorf("user: register: %w", err)
	}
	if err := uc.repo.Save(ctx, u); err != nil {
		return AuthResult{}, fmt.Errorf("user: save user: %w", err)
	}

	token, err := uc.tokens.Issue(u.ID(), uc.clk.Now())
	if err != nil {
		return AuthResult{}, fmt.Errorf("user: issue token: %w", err)
	}
	if err := publishEvents(ctx, uc.bus, u.PullEvents()); err != nil {
		return AuthResult{}, fmt.Errorf("user: publish events: %w", err)
	}
	return AuthResult{Token: token.Value, ExpiresAt: token.ExpiresAt, User: toUserDTO(u)}, nil
}
