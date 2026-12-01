package server

import (
	"context"
	"sync"
	"sync/atomic"
)

type drainCtxKey struct{}

// DrainCoordinator manages staged graceful shutdown readiness and SSE drain broadcasting.
type DrainCoordinator struct {
	draining atomic.Bool
	drainCh  chan struct{}
	once     sync.Once
}

// NewDrainCoordinator initializes a non-draining coordinator with an open drain channel.
func NewDrainCoordinator() *DrainCoordinator {
	return &DrainCoordinator{
		drainCh: make(chan struct{}),
	}
}

// MarkDraining flips readiness probes to 503 Not Ready without canceling active short requests.
func (d *DrainCoordinator) MarkDraining() {
	d.draining.Store(true)
}

// IsDraining reports whether graceful shutdown drain has started.
func (d *DrainCoordinator) IsDraining() bool {
	return d.draining.Load()
}

// Chan returns the read-only channel closed to signal active SSE handlers to flush and exit.
func (d *DrainCoordinator) Chan() <-chan struct{} {
	return d.drainCh
}

// Close broadcasts the drain signal to all listening SSE handlers.
func (d *DrainCoordinator) Close() {
	d.once.Do(func() {
		close(d.drainCh)
	})
}

// WithDrainChan embeds ch into ctx for injection via http.Server.BaseContext.
func WithDrainChan(ctx context.Context, ch <-chan struct{}) context.Context {
	return context.WithValue(ctx, drainCtxKey{}, ch)
}

// DrainChanFromContext extracts the read-only drain signal channel injected via BaseContext.
func DrainChanFromContext(ctx context.Context) <-chan struct{} {
	if ctx == nil {
		return nil
	}
	ch, _ := ctx.Value(drainCtxKey{}).(<-chan struct{})
	return ch
}
