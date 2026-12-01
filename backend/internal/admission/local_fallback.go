package admission

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	localBucketPruneThreshold = 1024
	localBucketStaleAfter     = 10 * time.Minute
)

type localTokenBucket struct {
	tokens     int64
	rem        int64
	lastRefill time.Time
	lastRate   int64
	lastCap    int64
}

func (b *localTokenBucket) refill(now time.Time, ratePerMin, capacity int64) {
	if b.lastRefill.IsZero() {
		b.tokens = capacity
		b.rem = 0
		b.lastRefill = now
		b.lastRate = ratePerMin
		b.lastCap = capacity
		return
	}
	if b.lastCap != capacity || b.lastRate != ratePerMin {
		if b.tokens > capacity {
			b.tokens = capacity
		}
		b.lastRate = ratePerMin
		b.lastCap = capacity
	}
	if !now.After(b.lastRefill) {
		return
	}
	elapsedMs := now.Sub(b.lastRefill).Milliseconds()
	if elapsedMs > 60000 {
		elapsedMs = 60000
	}
	num := elapsedMs*ratePerMin + b.rem
	added := num / 60000
	b.rem = num % 60000
	b.tokens += added
	if b.tokens >= capacity {
		b.tokens = capacity
		b.rem = 0
	}
	b.lastRefill = now
}

// localFallbackLimiter implements a per-node 1/N token bucket rate limiter used when Redis is unreachable.
// Total long-term Tenant Quota runs Fail-Open in this mode while static 400 limits remain enforced.
type localFallbackLimiter struct {
	mu           sync.Mutex
	clusterNodes int
	tpmBuckets   map[uuid.UUID]*localTokenBucket
	rpmBuckets   map[uuid.UUID]*localTokenBucket
	nowFn        func() time.Time
}

func newLocalFallbackLimiter(clusterNodes int, nowFn func() time.Time) *localFallbackLimiter {
	if clusterNodes < 1 {
		clusterNodes = 1
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &localFallbackLimiter{
		clusterNodes: clusterNodes,
		tpmBuckets:   make(map[uuid.UUID]*localTokenBucket),
		rpmBuckets:   make(map[uuid.UUID]*localTokenBucket),
		nowFn:        nowFn,
	}
}

func (l *localFallbackLimiter) allow(tenantID uuid.UUID, tpmLimit int64, maxSingle int32, vkeyID uuid.UUID, rpmLimit int32, reserved int64) error {
	now := l.nowFn()
	l.mu.Lock()
	defer l.mu.Unlock()

	l.maybePruneLocked(now)

	var tpmBucket *localTokenBucket
	var tpmRate, tpmCap int64
	if tpmLimit > 0 {
		tpmRate = max(int64(1), tpmLimit/int64(l.clusterNodes))
		// Keep burst capacity at least MaxSingleRequestTokens (capped at TPMLimit) so large N
		// does not starve default-4096 requests on fallback.
		tpmCap = min(tpmLimit, max(tpmRate, int64(maxSingle)))
		tpmBucket = l.tpmBuckets[tenantID]
		if tpmBucket == nil {
			tpmBucket = &localTokenBucket{}
			l.tpmBuckets[tenantID] = tpmBucket
		}
		tpmBucket.refill(now, tpmRate, tpmCap)
		if tpmBucket.tokens < reserved {
			deficit := reserved - tpmBucket.tokens
			retryAfter := int(math.Ceil(float64(deficit*60) / float64(tpmRate)))
			return newRateLimitError(
				ErrCodeRateLimitExceeded,
				fmt.Sprintf("tenant local fallback TPM rate limit exceeded (1/%d share)", l.clusterNodes),
				max(1, retryAfter),
			)
		}
	}

	var rpmBucket *localTokenBucket
	if rpmLimit > 0 {
		rpmRate := max(int64(1), int64(rpmLimit)/int64(l.clusterNodes))
		rpmBucket = l.rpmBuckets[vkeyID]
		if rpmBucket == nil {
			rpmBucket = &localTokenBucket{}
			l.rpmBuckets[vkeyID] = rpmBucket
		}
		rpmBucket.refill(now, rpmRate, rpmRate)
		if rpmBucket.tokens < 1 {
			retryAfter := int(math.Ceil(60.0 / float64(rpmRate)))
			return newRateLimitError(
				ErrCodeRateLimitExceeded,
				fmt.Sprintf("virtual key local fallback RPM rate limit exceeded (1/%d share)", l.clusterNodes),
				max(1, retryAfter),
			)
		}
	}

	if tpmBucket != nil {
		tpmBucket.tokens -= reserved
	}
	if rpmBucket != nil {
		rpmBucket.tokens--
	}
	return nil
}

func (l *localFallbackLimiter) maybePruneLocked(now time.Time) {
	if len(l.tpmBuckets) > localBucketPruneThreshold {
		for k, b := range l.tpmBuckets {
			if now.Sub(b.lastRefill) > localBucketStaleAfter {
				delete(l.tpmBuckets, k)
			}
		}
	}
	if len(l.rpmBuckets) > localBucketPruneThreshold {
		for k, b := range l.rpmBuckets {
			if now.Sub(b.lastRefill) > localBucketStaleAfter {
				delete(l.rpmBuckets, k)
			}
		}
	}
}
