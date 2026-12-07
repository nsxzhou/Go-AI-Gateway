package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nsxzhou/go-ai-gateway/internal/domain"
)

var (
	ErrNotFound          = errors.New("record not found")
	ErrConflict          = errors.New("record conflict")
	ErrInvalidReference  = errors.New("referenced record does not exist")
	ErrInvalidTransition = errors.New("invalid state transition")
	ErrInvalidInput      = errors.New("invalid repository input")
)

// OptionalNullable distinguishes omitted JSON fields from explicit null and concrete values in PATCH updates.
type OptionalNullable[T any] struct {
	Set   bool
	Valid bool
	Value T
}

// UnmarshalJSON tracks whether a field was explicitly provided and whether it was null.
func (o *OptionalNullable[T]) UnmarshalJSON(data []byte) error {
	o.Set = true
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		var zero T
		o.Valid = false
		o.Value = zero
		return nil
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	o.Valid = true
	o.Value = v
	return nil
}

// AdminRepository executes control-plane CRUD, ledger queries, and dashboard aggregations against PostgreSQL.
type AdminRepository struct {
	pool   *pgxpool.Pool
	cipher *ChannelKeyCipher
}

// NewAdminRepository constructs an AdminRepository backed by pool and cipher.
func NewAdminRepository(pool *pgxpool.Pool, cipher *ChannelKeyCipher) (*AdminRepository, error) {
	if pool == nil {
		return nil, errors.New("postgres pool must not be nil")
	}
	if cipher == nil {
		return nil, errors.New("channel key cipher must not be nil")
	}
	return &AdminRepository{pool: pool, cipher: cipher}, nil
}

// CreateTenantInput holds fields for creating a Tenant.
type CreateTenantInput struct {
	Name                   string
	TotalQuotaTokens       *int64
	TPMLimit               int64
	MaxSingleRequestTokens int32
	Status                 domain.TenantStatus
}

// UpdateTenantInput holds partial PATCH fields for updating a Tenant.
type UpdateTenantInput struct {
	Name                   *string
	TotalQuotaTokens       OptionalNullable[int64]
	TPMLimit               *int64
	MaxSingleRequestTokens *int32
	Status                 *domain.TenantStatus
}

// CreateVirtualKeyInput holds pre-hashed fields for creating a Virtual Key.
type CreateVirtualKeyInput struct {
	TenantID      uuid.UUID
	Name          string
	KeyPrefix     string
	KeyHash       []byte
	AllowedModels []string
	RPMLimit      int32
	Status        domain.VirtualKeyStatus
	ExpiresAt     *time.Time
}

// UpdateVirtualKeyInput holds partial PATCH fields for updating a Virtual Key.
type UpdateVirtualKeyInput struct {
	Name          *string
	AllowedModels *[]string
	RPMLimit      *int32
	Status        *domain.VirtualKeyStatus
	ExpiresAt     OptionalNullable[time.Time]
}

// CreateChannelInput holds fields (including plaintext upstream API key to encrypt) for creating a Channel.
type CreateChannelInput struct {
	Name        string
	BaseURL     string
	PlainAPIKey string
	Enabled     bool
}

// UpdateChannelInput holds partial PATCH fields for updating a Channel.
// Omitting or sending blank PlainAPIKey preserves the existing encrypted key.
type UpdateChannelInput struct {
	Name        *string
	BaseURL     *string
	PlainAPIKey *string
	Enabled     *bool
}

// CreateRouteInput holds fields for creating a Route.
type CreateRouteInput struct {
	ModelID       uuid.UUID
	ChannelID     uuid.UUID
	ProtocolMode  domain.ProtocolMode
	Priority      int32
	Weight        int32
	UpstreamModel string
	Enabled       bool
}

// UpdateRouteInput holds partial PATCH fields for updating a Route.
type UpdateRouteInput struct {
	ProtocolMode  *domain.ProtocolMode
	Priority      *int32
	Weight        *int32
	UpstreamModel *string
	Enabled       *bool
}

// ImportChannelModelItem describes one logical Model and its Route binding to import onto a Channel.
type ImportChannelModelItem struct {
	ModelName     string
	UpstreamModel string
	ProtocolMode  domain.ProtocolMode
	Priority      int32
	Weight        int32
	Enabled       bool
}

// ImportChannelModelsResult summarizes transactional Model reuse/creation and Route insertion for a Channel.
type ImportChannelModelsResult struct {
	ChannelID     uuid.UUID
	CreatedModels int
	ReusedModels  int
	CreatedRoutes int
	SkippedRoutes int
	Routes        []domain.Route
}

// LedgerFilter specifies query parameters for paginated Ledger Entry lookup.
type LedgerFilter struct {
	TenantID     *uuid.UUID
	VirtualKeyID *uuid.UUID
	ModelQuery   string
	StatusQuery  string
	From         *time.Time
	To           *time.Time
	Page         int
	PageSize     int
}

// LedgerRow enriches domain.LedgerEntry with joined display names for control-plane UI consumption.
type LedgerRow struct {
	domain.LedgerEntry
	TenantName     string
	VirtualKeyName string
	KeyPrefix      string
	ModelName      string
	ChannelName    string
}

// DashboardSummaryMetrics holds scalar request, token, and latency percentiles over a time window.
type DashboardSummaryMetrics struct {
	TotalRequests   int64   `json:"total_requests"`
	SuccessRequests int64   `json:"success_requests"`
	ErrorRequests   int64   `json:"error_requests"`
	SuccessRate     float64 `json:"success_rate"`
	InputTokens     int64   `json:"input_tokens"`
	OutputTokens    int64   `json:"output_tokens"`
	TotalTokens     int64   `json:"total_tokens"`
	P95TTFTMs       float64 `json:"p95_ttft_ms"`
	P99TTFTMs       float64 `json:"p99_ttft_ms"`
	P95DurationMs   float64 `json:"p95_duration_ms"`
	P99DurationMs   float64 `json:"p99_duration_ms"`
}

// DashboardSeriesPoint represents one zero-filled time bucket in the dashboard chart series.
type DashboardSeriesPoint struct {
	BucketStart   time.Time `json:"bucket_start"`
	Requests      int64     `json:"requests"`
	Errors        int64     `json:"errors"`
	TotalTokens   int64     `json:"total_tokens"`
	P95TTFTMs     float64   `json:"p95_ttft_ms"`
	P95DurationMs float64   `json:"p95_duration_ms"`
}

// DashboardAggregate bundles SQL-computed summary metrics and time-series buckets.
type DashboardAggregate struct {
	Window  string
	Summary DashboardSummaryMetrics
	Series  []DashboardSeriesPoint
}

// CountAdminUsers returns the number of rows in admin_users.
func (r *AdminRepository) CountAdminUsers(ctx context.Context) (int64, error) {
	var n int64
	if err := r.pool.QueryRow(ctx, `SELECT COUNT(*) FROM admin_users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count admin users: %w", err)
	}
	return n, nil
}

// EnsureBootstrapAdmin inserts an initial Admin User if username does not yet exist, never overwriting existing passwords.
func (r *AdminRepository) EnsureBootstrapAdmin(ctx context.Context, username, passwordHash string) (bool, error) {
	u := strings.TrimSpace(username)
	if u == "" || strings.TrimSpace(passwordHash) == "" {
		return false, fmt.Errorf("%w: username and password_hash are required", ErrInvalidInput)
	}
	tag, err := r.pool.Exec(ctx, `
		INSERT INTO admin_users (username, password_hash)
		VALUES ($1, $2)
		ON CONFLICT (username) DO NOTHING`, u, passwordHash)
	if err != nil {
		return false, fmt.Errorf("bootstrap admin user: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// GetAdminUserByUsername looks up an Admin User by unique username.
func (r *AdminRepository) GetAdminUserByUsername(ctx context.Context, username string) (domain.AdminUser, error) {
	var u domain.AdminUser
	err := r.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, created_at, updated_at
		FROM admin_users
		WHERE username = $1`, strings.TrimSpace(username)).Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return domain.AdminUser{}, mapPGError(err)
	}
	return u, nil
}

// GetAdminUserByID looks up an Admin User by ID.
func (r *AdminRepository) GetAdminUserByID(ctx context.Context, id uuid.UUID) (domain.AdminUser, error) {
	var u domain.AdminUser
	err := r.pool.QueryRow(ctx, `
		SELECT id, username, password_hash, created_at, updated_at
		FROM admin_users
		WHERE id = $1`, id).Scan(
		&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt, &u.UpdatedAt,
	)
	if err != nil {
		return domain.AdminUser{}, mapPGError(err)
	}
	return u, nil
}

// ListTenants returns all Tenants ordered newest first.
func (r *AdminRepository) ListTenants(ctx context.Context) ([]domain.Tenant, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, total_quota_tokens, used_quota_tokens, tpm_limit,
		       max_single_request_tokens, status, created_at, updated_at
		FROM tenants
		ORDER BY created_at DESC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list tenants: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Tenant, 0)
	for rows.Next() {
		t, err := scanTenant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTenant returns one Tenant by ID.
func (r *AdminRepository) GetTenant(ctx context.Context, id uuid.UUID) (domain.Tenant, error) {
	row := r.pool.QueryRow(ctx, `
		SELECT id, name, total_quota_tokens, used_quota_tokens, tpm_limit,
		       max_single_request_tokens, status, created_at, updated_at
		FROM tenants
		WHERE id = $1`, id)
	t, err := scanTenant(row)
	if err != nil {
		return domain.Tenant{}, mapPGError(err)
	}
	return t, nil
}

// CreateTenant inserts a new Tenant after domain validation.
func (r *AdminRepository) CreateTenant(ctx context.Context, in CreateTenantInput) (domain.Tenant, error) {
	status := in.Status
	if status == "" {
		status = domain.TenantStatusActive
	}
	candidate := domain.Tenant{
		Name:                   strings.TrimSpace(in.Name),
		TotalQuotaTokens:       in.TotalQuotaTokens,
		TPMLimit:               in.TPMLimit,
		MaxSingleRequestTokens: in.MaxSingleRequestTokens,
		Status:                 status,
	}
	if err := candidate.Validate(); err != nil {
		return domain.Tenant{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	row := r.pool.QueryRow(ctx, `
		INSERT INTO tenants (name, total_quota_tokens, tpm_limit, max_single_request_tokens, status)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, name, total_quota_tokens, used_quota_tokens, tpm_limit,
		          max_single_request_tokens, status, created_at, updated_at`,
		candidate.Name, candidate.TotalQuotaTokens, candidate.TPMLimit, candidate.MaxSingleRequestTokens, string(candidate.Status),
	)
	t, err := scanTenant(row)
	if err != nil {
		return domain.Tenant{}, mapPGError(err)
	}
	return t, nil
}

// UpdateTenant applies partial PATCH updates to a Tenant inside a serializable row lock.
func (r *AdminRepository) UpdateTenant(ctx context.Context, id uuid.UUID, in UpdateTenantInput) (domain.Tenant, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Tenant{}, fmt.Errorf("begin update tenant tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cur, err := scanTenant(tx.QueryRow(ctx, `
		SELECT id, name, total_quota_tokens, used_quota_tokens, tpm_limit,
		       max_single_request_tokens, status, created_at, updated_at
		FROM tenants
		WHERE id = $1
		FOR UPDATE`, id))
	if err != nil {
		return domain.Tenant{}, mapPGError(err)
	}

	if in.Name != nil {
		cur.Name = strings.TrimSpace(*in.Name)
	}
	if in.TotalQuotaTokens.Set {
		if in.TotalQuotaTokens.Valid {
			v := in.TotalQuotaTokens.Value
			cur.TotalQuotaTokens = &v
		} else {
			cur.TotalQuotaTokens = nil
		}
	}
	if in.TPMLimit != nil {
		cur.TPMLimit = *in.TPMLimit
	}
	if in.MaxSingleRequestTokens != nil {
		cur.MaxSingleRequestTokens = *in.MaxSingleRequestTokens
	}
	if in.Status != nil {
		cur.Status = *in.Status
	}

	if err := cur.Validate(); err != nil {
		return domain.Tenant{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	updated, err := scanTenant(tx.QueryRow(ctx, `
		UPDATE tenants
		SET name = $2,
		    total_quota_tokens = $3,
		    tpm_limit = $4,
		    max_single_request_tokens = $5,
		    status = $6,
		    updated_at = now()
		WHERE id = $1
		RETURNING id, name, total_quota_tokens, used_quota_tokens, tpm_limit,
		          max_single_request_tokens, status, created_at, updated_at`,
		id, cur.Name, cur.TotalQuotaTokens, cur.TPMLimit, cur.MaxSingleRequestTokens, string(cur.Status),
	))
	if err != nil {
		return domain.Tenant{}, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Tenant{}, fmt.Errorf("commit update tenant tx: %w", err)
	}
	return updated, nil
}

// ListVirtualKeys returns Virtual Keys optionally filtered by tenantID.
func (r *AdminRepository) ListVirtualKeys(ctx context.Context, tenantID *uuid.UUID) ([]domain.VirtualKey, error) {
	query := `
		SELECT id, tenant_id, name, key_prefix, key_hash, allowed_models,
		       rpm_limit, status, expires_at, created_at, updated_at
		FROM virtual_keys`
	var args []any
	if tenantID != nil {
		query += ` WHERE tenant_id = $1`
		args = append(args, *tenantID)
	}
	query += ` ORDER BY created_at DESC, id ASC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list virtual_keys: %w", err)
	}
	defer rows.Close()

	out := make([]domain.VirtualKey, 0)
	for rows.Next() {
		vk, err := scanVirtualKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, vk)
	}
	return out, rows.Err()
}

// CreateVirtualKey persists a new pre-hashed Virtual Key.
func (r *AdminRepository) CreateVirtualKey(ctx context.Context, in CreateVirtualKeyInput) (domain.VirtualKey, error) {
	status := in.Status
	if status == "" {
		status = domain.VirtualKeyStatusActive
	}
	allowed := normalizeAllowedModels(in.AllowedModels)
	candidate := domain.VirtualKey{
		TenantID:      in.TenantID,
		Name:          strings.TrimSpace(in.Name),
		KeyPrefix:     strings.TrimSpace(in.KeyPrefix),
		KeyHash:       in.KeyHash,
		AllowedModels: allowed,
		RPMLimit:      in.RPMLimit,
		Status:        status,
		ExpiresAt:     in.ExpiresAt,
	}
	if err := candidate.Validate(); err != nil {
		return domain.VirtualKey{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	allowedJSON, err := json.Marshal(candidate.AllowedModels)
	if err != nil {
		return domain.VirtualKey{}, fmt.Errorf("encode allowed_models: %w", err)
	}

	vk, err := scanVirtualKey(r.pool.QueryRow(ctx, `
		INSERT INTO virtual_keys (tenant_id, name, key_prefix, key_hash, allowed_models, rpm_limit, status, expires_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8)
		RETURNING id, tenant_id, name, key_prefix, key_hash, allowed_models,
		          rpm_limit, status, expires_at, created_at, updated_at`,
		candidate.TenantID, candidate.Name, candidate.KeyPrefix, candidate.KeyHash,
		string(allowedJSON), candidate.RPMLimit, string(candidate.Status), candidate.ExpiresAt,
	))
	if err != nil {
		return domain.VirtualKey{}, mapPGError(err)
	}
	return vk, nil
}

// UpdateVirtualKey updates mutable Virtual Key fields, forbidding revival of revoked keys.
func (r *AdminRepository) UpdateVirtualKey(ctx context.Context, id uuid.UUID, in UpdateVirtualKeyInput) (domain.VirtualKey, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.VirtualKey{}, fmt.Errorf("begin update virtual_key tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cur, err := scanVirtualKey(tx.QueryRow(ctx, `
		SELECT id, tenant_id, name, key_prefix, key_hash, allowed_models,
		       rpm_limit, status, expires_at, created_at, updated_at
		FROM virtual_keys
		WHERE id = $1
		FOR UPDATE`, id))
	if err != nil {
		return domain.VirtualKey{}, mapPGError(err)
	}

	if in.Name != nil {
		cur.Name = strings.TrimSpace(*in.Name)
	}
	if in.AllowedModels != nil {
		cur.AllowedModels = normalizeAllowedModels(*in.AllowedModels)
	}
	if in.RPMLimit != nil {
		cur.RPMLimit = *in.RPMLimit
	}
	if in.Status != nil {
		if cur.Status == domain.VirtualKeyStatusRevoked && *in.Status != domain.VirtualKeyStatusRevoked {
			return domain.VirtualKey{}, fmt.Errorf("%w: revoked virtual key cannot be restored", ErrInvalidTransition)
		}
		cur.Status = *in.Status
	}
	if in.ExpiresAt.Set {
		if in.ExpiresAt.Valid {
			t := in.ExpiresAt.Value.UTC()
			cur.ExpiresAt = &t
		} else {
			cur.ExpiresAt = nil
		}
	}

	if err := cur.Validate(); err != nil {
		return domain.VirtualKey{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	allowedJSON, err := json.Marshal(cur.AllowedModels)
	if err != nil {
		return domain.VirtualKey{}, fmt.Errorf("encode allowed_models: %w", err)
	}

	updated, err := scanVirtualKey(tx.QueryRow(ctx, `
		UPDATE virtual_keys
		SET name = $2,
		    allowed_models = $3::jsonb,
		    rpm_limit = $4,
		    status = $5,
		    expires_at = $6,
		    updated_at = now()
		WHERE id = $1
		RETURNING id, tenant_id, name, key_prefix, key_hash, allowed_models,
		          rpm_limit, status, expires_at, created_at, updated_at`,
		id, cur.Name, string(allowedJSON), cur.RPMLimit, string(cur.Status), cur.ExpiresAt,
	))
	if err != nil {
		return domain.VirtualKey{}, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.VirtualKey{}, fmt.Errorf("commit update virtual_key tx: %w", err)
	}
	return updated, nil
}

// RevokeVirtualKey performs an irreversible soft-revocation (status='revoked') preserving Ledger Entry FKs.
func (r *AdminRepository) RevokeVirtualKey(ctx context.Context, id uuid.UUID) (domain.VirtualKey, error) {
	vk, err := scanVirtualKey(r.pool.QueryRow(ctx, `
		UPDATE virtual_keys
		SET status = 'revoked', updated_at = now()
		WHERE id = $1
		RETURNING id, tenant_id, name, key_prefix, key_hash, allowed_models,
		          rpm_limit, status, expires_at, created_at, updated_at`, id))
	if err != nil {
		return domain.VirtualKey{}, mapPGError(err)
	}
	return vk, nil
}

// ListModels returns all logical Models ordered by name.
func (r *AdminRepository) ListModels(ctx context.Context) ([]domain.Model, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, enabled, created_at, updated_at
		FROM models
		ORDER BY name ASC`)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Model, 0)
	for rows.Next() {
		var m domain.Model
		if err := rows.Scan(&m.ID, &m.Name, &m.Enabled, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan model: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateModel inserts a new logical Model.
func (r *AdminRepository) CreateModel(ctx context.Context, name string, enabled bool) (domain.Model, error) {
	m := domain.Model{Name: strings.TrimSpace(name), Enabled: enabled}
	if err := m.Validate(); err != nil {
		return domain.Model{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	err := r.pool.QueryRow(ctx, `
		INSERT INTO models (name, enabled)
		VALUES ($1, $2)
		RETURNING id, name, enabled, created_at, updated_at`,
		m.Name, m.Enabled,
	).Scan(&m.ID, &m.Name, &m.Enabled, &m.CreatedAt, &m.UpdatedAt)
	if err != nil {
		return domain.Model{}, mapPGError(err)
	}
	return m, nil
}

// UpdateModel applies partial updates to a logical Model.
func (r *AdminRepository) UpdateModel(ctx context.Context, id uuid.UUID, name *string, enabled *bool) (domain.Model, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Model{}, fmt.Errorf("begin update model tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var cur domain.Model
	if err := tx.QueryRow(ctx, `
		SELECT id, name, enabled, created_at, updated_at
		FROM models
		WHERE id = $1
		FOR UPDATE`, id).Scan(&cur.ID, &cur.Name, &cur.Enabled, &cur.CreatedAt, &cur.UpdatedAt); err != nil {
		return domain.Model{}, mapPGError(err)
	}
	if name != nil {
		cur.Name = strings.TrimSpace(*name)
	}
	if enabled != nil {
		cur.Enabled = *enabled
	}
	if err := cur.Validate(); err != nil {
		return domain.Model{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	var updated domain.Model
	if err := tx.QueryRow(ctx, `
		UPDATE models
		SET name = $2, enabled = $3, updated_at = now()
		WHERE id = $1
		RETURNING id, name, enabled, created_at, updated_at`,
		id, cur.Name, cur.Enabled,
	).Scan(&updated.ID, &updated.Name, &updated.Enabled, &updated.CreatedAt, &updated.UpdatedAt); err != nil {
		return domain.Model{}, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Model{}, fmt.Errorf("commit update model tx: %w", err)
	}
	return updated, nil
}

// ListChannels returns all Channels (only redacted masks, never decrypted keys).
func (r *AdminRepository) ListChannels(ctx context.Context) ([]domain.Channel, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, base_url, encrypted_api_key,
		       api_key_nonce, api_key_mask, enabled, created_at, updated_at
		FROM channels
		ORDER BY created_at DESC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Channel, 0)
	for rows.Next() {
		ch, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// GetChannel fetches a single Channel by ID.
func (r *AdminRepository) GetChannel(ctx context.Context, id uuid.UUID) (domain.Channel, error) {
	ch, err := scanChannel(r.pool.QueryRow(ctx, `
		SELECT id, name, base_url, encrypted_api_key,
		       api_key_nonce, api_key_mask, enabled, created_at, updated_at
		FROM channels
		WHERE id = $1`, id))
	if err != nil {
		return domain.Channel{}, mapPGError(err)
	}
	return ch, nil
}

// GetDecryptedChannel fetches a single Channel and decrypts its upstream api_key for control-plane probing.
func (r *AdminRepository) GetDecryptedChannel(ctx context.Context, id uuid.UUID) (ResolvedChannel, error) {
	ch, err := r.GetChannel(ctx, id)
	if err != nil {
		return ResolvedChannel{}, err
	}
	plainKey, err := r.cipher.Decrypt(ch.EncryptedAPIKey, ch.APIKeyNonce)
	if err != nil {
		return ResolvedChannel{}, fmt.Errorf("decrypt channel api key: %w", err)
	}
	return NewResolvedChannel(ch, plainKey), nil
}

// CreateChannel encrypts PlainAPIKey via AES-256-GCM and persists a new Channel.
func (r *AdminRepository) CreateChannel(ctx context.Context, in CreateChannelInput) (domain.Channel, error) {
	baseURL, err := validateChannelURL(in.BaseURL)
	if err != nil {
		return domain.Channel{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	enc, nonce, mask, err := r.cipher.Encrypt(strings.TrimSpace(in.PlainAPIKey))
	if err != nil {
		return domain.Channel{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	candidate := domain.Channel{
		Name:            strings.TrimSpace(in.Name),
		BaseURL:         baseURL,
		EncryptedAPIKey: enc,
		APIKeyNonce:     nonce,
		APIKeyMask:      mask,
		Enabled:         in.Enabled,
	}
	if err := candidate.Validate(); err != nil {
		return domain.Channel{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	ch, err := scanChannel(r.pool.QueryRow(ctx, `
		INSERT INTO channels (name, base_url, encrypted_api_key, api_key_nonce, api_key_mask, enabled)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, name, base_url, encrypted_api_key,
		          api_key_nonce, api_key_mask, enabled, created_at, updated_at`,
		candidate.Name, candidate.BaseURL,
		candidate.EncryptedAPIKey, candidate.APIKeyNonce, candidate.APIKeyMask, candidate.Enabled,
	))
	if err != nil {
		return domain.Channel{}, mapPGError(err)
	}
	return ch, nil
}

// UpdateChannel applies partial PATCH updates to a Channel, preserving existing encrypted keys when api_key is empty,
// and reports whether connectivity/credential fields changed so circuit breakers can reset.
func (r *AdminRepository) UpdateChannel(ctx context.Context, id uuid.UUID, in UpdateChannelInput) (domain.Channel, bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Channel{}, false, fmt.Errorf("begin update channel tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cur, err := scanChannel(tx.QueryRow(ctx, `
		SELECT id, name, base_url, encrypted_api_key,
		       api_key_nonce, api_key_mask, enabled, created_at, updated_at
		FROM channels
		WHERE id = $1
		FOR UPDATE`, id))
	if err != nil {
		return domain.Channel{}, false, mapPGError(err)
	}

	var resetCircuit bool
	if in.Name != nil {
		cur.Name = strings.TrimSpace(*in.Name)
	}
	if in.BaseURL != nil {
		normalized, err := validateChannelURL(*in.BaseURL)
		if err != nil {
			return domain.Channel{}, false, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		if normalized != cur.BaseURL {
			resetCircuit = true
		}
		cur.BaseURL = normalized
	}
	if in.PlainAPIKey != nil && strings.TrimSpace(*in.PlainAPIKey) != "" {
		enc, nonce, mask, err := r.cipher.Encrypt(strings.TrimSpace(*in.PlainAPIKey))
		if err != nil {
			return domain.Channel{}, false, fmt.Errorf("%w: %v", ErrInvalidInput, err)
		}
		cur.EncryptedAPIKey = enc
		cur.APIKeyNonce = nonce
		cur.APIKeyMask = mask
		resetCircuit = true
	}
	if in.Enabled != nil {
		if !cur.Enabled && *in.Enabled {
			resetCircuit = true
		}
		cur.Enabled = *in.Enabled
	}

	if err := cur.Validate(); err != nil {
		return domain.Channel{}, false, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	updated, err := scanChannel(tx.QueryRow(ctx, `
		UPDATE channels
		SET name = $2,
		    base_url = $3,
		    encrypted_api_key = $4,
		    api_key_nonce = $5,
		    api_key_mask = $6,
		    enabled = $7,
		    updated_at = now()
		WHERE id = $1
		RETURNING id, name, base_url, encrypted_api_key,
		          api_key_nonce, api_key_mask, enabled, created_at, updated_at`,
		id, cur.Name, cur.BaseURL,
		cur.EncryptedAPIKey, cur.APIKeyNonce, cur.APIKeyMask, cur.Enabled,
	))
	if err != nil {
		return domain.Channel{}, false, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Channel{}, false, fmt.Errorf("commit update channel tx: %w", err)
	}
	return updated, resetCircuit, nil
}

// ListRoutes returns Routes optionally filtered by modelID, ordered by priority ascending.
func (r *AdminRepository) ListRoutes(ctx context.Context, modelID *uuid.UUID) ([]domain.Route, error) {
	query := `
		SELECT id, model_id, channel_id, protocol_mode, priority, weight, upstream_model, enabled, created_at, updated_at
		FROM routes`
	var args []any
	if modelID != nil {
		query += ` WHERE model_id = $1`
		args = append(args, *modelID)
	}
	query += ` ORDER BY priority ASC, created_at ASC, id ASC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list routes: %w", err)
	}
	defer rows.Close()

	out := make([]domain.Route, 0)
	for rows.Next() {
		rt, err := scanRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rt)
	}
	return out, rows.Err()
}

// CreateRoute binds a Model to a Channel with protocol mode, priority, and weight.
func (r *AdminRepository) CreateRoute(ctx context.Context, in CreateRouteInput) (domain.Route, error) {
	candidate := domain.Route{
		ModelID:       in.ModelID,
		ChannelID:     in.ChannelID,
		ProtocolMode:  in.ProtocolMode,
		Priority:      in.Priority,
		Weight:        in.Weight,
		UpstreamModel: strings.TrimSpace(in.UpstreamModel),
		Enabled:       in.Enabled,
	}
	if err := candidate.Validate(); err != nil {
		return domain.Route{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	rt, err := scanRoute(r.pool.QueryRow(ctx, `
		INSERT INTO routes (model_id, channel_id, protocol_mode, priority, weight, upstream_model, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, model_id, channel_id, protocol_mode, priority, weight, upstream_model, enabled, created_at, updated_at`,
		candidate.ModelID, candidate.ChannelID, string(candidate.ProtocolMode), candidate.Priority, candidate.Weight, candidate.UpstreamModel, candidate.Enabled,
	))
	if err != nil {
		return domain.Route{}, mapPGError(err)
	}
	return rt, nil
}

// UpdateRoute updates protocol_mode, priority, weight, upstream_model, or enabled state of a Route.
func (r *AdminRepository) UpdateRoute(ctx context.Context, id uuid.UUID, in UpdateRouteInput) (domain.Route, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Route{}, fmt.Errorf("begin update route tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	cur, err := scanRoute(tx.QueryRow(ctx, `
		SELECT id, model_id, channel_id, protocol_mode, priority, weight, upstream_model, enabled, created_at, updated_at
		FROM routes
		WHERE id = $1
		FOR UPDATE`, id))
	if err != nil {
		return domain.Route{}, mapPGError(err)
	}

	if in.ProtocolMode != nil {
		cur.ProtocolMode = *in.ProtocolMode
	}
	if in.Priority != nil {
		cur.Priority = *in.Priority
	}
	if in.Weight != nil {
		cur.Weight = *in.Weight
	}
	if in.UpstreamModel != nil {
		cur.UpstreamModel = strings.TrimSpace(*in.UpstreamModel)
	}
	if in.Enabled != nil {
		cur.Enabled = *in.Enabled
	}
	if err := cur.Validate(); err != nil {
		return domain.Route{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}

	updated, err := scanRoute(tx.QueryRow(ctx, `
		UPDATE routes
		SET protocol_mode = $2, priority = $3, weight = $4, upstream_model = $5, enabled = $6, updated_at = now()
		WHERE id = $1
		RETURNING id, model_id, channel_id, protocol_mode, priority, weight, upstream_model, enabled, created_at, updated_at`,
		id, string(cur.ProtocolMode), cur.Priority, cur.Weight, cur.UpstreamModel, cur.Enabled,
	))
	if err != nil {
		return domain.Route{}, mapPGError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Route{}, fmt.Errorf("commit update route tx: %w", err)
	}
	return updated, nil
}

// ImportChannelModels atomically ensures logical Models exist and inserts Route bindings onto channelID,
// reusing existing Models by name and skipping already-bound (model_id, channel_id) Routes.
func (r *AdminRepository) ImportChannelModels(ctx context.Context, channelID uuid.UUID, items []ImportChannelModelItem) (ImportChannelModelsResult, error) {
	if channelID == uuid.Nil {
		return ImportChannelModelsResult{}, fmt.Errorf("%w: invalid channel_id", ErrInvalidInput)
	}
	if len(items) == 0 || len(items) > 500 {
		return ImportChannelModelsResult{}, fmt.Errorf("%w: items must contain 1..500 entries", ErrInvalidInput)
	}

	normalized := make([]ImportChannelModelItem, 0, len(items))
	seenNames := make(map[string]struct{}, len(items))
	for i, item := range items {
		modelName := strings.TrimSpace(item.ModelName)
		if modelName == "" {
			return ImportChannelModelsResult{}, fmt.Errorf("%w: items[%d].model_name must not be empty", ErrInvalidInput, i)
		}
		if _, dup := seenNames[modelName]; dup {
			return ImportChannelModelsResult{}, fmt.Errorf("%w: duplicate model_name %q in import batch", ErrInvalidInput, modelName)
		}
		seenNames[modelName] = struct{}{}

		if !item.ProtocolMode.Valid() {
			return ImportChannelModelsResult{}, fmt.Errorf("%w: items[%d].protocol_mode %q is invalid", ErrInvalidInput, i, item.ProtocolMode)
		}
		if item.Priority < 0 || item.Weight <= 0 {
			return ImportChannelModelsResult{}, fmt.Errorf("%w: items[%d] priority must be >= 0 and weight must be > 0", ErrInvalidInput, i)
		}

		upstreamModel := strings.TrimSpace(item.UpstreamModel)
		if upstreamModel == modelName {
			upstreamModel = ""
		}

		normalized = append(normalized, ImportChannelModelItem{
			ModelName:     modelName,
			UpstreamModel: upstreamModel,
			ProtocolMode:  item.ProtocolMode,
			Priority:      item.Priority,
			Weight:        item.Weight,
			Enabled:       item.Enabled,
		})
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ImportChannelModelsResult{}, fmt.Errorf("begin import channel models tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var chExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM channels WHERE id = $1)`, channelID).Scan(&chExists); err != nil {
		return ImportChannelModelsResult{}, mapPGError(err)
	}
	if !chExists {
		return ImportChannelModelsResult{}, ErrNotFound
	}

	res := ImportChannelModelsResult{
		ChannelID: channelID,
		Routes:    make([]domain.Route, 0, len(normalized)),
	}

	for _, item := range normalized {
		var model domain.Model
		err := tx.QueryRow(ctx, `
			INSERT INTO models (name, enabled)
			VALUES ($1, $2)
			ON CONFLICT (name) DO NOTHING
			RETURNING id, name, enabled, created_at, updated_at`,
			item.ModelName, item.Enabled,
		).Scan(&model.ID, &model.Name, &model.Enabled, &model.CreatedAt, &model.UpdatedAt)
		if err != nil {
			if !errors.Is(err, pgx.ErrNoRows) {
				return ImportChannelModelsResult{}, mapPGError(err)
			}
			if selErr := tx.QueryRow(ctx, `
				SELECT id, name, enabled, created_at, updated_at
				FROM models
				WHERE name = $1`,
				item.ModelName,
			).Scan(&model.ID, &model.Name, &model.Enabled, &model.CreatedAt, &model.UpdatedAt); selErr != nil {
				return ImportChannelModelsResult{}, mapPGError(selErr)
			}
			res.ReusedModels++
		} else {
			res.CreatedModels++
		}

		rt, err := scanRoute(tx.QueryRow(ctx, `
			INSERT INTO routes (model_id, channel_id, protocol_mode, priority, weight, upstream_model, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (model_id, channel_id) DO NOTHING
			RETURNING id, model_id, channel_id, protocol_mode, priority, weight, upstream_model, enabled, created_at, updated_at`,
			model.ID, channelID, string(item.ProtocolMode), item.Priority, item.Weight, item.UpstreamModel, item.Enabled,
		))
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				res.SkippedRoutes++
				continue
			}
			return ImportChannelModelsResult{}, mapPGError(err)
		}
		res.CreatedRoutes++
		res.Routes = append(res.Routes, rt)
	}

	if err := tx.Commit(ctx); err != nil {
		return ImportChannelModelsResult{}, fmt.Errorf("commit import channel models tx: %w", err)
	}
	return res, nil
}

// DeleteRoute permanently removes a Route rule (ledger_entries carries no foreign key to routes).
func (r *AdminRepository) DeleteRoute(ctx context.Context, id uuid.UUID) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM routes WHERE id = $1`, id)
	if err != nil {
		return mapPGError(err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListLedgerEntries queries paginated Ledger Entries joined with entity display names.
func (r *AdminRepository) ListLedgerEntries(ctx context.Context, f LedgerFilter) ([]LedgerRow, int64, error) {
	page := f.Page
	if page < 1 {
		page = 1
	}
	pageSize := f.PageSize
	if pageSize < 1 {
		pageSize = 20
	} else if pageSize > 100 {
		pageSize = 100
	}

	var conds []string
	var args []any
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if f.TenantID != nil {
		conds = append(conds, "l.tenant_id = "+addArg(*f.TenantID))
	}
	if f.VirtualKeyID != nil {
		conds = append(conds, "l.virtual_key_id = "+addArg(*f.VirtualKeyID))
	}
	if mq := strings.TrimSpace(f.ModelQuery); mq != "" {
		if mid, err := uuid.Parse(mq); err == nil {
			conds = append(conds, "l.model_id = "+addArg(mid))
		} else {
			p := addArg(mq)
			conds = append(conds, fmt.Sprintf("(m.name = %s OR l.upstream_model = %s)", p, p))
		}
	}
	if sq := strings.ToLower(strings.TrimSpace(f.StatusQuery)); sq != "" {
		switch sq {
		case "2xx":
			conds = append(conds, "l.http_status >= 200 AND l.http_status < 300")
		case "4xx":
			conds = append(conds, "l.http_status >= 400 AND l.http_status < 500")
		case "5xx":
			conds = append(conds, "l.http_status >= 500 AND l.http_status < 600")
		default:
			code, err := strconv.Atoi(sq)
			if err != nil || code < 100 || code > 599 {
				return nil, 0, fmt.Errorf("%w: invalid status filter %q", ErrInvalidInput, f.StatusQuery)
			}
			conds = append(conds, "l.http_status = "+addArg(code))
		}
	}
	if f.From != nil {
		conds = append(conds, "l.created_at >= "+addArg(*f.From))
	}
	if f.To != nil {
		conds = append(conds, "l.created_at <= "+addArg(*f.To))
	}

	whereClause := ""
	if len(conds) > 0 {
		whereClause = "WHERE " + strings.Join(conds, " AND ")
	}

	const joins = `
		FROM ledger_entries l
		LEFT JOIN tenants t ON t.id = l.tenant_id
		LEFT JOIN virtual_keys vk ON vk.id = l.virtual_key_id
		LEFT JOIN models m ON m.id = l.model_id
		LEFT JOIN channels c ON c.id = l.channel_id`

	var total int64
	if err := r.pool.QueryRow(ctx, "SELECT COUNT(*) "+joins+" "+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count ledger_entries: %w", err)
	}
	if total == 0 {
		return []LedgerRow{}, 0, nil
	}

	limitArg := addArg(pageSize)
	offsetArg := addArg((page - 1) * pageSize)

	rows, err := r.pool.Query(ctx, `
		SELECT l.id, l.request_id, l.tenant_id, l.virtual_key_id, l.model_id, l.channel_id,
		       l.endpoint, l.upstream_model, l.stream, l.input_tokens, l.output_tokens, l.total_tokens,
		       l.usage_estimated, l.http_status, l.ttft_ms, l.duration_ms, l.error_code, l.created_at,
		       COALESCE(t.name, ''), COALESCE(vk.name, ''), COALESCE(vk.key_prefix, ''),
		       COALESCE(m.name, ''), COALESCE(c.name, '')
		`+joins+` `+whereClause+`
		ORDER BY l.created_at DESC, l.id DESC
		LIMIT `+limitArg+` OFFSET `+offsetArg, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list ledger_entries: %w", err)
	}
	defer rows.Close()

	out := make([]LedgerRow, 0)
	for rows.Next() {
		var row LedgerRow
		if err := rows.Scan(
			&row.ID, &row.RequestID, &row.TenantID, &row.VirtualKeyID, &row.ModelID, &row.ChannelID,
			&row.Endpoint, &row.UpstreamModel, &row.Stream, &row.InputTokens, &row.OutputTokens, &row.TotalTokens,
			&row.UsageEstimated, &row.HTTPStatus, &row.TTFTMs, &row.DurationMs, &row.ErrorCode, &row.CreatedAt,
			&row.TenantName, &row.VirtualKeyName, &row.KeyPrefix, &row.ModelName, &row.ChannelName,
		); err != nil {
			return nil, 0, fmt.Errorf("scan ledger row: %w", err)
		}
		out = append(out, row)
	}
	return out, total, rows.Err()
}

// GetDashboardSummary computes summary metrics and zero-filled bucketed time-series over 1h, 24h, or 7d.
func (r *AdminRepository) GetDashboardSummary(ctx context.Context, window string) (DashboardAggregate, error) {
	var bucketInterval string
	var bucketCount int
	switch window {
	case "", "1h":
		window = "1h"
		bucketInterval = "5 minutes"
		bucketCount = 12
	case "24h":
		bucketInterval = "1 hour"
		bucketCount = 24
	case "7d":
		bucketInterval = "6 hours"
		bucketCount = 28
	default:
		return DashboardAggregate{}, fmt.Errorf("%w: unsupported window %q (expected 1h, 24h, or 7d)", ErrInvalidInput, window)
	}

	agg := DashboardAggregate{
		Window: window,
		Series: make([]DashboardSeriesPoint, 0, bucketCount),
	}

	err := r.pool.QueryRow(ctx, `
		WITH bounds AS (
			SELECT
				date_bin($1::interval, now(), TIMESTAMPTZ '1970-01-01 00:00:00Z') AS end_bucket,
				date_bin($1::interval, now(), TIMESTAMPTZ '1970-01-01 00:00:00Z') - (($2::int - 1) * $1::interval) AS start_bucket
		)
		SELECT
			COUNT(l.id)::bigint,
			COUNT(l.id) FILTER (WHERE l.http_status < 400)::bigint,
			COUNT(l.id) FILTER (WHERE l.http_status >= 400)::bigint,
			COALESCE(SUM(l.input_tokens), 0)::bigint,
			COALESCE(SUM(l.output_tokens), 0)::bigint,
			COALESCE(SUM(l.total_tokens), 0)::bigint,
			COALESCE(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY l.ttft_ms) FILTER (WHERE l.stream AND l.ttft_ms > 0), 0)::double precision,
			COALESCE(PERCENTILE_CONT(0.99) WITHIN GROUP (ORDER BY l.ttft_ms) FILTER (WHERE l.stream AND l.ttft_ms > 0), 0)::double precision,
			COALESCE(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY l.duration_ms), 0)::double precision,
			COALESCE(PERCENTILE_CONT(0.99) WITHIN GROUP (ORDER BY l.duration_ms), 0)::double precision
		FROM bounds b
		LEFT JOIN ledger_entries l ON l.created_at >= b.start_bucket`,
		bucketInterval, bucketCount,
	).Scan(
		&agg.Summary.TotalRequests,
		&agg.Summary.SuccessRequests,
		&agg.Summary.ErrorRequests,
		&agg.Summary.InputTokens,
		&agg.Summary.OutputTokens,
		&agg.Summary.TotalTokens,
		&agg.Summary.P95TTFTMs,
		&agg.Summary.P99TTFTMs,
		&agg.Summary.P95DurationMs,
		&agg.Summary.P99DurationMs,
	)
	if err != nil {
		return DashboardAggregate{}, fmt.Errorf("query dashboard summary: %w", err)
	}
	if agg.Summary.TotalRequests > 0 {
		agg.Summary.SuccessRate = float64(agg.Summary.SuccessRequests) / float64(agg.Summary.TotalRequests)
	}

	rows, err := r.pool.Query(ctx, `
		WITH bounds AS (
			SELECT
				date_bin($1::interval, now(), TIMESTAMPTZ '1970-01-01 00:00:00Z') AS end_bucket,
				date_bin($1::interval, now(), TIMESTAMPTZ '1970-01-01 00:00:00Z') - (($2::int - 1) * $1::interval) AS start_bucket
		),
		buckets AS (
			SELECT generate_series(start_bucket, end_bucket, $1::interval) AS bucket_start
			FROM bounds
		),
		scoped AS (
			SELECT
				date_bin($1::interval, l.created_at, TIMESTAMPTZ '1970-01-01 00:00:00Z') AS bucket_start,
				l.http_status,
				l.stream,
				l.ttft_ms,
				l.duration_ms,
				l.total_tokens
			FROM ledger_entries l, bounds b
			WHERE l.created_at >= b.start_bucket
		)
		SELECT
			b.bucket_start,
			COUNT(s.http_status)::bigint,
			COUNT(s.http_status) FILTER (WHERE s.http_status >= 400)::bigint,
			COALESCE(SUM(s.total_tokens), 0)::bigint,
			COALESCE(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY s.ttft_ms) FILTER (WHERE s.stream AND s.ttft_ms > 0), 0)::double precision,
			COALESCE(PERCENTILE_CONT(0.95) WITHIN GROUP (ORDER BY s.duration_ms), 0)::double precision
		FROM buckets b
		LEFT JOIN scoped s ON s.bucket_start = b.bucket_start
		GROUP BY b.bucket_start
		ORDER BY b.bucket_start ASC`,
		bucketInterval, bucketCount,
	)
	if err != nil {
		return DashboardAggregate{}, fmt.Errorf("query dashboard series: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var pt DashboardSeriesPoint
		if err := rows.Scan(&pt.BucketStart, &pt.Requests, &pt.Errors, &pt.TotalTokens, &pt.P95TTFTMs, &pt.P95DurationMs); err != nil {
			return DashboardAggregate{}, fmt.Errorf("scan dashboard series: %w", err)
		}
		agg.Series = append(agg.Series, pt)
	}
	if err := rows.Err(); err != nil {
		return DashboardAggregate{}, err
	}
	return agg, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTenant(row rowScanner) (domain.Tenant, error) {
	var t domain.Tenant
	var status string
	if err := row.Scan(
		&t.ID, &t.Name, &t.TotalQuotaTokens, &t.UsedQuotaTokens, &t.TPMLimit,
		&t.MaxSingleRequestTokens, &status, &t.CreatedAt, &t.UpdatedAt,
	); err != nil {
		return domain.Tenant{}, err
	}
	t.Status = domain.TenantStatus(status)
	return t, nil
}

func scanVirtualKey(row rowScanner) (domain.VirtualKey, error) {
	var vk domain.VirtualKey
	var allowedRaw []byte
	var status string
	if err := row.Scan(
		&vk.ID, &vk.TenantID, &vk.Name, &vk.KeyPrefix, &vk.KeyHash, &allowedRaw,
		&vk.RPMLimit, &status, &vk.ExpiresAt, &vk.CreatedAt, &vk.UpdatedAt,
	); err != nil {
		return domain.VirtualKey{}, err
	}
	if len(allowedRaw) > 0 {
		if err := json.Unmarshal(allowedRaw, &vk.AllowedModels); err != nil {
			return domain.VirtualKey{}, fmt.Errorf("decode virtual_key allowed_models: %w", err)
		}
	}
	if vk.AllowedModels == nil {
		vk.AllowedModels = []string{}
	}
	vk.Status = domain.VirtualKeyStatus(status)
	return vk, nil
}

func scanChannel(row rowScanner) (domain.Channel, error) {
	var c domain.Channel
	if err := row.Scan(
		&c.ID, &c.Name, &c.BaseURL, &c.EncryptedAPIKey,
		&c.APIKeyNonce, &c.APIKeyMask, &c.Enabled, &c.CreatedAt, &c.UpdatedAt,
	); err != nil {
		return domain.Channel{}, err
	}
	return c, nil
}

func scanRoute(row rowScanner) (domain.Route, error) {
	var rt domain.Route
	var mode string
	if err := row.Scan(
		&rt.ID, &rt.ModelID, &rt.ChannelID, &mode, &rt.Priority, &rt.Weight,
		&rt.UpstreamModel, &rt.Enabled, &rt.CreatedAt, &rt.UpdatedAt,
	); err != nil {
		return domain.Route{}, err
	}
	rt.ProtocolMode = domain.ProtocolMode(mode)
	return rt, nil
}

func normalizeAllowedModels(models []string) []string {
	out := make([]string, 0, len(models))
	seen := make(map[string]struct{}, len(models))
	for _, m := range models {
		trimmed := strings.TrimSpace(m)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func validateChannelURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("base_url must be a valid http or https URL")
	}
	return strings.TrimRight(trimmed, "/"), nil
}

func mapPGError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return fmt.Errorf("%w: %s", ErrConflict, pgErr.ConstraintName)
		case "23503":
			return fmt.Errorf("%w: %s", ErrInvalidReference, pgErr.ConstraintName)
		case "22P02", "23514":
			return fmt.Errorf("%w: %s", ErrInvalidInput, pgErr.Message)
		}
	}
	return err
}
