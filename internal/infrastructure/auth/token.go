// Package auth provides the HMAC-SHA256 implementation of user.TokenIssuer.
//
// 令牌格式为 base64url(payload).base64url(signature)，payload 是包含
// 用户标识与过期时间的 JSON。无需引入 JWT 依赖，且可无状态校验。
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	userdomain "github.com/walry/ledger/internal/domain/user"
)

// TokenIssuer signs and verifies access tokens.
type TokenIssuer struct {
	secret []byte
	ttl    time.Duration
}

// NewTokenIssuer constructs a token issuer. A non-positive ttl falls back to 7 days.
func NewTokenIssuer(secret string, ttl time.Duration) *TokenIssuer {
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	return &TokenIssuer{secret: []byte(secret), ttl: ttl}
}

var _ userdomain.TokenIssuer = (*TokenIssuer)(nil)

type claims struct {
	Subject string `json:"sub"`
	Issued  int64  `json:"iat"`
	Expires int64  `json:"exp"`
}

// Issue signs a token for userID.
func (t *TokenIssuer) Issue(userID userdomain.UserId, now time.Time) (userdomain.Token, error) {
	if userID.IsZero() {
		return userdomain.Token{}, errors.New("auth: user id is required")
	}
	c := claims{
		Subject: userID.String(),
		Issued:  now.Unix(),
		Expires: now.Add(t.ttl).Unix(),
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return userdomain.Token{}, err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payload)
	return userdomain.Token{
		Value:     encoded + "." + t.sign(encoded),
		ExpiresAt: time.Unix(c.Expires, 0),
	}, nil
}

// Verify checks the signature and expiry, returning the user id.
func (t *TokenIssuer) Verify(value string, now time.Time) (userdomain.UserId, error) {
	payloadPart, signature, ok := strings.Cut(value, ".")
	if !ok || payloadPart == "" || signature == "" {
		return "", userdomain.ErrInvalidToken
	}
	if !hmac.Equal([]byte(t.sign(payloadPart)), []byte(signature)) {
		return "", userdomain.ErrInvalidToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(payloadPart)
	if err != nil {
		return "", userdomain.ErrInvalidToken
	}
	var c claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return "", userdomain.ErrInvalidToken
	}
	if c.Subject == "" || now.Unix() >= c.Expires {
		return "", userdomain.ErrInvalidToken
	}
	return userdomain.NewUserId(c.Subject), nil
}

func (t *TokenIssuer) sign(payload string) string {
	mac := hmac.New(sha256.New, t.secret)
	mac.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
