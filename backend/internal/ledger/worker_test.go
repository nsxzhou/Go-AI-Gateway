package ledger

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

func validEntry(reqID string, tokens int32) domain.LedgerEntry {
	return domain.LedgerEntry{
		RequestID:    reqID,
		TenantID:     uuid.New(),
		VirtualKeyID: uuid.New(),
		Endpoint:     domain.EndpointChatCompletions,
		TotalTokens:  tokens,
		HTTPStatus:   200,
		CreatedAt:    time.Now().UTC(),
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func TestWorkerIgnoresCanceledCallerContextAndDrainsOnShutdown(t *testing.T) {
	var mu sync.Mutex
	var flushed []domain.LedgerEntry

	w := newWorkerWithFlusher(func(_ context.Context, entries []domain.LedgerEntry) error {
		mu.Lock()
		defer mu.Unlock()
		flushed = append(flushed, entries...)
		return nil
	}, config.LedgerConfig{
		QueueSize:     64,
		BatchSize:     10,
		FlushInterval: time.Hour, // force drain purely via Shutdown
	}, discardLogger())
	w.Start()

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	for i := 0; i < 7; i++ {
		w.Record(canceledCtx, validEntry("req-"+uuid.NewString(), 100))
	}

	if err := w.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}

	mu.Lock()
	gotLen := len(flushed)
	mu.Unlock()
	if gotLen != 7 {
		t.Fatalf("flushed %d entries, want 7 (must ignore canceled caller context)", gotLen)
	}

	stats := w.Stats()
	if stats.EnqueuedTotal != 7 || stats.FlushedTotal != 7 || stats.DroppedTotal != 0 || stats.QueueDepth != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestWorkerNonBlockingDropWhenFullAndConcurrentRecordShutdownRace(t *testing.T) {
	gate := make(chan struct{})
	w := newWorkerWithFlusher(func(ctx context.Context, _ []domain.LedgerEntry) error {
		select {
		case <-gate:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}, config.LedgerConfig{
		QueueSize:     4,
		BatchSize:     1,
		FlushInterval: 10 * time.Millisecond,
	}, discardLogger())
	w.Start()

	// Fill channel while worker blocks on the first entry in flusher.
	for i := 0; i < 20; i++ {
		w.Record(context.Background(), validEntry("fill-"+uuid.NewString(), 10))
	}

	// Ensure concurrent Record calls during Shutdown never panic.
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				w.Record(context.Background(), validEntry("race-"+uuid.NewString(), 5))
			}
		}()
	}

	close(gate)
	if err := w.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	wg.Wait()

	if w.Stats().DroppedTotal == 0 {
		t.Fatalf("expected non-zero DroppedTotal when queue capacity=4 is saturated")
	}
}

func TestWorkerPermanentErrorIsolationAndShutdownTimeout(t *testing.T) {
	var mu sync.Mutex
	var saved []string

	w := newWorkerWithFlusher(func(_ context.Context, entries []domain.LedgerEntry) error {
		for _, e := range entries {
			if e.RequestID == "bad-fk" {
				return &pgconn.PgError{Code: "23503", Message: "foreign key violation"}
			}
		}
		mu.Lock()
		for _, e := range entries {
			saved = append(saved, e.RequestID)
		}
		mu.Unlock()
		return nil
	}, config.LedgerConfig{
		QueueSize:     32,
		BatchSize:     3,
		FlushInterval: 20 * time.Millisecond,
	}, discardLogger())
	w.Start()

	w.Record(context.Background(), validEntry("good-1", 10))
	w.Record(context.Background(), validEntry("bad-fk", 20))
	w.Record(context.Background(), validEntry("good-2", 30))

	if err := w.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown failed: %v", err)
	}
	mu.Lock()
	gotSaved := append([]string(nil), saved...)
	mu.Unlock()
	if len(gotSaved) != 2 || gotSaved[0] != "good-1" || gotSaved[1] != "good-2" {
		t.Fatalf("expected good rows preserved around bad row isolation, got %v", gotSaved)
	}
	if stats := w.Stats(); stats.FlushedTotal != 2 || stats.DroppedTotal != 1 {
		t.Fatalf("unexpected isolation stats: %+v", stats)
	}

	// Verify Shutdown returns timeout error instead of hanging indefinitely if DB blocks.
	var started atomic.Bool
	wHang := newWorkerWithFlusher(func(ctx context.Context, _ []domain.LedgerEntry) error {
		started.Store(true)
		<-ctx.Done()
		return ctx.Err()
	}, config.LedgerConfig{
		QueueSize:     8,
		BatchSize:     1,
		FlushInterval: 10 * time.Millisecond,
	}, discardLogger())
	wHang.Start()
	wHang.Record(context.Background(), validEntry("hang-1", 10))
	for !started.Load() {
		time.Sleep(5 * time.Millisecond)
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	err := wHang.Shutdown(shutCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded on hung flusher shutdown, got %v", err)
	}
}
