package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/admin"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/admission"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/ledger"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/server"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

func TestClusterConfigSyncerResetsCircuitAndHandlesRedisDownGracefully(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rdb.Close() }()

	sub := rdb.Subscribe(context.Background(), store.ConfigReloadChannel)
	defer func() { _ = sub.Close() }()
	if _, err := sub.Receive(context.Background()); err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}

	svc, err := relay.NewService(
		&snapshotRouteResolver{snapshots: store.NewStaticSnapshotStore(&store.RoutingSnapshot{})},
		nil,
		nil,
		config.Default().Relay,
		config.Default().Server,
		config.Default().Admission,
		nil,
	)
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	syncer := &clusterConfigSyncer{
		snapshots: store.NewStaticSnapshotStore(&store.RoutingSnapshot{}),
		rdb:       rdb,
		relay:     svc,
		logger:    slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}

	chID := uuid.New()
	syncer.SyncAfterMutation(context.Background(), "circuit_reset", &chID)

	select {
	case msg := <-sub.Channel():
		var ev store.ReloadEvent
		if err := json.Unmarshal([]byte(msg.Payload), &ev); err != nil {
			t.Fatalf("decode reload event: %v", err)
		}
		if ev.Reason != "circuit_reset" || ev.ChannelID != chID.String() {
			t.Fatalf("unexpected reload event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reload event")
	}

	// Simulate Redis unavailable: SyncAfterMutation must not panic or block.
	mr.Close()
	syncer.SyncAfterMutation(context.Background(), "tenant_updated", nil)
}

func TestEndToEndControlPlaneAndDataPlaneFailoverPostgresRedis(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_POSTGRES_DSN")
	redisAddr := os.Getenv("GATEWAY_TEST_REDIS_ADDR")
	if dsn == "" || redisAddr == "" {
		t.Skip("GATEWAY_TEST_POSTGRES_DSN or GATEWAY_TEST_REDIS_ADDR not set; skipping E2E Phase 4 integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if _, err := store.MigrateUp(ctx, dsn); err != nil {
		t.Fatalf("MigrateUp failed: %v", err)
	}
	pgPool, err := store.NewPostgresPool(ctx, config.PostgresConfig{DSN: dsn, MaxConns: 6, MinConns: 1})
	if err != nil {
		t.Fatalf("NewPostgresPool failed: %v", err)
	}
	defer pgPool.Close()

	rdb := redis.NewClient(&redis.Options{Addr: redisAddr})
	defer func() { _ = rdb.Close() }()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Skipf("Redis unavailable at %s: %v", redisAddr, err)
	}

	var masterKey [32]byte
	for i := range masterKey {
		masterKey[i] = byte(i + 1)
	}
	cipher, _ := store.NewChannelKeyCipher(masterKey)
	snapStore, _ := store.NewSnapshotStore(pgPool, cipher)
	if _, err := snapStore.Reload(ctx); err != nil {
		t.Fatalf("initial Reload failed: %v", err)
	}

	suffix := uuid.NewString()[:8]
	adminUser := "e2e-admin-" + suffix
	adminPass := "e2e-secret-pass"
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	adminRepo, _ := store.NewAdminRepository(pgPool, cipher)
	if err := bootstrapAdminUser(ctx, adminRepo, config.SecurityConfig{
		AdminUsername: adminUser,
		AdminPassword: adminPass,
	}, logger); err != nil {
		t.Fatalf("bootstrapAdminUser failed: %v", err)
	}

	admCtrl, _ := admission.NewController(rdb, config.Default().Admission, logger)
	ledgerCfg := config.Default().Ledger
	ledgerCfg.FlushInterval = 50 * time.Millisecond
	ledgerWorker, _ := ledger.NewWorker(pgPool, ledgerCfg, logger)
	ledgerWorker.Start()

	relayCfg := config.Default().Relay
	relayCfg.RetryBaseBackoff = 5 * time.Millisecond
	relayCfg.RetryMaxBackoff = 10 * time.Millisecond
	relayCfg.CircuitBreaker.ConsecutiveFailures = 2
	relaySvc, _ := relay.NewService(
		&snapshotRouteResolver{snapshots: snapStore},
		&admissionAdapter{ctrl: admCtrl},
		ledgerWorker,
		relayCfg,
		config.Default().Server,
		config.Default().Admission,
		server.DrainChanFromContext,
	)

	sessions, _ := auth.NewAdminSessionManager("0123456789abcdef0123456789abcdef", time.Hour)
	syncer := &clusterConfigSyncer{snapshots: snapStore, rdb: rdb, relay: relaySvc, logger: logger}
	adminHandler, _ := admin.NewHandler(adminRepo, sessions, syncer, relaySvc)
	authenticator, _ := auth.NewSnapshotAuthenticator(snapStore)

	engine, err := server.NewEngine(server.RouterDeps{
		Logger:        logger,
		ServerConfig:  config.Default().Server,
		Drain:         server.NewDrainCoordinator(),
		PostgresPing:  pgPool.Ping,
		RedisPing:     func(c context.Context) error { return rdb.Ping(c).Err() },
		Authenticator: authenticator,
		Relay:         relaySvc,
		AdminSession:  sessions,
		AdminHandler:  adminHandler,
	})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	gwSrv := httptest.NewServer(engine)
	defer gwSrv.Close()

	// Mock primary (always 500) and backup (200 SSE) upstreams.
	primaryUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"primary down"}}`)
	}))
	defer primaryUp.Close()

	backupUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"e2e-ok\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[],\"usage\":{\"prompt_tokens\":4,\"completion_tokens\":2,\"total_tokens\":6}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		fl.Flush()
	}))
	defer backupUp.Close()

	client := &http.Client{Timeout: 10 * time.Second}
	doAdmin := func(method, path string, body any, cookie *http.Cookie) (*http.Response, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, gwSrv.URL+path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, raw
	}

	// 1. Login via Admin API.
	loginResp, loginRaw := doAdmin(http.MethodPost, "/admin/v1/auth/login", map[string]string{
		"username": adminUser,
		"password": adminPass,
	}, nil)
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("admin login status=%d body=%s", loginResp.StatusCode, string(loginRaw))
	}
	var sessionCookie *http.Cookie
	for _, c := range loginResp.Cookies() {
		if c.Name == auth.AdminSessionCookieName {
			sessionCookie = c
		}
	}
	if sessionCookie == nil {
		t.Fatal("expected HttpOnly session cookie from login")
	}

	// 2. Provision Tenant, VirtualKey, Model, 2 Channels, 2 Routes via Control Plane.
	_, tRaw := doAdmin(http.MethodPost, "/admin/v1/tenants", map[string]any{
		"name": "e2e-tenant-" + suffix, "total_quota_tokens": 10000, "tpm_limit": 5000, "max_single_request_tokens": 8192,
	}, sessionCookie)
	var tEnv admin.Envelope[admin.TenantDTO]
	_ = json.Unmarshal(tRaw, &tEnv)

	modelName := "e2e-gpt-" + suffix
	_, mRaw := doAdmin(http.MethodPost, "/admin/v1/models", map[string]any{"name": modelName, "enabled": true}, sessionCookie)
	var mEnv admin.Envelope[admin.ModelDTO]
	_ = json.Unmarshal(mRaw, &mEnv)

	_, vkRaw := doAdmin(http.MethodPost, "/admin/v1/virtual-keys", map[string]any{
		"tenant_id": tEnv.Data.ID, "name": "e2e-key", "allowed_models": []string{modelName},
	}, sessionCookie)
	var vkEnv admin.Envelope[admin.CreatedVirtualKeyDTO]
	_ = json.Unmarshal(vkRaw, &vkEnv)

	_, ch1Raw := doAdmin(http.MethodPost, "/admin/v1/channels", map[string]any{
		"name": "e2e-ch1-" + suffix, "base_url": primaryUp.URL, "protocol_mode": "dual", "api_key": "sk-p1-12345678", "enabled": true,
	}, sessionCookie)
	var ch1Env admin.Envelope[admin.ChannelDTO]
	_ = json.Unmarshal(ch1Raw, &ch1Env)

	_, ch2Raw := doAdmin(http.MethodPost, "/admin/v1/channels", map[string]any{
		"name": "e2e-ch2-" + suffix, "base_url": backupUp.URL, "protocol_mode": "dual", "api_key": "sk-p2-12345678", "enabled": true,
	}, sessionCookie)
	var ch2Env admin.Envelope[admin.ChannelDTO]
	_ = json.Unmarshal(ch2Raw, &ch2Env)

	t.Cleanup(func() {
		bg := context.Background()
		_, _ = pgPool.Exec(bg, `DELETE FROM ledger_entries WHERE tenant_id = $1`, tEnv.Data.ID)
		_, _ = pgPool.Exec(bg, `DELETE FROM virtual_keys WHERE tenant_id = $1`, tEnv.Data.ID)
		_, _ = pgPool.Exec(bg, `DELETE FROM tenants WHERE id = $1`, tEnv.Data.ID)
		_, _ = pgPool.Exec(bg, `DELETE FROM models WHERE id = $1`, mEnv.Data.ID)
		_, _ = pgPool.Exec(bg, `DELETE FROM channels WHERE id IN ($1, $2)`, ch1Env.Data.ID, ch2Env.Data.ID)
		_, _ = pgPool.Exec(bg, `DELETE FROM admin_users WHERE username = $1`, adminUser)
	})

	doAdmin(http.MethodPost, "/admin/v1/routes", map[string]any{
		"model_id": mEnv.Data.ID, "channel_id": ch1Env.Data.ID, "priority": 0, "weight": 100, "enabled": true,
	}, sessionCookie)
	doAdmin(http.MethodPost, "/admin/v1/routes", map[string]any{
		"model_id": mEnv.Data.ID, "channel_id": ch2Env.Data.ID, "priority": 1, "weight": 100, "enabled": true,
	}, sessionCookie)

	// 3. Fire two data-plane requests immediately (proves Read-Your-Writes + failover + tripping ch1 Open).
	for i := 0; i < 2; i++ {
		req, _ := http.NewRequest(http.MethodPost, gwSrv.URL+domain.EndpointChatCompletions,
			strings.NewReader(`{"model":"`+modelName+`","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer "+vkEnv.Data.SecretKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("inference call %d failed: %v", i, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "e2e-ok") {
			t.Fatalf("inference %d unexpected status=%d body=%s", i, resp.StatusCode, string(body))
		}
	}

	// 4. Verify ch1 is now reported Open in GET /admin/v1/channels, then reset to Closed.
	_, chListRaw := doAdmin(http.MethodGet, "/admin/v1/channels", nil, sessionCookie)
	var chListEnv admin.Envelope[[]admin.ChannelDTO]
	_ = json.Unmarshal(chListRaw, &chListEnv)
	var foundOpen bool
	for _, ch := range chListEnv.Data {
		if ch.ID == ch1Env.Data.ID && ch.CircuitState == relay.CircuitOpen {
			foundOpen = true
		}
	}
	if !foundOpen {
		t.Fatalf("expected ch1 circuit_state=open in /admin/v1/channels: %s", string(chListRaw))
	}

	_, resetRaw := doAdmin(http.MethodPost, "/admin/v1/channels/"+ch1Env.Data.ID.String()+"/circuit/reset", nil, sessionCookie)
	if !strings.Contains(string(resetRaw), `"circuit_state":"closed"`) {
		t.Fatalf("expected closed after reset: %s", string(resetRaw))
	}

	// 5. Flush async ledger worker and verify GET /admin/v1/ledger & dashboard/summary.
	shutCtx, shutCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutCancel()
	if err := ledgerWorker.Shutdown(shutCtx); err != nil {
		t.Fatalf("ledgerWorker.Shutdown failed: %v", err)
	}

	_, ledgerRaw := doAdmin(http.MethodGet, "/admin/v1/ledger?tenant_id="+tEnv.Data.ID.String(), nil, sessionCookie)
	var ledgerEnv admin.PaginatedEnvelope[admin.LedgerRowDTO]
	_ = json.Unmarshal(ledgerRaw, &ledgerEnv)
	if ledgerEnv.Meta.Total != 2 || len(ledgerEnv.Data) != 2 {
		t.Fatalf("expected 2 ledger entries, got meta=%+v len=%d", ledgerEnv.Meta, len(ledgerEnv.Data))
	}

	_, dashRaw := doAdmin(http.MethodGet, "/admin/v1/dashboard/summary?window=1h", nil, sessionCookie)
	if !strings.Contains(string(dashRaw), `"window":"1h"`) {
		t.Fatalf("unexpected dashboard response: %s", string(dashRaw))
	}
}
