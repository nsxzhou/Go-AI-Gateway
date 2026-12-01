package store

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// ConfigReloadChannel is the Redis Pub/Sub channel broadcasting control-plane mutations.
const ConfigReloadChannel = "gw:config:reload"

// ReloadEvent carries reload metadata and an optional ChannelID whose circuit breaker should reset.
type ReloadEvent struct {
	Reason    string `json:"reason"`
	ChannelID string `json:"channel_id,omitempty"`
	SentAt    int64  `json:"sent_at"`
}

// PublishConfigReload broadcasts a ReloadEvent over Redis Pub/Sub.
func PublishConfigReload(ctx context.Context, rdb redis.UniversalClient, event ReloadEvent) error {
	if rdb == nil {
		return errors.New("redis client is nil")
	}
	if event.SentAt == 0 {
		event.SentAt = time.Now().UTC().UnixMilli()
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return rdb.Publish(ctx, ConfigReloadChannel, string(payload)).Err()
}

// StartPubSubLoop subscribes to ConfigReloadChannel and reloads the snapshot immediately on events,
// reconnecting with bounded backoff if Redis is temporarily unavailable.
func (s *SnapshotStore) StartPubSubLoop(
	ctx context.Context,
	rdb redis.UniversalClient,
	onChannelReset func(uuid.UUID),
	logger *slog.Logger,
) {
	if rdb == nil {
		return
	}
	backoff := 500 * time.Millisecond
	const maxBackoff = 5 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		err := s.consumePubSubSession(ctx, rdb, onChannelReset, logger, func() {
			backoff = 500 * time.Millisecond
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil && logger != nil {
			logger.Warn("config reload pubsub disconnected; retrying", slog.String("error", err.Error()))
		}

		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff = minDuration(backoff*2, maxBackoff)
	}
}

func (s *SnapshotStore) consumePubSubSession(
	ctx context.Context,
	rdb redis.UniversalClient,
	onChannelReset func(uuid.UUID),
	logger *slog.Logger,
	onConnected func(),
) error {
	sub := rdb.Subscribe(ctx, ConfigReloadChannel)
	defer func() { _ = sub.Close() }()

	if _, err := sub.Receive(ctx); err != nil {
		return err
	}
	if onConnected != nil {
		onConnected()
	}

	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return nil
		case msg, ok := <-ch:
			if !ok {
				return errors.New("pubsub channel closed")
			}
			s.handleReloadMessage(ctx, msg.Payload, onChannelReset, logger)
		}
	}
}

func (s *SnapshotStore) handleReloadMessage(
	ctx context.Context,
	payload string,
	onChannelReset func(uuid.UUID),
	logger *slog.Logger,
) {
	var ev ReloadEvent
	if strings.TrimSpace(payload) != "" && json.Unmarshal([]byte(payload), &ev) == nil {
		if ev.ChannelID != "" && onChannelReset != nil {
			if id, err := uuid.Parse(ev.ChannelID); err == nil {
				onChannelReset(id)
			}
		}
	}

	reloadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := s.Reload(reloadCtx); err != nil && ctx.Err() == nil && logger != nil {
		logger.Warn("snapshot pubsub reload failed", slog.String("error", err.Error()))
	}
}
