package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestTenantRemainingQuotaTokens(t *testing.T) {
	unlimited := Tenant{
		ID:                     uuid.New(),
		Name:                   "unlimited-team",
		TotalQuotaTokens:       nil,
		UsedQuotaTokens:        500,
		TPMLimit:               10000,
		MaxSingleRequestTokens: 4096,
		Status:                 TenantStatusActive,
	}
	if err := unlimited.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rem, limited := unlimited.RemainingQuotaTokens(); limited || rem != 0 {
		t.Fatalf("got (%d, %v), want (0, false)", rem, limited)
	}

	capTokens := int64(1000)
	capped := unlimited
	capped.TotalQuotaTokens = &capTokens
	capped.UsedQuotaTokens = 400
	if rem, limited := capped.RemainingQuotaTokens(); !limited || rem != 600 {
		t.Fatalf("got (%d, %v), want (600, true)", rem, limited)
	}

	capped.UsedQuotaTokens = 1200 // floor at 0 when overdrawn during fallback
	if rem, limited := capped.RemainingQuotaTokens(); !limited || rem != 0 {
		t.Fatalf("got (%d, %v), want (0, true)", rem, limited)
	}
}

func TestVirtualKeyUsabilityAndModels(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	past := now.Add(-time.Second)

	vk := VirtualKey{
		ID:            uuid.New(),
		TenantID:      uuid.New(),
		Name:          "dev-key",
		KeyPrefix:     "gw-vk-abcd...",
		KeyHash:       make([]byte, 32),
		AllowedModels: []string{"gpt-4o", "gpt-5"},
		RPMLimit:      60,
		Status:        VirtualKeyStatusActive,
		ExpiresAt:     &future,
	}
	if err := vk.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if !vk.IsUsable(now) {
		t.Fatal("expected active unexpired key to be usable")
	}
	if !vk.AllowsModel("gpt-4o") || vk.AllowsModel("claude-3") {
		t.Fatal("unexpected AllowsModel result")
	}

	vk.AllowedModels = []string{"*"}
	if !vk.AllowsModel("anything") {
		t.Fatal("wildcard key should allow any non-empty model")
	}

	vk.ExpiresAt = &past
	if vk.IsUsable(now) {
		t.Fatal("expired key must not be usable")
	}

	vk.ExpiresAt = nil
	vk.Status = VirtualKeyStatusRevoked
	if vk.IsUsable(now) {
		t.Fatal("revoked key must not be usable")
	}
}

func TestRouteProtocolCapabilitiesAndMapping(t *testing.T) {
	ch := Channel{
		ID:              uuid.New(),
		Name:            "openai-compat",
		BaseURL:         "https://api.example.com/v1",
		EncryptedAPIKey: []byte("cipher"),
		APIKeyNonce:     make([]byte, 12),
		APIKeyMask:      "sk-...1234",
		Enabled:         true,
	}
	if err := ch.Validate(); err != nil {
		t.Fatalf("Channel Validate failed: %v", err)
	}

	base := Route{
		ID:           uuid.New(),
		ModelID:      uuid.New(),
		ChannelID:    ch.ID,
		ProtocolMode: ProtocolChatCompletionsOnly,
		Priority:     0,
		Weight:       100,
		Enabled:      true,
	}
	if err := base.Validate(); err != nil {
		t.Fatalf("Route Validate failed: %v", err)
	}
	if !base.SupportsNativeEndpoint(EndpointChatCompletions) || base.SupportsNativeEndpoint(EndpointResponses) {
		t.Fatal("unexpected native support for chat_completions_only")
	}
	if !base.CanServeEndpoint(EndpointResponses) {
		t.Fatal("chat_completions_only route must serve /v1/responses via fallback translation")
	}

	respOnly := base
	respOnly.ProtocolMode = ProtocolResponsesOnly
	if respOnly.CanServeEndpoint(EndpointChatCompletions) || !respOnly.CanServeEndpoint(EndpointResponses) {
		t.Fatal("responses_only route should serve /v1/responses only")
	}

	dual := base
	dual.ProtocolMode = ProtocolDual
	if !dual.SupportsNativeEndpoint(EndpointChatCompletions) || !dual.SupportsNativeEndpoint(EndpointResponses) {
		t.Fatal("dual route should natively support both endpoints")
	}

	if got := base.EffectiveUpstreamModel("gpt-4o"); got != "gpt-4o" {
		t.Fatalf("EffectiveUpstreamModel = %q, want gpt-4o", got)
	}
	base.UpstreamModel = "gpt-4o-2024-11-20"
	if got := base.EffectiveUpstreamModel("gpt-4o"); got != "gpt-4o-2024-11-20" {
		t.Fatalf("EffectiveUpstreamModel = %q, want mapped model", got)
	}

	if got := BuildUpstreamEndpointURL("https://api.openai.com/v1/", EndpointModels); got != "https://api.openai.com/v1/models" {
		t.Fatalf("BuildUpstreamEndpointURL with /v1 = %q", got)
	}
	if got := BuildUpstreamEndpointURL("https://api.openai.com", EndpointModels); got != "https://api.openai.com/v1/models" {
		t.Fatalf("BuildUpstreamEndpointURL without /v1 = %q", got)
	}
}

func TestLedgerEntryAllowsNullableModelAndChannel(t *testing.T) {
	entry := LedgerEntry{
		ID:           uuid.New(),
		RequestID:    "req-123",
		TenantID:     uuid.New(),
		VirtualKeyID: uuid.New(),
		Endpoint:     EndpointResponses,
		HTTPStatus:   403,
		ErrorCode:    "model_not_allowed",
	}
	if err := entry.Validate(); err != nil {
		t.Fatalf("LedgerEntry Validate failed for pre-routing error: %v", err)
	}
}
