package admin

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-gateway/internal/store"
)

// Repository abstracts control-plane PostgreSQL persistence for Handler testability.
type Repository interface {
	GetAdminUserByUsername(ctx context.Context, username string) (domain.AdminUser, error)

	ListTenants(ctx context.Context) ([]domain.Tenant, error)
	CreateTenant(ctx context.Context, in store.CreateTenantInput) (domain.Tenant, error)
	UpdateTenant(ctx context.Context, id uuid.UUID, in store.UpdateTenantInput) (domain.Tenant, error)

	ListVirtualKeys(ctx context.Context, tenantID *uuid.UUID) ([]domain.VirtualKey, error)
	CreateVirtualKey(ctx context.Context, in store.CreateVirtualKeyInput) (domain.VirtualKey, error)
	UpdateVirtualKey(ctx context.Context, id uuid.UUID, in store.UpdateVirtualKeyInput) (domain.VirtualKey, error)
	RevokeVirtualKey(ctx context.Context, id uuid.UUID) (domain.VirtualKey, error)

	ListModels(ctx context.Context) ([]domain.Model, error)
	CreateModel(ctx context.Context, name string, enabled bool) (domain.Model, error)
	UpdateModel(ctx context.Context, id uuid.UUID, name *string, enabled *bool) (domain.Model, error)

	ListChannels(ctx context.Context) ([]domain.Channel, error)
	GetChannel(ctx context.Context, id uuid.UUID) (domain.Channel, error)
	GetDecryptedChannel(ctx context.Context, id uuid.UUID) (store.ResolvedChannel, error)
	CreateChannel(ctx context.Context, in store.CreateChannelInput) (domain.Channel, error)
	UpdateChannel(ctx context.Context, id uuid.UUID, in store.UpdateChannelInput) (domain.Channel, bool, error)

	ListRoutes(ctx context.Context, modelID *uuid.UUID) ([]domain.Route, error)
	CreateRoute(ctx context.Context, in store.CreateRouteInput) (domain.Route, error)
	UpdateRoute(ctx context.Context, id uuid.UUID, in store.UpdateRouteInput) (domain.Route, error)
	DeleteRoute(ctx context.Context, id uuid.UUID) error
	ImportChannelModels(ctx context.Context, channelID uuid.UUID, items []store.ImportChannelModelItem) (store.ImportChannelModelsResult, error)

	ListLedgerEntries(ctx context.Context, f store.LedgerFilter) ([]store.LedgerRow, int64, error)
	GetDashboardSummary(ctx context.Context, window string) (store.DashboardAggregate, error)
}

// ConfigSynchronizer refreshes local snapshots and broadcasts cluster reload/reset notifications after writes.
type ConfigSynchronizer interface {
	SyncAfterMutation(ctx context.Context, reason string, resetChannelID *uuid.UUID)
}

// CircuitController exposes read-only circuit breaker snapshots (reset flows through ConfigSynchronizer).
type CircuitController interface {
	CircuitSnapshots() map[uuid.UUID]relay.ChannelCircuitSnapshot
	ChannelCircuit(channelID uuid.UUID) relay.ChannelCircuitSnapshot
}

// Envelope wraps single-resource success responses.
type Envelope[T any] struct {
	Data T `json:"data"`
}

// PaginationMeta carries pagination totals for list endpoints.
type PaginationMeta struct {
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
}

// PaginatedEnvelope wraps paged list responses.
type PaginatedEnvelope[T any] struct {
	Data []T            `json:"data"`
	Meta PaginationMeta `json:"meta"`
}

// ErrorDetail carries a machine-readable code and message.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorEnvelope wraps control-plane errors.
type ErrorEnvelope struct {
	Error ErrorDetail `json:"error"`
}

// TenantDTO represents Tenant fields exposed via /admin/v1/tenants.
type TenantDTO struct {
	ID                     uuid.UUID           `json:"id"`
	Name                   string              `json:"name"`
	TotalQuotaTokens       *int64              `json:"total_quota_tokens"`
	UsedQuotaTokens        int64               `json:"used_quota_tokens"`
	TPMLimit               int64               `json:"tpm_limit"`
	MaxSingleRequestTokens int32               `json:"max_single_request_tokens"`
	Status                 domain.TenantStatus `json:"status"`
	CreatedAt              time.Time           `json:"created_at"`
	UpdatedAt              time.Time           `json:"updated_at"`
}

// VirtualKeyDTO represents sanitized VirtualKey fields (never key_hash).
type VirtualKeyDTO struct {
	ID            uuid.UUID               `json:"id"`
	TenantID      uuid.UUID               `json:"tenant_id"`
	Name          string                  `json:"name"`
	KeyPrefix     string                  `json:"key_prefix"`
	AllowedModels []string                `json:"allowed_models"`
	RPMLimit      int32                   `json:"rpm_limit"`
	Status        domain.VirtualKeyStatus `json:"status"`
	ExpiresAt     *time.Time              `json:"expires_at"`
	CreatedAt     time.Time               `json:"created_at"`
	UpdatedAt     time.Time               `json:"updated_at"`
}

// CreatedVirtualKeyDTO returns the one-time plaintext secret_key alongside VirtualKeyDTO.
type CreatedVirtualKeyDTO struct {
	VirtualKeyDTO
	SecretKey string `json:"secret_key"`
}

// ModelDTO represents Model fields exposed via /admin/v1/models.
type ModelDTO struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ChannelDTO represents masked Channel configuration plus live in-memory circuit state.
type ChannelDTO struct {
	ID                  uuid.UUID          `json:"id"`
	Name                string             `json:"name"`
	BaseURL             string             `json:"base_url"`
	APIKeyMask          string             `json:"api_key_mask"`
	Enabled             bool               `json:"enabled"`
	CircuitState        relay.CircuitState `json:"circuit_state"`
	ConsecutiveFailures int                `json:"consecutive_failures"`
	OpenUntil           *time.Time         `json:"open_until"`
	CreatedAt           time.Time          `json:"created_at"`
	UpdatedAt           time.Time          `json:"updated_at"`
}

// RouteDTO represents Route bindings exposed via /admin/v1/routes.
type RouteDTO struct {
	ID            uuid.UUID           `json:"id"`
	ModelID       uuid.UUID           `json:"model_id"`
	ChannelID     uuid.UUID           `json:"channel_id"`
	ProtocolMode  domain.ProtocolMode `json:"protocol_mode"`
	Priority      int32               `json:"priority"`
	Weight        int32               `json:"weight"`
	UpstreamModel string              `json:"upstream_model"`
	Enabled       bool                `json:"enabled"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
}

// UpstreamModelDTO represents one model entry discovered from an upstream /v1/models endpoint.
type UpstreamModelDTO struct {
	ID      string `json:"id"`
	OwnedBy string `json:"owned_by"`
	Created int64  `json:"created"`
}

// UpstreamModelsResultDTO wraps the normalized upstream models discovered for a Channel.
type UpstreamModelsResultDTO struct {
	ChannelID uuid.UUID          `json:"channel_id"`
	Models    []UpstreamModelDTO `json:"models"`
}

// ImportChannelModelsResultDTO summarizes transactional Model+Route batch import for a Channel.
type ImportChannelModelsResultDTO struct {
	ChannelID     uuid.UUID  `json:"channel_id"`
	CreatedModels int        `json:"created_models"`
	ReusedModels  int        `json:"reused_models"`
	CreatedRoutes int        `json:"created_routes"`
	SkippedRoutes int        `json:"skipped_routes"`
	Routes        []RouteDTO `json:"routes"`
}

// LedgerRowDTO exposes a Ledger Entry enriched with joined display names.
type LedgerRowDTO struct {
	ID             uuid.UUID  `json:"id"`
	RequestID      string     `json:"request_id"`
	TenantID       uuid.UUID  `json:"tenant_id"`
	TenantName     string     `json:"tenant_name"`
	VirtualKeyID   uuid.UUID  `json:"virtual_key_id"`
	VirtualKeyName string     `json:"virtual_key_name"`
	KeyPrefix      string     `json:"key_prefix"`
	ModelID        *uuid.UUID `json:"model_id"`
	ModelName      string     `json:"model_name"`
	ChannelID      *uuid.UUID `json:"channel_id"`
	ChannelName    string     `json:"channel_name"`
	Endpoint       string     `json:"endpoint"`
	UpstreamModel  string     `json:"upstream_model"`
	Stream         bool       `json:"stream"`
	InputTokens    int32      `json:"input_tokens"`
	OutputTokens   int32      `json:"output_tokens"`
	TotalTokens    int32      `json:"total_tokens"`
	UsageEstimated bool       `json:"usage_estimated"`
	HTTPStatus     int32      `json:"http_status"`
	TTFTMs         int32      `json:"ttft_ms"`
	DurationMs     int32      `json:"duration_ms"`
	ErrorCode      string     `json:"error_code"`
	CreatedAt      time.Time  `json:"created_at"`
}

// DashboardSummaryDTO is the full payload for GET /admin/v1/dashboard/summary.
type DashboardSummaryDTO struct {
	Window   string                        `json:"window"`
	Summary  store.DashboardSummaryMetrics `json:"summary"`
	Series   []store.DashboardSeriesPoint  `json:"series"`
	Channels []ChannelDTO                  `json:"channels"`
}
