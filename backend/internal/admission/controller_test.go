package admission

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

func newTestMiniredis(t *testing.T, base time.Time) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()
	m := miniredis.RunT(t)
	m.SetTime(base)
	rdb := redis.NewClient(&redis.Options{Addr: m.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return m, rdb
}

func testTenant(total *int64, used, tpm int64, maxSingle int32) domain.Tenant {
	return domain.Tenant{
		ID:                     uuid.New(),
		Name:                   "acme-" + uuid.NewString()[:8],
		TotalQuotaTokens:       total,
		UsedQuotaTokens:        used,
		TPMLimit:               tpm,
		MaxSingleRequestTokens: maxSingle,
		Status:                 domain.TenantStatusActive,
	}
}

func testVKey(tenantID uuid.UUID, rpm int32) domain.VirtualKey {
	return domain.VirtualKey{
		ID:            uuid.New(),
		TenantID:      tenantID,
		Name:          "vk",
		AllowedModels: []string{"*"},
		RPMLimit:      rpm,
		Status:        domain.VirtualKeyStatusActive,
	}
}

func int64Ptr(v int64) *int64 { return &v }

func discardLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func TestReserveCommitPositiveNegativeAndZeroDelta(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m, rdb := newTestMiniredis(t, base)

	cfg := config.Default().Admission
	ctrl, err := NewController(rdb, cfg, discardLogger())
	if err != nil {
		t.Fatalf("NewController failed: %v", err)
	}

	tenant := testTenant(int64Ptr(5000), 0, 5000, 4096)
	vk := testVKey(tenant.ID, 0)
	ctx := context.Background()

	// 1. Reserve 1000, Commit 300 (delta = +700 refunded).
	l1, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 200, MaxOutputTokens: 800,
	})
	if err != nil || l1.Mode != ModeRedisLua || l1.ReservedTokens != 1000 {
		t.Fatalf("unexpected reserve 1: lease=%+v err=%v", l1, err)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "4000" {
		t.Fatalf("remaining after reserve = %s, want 4000", got)
	}
	if err := ctrl.Commit(ctx, CommitRequest{
		LeaseID: l1.LeaseID, TenantID: tenant.ID, TPMLimit: tenant.TPMLimit, ActualTotalTokens: 300,
	}); err != nil {
		t.Fatalf("commit 1 failed: %v", err)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "4700" {
		t.Fatalf("remaining after positive delta commit = %s, want 4700", got)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "active_reserved"); got != "0" {
		t.Fatalf("active_reserved = %s, want 0", got)
	}
	if got := m.HGet(tpmKey(tenant.ID.String()), "tokens"); got != "4700" {
		t.Fatalf("tpm tokens after positive delta commit = %s, want 4700", got)
	}

	// Duplicate commit must be an idempotent no-op.
	_ = ctrl.Commit(ctx, CommitRequest{
		LeaseID: l1.LeaseID, TenantID: tenant.ID, TPMLimit: tenant.TPMLimit, ActualTotalTokens: 0,
	})
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "4700" {
		t.Fatalf("duplicate commit mutated remaining to %s", got)
	}

	// 2. Reserve 1000, Commit 1200 (negative delta = -200 deducted).
	l2, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 200, MaxOutputTokens: 800,
	})
	if err != nil {
		t.Fatalf("reserve 2 failed: %v", err)
	}
	_ = ctrl.Commit(ctx, CommitRequest{
		LeaseID: l2.LeaseID, TenantID: tenant.ID, TPMLimit: tenant.TPMLimit, ActualTotalTokens: 1200,
	})
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "3500" {
		t.Fatalf("remaining after negative delta commit = %s, want 3500", got)
	}
	if got := m.HGet(tpmKey(tenant.ID.String()), "tokens"); got != "3500" {
		t.Fatalf("tpm tokens after negative delta commit = %s, want 3500", got)
	}

	// 3. Reserve 1000, Commit 0 (pre-first-byte failure full refund).
	l3, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 200, MaxOutputTokens: 800,
	})
	if err != nil {
		t.Fatalf("reserve 3 failed: %v", err)
	}
	_ = ctrl.Commit(ctx, CommitRequest{
		LeaseID: l3.LeaseID, TenantID: tenant.ID, TPMLimit: tenant.TPMLimit, ActualTotalTokens: 0,
	})
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "3500" {
		t.Fatalf("remaining after zero-actual commit = %s, want 3500", got)
	}

	stats := ctrl.Stats()
	if stats.AllowedTotal != 3 || stats.CommitSuccessTotal != 3 || stats.CommitExpiredTotal != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestBoundedSweepOver32AndLateCommitIdempotency(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m, rdb := newTestMiniredis(t, base)

	cfg := config.Default().Admission
	cfg.LeaseTTL = 180 * time.Second
	ctrl, err := NewController(rdb, cfg, discardLogger())
	if err != nil {
		t.Fatalf("NewController failed: %v", err)
	}

	tenant := testTenant(int64Ptr(5000), 0, 10000, 4096)
	vk := testVKey(tenant.ID, 0)
	ctx := context.Background()

	// Create 45 uncommitted reservations of 100 tokens each (total 4500, remaining 500).
	leases := make([]Lease, 0, 45)
	for i := 0; i < 45; i++ {
		l, err := ctrl.Reserve(ctx, ReserveRequest{
			Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 40, MaxOutputTokens: 60,
		})
		if err != nil {
			t.Fatalf("reserve #%d failed: %v", i, err)
		}
		leases = append(leases, l)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "500" {
		t.Fatalf("remaining before expiry = %s, want 500", got)
	}

	// Advance miniredis clock past 180s lease TTL (and past 240s PEXPIRE to verify ZSET lossless refund).
	m.SetTime(base.Add(250 * time.Second))
	m.FastForward(250 * time.Second)

	// First Reserve must sweep strictly at most 32 expired leases (3200 refunded), deduct 100 -> 3600.
	_, err = ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 40, MaxOutputTokens: 60,
	})
	if err != nil {
		t.Fatalf("reserve after expiry #1 failed: %v", err)
	}
	if stats := ctrl.Stats(); stats.RedisLeaseSweptTotal != MaxSweepPerReserve {
		t.Fatalf("first sweep count = %d, want %d", stats.RedisLeaseSweptTotal, MaxSweepPerReserve)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "3600" {
		t.Fatalf("remaining after first bounded sweep = %s, want 3600", got)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "active_reserved"); got != "1400" {
		t.Fatalf("active_reserved after first bounded sweep = %s, want 1400", got)
	}
	// TPM must NOT exceed TPMLimit from sweeping 180s-old leases.
	if got := m.HGet(tpmKey(tenant.ID.String()), "tokens"); got != "9900" {
		t.Fatalf("tpm tokens after sweep = %s, want 9900 (cap 10000 - 100)", got)
	}

	// Second Reserve sweeps the remaining 13 expired leases (1300 refunded), deduct 100 -> 4800.
	_, err = ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 40, MaxOutputTokens: 60,
	})
	if err != nil {
		t.Fatalf("reserve after expiry #2 failed: %v", err)
	}
	if stats := ctrl.Stats(); stats.RedisLeaseSweptTotal != 45 {
		t.Fatalf("total swept count = %d, want 45", stats.RedisLeaseSweptTotal)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "4800" {
		t.Fatalf("remaining after second bounded sweep = %s, want 4800", got)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "active_reserved"); got != "200" {
		t.Fatalf("active_reserved after second bounded sweep = %s, want 200", got)
	}

	// Late Commit for an already-swept lease must be a safe no-op.
	_ = ctrl.Commit(ctx, CommitRequest{
		LeaseID: leases[0].LeaseID, TenantID: tenant.ID, TPMLimit: tenant.TPMLimit, ActualTotalTokens: 10,
	})
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "4800" {
		t.Fatalf("late commit modified remaining to %s, want 4800", got)
	}
	if stats := ctrl.Stats(); stats.CommitExpiredTotal != 1 {
		t.Fatalf("CommitExpiredTotal = %d, want 1", stats.CommitExpiredTotal)
	}
}

func TestQuotaNoOverwriteAndTotalCapSync(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m, rdb := newTestMiniredis(t, base)
	ctrl, _ := NewController(rdb, config.Default().Admission, discardLogger())
	ctx := context.Background()

	// Start with unlimited quota (total_cap = -1) and TPM = 10000.
	tenant := testTenant(nil, 200, 10000, 4096)
	vk := testVKey(tenant.ID, 0)

	// In-flight reservation of 1000 while unlimited.
	l1, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 200, MaxOutputTokens: 800,
	})
	if err != nil {
		t.Fatalf("reserve unlimited failed: %v", err)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "total_cap"); got != "-1" {
		t.Fatalf("total_cap = %s, want -1", got)
	}

	// Admin switches tenant from unlimited -> finite cap 5000 (snapshot used=500, active_reserved=1000).
	tenant.TotalQuotaTokens = int64Ptr(5000)
	tenant.UsedQuotaTokens = 500
	l2, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 100, MaxOutputTokens: 400,
	})
	if err != nil {
		t.Fatalf("reserve after unlimited->finite failed: %v", err)
	}
	// remaining = 5000 - 500 (used) - 1000 (active_reserved) - 500 (l2) = 3000
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "3000" {
		t.Fatalf("remaining after NULL->finite transition = %s, want 3000", got)
	}

	// Lagging snapshot UsedQuotaTokens changes without changing TotalQuotaTokens MUST NOT overwrite Redis remaining.
	tenant.UsedQuotaTokens = 0
	if _, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 100, MaxOutputTokens: 400,
	}); err != nil {
		t.Fatalf("reserve with lagging snapshot failed: %v", err)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "2500" {
		t.Fatalf("lagging snapshot overwrote remaining: got %s, want 2500", got)
	}

	// Admin bumps total_quota_tokens from 5000 -> 15000 (+10000).
	tenant.TotalQuotaTokens = int64Ptr(15000)
	if _, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 100, MaxOutputTokens: 400,
	}); err != nil {
		t.Fatalf("reserve after cap bump failed: %v", err)
	}
	// remaining = 2500 + 10000 - 500 = 12000
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "12000" {
		t.Fatalf("remaining after cap increase = %s, want 12000", got)
	}

	_ = l1
	_ = l2
}

func TestIntegerRemainderBucketNoDriftAndVirtualKeyRPM(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m, rdb := newTestMiniredis(t, base)
	ctrl, _ := NewController(rdb, config.Default().Admission, discardLogger())
	ctx := context.Background()

	// TPM = 6000 -> 0.1 token/ms -> every 5ms adds 0.5 token (naive floor would lose all tokens!).
	tenant := testTenant(nil, 0, 6000, 6000)
	vk := testVKey(tenant.ID, 0)

	// Drain bucket completely (6000 tokens).
	l1, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 1000, MaxOutputTokens: 5000,
	})
	if err != nil {
		t.Fatalf("initial drain failed: %v", err)
	}
	if got := m.HGet(tpmKey(tenant.ID.String()), "tokens"); got != "0" {
		t.Fatalf("expected drained tpm=0, got %s", got)
	}
	_ = l1

	// Advance 5ms twenty times (= 100ms total = 10 exact tokens) with rejected probes in between.
	curTime := base
	for i := 0; i < 20; i++ {
		curTime = curTime.Add(5 * time.Millisecond)
		m.SetTime(curTime)
		_, _ = ctrl.Reserve(ctx, ReserveRequest{
			Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 20, MaxOutputTokens: 0,
		})
	}
	if got := m.HGet(tpmKey(tenant.ID.String()), "tokens"); got != "10" {
		t.Fatalf("expected exact 10 tokens refilled across 20x5ms intervals, got %s", got)
	}
	// Requesting 10 tokens now must succeed!
	if _, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 10, MaxOutputTokens: 0,
	}); err != nil {
		t.Fatalf("expected 10-token reserve to succeed without drift: %v", err)
	}

	// Test VirtualKey RPM limit = 2 (TPM unlimited = 0, TotalQuota = nil -> untracked token lease, still enforces RPM).
	unlimTenant := testTenant(nil, 0, 0, 4096)
	rpmKey := testVKey(unlimTenant.ID, 2)
	for i := 0; i < 2; i++ {
		l, err := ctrl.Reserve(ctx, ReserveRequest{
			Tenant: unlimTenant, VirtualKey: rpmKey, EstimatedInputTokens: 10, MaxOutputTokens: 20,
		})
		if err != nil {
			t.Fatalf("rpm request #%d failed: %v", i, err)
		}
		// Commit must NOT refund RPM count.
		_ = ctrl.Commit(ctx, CommitRequest{LeaseID: l.LeaseID, TenantID: unlimTenant.ID, ActualTotalTokens: 0})
	}
	_, err = ctrl.Reserve(ctx, ReserveRequest{
		Tenant: unlimTenant, VirtualKey: rpmKey, EstimatedInputTokens: 10, MaxOutputTokens: 20,
	})
	var rej *RejectionError
	if !errors.As(err, &rej) || rej.HTTPStatus != 429 || rej.Code != ErrCodeRateLimitExceeded || rej.RetryAfterSec < 1 {
		t.Fatalf("expected 429 rate_limit_exceeded with Retry-After, got err=%v", err)
	}
}

func Test400Vs429AndRetryAfter(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	_, rdb := newTestMiniredis(t, base)
	cfg := config.Default().Admission
	cfg.LeaseTTL = 120 * time.Second
	ctrl, _ := NewController(rdb, cfg, discardLogger())
	ctx := context.Background()

	tenant := testTenant(int64Ptr(1000), 0, 800, 600)
	vk := testVKey(tenant.ID, 0)

	// 1. Exceeds max_single_request_tokens (600) -> 400
	_, err := ctrl.Reserve(ctx, ReserveRequest{Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 200, MaxOutputTokens: 500})
	var rej *RejectionError
	if !errors.As(err, &rej) || rej.HTTPStatus != 400 {
		t.Fatalf("expected 400 for max_single_request_tokens, got %v", err)
	}

	// 2. Exceeds tpm_limit (800) when max_single=1500 -> 400
	tenant2 := testTenant(int64Ptr(5000), 0, 800, 1500)
	vk2 := testVKey(tenant2.ID, 0)
	_, err = ctrl.Reserve(ctx, ReserveRequest{Tenant: tenant2, VirtualKey: vk2, EstimatedInputTokens: 400, MaxOutputTokens: 500})
	if !errors.As(err, &rej) || rej.HTTPStatus != 400 {
		t.Fatalf("expected 400 for > tpm_limit, got %v", err)
	}

	// 3. Exceeds total_quota_tokens (1000) when max_single=2000 -> 400
	tenant3 := testTenant(int64Ptr(1000), 0, 0, 2000)
	vk3 := testVKey(tenant3.ID, 0)
	_, err = ctrl.Reserve(ctx, ReserveRequest{Tenant: tenant3, VirtualKey: vk3, EstimatedInputTokens: 500, MaxOutputTokens: 600})
	if !errors.As(err, &rej) || rej.HTTPStatus != 400 {
		t.Fatalf("expected 400 for > total_quota_tokens, got %v", err)
	}

	// 4. Quota exhausted with active lease -> 429 quota_exceeded with Retry-After bounded by lease_ttl (120s).
	l1, err := ctrl.Reserve(ctx, ReserveRequest{Tenant: tenant3, VirtualKey: vk3, EstimatedInputTokens: 400, MaxOutputTokens: 500})
	if err != nil {
		t.Fatalf("reserve 900 failed: %v", err)
	}
	_, err = ctrl.Reserve(ctx, ReserveRequest{Tenant: tenant3, VirtualKey: vk3, EstimatedInputTokens: 100, MaxOutputTokens: 100})
	if !errors.As(err, &rej) || rej.HTTPStatus != 429 || rej.Code != ErrCodeQuotaExceeded || rej.RetryAfterSec != 120 {
		t.Fatalf("expected 429 quota_exceeded retry_after=120, got %+v (err=%v)", rej, err)
	}

	// Commit 900 permanently -> no active lease left -> next over-quota returns fallback Retry-After=60.
	_ = ctrl.Commit(ctx, CommitRequest{LeaseID: l1.LeaseID, TenantID: tenant3.ID, ActualTotalTokens: 900})
	_, err = ctrl.Reserve(ctx, ReserveRequest{Tenant: tenant3, VirtualKey: vk3, EstimatedInputTokens: 100, MaxOutputTokens: 100})
	if !errors.As(err, &rej) || rej.HTTPStatus != 429 || rej.Code != ErrCodeQuotaExceeded || rej.RetryAfterSec != 60 {
		t.Fatalf("expected 429 quota_exceeded retry_after=60 without active leases, got %+v (err=%v)", rej, err)
	}
}

func TestLocal1OverNFallbackCooldownAndBurstFloor(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m, rdb := newTestMiniredis(t, base)

	now := base
	var nowMu sync.Mutex
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advanceNow := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	cfg := config.Default().Admission
	cfg.ClusterNodes = 4
	cfg.RedisTimeout = 100 * time.Millisecond
	cfg.FallbackCooldown = 3 * time.Second
	ctrl, _ := NewController(rdb, cfg, discardLogger())
	ctrl.setClockForTest(getNow)

	// TPMLimit = 10000, ClusterNodes = 4 -> 1/N rate = 2500/min, burstCap = min(10000, max(2500, 8192)) = 8192.
	tenant := testTenant(int64Ptr(100000), 0, 10000, 8192)
	vk := testVKey(tenant.ID, 0)
	ctx := context.Background()

	// Simulate Redis crash.
	m.Close()

	// Default 4096 + 54 input = 4150 MUST succeed once on 1/N fallback (burstCap=8192, not starved by 2500!).
	l1, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 54, MaxOutputTokens: 4096,
	})
	if err != nil || l1.Mode != ModeLocalFallback {
		t.Fatalf("expected local_fallback admit on first 4150 request, got lease=%+v err=%v", l1, err)
	}
	// Commit on local fallback is a no-op.
	if err := ctrl.Commit(ctx, CommitRequest{LeaseID: l1.LeaseID, TenantID: tenant.ID, ActualTotalTokens: 100}); err != nil {
		t.Fatalf("local commit returned error: %v", err)
	}

	// Second simultaneous 4150 (remaining 4042 < 4150) -> 429 rate_limit_exceeded.
	_, err = ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 54, MaxOutputTokens: 4096,
	})
	var rej *RejectionError
	if !errors.As(err, &rej) || rej.HTTPStatus != 429 {
		t.Fatalf("expected 429 on second simultaneous fallback burst, got %v", err)
	}

	// Advance 3s cooldown + 60s refill -> +2500 tokens -> 4042 + 2500 = 6542 -> another 4150 succeeds,
	// and since Redis is back up after Start, cooldown clears and switches back to redis_lua!
	m2 := miniredis.RunT(t)
	m2.SetTime(base.Add(65 * time.Second))
	rdb2 := redis.NewClient(&redis.Options{Addr: m2.Addr()})
	defer rdb2.Close()
	ctrl.rdb = rdb2

	advanceNow(65 * time.Second)
	l2, err := ctrl.Reserve(ctx, ReserveRequest{
		Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 54, MaxOutputTokens: 4096,
	})
	if err != nil || l2.Mode != ModeRedisLua {
		t.Fatalf("expected recovery back to redis_lua after cooldown, got lease=%+v err=%v", l2, err)
	}
}

func TestConcurrentReserveRaceAndNoDoubleSpend(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	m, rdb := newTestMiniredis(t, base)
	ctrl, _ := NewController(rdb, config.Default().Admission, discardLogger())

	tenant := testTenant(int64Ptr(2000), 0, 2000, 1000)
	vk := testVKey(tenant.ID, 0)

	const workers = 40
	var allowed atomic.Int32
	var rejected atomic.Int32
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			_, err := ctrl.Reserve(context.Background(), ReserveRequest{
				Tenant:               tenant,
				VirtualKey:           vk,
				EstimatedInputTokens: 50,
				MaxOutputTokens:      150, // 200 each -> max 10 allowed
			})
			if err == nil {
				allowed.Add(1)
				return
			}
			var rej *RejectionError
			if errors.As(err, &rej) && rej.HTTPStatus == 429 {
				rejected.Add(1)
				return
			}
			t.Errorf("worker %d unexpected error: %v", idx, err)
		}(i)
	}
	wg.Wait()

	if allowed.Load() != 10 || rejected.Load() != 30 {
		t.Fatalf("allowed=%d rejected=%d, want 10/30 (no overspend)", allowed.Load(), rejected.Load())
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "0" {
		t.Fatalf("final remaining = %s, want 0", got)
	}
	if got := m.HGet(quotaKey(tenant.ID.String()), "active_reserved"); got != "2000" {
		t.Fatalf("final active_reserved = %s, want 2000", got)
	}

	_ = fmt.Sprintf("verified stats=%+v", ctrl.Stats())
}

func TestTotalCapDownscaleClampsRefunds(t *testing.T) {
	ctx := context.Background()

	t.Run("commit refund after cap downscale never exceeds total_cap", func(t *testing.T) {
		base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		m, rdb := newTestMiniredis(t, base)
		ctrl, _ := NewController(rdb, config.Default().Admission, discardLogger())

		tenant := testTenant(int64Ptr(1000), 0, 100000, 4096)
		vk := testVKey(tenant.ID, 0)

		leaseA, err := ctrl.Reserve(ctx, ReserveRequest{
			Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 200, MaxOutputTokens: 300,
		})
		if err != nil {
			t.Fatalf("reserve A failed: %v", err)
		}

		// Admin shrinks total_quota_tokens from 1000 -> 200 and request B syncs total_cap (remaining clamped to 0, B rejected).
		tenant.TotalQuotaTokens = int64Ptr(200)
		if _, err := ctrl.Reserve(ctx, ReserveRequest{
			Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 50, MaxOutputTokens: 50,
		}); err == nil {
			t.Fatal("expected quota_exceeded after cap downscale")
		}
		if got := m.HGet(quotaKey(tenant.ID.String()), "total_cap"); got != "200" {
			t.Fatalf("total_cap = %s, want 200", got)
		}

		// Request A settles 0 tokens (delta = +500): remaining must clamp to total_cap=200, not rebound to 500.
		if err := ctrl.Commit(ctx, CommitRequest{
			LeaseID:           leaseA.LeaseID,
			TenantID:          tenant.ID,
			TPMLimit:          tenant.TPMLimit,
			ActualTotalTokens: 0,
		}); err != nil {
			t.Fatalf("commit A failed: %v", err)
		}
		if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "200" {
			t.Fatalf("remaining after commit refund = %s, want 200 (must not exceed total_cap)", got)
		}
	})

	t.Run("expired lease sweep after cap downscale never exceeds total_cap", func(t *testing.T) {
		base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
		m, rdb := newTestMiniredis(t, base)
		cfg := config.Default().Admission
		cfg.LeaseTTL = 30 * time.Second
		ctrl, _ := NewController(rdb, cfg, discardLogger())

		tenant := testTenant(int64Ptr(1000), 0, 100000, 4096)
		vk := testVKey(tenant.ID, 0)

		if _, err := ctrl.Reserve(ctx, ReserveRequest{
			Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 200, MaxOutputTokens: 300,
		}); err != nil {
			t.Fatalf("reserve A failed: %v", err)
		}

		tenant.TotalQuotaTokens = int64Ptr(200)
		_, _ = ctrl.Reserve(ctx, ReserveRequest{
			Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 50, MaxOutputTokens: 50,
		})

		// Advance clock past LeaseTTL so sweeping lease A refunds 500 tokens when total_cap=200.
		m.SetTime(base.Add(40 * time.Second))
		m.FastForward(40 * time.Second)

		if _, err := ctrl.Reserve(ctx, ReserveRequest{
			Tenant: tenant, VirtualKey: vk, EstimatedInputTokens: 20, MaxOutputTokens: 30,
		}); err != nil {
			t.Fatalf("reserve after sweep failed: %v", err)
		}
		// Clamped remaining (200) - new reserve (50) = 150.
		if got := m.HGet(quotaKey(tenant.ID.String()), "remaining"); got != "150" {
			t.Fatalf("remaining after sweep + reserve = %s, want 150 (clamped at 200 before deduction)", got)
		}
	})
}
