package auth

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	passwordIterations = 600_000
	passwordSaltSize   = 16
	passwordKeySize    = 32
	minPasswordLen     = 10
	maxPasswordLen     = 256
)

var dummyHash = mustHash("dummy-password-for-timing")

func HashPassword(password string) (string, error) {
	if err := validatePassword(password); err != nil {
		return "", err
	}
	return hashWithIterations(password, passwordIterations)
}

func mustHash(password string) string {
	h, err := hashWithIterations(password, passwordIterations)
	if err != nil {
		panic(err)
	}
	return h
}

func hashWithIterations(password string, iterations int) (string, error) {
	salt := make([]byte, passwordSaltSize)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iterations, passwordKeySize)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

// VerifyPassword supports the current format and computes a dummy hash for
// unknown users so login timing does not reveal whether a username exists.
func VerifyPassword(encoded, password string) bool {
	if encoded == "" {
		encoded = dummyHash
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		_, _ = hashWithIterations(password, passwordIterations)
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 50_000 || iterations > 5_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iterations, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

func validatePassword(password string) error {
	if len(password) < minPasswordLen {
		return fmt.Errorf("пароль должен быть не короче %d символов", minPasswordLen)
	}
	if len(password) > maxPasswordLen {
		return fmt.Errorf("пароль длиннее %d байт", maxPasswordLen)
	}
	return nil
}

func GeneratePassword() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	// base64url without padding: 24 characters, easy to copy over SSH.
	return base64.RawURLEncoding.EncodeToString(b), nil
}

var (
	ErrInvalidCredentials = errors.New("неверный логин или пароль")
	ErrTooManyAttempts    = errors.New("слишком много попыток входа, попробуйте позже")
)
