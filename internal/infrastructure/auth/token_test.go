package auth

import (
	"strings"
	"testing"
	"time"

	userdomain "github.com/walry/ledger/internal/domain/user"
)

func TestTokenIssuerRoundTrip(t *testing.T) {
	issuer := NewTokenIssuer("test-secret", time.Hour)
	now := time.Unix(1_700_000_000, 0)

	token, err := issuer.Issue(userdomain.NewUserId("user-1"), now)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if token.Value == "" || !token.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("unexpected token: %+v", token)
	}

	got, err := issuer.Verify(token.Value, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if got.String() != "user-1" {
		t.Fatalf("subject = %q, want user-1", got.String())
	}
}

func TestTokenIssuerRejectsTamperedAndExpired(t *testing.T) {
	issuer := NewTokenIssuer("test-secret", time.Hour)
	now := time.Unix(1_700_000_000, 0)
	token, err := issuer.Issue(userdomain.NewUserId("user-1"), now)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}

	replacement := byte('x')
	if token.Value[len(token.Value)-1] == replacement {
		replacement = 'y'
	}
	tampered := token.Value[:len(token.Value)-1] + string(replacement)
	if _, err := issuer.Verify(tampered, now); err == nil {
		t.Fatal("tampered token accepted")
	}
	if _, err := issuer.Verify(token.Value, now.Add(2*time.Hour)); err == nil {
		t.Fatal("expired token accepted")
	}
	if _, err := issuer.Verify("", now); err == nil {
		t.Fatal("empty token accepted")
	}
	if strings.Count(token.Value, ".") != 1 {
		t.Fatalf("unexpected token format: %q", token.Value)
	}
}
