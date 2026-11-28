// Package password provides the bcrypt implementation of user.PasswordHasher.
package password

import (
	"errors"

	"golang.org/x/crypto/bcrypt"

	userdomain "github.com/walry/ledger/internal/domain/user"
)

// BcryptHasher hashes passwords with bcrypt at the library's default cost.
type BcryptHasher struct {
	cost int
}

// NewBcryptHasher constructs a hasher with the default cost.
func NewBcryptHasher() *BcryptHasher { return &BcryptHasher{cost: bcrypt.DefaultCost} }

var _ userdomain.PasswordHasher = (*BcryptHasher)(nil)

// Hash returns the bcrypt hash of plain.
func (h *BcryptHasher) Hash(plain string) (string, error) {
	if plain == "" {
		return "", errors.New("password: empty password")
	}
	b, err := bcrypt.GenerateFromPassword([]byte(plain), h.cost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// Compare verifies plain against hash.
func (h *BcryptHasher) Compare(hash, plain string) error {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain))
}
