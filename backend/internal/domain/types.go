package domain

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	EndpointChatCompletions = "/v1/chat/completions"
	EndpointResponses       = "/v1/responses"
	EndpointModels          = "/v1/models"
)

// BuildUpstreamEndpointURL resolves baseURL + endpoint while avoiding duplicate /v1 prefixes.
func BuildUpstreamEndpointURL(baseURL, endpoint string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(trimmed, "/v1") && strings.HasPrefix(endpoint, "/v1/") {
		return trimmed + strings.TrimPrefix(endpoint, "/v1")
	}
	return trimmed + endpoint
}

// TenantStatus represents the lifecycle state of a Tenant.
type TenantStatus string

const (
	TenantStatusActive   TenantStatus = "active"
	TenantStatusDisabled TenantStatus = "disabled"
)

// Valid reports whether s is a recognized TenantStatus.
func (s TenantStatus) Valid() bool {
	return s == TenantStatusActive || s == TenantStatusDisabled
}

// Tenant owns a shared Quota pool and one or more Virtual Keys.
// TotalQuotaTokens == nil indicates an unlimited long-term token budget (still subject to TPMLimit).
type Tenant struct {
	ID                     uuid.UUID
	Name                   string
	TotalQuotaTokens       *int64
	UsedQuotaTokens        int64
	TPMLimit               int64
	MaxSingleRequestTokens int32
	Status                 TenantStatus
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

// RemainingQuotaTokens returns the remaining long-term token quota and whether a finite cap is configured.
func (t Tenant) RemainingQuotaTokens() (remaining int64, limited bool) {
	if t.TotalQuotaTokens == nil {
		return 0, false
	}
	rem := *t.TotalQuotaTokens - t.UsedQuotaTokens
	if rem < 0 {
		return 0, true
	}
	return rem, true
}

// Validate checks domain invariants for Tenant.
func (t Tenant) Validate() error {
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("tenant: %w", ErrEmptyName)
	}
	if t.TotalQuotaTokens != nil && *t.TotalQuotaTokens < 0 {
		return fmt.Errorf("tenant total_quota_tokens: %w", ErrInvalidTenantQuota)
	}
	if t.UsedQuotaTokens < 0 || t.TPMLimit < 0 || t.MaxSingleRequestTokens <= 0 {
		return fmt.Errorf("tenant limits: %w", ErrInvalidTenantQuota)
	}
	if !t.Status.Valid() {
		return fmt.Errorf("tenant status %q: %w", t.Status, ErrInvalidStatus)
	}
	return nil
}

// VirtualKeyStatus represents the lifecycle state of a Virtual Key.
// Revoked keys are soft-deleted to preserve immutable Ledger Entry references.
type VirtualKeyStatus string

const (
	VirtualKeyStatusActive   VirtualKeyStatus = "active"
	VirtualKeyStatusDisabled VirtualKeyStatus = "disabled"
	VirtualKeyStatusRevoked  VirtualKeyStatus = "revoked"
)

// Valid reports whether s is a recognized VirtualKeyStatus.
func (s VirtualKeyStatus) Valid() bool {
	return s == VirtualKeyStatusActive || s == VirtualKeyStatusDisabled || s == VirtualKeyStatusRevoked
}

// VirtualKey is an inbound credential belonging to a single Tenant.
type VirtualKey struct {
	ID            uuid.UUID
	TenantID      uuid.UUID
	Name          string
	KeyPrefix     string
	KeyHash       []byte
	AllowedModels []string
	RPMLimit      int32
	Status        VirtualKeyStatus
	ExpiresAt     *time.Time
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// IsUsable reports whether the Virtual Key is active and unexpired at now.
func (k VirtualKey) IsUsable(now time.Time) bool {
	if k.Status != VirtualKeyStatusActive {
		return false
	}
	if k.ExpiresAt != nil && !now.Before(*k.ExpiresAt) {
		return false
	}
	return true
}

// AllowsModel reports whether the Virtual Key grants access to logical modelName.
func (k VirtualKey) AllowsModel(modelName string) bool {
	if strings.TrimSpace(modelName) == "" {
		return false
	}
	return slices.Contains(k.AllowedModels, "*") || slices.Contains(k.AllowedModels, modelName)
}

// Validate checks domain invariants for VirtualKey.
func (k VirtualKey) Validate() error {
	if k.TenantID == uuid.Nil {
		return fmt.Errorf("virtual_key tenant_id: %w", ErrInvalidVirtualKey)
	}
	if strings.TrimSpace(k.Name) == "" || strings.TrimSpace(k.KeyPrefix) == "" {
		return fmt.Errorf("virtual_key name/prefix: %w", ErrInvalidVirtualKey)
	}
	if len(k.KeyHash) != 32 {
		return fmt.Errorf("virtual_key key_hash length=%d: %w", len(k.KeyHash), ErrInvalidVirtualKey)
	}
	if k.RPMLimit < 0 {
		return fmt.Errorf("virtual_key rpm_limit: %w", ErrInvalidVirtualKey)
	}
	if !k.Status.Valid() {
		return fmt.Errorf("virtual_key status %q: %w", k.Status, ErrInvalidStatus)
	}
	return nil
}

// Model is a logical model identifier exposed to clients and dispatched via Routes.
type Model struct {
	ID        uuid.UUID
	Name      string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Validate checks domain invariants for Model.
func (m Model) Validate() error {
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("model: %w", ErrEmptyName)
	}
	return nil
}

// ProtocolMode defines which OpenAI endpoints a Route's upstream target supports natively.
type ProtocolMode string

const (
	ProtocolChatCompletionsOnly ProtocolMode = "chat_completions_only"
	ProtocolResponsesOnly       ProtocolMode = "responses_only"
	ProtocolDual                ProtocolMode = "dual"
)

// Valid reports whether p is a recognized ProtocolMode.
func (p ProtocolMode) Valid() bool {
	return p == ProtocolChatCompletionsOnly || p == ProtocolResponsesOnly || p == ProtocolDual
}

// Channel represents an upstream model service entry with encrypted credentials.
type Channel struct {
	ID              uuid.UUID
	Name            string
	BaseURL         string
	EncryptedAPIKey []byte
	APIKeyNonce     []byte
	APIKeyMask      string
	Enabled         bool
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Validate checks domain invariants for Channel.
func (c Channel) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("channel: %w", ErrEmptyName)
	}
	u, err := url.Parse(strings.TrimSpace(c.BaseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("channel base_url: %w", ErrInvalidChannel)
	}
	if len(c.EncryptedAPIKey) == 0 || len(c.APIKeyNonce) != 12 || strings.TrimSpace(c.APIKeyMask) == "" {
		return fmt.Errorf("channel credentials: %w", ErrInvalidChannel)
	}
	return nil
}

// Route binds a logical Model to an upstream Channel with protocol mode, priority, weight, and optional model mapping.
type Route struct {
	ID            uuid.UUID
	ModelID       uuid.UUID
	ChannelID     uuid.UUID
	ProtocolMode  ProtocolMode
	Priority      int32
	Weight        int32
	UpstreamModel string
	Enabled       bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// SupportsNativeEndpoint reports whether the Route's upstream target natively accepts endpoint.
func (r Route) SupportsNativeEndpoint(endpoint string) bool {
	switch endpoint {
	case EndpointChatCompletions:
		return r.ProtocolMode == ProtocolChatCompletionsOnly || r.ProtocolMode == ProtocolDual
	case EndpointResponses:
		return r.ProtocolMode == ProtocolResponsesOnly || r.ProtocolMode == ProtocolDual
	default:
		return false
	}
}

// CanServeEndpoint reports whether the gateway can dispatch endpoint via this Route
// either natively or via Responses -> Chat Completions fallback translation.
func (r Route) CanServeEndpoint(endpoint string) bool {
	if r.SupportsNativeEndpoint(endpoint) {
		return true
	}
	return endpoint == EndpointResponses && r.ProtocolMode == ProtocolChatCompletionsOnly
}

// EffectiveUpstreamModel returns UpstreamModel when set, falling back to logicalModelName.
func (r Route) EffectiveUpstreamModel(logicalModelName string) string {
	if m := strings.TrimSpace(r.UpstreamModel); m != "" {
		return m
	}
	return logicalModelName
}

// Validate checks domain invariants for Route.
func (r Route) Validate() error {
	if r.ModelID == uuid.Nil || r.ChannelID == uuid.Nil {
		return fmt.Errorf("route model_id/channel_id: %w", ErrInvalidRoute)
	}
	if !r.ProtocolMode.Valid() {
		return fmt.Errorf("route protocol_mode %q: %w", r.ProtocolMode, ErrInvalidProtocolMode)
	}
	if r.Priority < 0 || r.Weight <= 0 {
		return fmt.Errorf("route priority/weight: %w", ErrInvalidRoute)
	}
	return nil
}

// LedgerEntry is an immutable audit record of one settled or failed inference request.
// Prompt and completion payloads are intentionally excluded.
type LedgerEntry struct {
	ID             uuid.UUID
	RequestID      string
	TenantID       uuid.UUID
	VirtualKeyID   uuid.UUID
	ModelID        *uuid.UUID
	ChannelID      *uuid.UUID
	Endpoint       string
	UpstreamModel  string
	Stream         bool
	InputTokens    int32
	OutputTokens   int32
	TotalTokens    int32
	UsageEstimated bool
	HTTPStatus     int32
	TTFTMs         int32
	DurationMs     int32
	ErrorCode      string
	CreatedAt      time.Time
}

// Validate checks domain invariants for LedgerEntry.
func (e LedgerEntry) Validate() error {
	if strings.TrimSpace(e.RequestID) == "" {
		return fmt.Errorf("ledger_entry request_id: %w", ErrInvalidLedgerEntry)
	}
	if e.TenantID == uuid.Nil || e.VirtualKeyID == uuid.Nil {
		return fmt.Errorf("ledger_entry tenant_id/virtual_key_id: %w", ErrInvalidLedgerEntry)
	}
	if strings.TrimSpace(e.Endpoint) == "" || e.HTTPStatus < 100 {
		return fmt.Errorf("ledger_entry endpoint/http_status: %w", ErrInvalidLedgerEntry)
	}
	if e.InputTokens < 0 || e.OutputTokens < 0 || e.TotalTokens < 0 || e.TTFTMs < 0 || e.DurationMs < 0 {
		return fmt.Errorf("ledger_entry negative metrics: %w", ErrInvalidLedgerEntry)
	}
	return nil
}

// AdminUser represents the control-plane administrator identity.
type AdminUser struct {
	ID           uuid.UUID
	Username     string
	PasswordHash string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// Validate checks domain invariants for AdminUser.
func (u AdminUser) Validate() error {
	if strings.TrimSpace(u.Username) == "" || strings.TrimSpace(u.PasswordHash) == "" {
		return fmt.Errorf("admin_user: %w", ErrInvalidAdminUser)
	}
	return nil
}
