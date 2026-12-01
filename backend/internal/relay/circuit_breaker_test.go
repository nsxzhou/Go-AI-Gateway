package relay

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
)

func TestCircuitBreakerConsecutiveFailureLifecycle(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	reg := NewCircuitRegistry(config.CircuitBreakerConfig{
		ConsecutiveFailures:      3,
		WindowDuration:           30 * time.Second,
		WindowMinSamples:         20,
		FailureRateThreshold:     0.5,
		OpenCooldown:             30 * time.Second,
		HalfOpenMaxProbes:        2,
		HalfOpenSuccessThreshold: 2,
	})
	reg.nowFn = func() time.Time { return now }

	chID := uuid.New()

	// Neutral outcomes never trip or change consecutive failure counts.
	for i := 0; i < 5; i++ {
		p, ok := reg.Acquire(chID)
		if !ok {
			t.Fatalf("expected closed channel to acquire at %d", i)
		}
		p.Finish(OutcomeNeutral)
	}

	// 2 failures -> 1 success resets consecutive failures.
	for i := 0; i < 2; i++ {
		p, _ := reg.Acquire(chID)
		p.Finish(OutcomeFailure)
	}
	p, _ := reg.Acquire(chID)
	p.Finish(OutcomeSuccess)
	if snap := reg.Snapshot(chID); snap.State != CircuitClosed || snap.ConsecutiveFailures != 0 {
		t.Fatalf("expected closed/0 after success reset, got %+v", snap)
	}

	// 3 consecutive failures trip to Open.
	for i := 0; i < 3; i++ {
		p, ok := reg.Acquire(chID)
		if !ok {
			t.Fatalf("expected closed channel to allow before trip")
		}
		p.Finish(OutcomeFailure)
	}
	snap := reg.Snapshot(chID)
	if snap.State != CircuitOpen || snap.OpenUntil == nil {
		t.Fatalf("expected open state with open_until, got %+v", snap)
	}
	if _, ok := reg.Acquire(chID); ok {
		t.Fatal("expected Open channel to reject acquire during cooldown")
	}

	// Advance past cooldown -> Half-Open allows up to 2 concurrent probes; 3rd skips.
	now = now.Add(30 * time.Second)
	p1, ok1 := reg.Acquire(chID)
	p2, ok2 := reg.Acquire(chID)
	_, ok3 := reg.Acquire(chID)
	if !ok1 || !ok2 || ok3 {
		t.Fatalf("unexpected half-open probe acquisition: ok1=%v ok2=%v ok3=%v", ok1, ok2, ok3)
	}

	// Neutral finish returns slot without affecting probe success counter; a new probe can enter.
	p2.Finish(OutcomeNeutral)
	p2.Finish(OutcomeNeutral) // idempotent double finish must not double-decrement
	p4, ok4 := reg.Acquire(chID)
	if !ok4 {
		t.Fatal("expected neutral release to restore half-open probe slot")
	}

	// Probe failure immediately trips back to Open.
	p1.Finish(OutcomeFailure)
	if snap := reg.Snapshot(chID); snap.State != CircuitOpen {
		t.Fatalf("expected probe failure to reopen circuit, got %+v", snap)
	}
	p4.Finish(OutcomeSuccess) // late finish after reopen must not corrupt state

	// Advance cooldown again and achieve 2 consecutive Half-Open successes -> Closed.
	now = now.Add(30 * time.Second)
	s1, ok := reg.Acquire(chID)
	if !ok {
		t.Fatal("expected first recovery probe")
	}
	s1.Finish(OutcomeSuccess)
	if snap := reg.Snapshot(chID); snap.State != CircuitHalfOpen {
		t.Fatalf("expected still half_open after 1 success, got %+v", snap)
	}
	s2, ok := reg.Acquire(chID)
	if !ok {
		t.Fatal("expected second recovery probe")
	}
	s2.Finish(OutcomeSuccess)
	if snap := reg.Snapshot(chID); snap.State != CircuitClosed || snap.ConsecutiveFailures != 0 {
		t.Fatalf("expected closed after 2 half-open successes, got %+v", snap)
	}
}

func TestCircuitBreakerSlidingWindowRateAndManualReset(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	reg := NewCircuitRegistry(config.CircuitBreakerConfig{
		ConsecutiveFailures:      10, // high so window rate triggers first
		WindowDuration:           30 * time.Second,
		WindowMinSamples:         6,
		FailureRateThreshold:     0.5,
		OpenCooldown:             30 * time.Second,
		HalfOpenMaxProbes:        1,
		HalfOpenSuccessThreshold: 1,
	})
	reg.nowFn = func() time.Time { return now }

	chID := uuid.New()
	// Alternating F, S, F, S, F, F => 4/6 failures >= 0.5 while max consecutive failures = 2 < 10.
	outcomes := []CircuitOutcome{
		OutcomeFailure, OutcomeSuccess, OutcomeFailure,
		OutcomeSuccess, OutcomeFailure, OutcomeFailure,
	}
	for _, out := range outcomes {
		p, ok := reg.Acquire(chID)
		if !ok {
			t.Fatal("expected acquire before window trip")
		}
		p.Finish(out)
		now = now.Add(time.Second)
	}
	if snap := reg.Snapshot(chID); snap.State != CircuitOpen {
		t.Fatalf("expected window failure rate to trip Open, got %+v", snap)
	}

	// Manual reset immediately restores Closed and clears sliding buckets.
	reg.Reset(chID)
	if snap := reg.Snapshot(chID); snap.State != CircuitClosed || snap.ConsecutiveFailures != 0 || snap.OpenUntil != nil {
		t.Fatalf("expected clean Closed state after Reset, got %+v", snap)
	}
}

func TestCircuitBreakerConcurrentRace(t *testing.T) {
	reg := NewCircuitRegistry(config.CircuitBreakerConfig{
		ConsecutiveFailures:      4,
		WindowDuration:           10 * time.Second,
		WindowMinSamples:         8,
		FailureRateThreshold:     0.5,
		OpenCooldown:             5 * time.Millisecond,
		HalfOpenMaxProbes:        2,
		HalfOpenSuccessThreshold: 2,
	})
	chID := uuid.New()
	var wg sync.WaitGroup
	var acquired atomic.Int64
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				if p, ok := reg.Acquire(chID); ok {
					acquired.Add(1)
					switch (id + i) % 3 {
					case 0:
						p.Finish(OutcomeFailure)
					case 1:
						p.Finish(OutcomeSuccess)
					default:
						p.Finish(OutcomeNeutral)
					}
				}
				_ = reg.Snapshots()
				if i%17 == 0 {
					time.Sleep(time.Millisecond)
				}
			}
		}(g)
	}
	wg.Wait()
	if acquired.Load() == 0 {
		t.Fatal("expected concurrent acquires")
	}
}
