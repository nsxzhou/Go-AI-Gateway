package admission

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

const (
	ModeRedisLua      = "redis_lua"
	ModeLocalFallback = "local_fallback"
	ModeUntracked     = "redis_untracked"

	localLeasePrefix     = "local-"
	untrackedLeasePrefix = "untracked-"
)

// ReserveRequest describes a pre-execution Quota Reservation check.
type ReserveRequest struct {
	Tenant               domain.Tenant
	VirtualKey           domain.VirtualKey
	EstimatedInputTokens int32
	MaxOutputTokens      int32
}

// Lease represents an active Reservation handle produced by Reserve.
type Lease struct {
	LeaseID        string
	ReservedTokens int32
	Mode           string
}

// CommitRequest describes post-response Quota Settlement for a Lease.
type CommitRequest struct {
	LeaseID           string
	TenantID          uuid.UUID
	TPMLimit          int64
	ActualTotalTokens int32
}

// StatsSnapshot holds lock-free atomic admission metrics for observability hooks.
type StatsSnapshot struct {
	AllowedTotal          int64
	RejectedQuotaTotal    int64
	RejectedRateTotal     int64
	Rejected400Total      int64
	DegradedLocalTotal    int64
	RedisLeaseSweptTotal  int64
	CommitSuccessTotal    int64
	CommitExpiredTotal    int64
	CommitFailedTotal     int64
}

// Controller enforces three-stage token Quota Reservation and Settlement via Redis Lua
// with automatic Fail-Open + 1/N local token-bucket degradation when Redis is unavailable.
type Controller struct {
	rdb      redis.UniversalClient
	cfg      config.AdmissionConfig
	logger   *slog.Logger
	fallback *localFallbackLimiter
	nowFn    func() time.Time

	cooldownUntilUnixNano atomic.Int64

	allowedTotal         atomic.Int64
	rejectedQuotaTotal   atomic.Int64
	rejectedRateTotal    atomic.Int64
	rejected400Total     atomic.Int64
	degradedLocalTotal   atomic.Int64
	redisLeaseSweptTotal atomic.Int64
	commitSuccessTotal   atomic.Int64
	commitExpiredTotal   atomic.Int64
	commitFailedTotal    atomic.Int64
}

// NewController constructs an admission Controller using cfg defaults when unset.
func NewController(rdb redis.UniversalClient, cfg config.AdmissionConfig, logger *slog.Logger) (*Controller, error) {
	if cfg.ClusterNodes < 1 {
		cfg.ClusterNodes = 1
	}
	if cfg.LeaseTTL <= 0 {
		cfg.LeaseTTL = 180 * time.Second
	}
	if cfg.RedisTimeout <= 0 {
		cfg.RedisTimeout = 150 * time.Millisecond
	}
	if cfg.FallbackCooldown <= 0 {
		cfg.FallbackCooldown = 3 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}

	nowFn := time.Now
	return &Controller{
		rdb:      rdb,
		cfg:      cfg,
		logger:   logger,
		fallback: newLocalFallbackLimiter(cfg.ClusterNodes, nowFn),
		nowFn:    nowFn,
	}, nil
}

// Stats returns a point-in-time atomic snapshot of admission counters.
func (c *Controller) Stats() StatsSnapshot {
	return StatsSnapshot{
		AllowedTotal:         c.allowedTotal.Load(),
		RejectedQuotaTotal:   c.rejectedQuotaTotal.Load(),
		RejectedRateTotal:    c.rejectedRateTotal.Load(),
		Rejected400Total:     c.rejected400Total.Load(),
		DegradedLocalTotal:   c.degradedLocalTotal.Load(),
		RedisLeaseSweptTotal: c.redisLeaseSweptTotal.Load(),
		CommitSuccessTotal:   c.commitSuccessTotal.Load(),
		CommitExpiredTotal:   c.commitExpiredTotal.Load(),
		CommitFailedTotal:    c.commitFailedTotal.Load(),
	}
}

// Reserve validates static 400 bounds and executes atomic Redis Lua admission (or 1/N local fallback).
func (c *Controller) Reserve(ctx context.Context, req ReserveRequest) (Lease, error) {
	estIn := max(int64(0), int64(req.EstimatedInputTokens))
	maxOut := max(int64(0), int64(req.MaxOutputTokens))
	reserved64 := estIn + maxOut
	reserved32 := clampInt32(reserved64)

	if err := c.validateStaticLimits(req.Tenant, reserved64); err != nil {
		c.rejected400Total.Add(1)
		return Lease{}, err
	}

	// If Redis is nil or currently in a failure cooldown window, fail-open immediately via 1/N local bucket.
	if c.rdb == nil || c.inCooldown() {
		return c.reserveFallback(req, reserved32)
	}

	leaseID := uuid.NewString()
	totalCap := int64(-1)
	snapshotUsed := max(int64(0), req.Tenant.UsedQuotaTokens)
	if req.Tenant.TotalQuotaTokens != nil {
		totalCap = *req.Tenant.TotalQuotaTokens
	}

	leaseTTLMs := max(int64(1000), c.cfg.LeaseTTL.Milliseconds())
	// Keep Redis key safety PEXPIRE strictly longer than leaseTTL so late commits or long-idle sweeps remain accurate.
	leasePexpireMs := leaseTTLMs + 60000

	tid := req.Tenant.ID.String()
	vkid := req.VirtualKey.ID.String()
	keys := []string{
		quotaKey(tid),
		tpmKey(tid),
		leasesExpKey(tid),
		leaseKey(tid, leaseID),
		vkeyRLKey(tid, vkid),
	}

	opCtx, cancel := context.WithTimeout(ctx, c.cfg.RedisTimeout)
	defer cancel()

	res, err := reserveScript.Run(opCtx, c.rdb, keys,
		leaseID,
		reserved64,
		leaseTTLMs,
		leasePexpireMs,
		totalCap,
		snapshotUsed,
		req.Tenant.TPMLimit,
		req.VirtualKey.RPMLimit,
		leasePrefix(tid),
	).Result()
	if err != nil {
		if errors.Is(err, context.Canceled) && ctx.Err() != nil {
			return Lease{}, ctx.Err()
		}
		c.enterCooldown(err)
		return c.reserveFallback(req, reserved32)
	}

	c.clearCooldown()
	return c.interpretReserveResult(res, leaseID, reserved32)
}

func (c *Controller) validateStaticLimits(tenant domain.Tenant, reserved int64) error {
	if reserved > int64(tenant.MaxSingleRequestTokens) {
		return newBadRequestError(
			ErrCodeInvalidRequest,
			fmt.Sprintf("estimated request tokens (%d) exceed max_single_request_tokens (%d)", reserved, tenant.MaxSingleRequestTokens),
		)
	}
	if tenant.TotalQuotaTokens != nil && reserved > *tenant.TotalQuotaTokens {
		return newBadRequestError(
			ErrCodeInvalidRequest,
			fmt.Sprintf("estimated request tokens (%d) exceed tenant total_quota_tokens (%d)", reserved, *tenant.TotalQuotaTokens),
		)
	}
	if tenant.TPMLimit > 0 && reserved > tenant.TPMLimit {
		return newBadRequestError(
			ErrCodeInvalidRequest,
			fmt.Sprintf("estimated request tokens (%d) exceed tenant tpm_limit (%d)", reserved, tenant.TPMLimit),
		)
	}
	return nil
}

func (c *Controller) interpretReserveResult(raw any, leaseID string, reserved32 int32) (Lease, error) {
	arr, ok := raw.([]any)
	if !ok || len(arr) < 4 {
		c.enterCooldown(fmt.Errorf("unexpected lua reserve response type %T", raw))
		return Lease{}, fmt.Errorf("unexpected redis reserve response")
	}

	okFlag, _ := toInt64(arr[0])
	reason, _ := arr[1].(string)
	arg2, _ := toInt64(arr[2])
	sweptCount, _ := toInt64(arr[3])

	if sweptCount > 0 {
		c.redisLeaseSweptTotal.Add(sweptCount)
	}

	if okFlag == 1 {
		c.allowedTotal.Add(1)
		if arg2 == 0 {
			return Lease{
				LeaseID:        untrackedLeasePrefix + leaseID,
				ReservedTokens: reserved32,
				Mode:           ModeUntracked,
			}, nil
		}
		return Lease{
			LeaseID:        leaseID,
			ReservedTokens: reserved32,
			Mode:           ModeRedisLua,
		}, nil
	}

	retryAfter := int(max(int64(1), arg2))
	switch reason {
	case "quota_exceeded":
		c.rejectedQuotaTotal.Add(1)
		return Lease{}, newRateLimitError(ErrCodeQuotaExceeded, "tenant token quota exhausted", retryAfter)
	case "rate_limit_exceeded_tpm":
		c.rejectedRateTotal.Add(1)
		return Lease{}, newRateLimitError(ErrCodeRateLimitExceeded, "tenant TPM rate limit exceeded", retryAfter)
	case "rate_limit_exceeded_rpm":
		c.rejectedRateTotal.Add(1)
		return Lease{}, newRateLimitError(ErrCodeRateLimitExceeded, "virtual key RPM rate limit exceeded", retryAfter)
	default:
		c.rejectedRateTotal.Add(1)
		return Lease{}, newRateLimitError(ErrCodeRateLimitExceeded, "rate limit exceeded", retryAfter)
	}
}

func (c *Controller) reserveFallback(req ReserveRequest, reserved32 int32) (Lease, error) {
	c.degradedLocalTotal.Add(1)
	if err := c.fallback.allow(
		req.Tenant.ID,
		req.Tenant.TPMLimit,
		req.Tenant.MaxSingleRequestTokens,
		req.VirtualKey.ID,
		req.VirtualKey.RPMLimit,
		int64(reserved32),
	); err != nil {
		c.rejectedRateTotal.Add(1)
		return Lease{}, err
	}
	c.allowedTotal.Add(1)
	return Lease{
		LeaseID:        localLeasePrefix + uuid.NewString(),
		ReservedTokens: reserved32,
		Mode:           ModeLocalFallback,
	}, nil
}

// Commit settles a Reservation against actual token usage using a bounded short Redis timeout.
// Errors are logged and counted without failing or blocking the client response path.
func (c *Controller) Commit(_ context.Context, req CommitRequest) error {
	if req.LeaseID == "" ||
		strings.HasPrefix(req.LeaseID, localLeasePrefix) ||
		strings.HasPrefix(req.LeaseID, untrackedLeasePrefix) ||
		strings.HasPrefix(req.LeaseID, "noop-") {
		return nil
	}
	if c.rdb == nil {
		return nil
	}

	tid := req.TenantID.String()
	keys := []string{
		quotaKey(tid),
		tpmKey(tid),
		leasesExpKey(tid),
		leaseKey(tid, req.LeaseID),
	}

	actual := max(int64(0), int64(req.ActualTotalTokens))
	opCtx, cancel := context.WithTimeout(context.Background(), c.cfg.RedisTimeout)
	defer cancel()

	res, err := commitScript.Run(opCtx, c.rdb, keys, req.LeaseID, actual, req.TPMLimit).Result()
	if err != nil {
		c.commitFailedTotal.Add(1)
		c.logger.Warn("redis admission commit failed; lease will self-heal on TTL sweep",
			slog.String("tenant_id", tid),
			slog.String("lease_id", req.LeaseID),
			slog.String("error", err.Error()),
		)
		return nil
	}

	arr, ok := res.([]any)
	if !ok || len(arr) < 2 {
		c.commitFailedTotal.Add(1)
		return nil
	}
	okFlag, _ := toInt64(arr[0])
	if okFlag == 1 {
		c.commitSuccessTotal.Add(1)
	} else {
		c.commitExpiredTotal.Add(1)
		c.logger.Warn("redis admission commit skipped for expired or missing lease",
			slog.String("tenant_id", tid),
			slog.String("lease_id", req.LeaseID),
		)
	}
	return nil
}

func (c *Controller) inCooldown() bool {
	until := c.cooldownUntilUnixNano.Load()
	return until > 0 && c.nowFn().UnixNano() < until
}

func (c *Controller) enterCooldown(err error) {
	until := c.nowFn().Add(c.cfg.FallbackCooldown).UnixNano()
	prev := c.cooldownUntilUnixNano.Swap(until)
	if prev == 0 || c.nowFn().UnixNano() >= prev {
		c.logger.Warn("redis admission unreachable; switching to 1/N local fallback",
			slog.Duration("cooldown", c.cfg.FallbackCooldown),
			slog.String("error", err.Error()),
		)
	}
}

func (c *Controller) clearCooldown() {
	c.cooldownUntilUnixNano.Store(0)
}

func (c *Controller) setClockForTest(fn func() time.Time) {
	c.nowFn = fn
	c.fallback.nowFn = fn
}

func quotaKey(tenantID string) string      { return "gw:quota:{" + tenantID + "}" }
func tpmKey(tenantID string) string        { return "gw:tpm:{" + tenantID + "}" }
func leasesExpKey(tenantID string) string  { return "gw:leases:exp:{" + tenantID + "}" }
func leasePrefix(tenantID string) string   { return "gw:lease:{" + tenantID + "}:" }
func leaseKey(tenantID, id string) string  { return "gw:lease:{" + tenantID + "}:" + id }
func vkeyRLKey(tenantID, id string) string { return "gw:vkey_rl:{" + tenantID + "}:" + id }

func toInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case float64:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func clampInt32(v int64) int32 {
	if v <= 0 {
		return 0
	}
	if v > int64(^uint32(0)>>1) {
		return int32(^uint32(0) >> 1)
	}
	return int32(v)
}
