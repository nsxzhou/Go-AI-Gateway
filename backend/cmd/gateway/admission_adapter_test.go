package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/admission"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
)

func TestAdmissionAdapterBridgesControllerAndErrors(t *testing.T) {
	m := miniredis.RunT(t)
	m.SetTime(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	rdb := redis.NewClient(&redis.Options{Addr: m.Addr()})
	defer rdb.Close()

	ctrl, err := admission.NewController(rdb, config.Default().Admission, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewController failed: %v", err)
	}
	adapter := &admissionAdapter{ctrl: ctrl}

	total := int64(500)
	tenant := domain.Tenant{
		ID:                     uuid.New(),
		Name:                   "adapter-tenant",
		TotalQuotaTokens:       &total,
		TPMLimit:               500,
		MaxSingleRequestTokens: 400,
		Status:                 domain.TenantStatusActive,
	}
	vk := domain.VirtualKey{
		ID:       uuid.New(),
		TenantID: tenant.ID,
		Name:     "vk",
		Status:   domain.VirtualKeyStatusActive,
	}

	// 1. Reserve 300 -> ok
	lease, err := adapter.Reserve(context.Background(), relay.ReserveRequest{
		RequestID:            "r1",
		Tenant:               tenant,
		VirtualKey:           vk,
		EstimatedInputTokens: 100,
		MaxOutputTokens:      200,
	})
	if err != nil || lease.Mode != admission.ModeRedisLua || lease.ReservedTokens != 300 {
		t.Fatalf("unexpected reserve: lease=%+v err=%v", lease, err)
	}

	// 2. Reserve another 300 -> 429 GatewayError with RetryAfterSec > 0
	_, err = adapter.Reserve(context.Background(), relay.ReserveRequest{
		RequestID:            "r2",
		Tenant:               tenant,
		VirtualKey:           vk,
		EstimatedInputTokens: 100,
		MaxOutputTokens:      200,
	})
	var gwErr *relay.GatewayError
	if !errors.As(err, &gwErr) || gwErr.HTTPStatus != http.StatusTooManyRequests || gwErr.Type != relay.ErrTypeRateLimit || gwErr.RetryAfterSec < 1 {
		t.Fatalf("expected 429 GatewayError with RetryAfterSec, got %+v (err=%v)", gwErr, err)
	}

	// 3. Commit 50 -> frees 250 tokens -> remaining = 450
	if err := adapter.Commit(context.Background(), relay.CommitRequest{
		LeaseID:           lease.LeaseID,
		TenantID:          tenant.ID,
		TPMLimit:          tenant.TPMLimit,
		ActualTotalTokens: 50,
	}); err != nil {
		t.Fatalf("adapter commit failed: %v", err)
	}

	if _, err := adapter.Reserve(context.Background(), relay.ReserveRequest{
		RequestID:            "r3",
		Tenant:               tenant,
		VirtualKey:           vk,
		EstimatedInputTokens: 100,
		MaxOutputTokens:      200,
	}); err != nil {
		t.Fatalf("expected reserve after commit to succeed, got %v", err)
	}
}
