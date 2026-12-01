package auth

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"
)

func TestGenerateAndVerifyVirtualKey(t *testing.T) {
	k1, err := GenerateVirtualKey()
	if err != nil {
		t.Fatalf("GenerateVirtualKey failed: %v", err)
	}
	k2, err := GenerateVirtualKey()
	if err != nil {
		t.Fatalf("second GenerateVirtualKey failed: %v", err)
	}

	if !strings.HasPrefix(k1.Plaintext, VirtualKeyPrefix) {
		t.Fatalf("key %q missing prefix %q", k1.Plaintext, VirtualKeyPrefix)
	}
	if len(k1.Plaintext) != len(VirtualKeyPrefix)+32 {
		t.Fatalf("unexpected key length %d", len(k1.Plaintext))
	}
	if !strings.HasPrefix(k1.Prefix, VirtualKeyPrefix) || !strings.HasSuffix(k1.Prefix, "...") {
		t.Fatalf("unexpected display prefix %q", k1.Prefix)
	}
	if len(k1.Hash) != sha256.Size {
		t.Fatalf("unexpected hash size %d", len(k1.Hash))
	}
	if k1.Plaintext == k2.Plaintext || bytes.Equal(k1.Hash, k2.Hash) {
		t.Fatal("generated keys must be unique")
	}

	if !VerifyVirtualKeyHash(k1.Plaintext, k1.Hash) {
		t.Fatal("VerifyVirtualKeyHash failed for matching key")
	}
	if VerifyVirtualKeyHash(k2.Plaintext, k1.Hash) {
		t.Fatal("VerifyVirtualKeyHash matched wrong key")
	}
	if VerifyVirtualKeyHash("", k1.Hash) || VerifyVirtualKeyHash(k1.Plaintext, []byte("short")) {
		t.Fatal("VerifyVirtualKeyHash accepted empty key or invalid hash length")
	}
}

func TestHashAndVerifyAdminPassword(t *testing.T) {
	if _, err := HashPassword("   "); err == nil {
		t.Fatal("expected error for blank password")
	}

	hash, err := HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !VerifyPassword(hash, "correct-horse-battery-staple") {
		t.Fatal("VerifyPassword failed for valid password")
	}
	if VerifyPassword(hash, "wrong-password") {
		t.Fatal("VerifyPassword matched wrong password")
	}
	if VerifyPassword(hash, "") || VerifyPassword("", "anything") {
		t.Fatal("VerifyPassword accepted empty input")
	}
}
