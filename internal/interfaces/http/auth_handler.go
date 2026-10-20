package http

import (
	"errors"
	nethttp "net/http"

	"github.com/gin-gonic/gin"

	userapp "github.com/walry/ledger/internal/application/user"
	userdomain "github.com/walry/ledger/internal/domain/user"
	"github.com/walry/ledger/internal/interfaces/http/middleware"
)

// AuthHandler 处理注册、登录与当前用户查询。
type AuthHandler struct {
	register *userapp.RegisterUserUseCase
	login    *userapp.LoginUserUseCase
	profile  *userapp.GetProfileUseCase
}

// NewAuthHandler 创建认证处理器。
func NewAuthHandler(
	register *userapp.RegisterUserUseCase,
	login *userapp.LoginUserUseCase,
	profile *userapp.GetProfileUseCase,
) *AuthHandler {
	return &AuthHandler{register: register, login: login, profile: profile}
}

type registerRequest struct {
	Username    string `json:"username" binding:"required"`
	Password    string `json:"password" binding:"required"`
	DisplayName string `json:"displayName"`
}

// Register 注册新用户并返回令牌。
func (h *AuthHandler) Register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondBindError(c, err)
		return
	}
	res, err := h.register.Execute(c.Request.Context(), userapp.RegisterUserCommand{
		Username:    req.Username,
		Password:    req.Password,
		DisplayName: req.DisplayName,
	})
	if err != nil {
		if errors.Is(err, userdomain.ErrUsernameTaken) {
			c.JSON(nethttp.StatusConflict, gin.H{"error": "用户名已被占用"})
			return
		}
		respondError(c, err)
		return
	}
	respondCreated(c, authResponse(res))
}

type loginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// Login 校验凭据并返回令牌。
func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		respondBindError(c, err)
		return
	}
	res, err := h.login.Execute(c.Request.Context(), userapp.LoginUserCommand{
		Username: req.Username,
		Password: req.Password,
	})
	if err != nil {
		if errors.Is(err, userdomain.ErrInvalidCredentials) {
			c.JSON(nethttp.StatusUnauthorized, gin.H{"error": "用户名或密码错误"})
			return
		}
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, authResponse(res))
}

// Me 返回当前登录用户。
func (h *AuthHandler) Me(c *gin.Context) {
	res, err := h.profile.Execute(c.Request.Context(), userapp.GetProfileQuery{
		UserID: c.GetString(middleware.ContextUserIDKey),
	})
	if err != nil {
		respondError(c, err)
		return
	}
	respond(c, nethttp.StatusOK, res)
}

func authResponse(res userapp.AuthResult) gin.H {
	return gin.H{
		"token":     res.Token,
		"expiresAt": res.ExpiresAt,
		"user":      res.User,
	}
}
