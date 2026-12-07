package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-gateway/internal/config"
	"github.com/nsxzhou/go-ai-gateway/internal/domain"
)

func TestOptionalNullableUnmarshalJSON(t *testing.T) {
	type patch struct {
		Quota OptionalNullable[int64] `json:"total_quota_tokens"`
	}

	var omitted patch
	if err := json.Unmarshal([]byte(`{}`), &omitted); err != nil {
		t.Fatalf("unmarshal omitted: %v", err)
	}
	if omitted.Quota.Set {
		t.Fatal("expected omitted field to have Set=false")
	}

	var nulled patch
	if err := json.Unmarshal([]byte(`{"total_quota_tokens":null}`), &nulled); err != nil {
		t.Fatalf("unmarshal null: %v", err)
	}
	if !nulled.Quota.Set || nulled.Quota.Valid {
		t.Fatalf("expected explicit null to have Set=true Valid=false, got %+v", nulled.Quota)
	}

	var valued patch
	if err := json.Unmarshal([]byte(`{"total_quota_tokens":5000}`), &valued); err != nil {
		t.Fatalf("unmarshal value: %v", err)
	}
	if !valued.Quota.Set || !valued.Quota.Valid || valued.Quota.Value != 5000 {
		t.Fatalf("expected valued field 5000, got %+v", valued.Quota)
	}
}

func TestAdminRepositoryPostgresCRUDAndAggregates(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_POSTGRES_DSN not set; skipping PostgreSQL AdminRepository integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("MigrateUp failed: %v", err)
	}
	pool, err := NewPostgresPool(ctx, config.PostgresConfig{DSN: dsn, MaxConns: 4, MinConns: 1})
	if err != nil {
		t.Fatalf("NewPostgresPool failed: %v", err)
	}
	defer pool.Close()

	var masterKey [32]byte
	for i := range masterKey {
		masterKey[i] = byte(i + 7)
	}
	cipher, err := NewChannelKeyCipher(masterKey)
	if err != nil {
		t.Fatalf("NewChannelKeyCipher: %v", err)
	}
	repo, err := NewAdminRepository(pool, cipher)
	if err != nil {
		t.Fatalf("NewAdminRepository: %v", err)
	}

	suffix := uuid.NewString()[:8]

	// 1. Admin user bootstrap (idempotent, never overwrites existing).
	created, err := repo.EnsureBootstrapAdmin(ctx, "admin-"+suffix, "$2a$10$hash1")
	if err != nil || !created {
		t.Fatalf("EnsureBootstrapAdmin create failed: created=%v err=%v", created, err)
	}
	createdAgain, err := repo.EnsureBootstrapAdmin(ctx, "admin-"+suffix, "$2a$10$hash2")
	if err != nil || createdAgain {
		t.Fatalf("EnsureBootstrapAdmin must not overwrite existing user: created=%v err=%v", createdAgain, err)
	}
	adminUser, err := repo.GetAdminUserByUsername(ctx, "admin-"+suffix)
	if err != nil || adminUser.PasswordHash != "$2a$10$hash1" {
		t.Fatalf("unexpected admin user: %+v err=%v", adminUser, err)
	}

	// 2. Tenant CRUD + triple-state total_quota_tokens null reset.
	capVal := int64(10000)
	tenant, err := repo.CreateTenant(ctx, CreateTenantInput{
		Name:                   "tenant-" + suffix,
		TotalQuotaTokens:       &capVal,
		TPMLimit:               5000,
		MaxSingleRequestTokens: 4096,
		Status:                 domain.TenantStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateTenant failed: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM ledger_entries WHERE tenant_id = $1`, tenant.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM virtual_keys WHERE tenant_id = $1`, tenant.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id = $1`, tenant.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM admin_users WHERE id = $1`, adminUser.ID)
	})

	updatedTenant, err := repo.UpdateTenant(ctx, tenant.ID, UpdateTenantInput{
		TotalQuotaTokens: OptionalNullable[int64]{Set: true, Valid: false},
	})
	if err != nil || updatedTenant.TotalQuotaTokens != nil {
		t.Fatalf("expected TotalQuotaTokens reset to nil, got %+v err=%v", updatedTenant.TotalQuotaTokens, err)
	}

	// 3. Virtual Key create, revoke, and block restoration.
	sum := sha256.Sum256([]byte("gw-vk-test-" + suffix))
	vk, err := repo.CreateVirtualKey(ctx, CreateVirtualKeyInput{
		TenantID:      tenant.ID,
		Name:          "vk-" + suffix,
		KeyPrefix:     "gw-vk-test...",
		KeyHash:       sum[:],
		AllowedModels: []string{"gpt-4o-" + suffix},
		RPMLimit:      60,
		Status:        domain.VirtualKeyStatusActive,
	})
	if err != nil {
		t.Fatalf("CreateVirtualKey failed: %v", err)
	}
	revoked, err := repo.RevokeVirtualKey(ctx, vk.ID)
	if err != nil || revoked.Status != domain.VirtualKeyStatusRevoked {
		t.Fatalf("RevokeVirtualKey failed: %+v err=%v", revoked, err)
	}
	activeStatus := domain.VirtualKeyStatusActive
	if _, err := repo.UpdateVirtualKey(ctx, vk.ID, UpdateVirtualKeyInput{Status: &activeStatus}); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition restoring revoked key, got %v", err)
	}

	// 4. Model, Channel (blank api_key preservation), and Route CRUD.
	model, err := repo.CreateModel(ctx, "gpt-4o-"+suffix, true)
	if err != nil {
		t.Fatalf("CreateModel failed: %v", err)
	}
	ch, err := repo.CreateChannel(ctx, CreateChannelInput{
		Name:        "ch-" + suffix,
		BaseURL:     "https://api.example.com/v1/",
		PlainAPIKey: "sk-original-1234567890",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("CreateChannel failed: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM models WHERE id = $1`, model.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM channels WHERE id = $1`, ch.ID)
	})

	decCh, err := repo.GetDecryptedChannel(ctx, ch.ID)
	if err != nil || decCh.APIKey() != "sk-original-1234567890" {
		t.Fatalf("GetDecryptedChannel failed: err=%v", err)
	}

	blank := "   "
	newName := "ch-renamed-" + suffix
	chUnchangedKey, resetNeeded, err := repo.UpdateChannel(ctx, ch.ID, UpdateChannelInput{
		Name:        &newName,
		PlainAPIKey: &blank,
	})
	if err != nil || resetNeeded || string(chUnchangedKey.EncryptedAPIKey) != string(ch.EncryptedAPIKey) {
		t.Fatalf("expected preserved encrypted key without circuit reset, reset=%v err=%v", resetNeeded, err)
	}

	rt, err := repo.CreateRoute(ctx, CreateRouteInput{
		ModelID:       model.ID,
		ChannelID:     ch.ID,
		ProtocolMode:  domain.ProtocolDual,
		Priority:      0,
		Weight:        100,
		UpstreamModel: "gpt-4o-upstream",
		Enabled:       true,
	})
	if err != nil {
		t.Fatalf("CreateRoute failed: %v", err)
	}

	// Transactional import: reuse existing model (skip existing route) + create a new aliased model/route.
	importedModelName := "alias-chat-" + suffix
	importRes, err := repo.ImportChannelModels(ctx, ch.ID, []ImportChannelModelItem{
		{
			ModelName:     model.Name,
			UpstreamModel: model.Name,
			ProtocolMode:  domain.ProtocolDual,
			Priority:      0,
			Weight:        100,
			Enabled:       true,
		},
		{
			ModelName:     importedModelName,
			UpstreamModel: "deepseek-chat",
			ProtocolMode:  domain.ProtocolChatCompletionsOnly,
			Priority:      1,
			Weight:        50,
			Enabled:       true,
		},
	})
	if err != nil {
		t.Fatalf("ImportChannelModels failed: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM models WHERE name = $1`, importedModelName)
	})
	if importRes.CreatedModels != 1 || importRes.ReusedModels != 1 || importRes.CreatedRoutes != 1 || importRes.SkippedRoutes != 1 {
		t.Fatalf("unexpected ImportChannelModels summary: %+v", importRes)
	}

	// 5. Ledger + Dashboard summary query verification.
	_, err = pool.Exec(ctx, `
		INSERT INTO ledger_entries (
			request_id, tenant_id, virtual_key_id, model_id, channel_id,
			endpoint, upstream_model, stream, input_tokens, output_tokens, total_tokens,
			usage_estimated, http_status, ttft_ms, duration_ms, error_code
		) VALUES ($1, $2, $3, $4, $5, '/v1/chat/completions', 'gpt-4o-upstream', true, 10, 20, 30, false, 200, 120, 450, '')`,
		"req-admin-test-"+suffix, tenant.ID, vk.ID, model.ID, ch.ID,
	)
	if err != nil {
		t.Fatalf("insert test ledger entry failed: %v", err)
	}

	rows, total, err := repo.ListLedgerEntries(ctx, LedgerFilter{
		TenantID:    &tenant.ID,
		ModelQuery:  model.Name,
		StatusQuery: "2xx",
		Page:        1,
		PageSize:    20,
	})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ChannelName != newName || rows[0].ModelName != model.Name {
		t.Fatalf("unexpected ledger query result: total=%d rows=%+v err=%v", total, rows, err)
	}

	agg, err := repo.GetDashboardSummary(ctx, "1h")
	if err != nil || len(agg.Series) != 12 || agg.Summary.TotalRequests < 1 {
		t.Fatalf("unexpected dashboard summary: agg=%+v err=%v", agg, err)
	}

	if err := repo.DeleteRoute(ctx, rt.ID); err != nil {
		t.Fatalf("DeleteRoute failed: %v", err)
	}
}
