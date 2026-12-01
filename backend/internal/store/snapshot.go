package store

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

// ResolvedChannel pairs a Channel entity with its memory-only decrypted upstream API key.
// The plaintext key is decrypted once during snapshot load and excluded from JSON and logs.
type ResolvedChannel struct {
	domain.Channel
	apiKey string
}

// NewResolvedChannel constructs a ResolvedChannel for tests or internal snapshot assembly.
func NewResolvedChannel(ch domain.Channel, apiKey string) ResolvedChannel {
	return ResolvedChannel{
		Channel: ch,
		apiKey:  apiKey,
	}
}

// APIKey returns the decrypted upstream Channel API key kept solely in memory.
func (c ResolvedChannel) APIKey() string {
	return c.apiKey
}

// LogValue masks the decrypted upstream credential so slog never leaks secrets.
func (c ResolvedChannel) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("id", c.ID.String()),
		slog.String("name", c.Name),
		slog.String("base_url", c.BaseURL),
		slog.String("protocol_mode", string(c.ProtocolMode)),
		slog.String("api_key_mask", c.APIKeyMask),
		slog.Bool("enabled", c.Enabled),
	)
}

// String returns a redacted representation safe for diagnostics.
func (c ResolvedChannel) String() string {
	return fmt.Sprintf("Channel{id=%s name=%s mode=%s mask=%s enabled=%t}",
		c.ID, c.Name, c.ProtocolMode, c.APIKeyMask, c.Enabled)
}

// RoutingSnapshot is an immutable point-in-time read view of control-plane entities.
type RoutingSnapshot struct {
	LoadedAt          time.Time
	TenantsByID       map[uuid.UUID]domain.Tenant
	VirtualKeysByHash map[[sha256.Size]byte]domain.VirtualKey
	ModelsByName      map[string]domain.Model
	ModelsByID        map[uuid.UUID]domain.Model
	EnabledModels     []domain.Model
	RoutesByModelID   map[uuid.UUID][]domain.Route
	ChannelsByID      map[uuid.UUID]ResolvedChannel
}

// BuildRoutingSnapshot indexes raw domain slices and decrypts enabled Channel credentials.
func BuildRoutingSnapshot(
	tenants []domain.Tenant,
	keys []domain.VirtualKey,
	models []domain.Model,
	channels []domain.Channel,
	routes []domain.Route,
	cipher *ChannelKeyCipher,
	loadedAt time.Time,
) (*RoutingSnapshot, error) {
	if cipher == nil {
		return nil, errors.New("channel key cipher must not be nil")
	}

	snap := &RoutingSnapshot{
		LoadedAt:          loadedAt,
		TenantsByID:       make(map[uuid.UUID]domain.Tenant, len(tenants)),
		VirtualKeysByHash: make(map[[sha256.Size]byte]domain.VirtualKey, len(keys)),
		ModelsByName:      make(map[string]domain.Model, len(models)),
		ModelsByID:        make(map[uuid.UUID]domain.Model, len(models)),
		RoutesByModelID:   make(map[uuid.UUID][]domain.Route),
		ChannelsByID:      make(map[uuid.UUID]ResolvedChannel, len(channels)),
	}

	for _, t := range tenants {
		snap.TenantsByID[t.ID] = t
	}
	for _, k := range keys {
		if len(k.KeyHash) != sha256.Size {
			return nil, fmt.Errorf("virtual key %s invalid hash length %d", k.ID, len(k.KeyHash))
		}
		var hash [sha256.Size]byte
		copy(hash[:], k.KeyHash)
		snap.VirtualKeysByHash[hash] = k
	}
	for _, m := range models {
		snap.ModelsByName[m.Name] = m
		snap.ModelsByID[m.ID] = m
		if m.Enabled {
			snap.EnabledModels = append(snap.EnabledModels, m)
		}
	}
	slices.SortFunc(snap.EnabledModels, func(a, b domain.Model) int {
		return cmp.Compare(a.Name, b.Name)
	})

	for _, ch := range channels {
		var plainKey string
		// Only decrypt enabled channels so a disabled/rotated entry does not block startup.
		if ch.Enabled {
			var err error
			plainKey, err = cipher.Decrypt(ch.EncryptedAPIKey, ch.APIKeyNonce)
			if err != nil {
				return nil, fmt.Errorf("decrypt channel %q (%s) api key: %w", ch.Name, ch.ID, err)
			}
		}
		snap.ChannelsByID[ch.ID] = NewResolvedChannel(ch, plainKey)
	}

	for _, r := range routes {
		if !r.Enabled {
			continue
		}
		snap.RoutesByModelID[r.ModelID] = append(snap.RoutesByModelID[r.ModelID], r)
	}
	for modelID, list := range snap.RoutesByModelID {
		slices.SortFunc(list, func(a, b domain.Route) int {
			if c := cmp.Compare(a.Priority, b.Priority); c != 0 {
				return c
			}
			return cmp.Compare(a.ID.String(), b.ID.String())
		})
		snap.RoutesByModelID[modelID] = list
	}

	return snap, nil
}

// SnapshotStore maintains a lock-free atomic snapshot of PostgreSQL routing configuration.
type SnapshotStore struct {
	pool    *pgxpool.Pool
	cipher  *ChannelKeyCipher
	current atomic.Pointer[RoutingSnapshot]
}

// NewSnapshotStore creates a SnapshotStore bound to pool and cipher.
func NewSnapshotStore(pool *pgxpool.Pool, cipher *ChannelKeyCipher) (*SnapshotStore, error) {
	if pool == nil {
		return nil, errors.New("postgres pool must not be nil")
	}
	if cipher == nil {
		return nil, errors.New("channel key cipher must not be nil")
	}
	return &SnapshotStore{
		pool:   pool,
		cipher: cipher,
	}, nil
}

// NewStaticSnapshotStore initializes an in-memory SnapshotStore without a database pool for unit tests.
func NewStaticSnapshotStore(snap *RoutingSnapshot) *SnapshotStore {
	s := &SnapshotStore{}
	s.current.Store(snap)
	return s
}

// Current returns the active immutable snapshot (or nil before first successful Reload).
func (s *SnapshotStore) Current() *RoutingSnapshot {
	return s.current.Load()
}

// Reload queries PostgreSQL in a repeatable-read read-only transaction and atomically swaps the snapshot.
func (s *SnapshotStore) Reload(ctx context.Context) (*RoutingSnapshot, error) {
	if s.pool == nil {
		return nil, errors.New("snapshot store has no postgres pool")
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return nil, fmt.Errorf("begin snapshot tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tenants, err := queryTenants(ctx, tx)
	if err != nil {
		return nil, err
	}
	keys, err := queryVirtualKeys(ctx, tx)
	if err != nil {
		return nil, err
	}
	models, err := queryModels(ctx, tx)
	if err != nil {
		return nil, err
	}
	channels, err := queryChannels(ctx, tx)
	if err != nil {
		return nil, err
	}
	routes, err := queryRoutes(ctx, tx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit snapshot tx: %w", err)
	}

	snap, err := BuildRoutingSnapshot(tenants, keys, models, channels, routes, s.cipher, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	s.current.Store(snap)
	return snap, nil
}

// StartRefreshLoop periodically reloads the snapshot until ctx is canceled.
func (s *SnapshotStore) StartRefreshLoop(ctx context.Context, interval time.Duration, logger *slog.Logger) {
	if interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reloadCtx, cancel := context.WithTimeout(ctx, minDuration(interval, 10*time.Second))
			_, err := s.Reload(reloadCtx)
			cancel()
			if err != nil && ctx.Err() == nil && logger != nil {
				logger.Warn("snapshot background reload failed", slog.String("error", err.Error()))
			}
		}
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func queryTenants(ctx context.Context, tx pgx.Tx) ([]domain.Tenant, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, name, total_quota_tokens, used_quota_tokens, tpm_limit,
		       max_single_request_tokens, status, created_at, updated_at
		FROM tenants`)
	if err != nil {
		return nil, fmt.Errorf("query tenants: %w", err)
	}
	defer rows.Close()

	var out []domain.Tenant
	for rows.Next() {
		var t domain.Tenant
		var status string
		if err := rows.Scan(
			&t.ID, &t.Name, &t.TotalQuotaTokens, &t.UsedQuotaTokens, &t.TPMLimit,
			&t.MaxSingleRequestTokens, &status, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan tenant: %w", err)
		}
		t.Status = domain.TenantStatus(status)
		out = append(out, t)
	}
	return out, rows.Err()
}

func queryVirtualKeys(ctx context.Context, tx pgx.Tx) ([]domain.VirtualKey, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, tenant_id, name, key_prefix, key_hash, allowed_models,
		       rpm_limit, status, expires_at, created_at, updated_at
		FROM virtual_keys`)
	if err != nil {
		return nil, fmt.Errorf("query virtual_keys: %w", err)
	}
	defer rows.Close()

	var out []domain.VirtualKey
	for rows.Next() {
		var k domain.VirtualKey
		var allowedRaw []byte
		var status string
		if err := rows.Scan(
			&k.ID, &k.TenantID, &k.Name, &k.KeyPrefix, &k.KeyHash, &allowedRaw,
			&k.RPMLimit, &status, &k.ExpiresAt, &k.CreatedAt, &k.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan virtual_key: %w", err)
		}
		if len(allowedRaw) > 0 {
			if err := json.Unmarshal(allowedRaw, &k.AllowedModels); err != nil {
				return nil, fmt.Errorf("decode virtual_key %s allowed_models: %w", k.ID, err)
			}
		}
		k.Status = domain.VirtualKeyStatus(status)
		out = append(out, k)
	}
	return out, rows.Err()
}

func queryModels(ctx context.Context, tx pgx.Tx) ([]domain.Model, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, name, enabled, created_at, updated_at
		FROM models`)
	if err != nil {
		return nil, fmt.Errorf("query models: %w", err)
	}
	defer rows.Close()

	var out []domain.Model
	for rows.Next() {
		var m domain.Model
		if err := rows.Scan(&m.ID, &m.Name, &m.Enabled, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan model: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func queryChannels(ctx context.Context, tx pgx.Tx) ([]domain.Channel, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, name, base_url, protocol_mode, encrypted_api_key,
		       api_key_nonce, api_key_mask, enabled, created_at, updated_at
		FROM channels`)
	if err != nil {
		return nil, fmt.Errorf("query channels: %w", err)
	}
	defer rows.Close()

	var out []domain.Channel
	for rows.Next() {
		var c domain.Channel
		var mode string
		if err := rows.Scan(
			&c.ID, &c.Name, &c.BaseURL, &mode, &c.EncryptedAPIKey,
			&c.APIKeyNonce, &c.APIKeyMask, &c.Enabled, &c.CreatedAt, &c.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan channel: %w", err)
		}
		c.ProtocolMode = domain.ProtocolMode(mode)
		out = append(out, c)
	}
	return out, rows.Err()
}

func queryRoutes(ctx context.Context, tx pgx.Tx) ([]domain.Route, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, model_id, channel_id, priority, weight, upstream_model,
		       enabled, created_at, updated_at
		FROM routes`)
	if err != nil {
		return nil, fmt.Errorf("query routes: %w", err)
	}
	defer rows.Close()

	var out []domain.Route
	for rows.Next() {
		var r domain.Route
		if err := rows.Scan(
			&r.ID, &r.ModelID, &r.ChannelID, &r.Priority, &r.Weight,
			&r.UpstreamModel, &r.Enabled, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan route: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
