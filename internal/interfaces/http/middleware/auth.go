package middleware

import (
	nethttp "net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/walry/ledger/internal/domain/ddd"
	userdomain "github.com/walry/ledger/internal/domain/user"
)

// ContextUserIDKey 是认证中间件写入 gin.Context 的用户标识键。
const ContextUserIDKey = "user_id"

// TokenVerifier 校验访问令牌并返回用户标识。
type TokenVerifier interface {
	Verify(value string, now time.Time) (userdomain.UserId, error)
}

// AuthMiddleware 校验 Bearer 令牌，失败时终止请求并返回 401。
func AuthMiddleware(verifier TokenVerifier) gin.HandlerFunc {
	return func(c *gin.Context) {
		value, ok := bearerToken(c.GetHeader("Authorization"))
		if !ok {
			c.AbortWithStatusJSON(nethttp.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		userID, err := verifier.Verify(value, time.Now())
		if err != nil {
			c.AbortWithStatusJSON(nethttp.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Set(ContextUserIDKey, userID.String())
		// 把归属用户注入 request context，仓储层据此做数据隔离。
		c.Request = c.Request.WithContext(ddd.WithOwner(c.Request.Context(), ddd.NewOwnerID(userID.String())))
		c.Next()
	}
}

func bearerToken(header string) (string, bool) {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(header[len(prefix):])
	return token, token != ""
}
