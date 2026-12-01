package ledger

import (
	"bytes"
	"context"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

func TestPostgresLedgerBatchIdempotencyAndTenantQuotaAccumulation(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_POSTGRES_DSN not set; skipping PostgreSQL ledger integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	adminPool, err := store.NewPostgresPool(ctx, config.PostgresConfig{DSN: dsn, MaxConns: 2, MinConns: 1})
	if err != nil {
		t.Fatalf("NewPostgresPool (admin) failed: %v", err)
	}
	defer adminPool.Close()

	// Isolate from internal/store's concurrent MigrateDown/DownTo(0) tests by using an ephemeral schema.
	schemaName := "ledger_it_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatalf("create ephemeral schema %q failed: %v", schemaName, err)
	}
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_, _ = adminPool.Exec(cleanCtx, "DROP SCHEMA IF EXISTS "+schemaName+" CASCADE")
	})

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse dsn failed: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schemaName+",public")
	u.RawQuery = q.Encode()
	schemaDSN := u.String()

	if _, err := store.MigrateUp(ctx, schemaDSN); err != nil {
		t.Fatalf("MigrateUp on isolated schema failed: %v", err)
	}

	pool, err := store.NewPostgresPool(ctx, config.PostgresConfig{DSN: schemaDSN, MaxConns: 5, MinConns: 1})
	if err != nil {
		t.Fatalf("NewPostgresPool failed: %v", err)
	}
	defer pool.Close()

	tenantID := uuid.New()
	vkeyID := uuid.New()
	modelID := uuid.New()
	channelID := uuid.New()

	_, err = pool.Exec(ctx, `
		INSERT INTO tenants (id, name, total_quota_tokens, used_quota_tokens, tpm_limit, max_single_request_tokens, status)
		VALUES ($1, $2, 100000, 100, 50000, 8192, 'active')`,
		tenantID, "ledger-test-"+tenantID.String()[:8],
	)
	if err != nil {
		t.Fatalf("seed tenant failed: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO virtual_keys (id, tenant_id, name, key_prefix, key_hash, allowed_models, rpm_limit, status)
		VALUES ($1, $2, 'test-key', 'gw-vk-test', decode('000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f', 'hex'), '["*"]'::jsonb, 0, 'active')`,
		vkeyID, tenantID,
	)
	if err != nil {
		t.Fatalf("seed virtual_key failed: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO models (id, name, enabled) VALUES ($1, $2, true)`, modelID, "gpt-ledger-"+modelID.String()[:8])
	if err != nil {
		t.Fatalf("seed model failed: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO channels (id, name, base_url, protocol_mode, encrypted_api_key, api_key_nonce, api_key_mask, enabled)
		VALUES ($1, $2, 'https://mock.local/v1', 'dual', '\x01'::bytea, decode('000102030405060708090a0b', 'hex'), 'sk-...test', true)`,
		channelID, "ch-ledger-"+channelID.String()[:8],
	)
	if err != nil {
		t.Fatalf("seed channel failed: %v", err)
	}

	var logBuf bytes.Buffer
	testLogger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	w, err := NewWorker(pool, config.LedgerConfig{
		QueueSize:     64,
		BatchSize:     10,
		FlushInterval: 20 * time.Millisecond,
	}, testLogger)
	if err != nil {
		t.Fatalf("NewWorker failed: %v", err)
	}
	t.Cleanup(func() {
		if t.Failed() && logBuf.Len() > 0 {
			t.Logf("worker logs:\n%s", logBuf.String())
		}
	})
	w.Start()

	req1 := "req-1-" + uuid.NewString()
	req2 := "req-2-" + uuid.NewString()
	req3 := "req-3-" + uuid.NewString()

	// Entry 1: valid inference (250 tokens)
	w.Record(ctx, domain.LedgerEntry{
		RequestID:      req1,
		TenantID:       tenantID,
		VirtualKeyID:   vkeyID,
		ModelID:        &modelID,
		ChannelID:      &channelID,
		Endpoint:       domain.EndpointChatCompletions,
		UpstreamModel:  "gpt-4o",
		Stream:         true,
		InputTokens:    100,
		OutputTokens:   150,
		TotalTokens:    250,
		UsageEstimated: false,
		HTTPStatus:     200,
		TTFTMs:         45,
		DurationMs:     320,
		CreatedAt:      time.Now().UTC(),
	})
	// Entry 2: duplicate req1 in same batch (must be ignored by ON CONFLICT DO NOTHING without double-adding quota!)
	w.Record(ctx, domain.LedgerEntry{
		RequestID:    req1,
		TenantID:     tenantID,
		VirtualKeyID: vkeyID,
		Endpoint:     domain.EndpointChatCompletions,
		TotalTokens:  999,
		HTTPStatus:   200,
		CreatedAt:    time.Now().UTC(),
	})
	// Entry 3: pre-routing 429 failure with nil ModelID & ChannelID (0 tokens)
	w.Record(ctx, domain.LedgerEntry{
		RequestID:    req2,
		TenantID:     tenantID,
		VirtualKeyID: vkeyID,
		Endpoint:     domain.EndpointResponses,
		HTTPStatus:   429,
		ErrorCode:    "quota_exceeded",
		CreatedAt:    time.Now().UTC(),
	})
	// Entry 4: second valid inference (150 tokens)
	w.Record(ctx, domain.LedgerEntry{
		RequestID:      req3,
		TenantID:       tenantID,
		VirtualKeyID:   vkeyID,
		ModelID:        &modelID,
		ChannelID:      &channelID,
		Endpoint:       domain.EndpointResponses,
		UpstreamModel:  "gpt-4o",
		Stream:         false,
		InputTokens:    50,
		OutputTokens:   100,
		TotalTokens:    150,
		UsageEstimated: true,
		HTTPStatus:     200,
		DurationMs:     120,
		CreatedAt:      time.Now().UTC(),
	})

	if err := w.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM ledger_entries WHERE tenant_id = $1`, tenantID).Scan(&count); err != nil {
		t.Fatalf("count ledger_entries failed: %v", err)
	}
	if count != 3 {
		t.Fatalf("ledger_entries count = %d, want 3 (duplicate req1 must be deduplicated)", count)
	}

	var usedQuota int64
	if err := pool.QueryRow(ctx, `SELECT used_quota_tokens FROM tenants WHERE id = $1`, tenantID).Scan(&usedQuota); err != nil {
		t.Fatalf("query tenants.used_quota_tokens failed: %v", err)
	}
	// Initial 100 + 250 (req1) + 0 (req2) + 150 (req3) = 500
	if usedQuota != 500 {
		t.Fatalf("tenants.used_quota_tokens = %d, want 500", usedQuota)
	}
}
