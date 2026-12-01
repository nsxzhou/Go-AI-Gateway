package main

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/telemetry"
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

// collectChannelCircuitStates enumerates every Channel from snapStore alongside its live circuit state
// (defaulting unseen channels to 0=closed) in deterministic name order.
func collectChannelCircuitStates(
	snapshots *store.SnapshotStore,
	live map[uuid.UUID]relay.ChannelCircuitSnapshot,
) []telemetry.CircuitStateValue {
	snap := snapshots.Current()
	if snap == nil || len(snap.ChannelsByID) == 0 {
		return nil
	}
	out := make([]telemetry.CircuitStateValue, 0, len(snap.ChannelsByID))
	for id, ch := range snap.ChannelsByID {
		val := 0.0
		if st, ok := live[id]; ok {
			switch st.State {
			case relay.CircuitOpen:
				val = 1
			case relay.CircuitHalfOpen:
				val = 2
			default:
				val = 0
			}
		}
		out = append(out, telemetry.CircuitStateValue{
			ChannelName: ch.Name,
			StateValue:  val,
		})
	}
	slices.SortFunc(out, func(a, b telemetry.CircuitStateValue) int {
		return cmp.Compare(a.ChannelName, b.ChannelName)
	})
	return out
}
