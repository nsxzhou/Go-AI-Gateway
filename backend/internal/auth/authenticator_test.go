package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

func TestSnapshotAuthenticator(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	past := now.Add(-time.Second)

	activeTenant := domain.Tenant{ID: uuid.New(), Name: "active-co", MaxSingleRequestTokens: 4096, Status: domain.TenantStatusActive}
	disabledTenant := domain.Tenant{ID: uuid.New(), Name: "disabled-co", MaxSingleRequestTokens: 4096, Status: domain.TenantStatusDisabled}

	goodKey, err := GenerateVirtualKey()
	if err != nil {
		t.Fatalf("GenerateVirtualKey failed: %v", err)
	}
	expiredKey, _ := GenerateVirtualKey()
	revokedKey, _ := GenerateVirtualKey()
	disabledTenantKey, _ := GenerateVirtualKey()

	snap := &store.RoutingSnapshot{
		TenantsByID: map[uuid.UUID]domain.Tenant{
			activeTenant.ID:   activeTenant,
			disabledTenant.ID: disabledTenant,
		},
		VirtualKeysByHash: map[[sha256.Size]byte]domain.VirtualKey{
			HashVirtualKey(goodKey.Plaintext): {
				ID:            uuid.New(),
				TenantID:      activeTenant.ID,
				Name:          "good",
				KeyPrefix:     goodKey.Prefix,
				KeyHash:       goodKey.Hash,
				AllowedModels: []string{"*"},
				Status:        domain.VirtualKeyStatusActive,
				ExpiresAt:     &future,
			},
			HashVirtualKey(expiredKey.Plaintext): {
				ID:        uuid.New(),
				TenantID:  activeTenant.ID,
				Name:      "expired",
				KeyPrefix: expiredKey.Prefix,
				KeyHash:   expiredKey.Hash,
				Status:    domain.VirtualKeyStatusActive,
				ExpiresAt: &past,
			},
			HashVirtualKey(revokedKey.Plaintext): {
				ID:        uuid.New(),
				TenantID:  activeTenant.ID,
				Name:      "revoked",
				KeyPrefix: revokedKey.Prefix,
				KeyHash:   revokedKey.Hash,
				Status:    domain.VirtualKeyStatusRevoked,
			},
			HashVirtualKey(disabledTenantKey.Plaintext): {
				ID:        uuid.New(),
				TenantID:  disabledTenant.ID,
				Name:      "disabled-tenant",
				KeyPrefix: disabledTenantKey.Prefix,
				KeyHash:   disabledTenantKey.Hash,
				Status:    domain.VirtualKeyStatusActive,
			},
		},
	}

	authSvc, err := NewSnapshotAuthenticator(store.NewStaticSnapshotStore(snap))
	if err != nil {
		t.Fatalf("NewSnapshotAuthenticator failed: %v", err)
	}
	authSvc.now = func() time.Time { return now }

	ident, err := authSvc.AuthenticateVirtualKey(context.Background(), goodKey.Plaintext)
	if err != nil {
		t.Fatalf("AuthenticateVirtualKey valid key failed: %v", err)
	}
	if ident.Tenant.ID != activeTenant.ID {
		t.Fatalf("got tenant %s, want %s", ident.Tenant.ID, activeTenant.ID)
	}

	for _, bad := range []string{"", "gw-vk-unknown", expiredKey.Plaintext, revokedKey.Plaintext, disabledTenantKey.Plaintext} {
		if _, err := authSvc.AuthenticateVirtualKey(context.Background(), bad); !errors.Is(err, ErrInvalidVirtualKey) {
			t.Fatalf("expected ErrInvalidVirtualKey for %q, got %v", bad, err)
		}
	}

	emptyStoreAuth, _ := NewSnapshotAuthenticator(store.NewStaticSnapshotStore(nil))
	if _, err := emptyStoreAuth.AuthenticateVirtualKey(context.Background(), goodKey.Plaintext); !errors.Is(err, ErrSnapshotUnavailable) {
		t.Fatalf("expected ErrSnapshotUnavailable, got %v", err)
	}
}
