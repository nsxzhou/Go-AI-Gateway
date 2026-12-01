package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

var (
	ErrInvalidVirtualKey    = errors.New("invalid or inactive virtual key")
	ErrSnapshotUnavailable  = errors.New("routing snapshot unavailable")
)

// CallerIdentity holds the authenticated Tenant and Virtual Key attached to an inbound request.
type CallerIdentity struct {
	Tenant     domain.Tenant
	VirtualKey domain.VirtualKey
}

// SnapshotReader returns the active read-only RoutingSnapshot.
type SnapshotReader interface {
	Current() *store.RoutingSnapshot
}

// VirtualKeyAuthenticator validates an inbound bearer Virtual Key credential.
type VirtualKeyAuthenticator interface {
	AuthenticateVirtualKey(ctx context.Context, plaintext string) (CallerIdentity, error)
}

// SnapshotAuthenticator authenticates Virtual Keys against an atomic in-memory RoutingSnapshot.
type SnapshotAuthenticator struct {
	snapshots SnapshotReader
	now       func() time.Time
}

// NewSnapshotAuthenticator constructs a SnapshotAuthenticator backed by snapshots.
func NewSnapshotAuthenticator(snapshots SnapshotReader) (*SnapshotAuthenticator, error) {
	if snapshots == nil {
		return nil, errors.New("snapshot reader must not be nil")
	}
	return &SnapshotAuthenticator{
		snapshots: snapshots,
		now:       func() time.Time { return time.Now().UTC() },
	}, nil
}

// AuthenticateVirtualKey verifies plaintext via SHA-256 index + constant-time hash comparison
// and enforces Virtual Key usability and Tenant active status.
func (a *SnapshotAuthenticator) AuthenticateVirtualKey(_ context.Context, plaintext string) (CallerIdentity, error) {
	token := strings.TrimSpace(plaintext)
	if token == "" {
		return CallerIdentity{}, ErrInvalidVirtualKey
	}

	snap := a.snapshots.Current()
	if snap == nil {
		return CallerIdentity{}, ErrSnapshotUnavailable
	}

	digest := HashVirtualKey(token)
	vk, ok := snap.VirtualKeysByHash[digest]
	if !ok || !VerifyVirtualKeyHash(token, vk.KeyHash) {
		return CallerIdentity{}, ErrInvalidVirtualKey
	}
	if !vk.IsUsable(a.now()) {
		return CallerIdentity{}, ErrInvalidVirtualKey
	}

	tenant, ok := snap.TenantsByID[vk.TenantID]
	if !ok || tenant.Status != domain.TenantStatusActive {
		return CallerIdentity{}, ErrInvalidVirtualKey
	}

	return CallerIdentity{
		Tenant:     tenant,
		VirtualKey: vk,
	}, nil
}
