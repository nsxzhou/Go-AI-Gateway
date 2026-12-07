package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-gateway/internal/config"
	"github.com/nsxzhou/go-ai-gateway/internal/domain"
)

func TestBuildRoutingSnapshotSortingDecryptionAndRedaction(t *testing.T) {
	var masterKey [32]byte
	for i := range masterKey {
		masterKey[i] = byte(i + 1)
	}
	cipher, err := NewChannelKeyCipher(masterKey)
	if err != nil {
		t.Fatalf("NewChannelKeyCipher failed: %v", err)
	}

	const upstreamSecret = "sk-upstream-secret-9876543210"
	encKey, nonce, mask, err := cipher.Encrypt(upstreamSecret)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}

	tenantID := uuid.New()
	modelA := domain.Model{ID: uuid.New(), Name: "gpt-4o", Enabled: true}
	modelB := domain.Model{ID: uuid.New(), Name: "claude-disabled", Enabled: false}
	modelC := domain.Model{ID: uuid.New(), Name: "gpt-4o-mini", Enabled: true}

	chEnabled := domain.Channel{
		ID:              uuid.New(),
		Name:            "openai-primary",
		BaseURL:         "https://api.openai.com/v1",
		EncryptedAPIKey: encKey,
		APIKeyNonce:     nonce,
		APIKeyMask:      mask,
		Enabled:         true,
	}
	chDisabled := domain.Channel{
		ID:              uuid.New(),
		Name:            "broken-disabled",
		BaseURL:         "https://broken.example.com/v1",
		EncryptedAPIKey: []byte("corrupted-ciphertext"),
		APIKeyNonce:     make([]byte, 12),
		APIKeyMask:      "sk-...0000",
		Enabled:         false,
	}

	routeLowPriority := domain.Route{ID: uuid.New(), ModelID: modelA.ID, ChannelID: chEnabled.ID, ProtocolMode: domain.ProtocolDual, Priority: 5, Weight: 100, Enabled: true}
	routeHighPriority := domain.Route{ID: uuid.New(), ModelID: modelA.ID, ChannelID: chEnabled.ID, ProtocolMode: domain.ProtocolDual, Priority: 1, Weight: 50, Enabled: true}
	routeDisabled := domain.Route{ID: uuid.New(), ModelID: modelA.ID, ChannelID: chEnabled.ID, ProtocolMode: domain.ProtocolChatCompletionsOnly, Priority: 0, Weight: 100, Enabled: false}

	sum := sha256.Sum256([]byte("gw-vk-testkey"))
	vk := domain.VirtualKey{
		ID:            uuid.New(),
		TenantID:      tenantID,
		Name:          "test",
		KeyPrefix:     "gw-vk-test...",
		KeyHash:       sum[:],
		AllowedModels: []string{"gpt-4o"},
		Status:        domain.VirtualKeyStatusActive,
	}

	snap, err := BuildRoutingSnapshot(
		[]domain.Tenant{{ID: tenantID, Name: "acme", MaxSingleRequestTokens: 4096, Status: domain.TenantStatusActive}},
		[]domain.VirtualKey{vk},
		[]domain.Model{modelA, modelB, modelC},
		[]domain.Channel{chEnabled, chDisabled},
		[]domain.Route{routeLowPriority, routeHighPriority, routeDisabled},
		cipher,
		time.Unix(1700000000, 0).UTC(),
	)
	if err != nil {
		t.Fatalf("BuildRoutingSnapshot failed: %v", err)
	}

	if got := snap.ChannelsByID[chEnabled.ID].APIKey(); got != upstreamSecret {
		t.Fatalf("decrypted APIKey = %q, want %q", got, upstreamSecret)
	}
	if got := snap.ChannelsByID[chDisabled.ID].APIKey(); got != "" {
		t.Fatalf("disabled channel APIKey should remain empty, got %q", got)
	}

	// Ensure slog and String() never leak the plaintext upstream API key.
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	logger.Info("channel check", slog.Any("channel", snap.ChannelsByID[chEnabled.ID]))
	if strings.Contains(logBuf.String(), upstreamSecret) || strings.Contains(snap.ChannelsByID[chEnabled.ID].String(), upstreamSecret) {
		t.Fatalf("channel logging leaked plaintext secret: %s", logBuf.String())
	}

	routes := snap.RoutesByModelID[modelA.ID]
	if len(routes) != 2 || routes[0].ID != routeHighPriority.ID || routes[1].ID != routeLowPriority.ID {
		t.Fatalf("unexpected sorted enabled routes: %+v", routes)
	}

	if len(snap.EnabledModels) != 2 || snap.EnabledModels[0].Name != "gpt-4o" || snap.EnabledModels[1].Name != "gpt-4o-mini" {
		t.Fatalf("unexpected enabled models: %+v", snap.EnabledModels)
	}

	if _, ok := snap.VirtualKeysByHash[sum]; !ok {
		t.Fatal("expected virtual key indexed by sha256 digest")
	}
}

func TestSnapshotStoreReloadFromPostgres(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_POSTGRES_DSN not set; skipping PostgreSQL snapshot integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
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
	cipher, err := NewChannelKeyCipher(masterKey)
	if err != nil {
		t.Fatalf("NewChannelKeyCipher failed: %v", err)
	}

	ss, err := NewSnapshotStore(pool, cipher)
	if err != nil {
		t.Fatalf("NewSnapshotStore failed: %v", err)
	}
	snap, err := ss.Reload(ctx)
	if err != nil {
		t.Fatalf("SnapshotStore.Reload failed: %v", err)
	}
	if snap == nil || ss.Current() != snap {
		t.Fatal("SnapshotStore.Current did not swap to reloaded snapshot")
	}
}
