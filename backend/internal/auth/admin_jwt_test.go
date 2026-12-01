package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

func TestAdminSessionManagerIssueVerifyAndSecurityGuards(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	mgr, err := NewAdminSessionManager("super-secret-jwt-key-123456", time.Hour)
	if err != nil {
		t.Fatalf("NewAdminSessionManager failed: %v", err)
	}
	mgr.nowFn = func() time.Time { return now }

	user := domain.AdminUser{
		ID:       uuid.New(),
		Username: "admin",
	}
	token, exp, err := mgr.IssueToken(user)
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if !exp.Equal(now.Add(time.Hour)) {
		t.Fatalf("unexpected expiry %v", exp)
	}

	ident, err := mgr.VerifyToken(token)
	if err != nil {
		t.Fatalf("VerifyToken failed: %v", err)
	}
	if ident.UserID != user.ID || ident.Username != "admin" {
		t.Fatalf("unexpected identity: %+v", ident)
	}

	ctx := WithAdminIdentity(context.Background(), ident)
	gotCtx, ok := AdminIdentityFromContext(ctx)
	if !ok || gotCtx.UserID != user.ID {
		t.Fatalf("context roundtrip mismatch: ok=%v got=%+v", ok, gotCtx)
	}

	// Wrong secret must fail.
	otherMgr, _ := NewAdminSessionManager("another-secret-jwt-key-654321", time.Hour)
	otherMgr.nowFn = func() time.Time { return now }
	if _, err := otherMgr.VerifyToken(token); !errors.Is(err, ErrInvalidAdminToken) {
		t.Fatalf("expected ErrInvalidAdminToken for wrong secret, got %v", err)
	}

	// Tampered alg=none token must fail.
	parts := strings.Split(token, ".")
	noneToken := "eyJhbGciOiJub25lIiwidHlwIjoiSldUIn0." + parts[1] + "."
	if _, err := mgr.VerifyToken(noneToken); !errors.Is(err, ErrInvalidAdminToken) {
		t.Fatalf("expected ErrInvalidAdminToken for alg=none token, got %v", err)
	}

	// Expired token must fail.
	now = now.Add(61 * time.Minute)
	if _, err := mgr.VerifyToken(token); !errors.Is(err, ErrInvalidAdminToken) {
		t.Fatalf("expected ErrInvalidAdminToken after TTL expiry, got %v", err)
	}
}
