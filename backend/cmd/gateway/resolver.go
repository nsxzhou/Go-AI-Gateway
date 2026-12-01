package main

import (
	"context"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

// snapshotRouteResolver adapts store.SnapshotStore to relay.RouteResolver without
// introducing a direct import dependency between internal/relay and internal/store.
type snapshotRouteResolver struct {
	snapshots *store.SnapshotStore
}

func (r *snapshotRouteResolver) ResolveModel(_ context.Context, modelName string) (domain.Model, bool) {
	snap := r.snapshots.Current()
	if snap == nil {
		return domain.Model{}, false
	}
	m, ok := snap.ModelsByName[modelName]
	return m, ok
}

func (r *snapshotRouteResolver) PlanTargets(_ context.Context, model domain.Model, endpoint string) ([]relay.UpstreamTarget, error) {
	snap := r.snapshots.Current()
	if snap == nil {
		return nil, nil
	}
	routes := snap.RoutesByModelID[model.ID]
	targets := make([]relay.UpstreamTarget, 0, len(routes))
	for _, rt := range routes {
		if !rt.Enabled {
			continue
		}
		ch, ok := snap.ChannelsByID[rt.ChannelID]
		if !ok || !ch.Enabled || !ch.CanServeEndpoint(endpoint) {
			continue
		}
		targets = append(targets, relay.UpstreamTarget{
			Route:         rt,
			ChannelID:     ch.ID,
			ChannelName:   ch.Name,
			BaseURL:       ch.BaseURL,
			ProtocolMode:  ch.ProtocolMode,
			UpstreamModel: rt.EffectiveUpstreamModel(model.Name),
			APIKey:        ch.APIKey(),
		})
	}
	return targets, nil
}

func (r *snapshotRouteResolver) ListAllowedModels(_ context.Context, vk domain.VirtualKey) []domain.Model {
	snap := r.snapshots.Current()
	if snap == nil {
		return nil
	}
	out := make([]domain.Model, 0, len(snap.EnabledModels))
	for _, m := range snap.EnabledModels {
		if vk.AllowsModel(m.Name) {
			out = append(out, m)
		}
	}
	return out
}
