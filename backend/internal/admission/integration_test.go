package admission

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
)

func TestRedis7IntegrationReserveCommitExpireAndBoundedSweep(t *testing.T) {
	addr := os.Getenv("GATEWAY_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GATEWAY_TEST_REDIS_ADDR not set; skipping real Redis 7 integration test")
	}

	rdb := redis.NewClient(&redis.Options{Addr: addr})
	defer rdb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatalf("ping redis %q failed: %v", addr, err)
	}

	cfg := config.Default().Admission
	cfg.LeaseTTL = 1 * time.Second // minimum supported by Lua (1000ms) for fast real-clock expiration test
	ctrl, err := NewController(rdb, cfg, discardLogger())
	if err != nil {
		t.Fatalf("NewController failed: %v", err)
	}

	tenant := testTenant(int64Ptr(5000), 0, 10000, 4096)
	vk := testVKey(tenant.ID, 100)
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		tid := tenant.ID.String()
		_ = rdb.Del(cleanCtx, quotaKey(tid), tpmKey(tid), leasesExpKey(tid), vkeyRLKey(tid, vk.ID.String())).Err()
	})

	// 1. Reserve 1000 -> Commit 250 -> remaining = 4250.
	l1, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 200, MaxOutputTokens: 800,
	})
	if err != nil || l1.Mode != ModeRedisLua {
		t.Fatalf("reserve failed: lease=%+v err=%v", l1, err)
	}
	if err := ctrl.Commit(ctx, CommitRequest{
		LeaseID: l1.LeaseID, TenantID: tenant.ID, TPMLimit: tenant.TPMLimit, ActualTotalTokens: 250,
	}); err != nil {
		t.Fatalf("commit failed: %v", err)
	}

	// 2. Create 36 uncommitted leases of 100 tokens each (3600 locked, remaining = 650).
	for i := 0; i < 36; i++ {
		if _, err := ctrl.Reserve(ctx, ReserveRequest{
			Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 40, MaxOutputTokens: 60,
		}); err != nil {
			t.Fatalf("lease #%d failed: %v", i, err)
		}
	}

	// Wait slightly over 1s real Redis server TIME.
	time.Sleep(1200 * time.Millisecond)

	// Sweep #1 clears 32 leases (3200 refunded), takes 100 -> remaining = 650 + 3200 - 100 = 3750.
	lSweep1, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 40, MaxOutputTokens: 60,
	})
	if err != nil {
		t.Fatalf("sweep #1 reserve failed: %v", err)
	}
	if stats := ctrl.Stats(); stats.RedisLeaseSweptTotal != MaxSweepPerReserve {
		t.Fatalf("sweep #1 swept=%d, want %d", stats.RedisLeaseSweptTotal, MaxSweepPerReserve)
	}
	_ = ctrl.Commit(ctx, CommitRequest{
		LeaseID: lSweep1.LeaseID, TenantID: tenant.ID, TPMLimit: tenant.TPMLimit, ActualTotalTokens: 0,
	})

	// Sweep #2 clears remaining 4 leases (400 refunded).
	lSweep2, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 40, MaxOutputTokens: 60,
	})
	if err != nil {
		t.Fatalf("sweep #2 reserve failed: %v", err)
	}
	_ = ctrl.Commit(ctx, CommitRequest{
		LeaseID: lSweep2.LeaseID, TenantID: tenant.ID, TPMLimit: tenant.TPMLimit, ActualTotalTokens: 0,
	})
	if stats := ctrl.Stats(); stats.RedisLeaseSweptTotal != 36 {
		t.Fatalf("total swept=%d, want 36", stats.RedisLeaseSweptTotal)
	}

	remStr, err := rdb.HGet(ctx, quotaKey(tenant.ID.String()), "remaining").Result()
	if err != nil || remStr != "4750" {
		t.Fatalf("real Redis 7 remaining after sweep + zero commits = %q (err=%v), want 4750", remStr, err)
	}
}

func TestRedis7ConcurrentAdmissionAtomicity(t *testing.T) {
	addr := os.Getenv("GATEWAY_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("GATEWAY_TEST_REDIS_ADDR not set; skipping real Redis 7 concurrency integration test")
	}

	rdb := redis.NewClient(&redis.Options{Addr: addr})
	defer rdb.Close()
	if err := rdb.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("ping redis failed: %v", err)
	}

	ctrl, _ := NewController(rdb, config.Default().Admission, discardLogger())
	tenant := testTenant(int64Ptr(1500), 0, 5000, 1000)
	vk := testVKey(tenant.ID, 0)
	t.Cleanup(func() {
		tid := tenant.ID.String()
		_ = rdb.Del(context.Background(), quotaKey(tid), tpmKey(tid), leasesExpKey(tid)).Err()
	})

	var okCnt, rejCnt atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := ctrl.Reserve(context.Background(), ReserveRequest{
				Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 100, MaxOutputTokens: 200, // 300 each -> max 5
			})
			if err == nil {
				okCnt.Add(1)
				return
			}
			var rej *RejectionError
			if errors.As(err, &rej) && rej.HTTPStatus == 429 {
				rejCnt.Add(1)
				return
			}
			t.Errorf("unexpected error: %v", err)
		}()
	}
	wg.Wait()

	if okCnt.Load() != 5 || rejCnt.Load() != 20 {
		t.Fatalf("redis 7 concurrent ok=%d rej=%d, want 5/20 (tenant=%s)", okCnt.Load(), rejCnt.Load(), uuid.UUID(tenant.ID))
	}
}
