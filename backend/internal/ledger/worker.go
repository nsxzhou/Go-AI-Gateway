package ledger

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

const (
	defaultFlushTimeout = 10 * time.Second
	maxBatchRetries     = 2

	batchUpsertLedgerCTE = `
WITH inserted AS (
	INSERT INTO ledger_entries (
		request_id, tenant_id, virtual_key_id, model_id, channel_id,
		endpoint, upstream_model, stream, input_tokens, output_tokens,
		total_tokens, usage_estimated, http_status, ttft_ms, duration_ms,
		error_code, created_at
	)
	SELECT * FROM UNNEST(
		$1::text[], $2::uuid[], $3::uuid[], $4::uuid[], $5::uuid[],
		$6::text[], $7::text[], $8::boolean[], $9::int4[], $10::int4[],
		$11::int4[], $12::boolean[], $13::int4[], $14::int4[], $15::int4[],
		$16::text[], $17::timestamptz[]
	)
	ON CONFLICT (request_id) DO NOTHING
	RETURNING tenant_id, total_tokens
),
agg AS (
	SELECT tenant_id, SUM(total_tokens)::bigint AS delta
	FROM inserted
	WHERE total_tokens > 0
	GROUP BY tenant_id
)
UPDATE tenants t
SET used_quota_tokens = t.used_quota_tokens + agg.delta,
    updated_at = now()
FROM agg
WHERE t.id = agg.tenant_id
`
)

type batchFlusher func(ctx context.Context, entries []domain.LedgerEntry) error

// StatsSnapshot holds lock-free atomic counters and queue depth for observability hooks.
type StatsSnapshot struct {
	EnqueuedTotal    int64
	FlushedTotal     int64
	DroppedTotal     int64
	FlushErrorsTotal int64
	QueueDepth       int
}

// Worker consumes Ledger Entries from a bounded channel and flushes batches into PostgreSQL
// while idempotently accumulating tenants.used_quota_tokens inside the same transaction.
type Worker struct {
	cfg     config.LedgerConfig
	logger  *slog.Logger
	flusher batchFlusher

	mu          sync.RWMutex
	closed      bool
	started     bool
	ch          chan domain.LedgerEntry
	wg          sync.WaitGroup
	flushCtx    context.Context
	flushCancel context.CancelFunc

	enqueuedTotal    atomic.Int64
	flushedTotal     atomic.Int64
	droppedTotal     atomic.Int64
	flushErrorsTotal atomic.Int64
}

// NewWorker constructs an async ledger Worker backed by pool.
func NewWorker(pool *pgxpool.Pool, cfg config.LedgerConfig, logger *slog.Logger) (*Worker, error) {
	if pool == nil {
		return nil, errors.New("postgres pool must not be nil")
	}
	return newWorkerWithFlusher(newPGFlusher(pool), cfg, logger), nil
}

func newWorkerWithFlusher(flusher batchFlusher, cfg config.LedgerConfig, logger *slog.Logger) *Worker {
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = 4096
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 128
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = 500 * time.Millisecond
	}
	if logger == nil {
		logger = slog.Default()
	}
	flushCtx, flushCancel := context.WithCancel(context.Background())
	return &Worker{
		cfg:         cfg,
		logger:      logger,
		flusher:     flusher,
		ch:          make(chan domain.LedgerEntry, cfg.QueueSize),
		flushCtx:    flushCtx,
		flushCancel: flushCancel,
	}
}

// Stats returns a point-in-time snapshot of async ledger queue depth and counters.
func (w *Worker) Stats() StatsSnapshot {
	return StatsSnapshot{
		EnqueuedTotal:    w.enqueuedTotal.Load(),
		FlushedTotal:     w.flushedTotal.Load(),
		DroppedTotal:     w.droppedTotal.Load(),
		FlushErrorsTotal: w.flushErrorsTotal.Load(),
		QueueDepth:       len(w.ch),
	}
}

// Record enqueues a Ledger Entry without blocking the request goroutine.
// Caller context cancellation is intentionally ignored so closed/canceled streams still persist audit records.
func (w *Worker) Record(_ context.Context, entry domain.LedgerEntry) {
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	if err := entry.Validate(); err != nil {
		w.droppedTotal.Add(1)
		w.logger.Warn("dropping invalid ledger entry",
			slog.String("request_id", entry.RequestID),
			slog.String("error", err.Error()),
		)
		return
	}

	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		w.droppedTotal.Add(1)
		return
	}

	select {
	case w.ch <- entry:
		w.enqueuedTotal.Add(1)
	default:
		w.droppedTotal.Add(1)
		w.logger.Warn("ledger queue full; dropping ledger entry",
			slog.String("request_id", entry.RequestID),
			slog.Int("queue_size", w.cfg.QueueSize),
		)
	}
}

// Start launches the background batch-flushing goroutine. Calling Start more than once is a no-op.
func (w *Worker) Start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.started || w.closed {
		return
	}
	w.started = true
	w.wg.Add(1)
	go w.runLoop()
}

// Shutdown closes the ledger channel and waits for all buffered entries to flush within ctx.
func (w *Worker) Shutdown(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}

	w.mu.Lock()
	if !w.closed {
		w.closed = true
		close(w.ch)
	}
	started := w.started
	w.mu.Unlock()

	if !started {
		w.flushCancel()
		return nil
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		w.wg.Wait()
	}()

	select {
	case <-done:
		w.flushCancel()
		return nil
	case <-ctx.Done():
		// Cancel in-flight DB writes only once the caller's shutdown deadline expires.
		w.flushCancel()
		<-done
		return fmt.Errorf("ledger shutdown timed out with %d queued entries: %w", len(w.ch), ctx.Err())
	}
}

func (w *Worker) runLoop() {
	defer w.wg.Done()

	ticker := time.NewTicker(w.cfg.FlushInterval)
	defer ticker.Stop()

	batch := make([]domain.LedgerEntry, 0, w.cfg.BatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		w.flushWithRetry(batch)
		clear(batch)
		batch = batch[:0]
	}

	for {
		select {
		case entry, ok := <-w.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, entry)
			if len(batch) >= w.cfg.BatchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (w *Worker) flushWithRetry(batch []domain.LedgerEntry) {
	if w.flushCtx.Err() != nil {
		w.droppedTotal.Add(int64(len(batch)))
		return
	}

	var err error
	for attempt := 0; attempt <= maxBatchRetries; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(attempt) * 50 * time.Millisecond
			timer := time.NewTimer(backoff)
			select {
			case <-w.flushCtx.Done():
				timer.Stop()
				w.droppedTotal.Add(int64(len(batch)))
				return
			case <-timer.C:
			}
		}

		opCtx, cancel := context.WithTimeout(w.flushCtx, defaultFlushTimeout)
		err = w.flusher(opCtx, batch)
		cancel()
		if err == nil {
			w.flushedTotal.Add(int64(len(batch)))
			return
		}
		if isPermanentPGError(err) {
			break
		}
	}

	w.flushErrorsTotal.Add(1)
	if isPermanentPGError(err) && len(batch) > 1 {
		// Isolate any single malformed/constraint-failing entry so valid records in the batch survive.
		w.logger.Warn("ledger batch hit permanent database error; isolating row by row",
			slog.Int("batch_size", len(batch)),
			slog.String("error", err.Error()),
		)
		for _, entry := range batch {
			opCtx, cancel := context.WithTimeout(w.flushCtx, defaultFlushTimeout)
			rowErr := w.flusher(opCtx, []domain.LedgerEntry{entry})
			cancel()
			if rowErr != nil {
				w.droppedTotal.Add(1)
				w.logger.Error("dropping permanently failing ledger entry",
					slog.String("request_id", entry.RequestID),
					slog.String("error", rowErr.Error()),
				)
			} else {
				w.flushedTotal.Add(1)
			}
		}
		return
	}

	w.droppedTotal.Add(int64(len(batch)))
	w.logger.Error("ledger batch flush failed; entries dropped",
		slog.Int("count", len(batch)),
		slog.String("error", err.Error()),
	)
}

func isPermanentPGError(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return strings.HasPrefix(pgErr.Code, "22") || strings.HasPrefix(pgErr.Code, "23")
}

func newPGFlusher(pool *pgxpool.Pool) batchFlusher {
	return func(ctx context.Context, entries []domain.LedgerEntry) error {
		n := len(entries)
		requestIDs := make([]string, n)
		tenantIDs := make([]pgtype.UUID, n)
		vkeyIDs := make([]pgtype.UUID, n)
		modelIDs := make([]pgtype.UUID, n)
		channelIDs := make([]pgtype.UUID, n)
		endpoints := make([]string, n)
		upstreamModels := make([]string, n)
		streams := make([]bool, n)
		inputTokens := make([]int32, n)
		outputTokens := make([]int32, n)
		totalTokens := make([]int32, n)
		usageEstimated := make([]bool, n)
		httpStatuses := make([]int32, n)
		ttftMs := make([]int32, n)
		durationMs := make([]int32, n)
		errorCodes := make([]string, n)
		createdAts := make([]time.Time, n)

		for i, e := range entries {
			requestIDs[i] = e.RequestID
			tenantIDs[i] = pgtype.UUID{Bytes: e.TenantID, Valid: true}
			vkeyIDs[i] = pgtype.UUID{Bytes: e.VirtualKeyID, Valid: true}
			if e.ModelID != nil {
				modelIDs[i] = pgtype.UUID{Bytes: *e.ModelID, Valid: true}
			}
			if e.ChannelID != nil {
				channelIDs[i] = pgtype.UUID{Bytes: *e.ChannelID, Valid: true}
			}
			endpoints[i] = e.Endpoint
			upstreamModels[i] = e.UpstreamModel
			streams[i] = e.Stream
			inputTokens[i] = e.InputTokens
			outputTokens[i] = e.OutputTokens
			totalTokens[i] = e.TotalTokens
			usageEstimated[i] = e.UsageEstimated
			httpStatuses[i] = e.HTTPStatus
			ttftMs[i] = e.TTFTMs
			durationMs[i] = e.DurationMs
			errorCodes[i] = e.ErrorCode
			createdAts[i] = e.CreatedAt.UTC()
		}

		tx, err := pool.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin ledger tx: %w", err)
		}
		defer func() { _ = tx.Rollback(ctx) }()

		if _, err := tx.Exec(ctx, batchUpsertLedgerCTE,
			requestIDs, tenantIDs, vkeyIDs, modelIDs, channelIDs,
			endpoints, upstreamModels, streams, inputTokens, outputTokens,
			totalTokens, usageEstimated, httpStatuses, ttftMs, durationMs,
			errorCodes, createdAts,
		); err != nil {
			return fmt.Errorf("exec ledger batch cte: %w", err)
		}

		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit ledger tx: %w", err)
		}
		return nil
	}
}
