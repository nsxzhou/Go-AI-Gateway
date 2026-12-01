package store

import (
	"bytes"
	"errors"
	"testing"
)

func testMasterKey(seed byte) [32]byte {
	var key [32]byte
	for i := range key {
		key[i] = seed + byte(i)
	}
	return key
}

func TestChannelKeyCipherRoundTripAndIsolation(t *testing.T) {
	cipher, err := NewChannelKeyCipher(testMasterKey(1))
	if err != nil {
		t.Fatalf("NewChannelKeyCipher failed: %v", err)
	}

	secret := "sk-live-secret-1234567890a8c2"
	ct1, n1, mask1, err := cipher.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	ct2, n2, mask2, err := cipher.Encrypt(secret)
	if err != nil {
		t.Fatalf("second Encrypt failed: %v", err)
	}

	if len(n1) != ChannelKeyNonceSize || len(n2) != ChannelKeyNonceSize {
		t.Fatalf("unexpected nonce lengths: %d, %d", len(n1), len(n2))
	}
	if bytes.Equal(n1, n2) || bytes.Equal(ct1, ct2) {
		t.Fatal("encrypting identical plaintext twice must use distinct nonces and ciphertexts")
	}
	if mask1 != "sk-...a8c2" || mask2 != mask1 {
		t.Fatalf("unexpected masks: %q, %q", mask1, mask2)
	}

	got1, err := cipher.Decrypt(ct1, n1)
	if err != nil || got1 != secret {
		t.Fatalf("Decrypt 1 got (%q, %v), want %q", got1, err, secret)
	}
	got2, err := cipher.Decrypt(ct2, n2)
	if err != nil || got2 != secret {
		t.Fatalf("Decrypt 2 got (%q, %v), want %q", got2, err, secret)
	}
}

func TestChannelKeyCipherRejectsTamperingAndWrongKey(t *testing.T) {
	cipherA, err := NewChannelKeyCipher(testMasterKey(1))
	if err != nil {
		t.Fatalf("NewChannelKeyCipher A failed: %v", err)
	}
	cipherB, err := NewChannelKeyCipher(testMasterKey(99))
	if err != nil {
		t.Fatalf("NewChannelKeyCipher B failed: %v", err)
	}

	ct, nonce, _, err := cipherA.Encrypt("sk-upstream-key-9999")
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}

	if _, err := cipherB.Decrypt(ct, nonce); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("expected ErrInvalidCiphertext with wrong key, got %v", err)
	}

	tampered := append([]byte(nil), ct...)
	tampered[0] ^= 0xff
	if _, err := cipherA.Decrypt(tampered, nonce); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("expected ErrInvalidCiphertext on tampered ciphertext, got %v", err)
	}

	if _, err := cipherA.Decrypt(ct, nonce[:4]); !errors.Is(err, ErrInvalidCiphertext) {
		t.Fatalf("expected ErrInvalidCiphertext on bad nonce length, got %v", err)
	}

	if _, _, _, err := cipherA.Encrypt("   "); !errors.Is(err, ErrEmptyUpstreamAPIKey) {
		t.Fatalf("expected ErrEmptyUpstreamAPIKey, got %v", err)
	}
}

func TestMaskAPIKeyEdgeCases(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"short", "***"},
		{"12345678", "***"},
		{"sk-1234567890", "sk-...7890"},
	}
	for _, tc := range cases {
		if got := MaskAPIKey(tc.in); got != tc.want {
			t.Fatalf("MaskAPIKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
