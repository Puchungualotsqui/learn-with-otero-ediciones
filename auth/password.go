package auth

import (
	"crypto/rand"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

func CheckPassword(hash, password string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

var dummyPasswordHash = func() []byte {
	hash, err := bcrypt.GenerateFromPassword([]byte("not-a-real-password"), bcrypt.DefaultCost)
	if err != nil {
		return nil
	}
	return hash
}()

// CheckDummyPassword spends the same bcrypt work as CheckPassword for unknown
// usernames, reducing login timing differences.
func CheckDummyPassword(password string) {
	if dummyPasswordHash != nil {
		_ = bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(password))
	}
}

// GenerateRandomPassword uses crypto/rand for every character. It never falls
// back to a predictable source.
func GenerateRandomPassword(length int) (string, error) {
	if length <= 0 {
		return "", fmt.Errorf("password length must be positive")
	}

	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	// Reject bytes that would introduce modulo bias.
	limit := 256 - (256 % len(charset))

	out := make([]byte, length)
	buf := make([]byte, 1)
	for i := 0; i < length; {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("generate random password: %w", err)
		}
		if int(buf[0]) >= limit {
			continue
		}
		out[i] = charset[int(buf[0])%len(charset)]
		i++
	}

	return string(out), nil
}
