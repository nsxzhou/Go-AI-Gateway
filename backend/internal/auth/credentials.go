package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

const (
	VirtualKeyPrefix     = "gw-vk-"
	virtualKeyEntropyLen = 24 // 24 random bytes encode to 32 raw URL-safe base64 chars
)

var ErrEmptyPassword = errors.New("password must not be empty")

// GeneratedVirtualKey holds the one-time plaintext secret alongside metadata persisted to PostgreSQL.
type GeneratedVirtualKey struct {
	Plaintext string
	Prefix    string
	Hash      []byte
}

// GenerateVirtualKey mints a new high-entropy Virtual Key with prefix "gw-vk-" and its SHA-256 digest.
func GenerateVirtualKey() (GeneratedVirtualKey, error) {
	buf := make([]byte, virtualKeyEntropyLen)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return GeneratedVirtualKey{}, fmt.Errorf("generate virtual key entropy: %w", err)
	}
	plaintext := VirtualKeyPrefix + base64.RawURLEncoding.EncodeToString(buf)
	sum := HashVirtualKey(plaintext)
	return GeneratedVirtualKey{
		Plaintext: plaintext,
		Prefix:    plaintext[:len(VirtualKeyPrefix)+4] + "...",
		Hash:      sum[:],
	}, nil
}

// HashVirtualKey returns the SHA-256 digest of a plaintext Virtual Key.
func HashVirtualKey(plaintext string) [sha256.Size]byte {
	return sha256.Sum256([]byte(plaintext))
}

// VerifyVirtualKeyHash compares plaintext against expectedHash using constant-time equality.
func VerifyVirtualKeyHash(plaintext string, expectedHash []byte) bool {
	if plaintext == "" || len(expectedHash) != sha256.Size {
		return false
	}
	actual := HashVirtualKey(plaintext)
	return subtle.ConstantTimeCompare(actual[:], expectedHash) == 1
}

// HashPassword hashes an administrator password with bcrypt.
func HashPassword(password string) (string, error) {
	if strings.TrimSpace(password) == "" {
		return "", ErrEmptyPassword
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hashed), nil
}

// VerifyPassword verifies a plaintext administrator password against a stored bcrypt hash.
func VerifyPassword(hash, password string) bool {
	if hash == "" || password == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
