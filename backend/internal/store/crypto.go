package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
)

const ChannelKeyNonceSize = 12

var (
	ErrEmptyUpstreamAPIKey = errors.New("upstream api key must not be empty")
	ErrInvalidCiphertext   = errors.New("invalid encrypted api key or nonce")
)

// ChannelKeyCipher encrypts and decrypts upstream Channel API keys using AES-256-GCM.
type ChannelKeyCipher struct {
	aead cipher.AEAD
}

// NewChannelKeyCipher initializes an AES-256-GCM cipher from a 32-byte master key.
func NewChannelKeyCipher(masterKey [32]byte) (*ChannelKeyCipher, error) {
	block, err := aes.NewCipher(masterKey[:])
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm aead: %w", err)
	}
	return &ChannelKeyCipher{aead: aead}, nil
}

// Encrypt seals plaintext using a fresh random 12-byte nonce and produces a safe display mask.
func (c *ChannelKeyCipher) Encrypt(plaintext string) (ciphertext []byte, nonce []byte, mask string, err error) {
	if strings.TrimSpace(plaintext) == "" {
		return nil, nil, "", ErrEmptyUpstreamAPIKey
	}
	nonce = make([]byte, ChannelKeyNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, nil, "", fmt.Errorf("generate nonce: %w", err)
	}
	ciphertext = c.aead.Seal(nil, nonce, []byte(plaintext), nil)
	return ciphertext, nonce, MaskAPIKey(plaintext), nil
}

// Decrypt authenticates and decrypts an upstream Channel API key.
func (c *ChannelKeyCipher) Decrypt(ciphertext, nonce []byte) (string, error) {
	if len(ciphertext) == 0 || len(nonce) != c.aead.NonceSize() {
		return "", ErrInvalidCiphertext
	}
	plain, err := c.aead.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidCiphertext, err)
	}
	return string(plain), nil
}

// MaskAPIKey produces a redacted display mask (e.g., "sk-...a8c2") without revealing short secrets.
func MaskAPIKey(plaintext string) string {
	trimmed := strings.TrimSpace(plaintext)
	runes := []rune(trimmed)
	if len(runes) == 0 {
		return ""
	}
	if len(runes) <= 8 {
		return "***"
	}
	return string(runes[:3]) + "..." + string(runes[len(runes)-4:])
}
