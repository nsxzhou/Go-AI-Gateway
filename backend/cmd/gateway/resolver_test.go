package main

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-gateway/internal/store"
	"github.com/nsxzhou/go-ai-gateway/internal/telemetry"
)

func TestSnapshotRouteResolver(t *testing.T) {
	model := domain.Model{ID: uuid.New(), Name: "gpt-4o", Enabled: true}
	chatOnlyModel := domain.Model{ID: uuid.New(), Name: "deepseek-chat", Enabled: true}
	disabledModel := domain.Model{ID: uuid.New(), Name: "legacy", Enabled: false}

	chRespOnly := domain.Channel{
		ID:      uuid.New(),
		Name:    "resp-only",
		BaseURL: "https://resp.example.com/v1",
		Enabled: true,
	}
	chChatOnly := domain.Channel{
		ID:      uuid.New(),
		Name:    "chat-only",
		BaseURL: "https://chat.example.com/v1",
		Enabled: true,
	}
	chDisabled := domain.Channel{
		ID:      uuid.New(),
		Name:    "disabled-ch",
		BaseURL: "https://off.example.com/v1",
		Enabled: false,
	}

	snap := &store.RoutingSnapshot{
		ModelsByName: map[string]domain.Model{
			model.Name:         model,
			chatOnlyModel.Name: chatOnlyModel,
			disabledModel.Name: disabledModel,
		},
		EnabledModels: []domain.Model{chatOnlyModel, model},
		ChannelsByID: map[uuid.UUID]store.ResolvedChannel{
			chRespOnly.ID: store.NewResolvedChannel(chRespOnly, "sk-resp"),
			chChatOnly.ID: store.NewResolvedChannel(chChatOnly, "sk-chat"),
			chDisabled.ID: store.NewResolvedChannel(chDisabled, ""),
		},
		RoutesByModelID: map[uuid.UUID][]domain.Route{
			model.ID: {
				{ID: uuid.New(), ModelID: model.ID, ChannelID: chDisabled.ID, ProtocolMode: domain.ProtocolDual, Priority: 0, Weight: 100, Enabled: true},
				{ID: uuid.New(), ModelID: model.ID, ChannelID: chRespOnly.ID, ProtocolMode: domain.ProtocolResponsesOnly, Priority: 1, Weight: 100, UpstreamModel: "gpt-4o-resp", Enabled: true},
				{ID: uuid.New(), ModelID: model.ID, ChannelID: chChatOnly.ID, ProtocolMode: domain.ProtocolChatCompletionsOnly, Priority: 2, Weight: 100, UpstreamModel: "", Enabled: true},
			},
			// Same physical Channel (chRespOnly) can simultaneously serve another model as chat_completions_only.
			chatOnlyModel.ID: {
				{ID: uuid.New(), ModelID: chatOnlyModel.ID, ChannelID: chRespOnly.ID, ProtocolMode: domain.ProtocolChatCompletionsOnly, Priority: 0, Weight: 100, Enabled: true},
			},
		},
	}

	resolver := &snapshotRouteResolver{snapshots: store.NewStaticSnapshotStore(snap)}

	if _, ok := resolver.ResolveModel(context.Background(), "gpt-4o"); !ok {
		t.Fatal("expected gpt-4o resolved")
	}

	// /v1/chat/completions must skip responses_only and disabled channels, landing on chat_completions_only.
	chatTargets, err := resolver.PlanTargets(context.Background(), model, domain.EndpointChatCompletions)
	if err != nil || len(chatTargets) != 1 || chatTargets[0].ChannelID != chChatOnly.ID || chatTargets[0].UpstreamModel != "gpt-4o" || chatTargets[0].ProtocolMode != domain.ProtocolChatCompletionsOnly {
		t.Fatalf("unexpected chat targets: %+v err=%v", chatTargets, err)
	}

	// /v1/responses can use both responses_only (priority 1) and chat_completions_only fallback (priority 2).
	respTargets, err := resolver.PlanTargets(context.Background(), model, domain.EndpointResponses)
	if err != nil || len(respTargets) != 2 || respTargets[0].ChannelID != chRespOnly.ID || respTargets[1].ChannelID != chChatOnly.ID {
		t.Fatalf("unexpected responses targets: %+v err=%v", respTargets, err)
	}

	// Verify per-route protocol independence on the same Channel.
	mixedTargets, err := resolver.PlanTargets(context.Background(), chatOnlyModel, domain.EndpointChatCompletions)
	if err != nil || len(mixedTargets) != 1 || mixedTargets[0].ChannelID != chRespOnly.ID || mixedTargets[0].ProtocolMode != domain.ProtocolChatCompletionsOnly {
		t.Fatalf("expected same channel to serve chat_completions_only route: %+v err=%v", mixedTargets, err)
	}

	vk := domain.VirtualKey{AllowedModels: []string{"gpt-4o", "legacy"}}
	allowed := resolver.ListAllowedModels(context.Background(), vk)
	if len(allowed) != 1 || allowed[0].Name != "gpt-4o" {
		t.Fatalf("unexpected allowed models: %+v", allowed)
	}

	states := collectChannelCircuitStates(resolver.snapshots, map[uuid.UUID]relay.ChannelCircuitSnapshot{
		chRespOnly.ID: {ChannelID: chRespOnly.ID, State: relay.CircuitOpen},
		chChatOnly.ID: {ChannelID: chChatOnly.ID, State: relay.CircuitHalfOpen},
	})
	want := []telemetry.CircuitStateValue{
		{ChannelName: "chat-only", StateValue: 2},
		{ChannelName: "disabled-ch", StateValue: 0},
		{ChannelName: "resp-only", StateValue: 1},
	}
	if len(states) != len(want) {
		t.Fatalf("len(states) = %d, want %d", len(states), len(want))
	}
	for i := range want {
		if states[i] != want[i] {
			t.Fatalf("states[%d] = %+v, want %+v", i, states[i], want[i])
		}
	}
}
