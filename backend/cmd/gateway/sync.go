package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

// clusterConfigSyncer guarantees read-your-writes snapshot reload on the mutating node
// and best-effort cluster broadcast over Redis Pub/Sub gw:config:reload.
type clusterConfigSyncer struct {
	snapshots *store.SnapshotStore
	rdb       redis.UniversalClient
	relay     *relay.Service
	logger    *slog.Logger
}

func (s *clusterConfigSyncer) SyncAfterMutation(ctx context.Context, reason string, resetChannelID *uuid.UUID) {
	if resetChannelID != nil && s.relay != nil {
		s.relay.ResetCircuit(*resetChannelID)
	}

	syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if s.snapshots != nil {
		if _, err := s.snapshots.Reload(syncCtx); err != nil && s.logger != nil {
			s.logger.Warn("synchronous snapshot reload after control-plane write failed",
				slog.String("reason", reason),
				slog.String("error", err.Error()),
			)
		}
	}

	if s.rdb != nil {
		ev := store.ReloadEvent{Reason: reason}
		if resetChannelID != nil {
			ev.ChannelID = resetChannelID.String()
		}
		if err := store.PublishConfigReload(syncCtx, s.rdb, ev); err != nil && s.logger != nil {
			s.logger.Warn("redis config reload broadcast failed; peers will converge via polling",
				slog.String("reason", reason),
				slog.String("error", err.Error()),
			)
		}
	}
}
