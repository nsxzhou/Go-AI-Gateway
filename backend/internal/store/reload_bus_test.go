package store

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

func TestReloadPubSubTriggersResetCallback(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	defer func() { _ = rdb.Close() }()

	ss := NewStaticSnapshotStore(&RoutingSnapshot{})
	resetCh := make(chan uuid.UUID, 2)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ss.StartPubSubLoop(ctx, rdb, func(id uuid.UUID) {
			resetCh <- id
		}, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	}()

	targetChID := uuid.New()
	// Give subscriber a brief moment to complete SUBSCRIBE before publishing.
	time.Sleep(50 * time.Millisecond)

	if err := PublishConfigReload(context.Background(), rdb, ReloadEvent{
		Reason:    "circuit_reset",
		ChannelID: targetChID.String(),
	}); err != nil {
		t.Fatalf("PublishConfigReload failed: %v", err)
	}

	select {
	case got := <-resetCh:
		if got != targetChID {
			t.Fatalf("reset callback id = %v, want %v", got, targetChID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pubsub channel reset callback")
	}

	cancel()
	wg.Wait()
}
