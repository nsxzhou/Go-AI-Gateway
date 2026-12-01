package relay

import (
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
)

// CircuitState represents the three-state health lifecycle of an upstream Channel.
type CircuitState string

const (
	CircuitClosed   CircuitState = "closed"
	CircuitOpen     CircuitState = "open"
	CircuitHalfOpen CircuitState = "half_open"
)

// CircuitOutcome classifies the completed result of a single Channel attempt.
type CircuitOutcome int

const (
	OutcomeNeutral CircuitOutcome = iota
	OutcomeSuccess
	OutcomeFailure
)

// ChannelCircuitSnapshot exposes a point-in-time read-only view of a Channel circuit breaker.
type ChannelCircuitSnapshot struct {
	ChannelID           uuid.UUID    `json:"channel_id"`
	State               CircuitState `json:"circuit_state"`
	ConsecutiveFailures int          `json:"consecutive_failures"`
	OpenUntil           *time.Time   `json:"open_until,omitempty"`
}

type windowBucket struct {
	sec      int64
	success  int
	failures int
}

type channelBreaker struct {
	mu                  sync.Mutex
	state               CircuitState
	consecutiveFailures int
	openUntil           time.Time
	halfOpenProbes      int
	halfOpenSuccesses   int
	buckets             []windowBucket
}

// ProbePermit tracks a single acquired Channel execution slot and releases/records outcome once.
type ProbePermit struct {
	reg       *CircuitRegistry
	channelID uuid.UUID
	halfOpen  bool
	once      sync.Once
}

// Finish records the attempt outcome and releases any Half-Open probe slot. Safe to call multiple times.
func (p *ProbePermit) Finish(outcome CircuitOutcome) {
	if p == nil || p.reg == nil {
		return
	}
	p.once.Do(func() {
		p.reg.finish(p.channelID, p.halfOpen, outcome)
	})
}

// CircuitRegistry manages per-Channel three-state circuit breakers in local process memory.
type CircuitRegistry struct {
	cfg   config.CircuitBreakerConfig
	nowFn func() time.Time

	mu       sync.RWMutex
	breakers map[uuid.UUID]*channelBreaker
}

// NewCircuitRegistry constructs a CircuitRegistry with normalized defaults.
func NewCircuitRegistry(cfg config.CircuitBreakerConfig) *CircuitRegistry {
	if cfg.ConsecutiveFailures < 1 {
		cfg.ConsecutiveFailures = 5
	}
	if cfg.WindowDuration < time.Second {
		cfg.WindowDuration = 30 * time.Second
	}
	if cfg.WindowMinSamples < 1 {
		cfg.WindowMinSamples = 10
	}
	if cfg.FailureRateThreshold <= 0 || cfg.FailureRateThreshold > 1 {
		cfg.FailureRateThreshold = 0.5
	}
	if cfg.OpenCooldown <= 0 {
		cfg.OpenCooldown = 30 * time.Second
	}
	if cfg.HalfOpenMaxProbes < 1 {
		cfg.HalfOpenMaxProbes = 2
	}
	if cfg.HalfOpenSuccessThreshold < 1 {
		cfg.HalfOpenSuccessThreshold = 2
	}
	return &CircuitRegistry{
		cfg:      cfg,
		nowFn:    func() time.Time { return time.Now().UTC() },
		breakers: make(map[uuid.UUID]*channelBreaker),
	}
}

// CanAcquire reports whether channelID currently has capacity without mutating Half-Open probe slots.
func (r *CircuitRegistry) CanAcquire(channelID uuid.UUID) bool {
	if r == nil || channelID == uuid.Nil {
		return true
	}
	b := r.getBreaker(channelID)
	if b == nil {
		return true
	}
	now := r.nowFn()
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case CircuitClosed:
		return true
	case CircuitOpen:
		return !now.Before(b.openUntil) && r.cfg.HalfOpenMaxProbes > 0
	case CircuitHalfOpen:
		return b.halfOpenProbes < r.cfg.HalfOpenMaxProbes
	default:
		return true
	}
}

// Acquire checks Channel availability and reserves a Half-Open probe slot when applicable.
func (r *CircuitRegistry) Acquire(channelID uuid.UUID) (*ProbePermit, bool) {
	if r == nil || channelID == uuid.Nil {
		return &ProbePermit{}, true
	}
	b := r.getOrCreateBreaker(channelID)
	now := r.nowFn()

	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case CircuitClosed:
		return &ProbePermit{reg: r, channelID: channelID}, true
	case CircuitOpen:
		if now.Before(b.openUntil) {
			return nil, false
		}
		b.state = CircuitHalfOpen
		b.halfOpenProbes = 0
		b.halfOpenSuccesses = 0
		fallthrough
	case CircuitHalfOpen:
		if b.halfOpenProbes >= r.cfg.HalfOpenMaxProbes {
			return nil, false
		}
		b.halfOpenProbes++
		return &ProbePermit{reg: r, channelID: channelID, halfOpen: true}, true
	default:
		return &ProbePermit{reg: r, channelID: channelID}, true
	}
}

func (r *CircuitRegistry) finish(channelID uuid.UUID, acquiredHalfOpen bool, outcome CircuitOutcome) {
	b := r.getOrCreateBreaker(channelID)
	now := r.nowFn()

	b.mu.Lock()
	defer b.mu.Unlock()

	if acquiredHalfOpen && b.halfOpenProbes > 0 {
		b.halfOpenProbes--
	}

	if outcome == OutcomeNeutral {
		return
	}

	switch b.state {
	case CircuitClosed:
		r.recordWindowLocked(b, now, outcome == OutcomeSuccess)
		if outcome == OutcomeSuccess {
			b.consecutiveFailures = 0
			return
		}
		b.consecutiveFailures++
		total, failures := r.windowCountsLocked(b, now)
		rateTripped := total >= r.cfg.WindowMinSamples && float64(failures)/float64(total) >= r.cfg.FailureRateThreshold
		if b.consecutiveFailures >= r.cfg.ConsecutiveFailures || rateTripped {
			r.tripOpenLocked(b, now)
		}
	case CircuitHalfOpen:
		if !acquiredHalfOpen {
			// Ignore late outcome from an older Closed request after state changed.
			return
		}
		if outcome == OutcomeFailure {
			r.tripOpenLocked(b, now)
			return
		}
		b.halfOpenSuccesses++
		if b.halfOpenSuccesses >= r.cfg.HalfOpenSuccessThreshold {
			r.resetLocked(b)
		}
	case CircuitOpen:
		// Stale in-flight Closed failures must not endlessly extend the current Open cooldown.
		return
	}
}

// Reset restores a single Channel circuit breaker immediately to Closed.
func (r *CircuitRegistry) Reset(channelID uuid.UUID) {
	if r == nil || channelID == uuid.Nil {
		return
	}
	b := r.getBreaker(channelID)
	if b == nil {
		return
	}
	b.mu.Lock()
	r.resetLocked(b)
	b.mu.Unlock()
}

// Snapshot returns the current circuit snapshot for channelID (defaults to Closed if unseen).
func (r *CircuitRegistry) Snapshot(channelID uuid.UUID) ChannelCircuitSnapshot {
	snap := ChannelCircuitSnapshot{
		ChannelID: channelID,
		State:     CircuitClosed,
	}
	if r == nil || channelID == uuid.Nil {
		return snap
	}
	b := r.getBreaker(channelID)
	if b == nil {
		return snap
	}
	now := r.nowFn()
	b.mu.Lock()
	defer b.mu.Unlock()
	return r.snapshotLocked(channelID, b, now)
}

// Snapshots returns a copy of all tracked Channel circuit snapshots.
func (r *CircuitRegistry) Snapshots() map[uuid.UUID]ChannelCircuitSnapshot {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	items := make([]struct {
		id uuid.UUID
		b  *channelBreaker
	}, 0, len(r.breakers))
	for id, b := range r.breakers {
		items = append(items, struct {
			id uuid.UUID
			b  *channelBreaker
		}{id: id, b: b})
	}
	r.mu.RUnlock()

	now := r.nowFn()
	out := make(map[uuid.UUID]ChannelCircuitSnapshot, len(items))
	for _, it := range items {
		it.b.mu.Lock()
		out[it.id] = r.snapshotLocked(it.id, it.b, now)
		it.b.mu.Unlock()
	}
	return out
}

func (r *CircuitRegistry) snapshotLocked(id uuid.UUID, b *channelBreaker, now time.Time) ChannelCircuitSnapshot {
	state := b.state
	var openUntil *time.Time
	if state == CircuitOpen {
		if !now.Before(b.openUntil) {
			state = CircuitHalfOpen
		} else {
			t := b.openUntil.UTC()
			openUntil = &t
		}
	}
	return ChannelCircuitSnapshot{
		ChannelID:           id,
		State:               state,
		ConsecutiveFailures: b.consecutiveFailures,
		OpenUntil:           openUntil,
	}
}

func (r *CircuitRegistry) tripOpenLocked(b *channelBreaker, now time.Time) {
	b.state = CircuitOpen
	b.openUntil = now.Add(r.cfg.OpenCooldown)
	b.halfOpenProbes = 0
	b.halfOpenSuccesses = 0
}

func (r *CircuitRegistry) resetLocked(b *channelBreaker) {
	b.state = CircuitClosed
	b.consecutiveFailures = 0
	b.openUntil = time.Time{}
	b.halfOpenProbes = 0
	b.halfOpenSuccesses = 0
	clear(b.buckets)
}

func (r *CircuitRegistry) windowBucketCount() int {
	n := int(r.cfg.WindowDuration / time.Second)
	if n < 1 {
		return 1
	}
	return n
}

func (r *CircuitRegistry) recordWindowLocked(b *channelBreaker, now time.Time, success bool) {
	sec := now.Unix()
	idx := int(sec % int64(len(b.buckets)))
	if idx < 0 {
		idx += len(b.buckets)
	}
	if b.buckets[idx].sec != sec {
		b.buckets[idx] = windowBucket{sec: sec}
	}
	if success {
		b.buckets[idx].success++
	} else {
		b.buckets[idx].failures++
	}
}

func (r *CircuitRegistry) windowCountsLocked(b *channelBreaker, now time.Time) (total int, failures int) {
	cutoff := now.Unix() - int64(len(b.buckets)) + 1
	for _, bk := range b.buckets {
		if bk.sec < cutoff || bk.sec == 0 {
			continue
		}
		total += bk.success + bk.failures
		failures += bk.failures
	}
	return total, failures
}

func (r *CircuitRegistry) getBreaker(id uuid.UUID) *channelBreaker {
	r.mu.RLock()
	b := r.breakers[id]
	r.mu.RUnlock()
	return b
}

func (r *CircuitRegistry) getOrCreateBreaker(id uuid.UUID) *channelBreaker {
	if b := r.getBreaker(id); b != nil {
		return b
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if b := r.breakers[id]; b != nil {
		return b
	}
	b := &channelBreaker{
		state:   CircuitClosed,
		buckets: make([]windowBucket, r.windowBucketCount()),
	}
	r.breakers[id] = b
	return b
}
