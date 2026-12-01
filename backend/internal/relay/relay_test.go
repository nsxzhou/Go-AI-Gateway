package relay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

type stubResolver struct {
	models  map[string]domain.Model
	targets map[uuid.UUID][]UpstreamTarget
}

func (r *stubResolver) ResolveModel(_ context.Context, modelName string) (domain.Model, bool) {
	m, ok := r.models[modelName]
	return m, ok
}

func (r *stubResolver) PlanTargets(_ context.Context, model domain.Model, endpoint string) ([]UpstreamTarget, error) {
	var out []UpstreamTarget
	for _, t := range r.targets[model.ID] {
		ch := domain.Channel{ProtocolMode: t.ProtocolMode}
		if ch.CanServeEndpoint(endpoint) {
			out = append(out, t)
		}
	}
	return out, nil
}

func (r *stubResolver) ListAllowedModels(_ context.Context, vk domain.VirtualKey) []domain.Model {
	var out []domain.Model
	for _, m := range r.models {
		if m.Enabled && vk.AllowsModel(m.Name) {
			out = append(out, m)
		}
	}
	return out
}

type recordingLedger struct {
	mu      sync.Mutex
	entries []domain.LedgerEntry
}

func (l *recordingLedger) Record(_ context.Context, entry domain.LedgerEntry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, entry)
}

func (l *recordingLedger) Entries() []domain.LedgerEntry {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]domain.LedgerEntry, len(l.entries))
	copy(out, l.entries)
	return out
}

func testIdent() (domain.Tenant, domain.VirtualKey) {
	tid := uuid.New()
	return domain.Tenant{
			ID:                     tid,
			Name:                   "acme",
			MaxSingleRequestTokens: 4096,
			Status:                 domain.TenantStatusActive,
		}, domain.VirtualKey{
			ID:            uuid.New(),
			TenantID:      tid,
			Name:          "key-1",
			AllowedModels: []string{"gpt-4o"},
			Status:        domain.VirtualKeyStatusActive,
		}
}

func TestClassifyRetryableStatus(t *testing.T) {
	for _, code := range []int{400, 401, 403, 404, 422} {
		if IsRetryableUpstreamStatus(code) {
			t.Fatalf("status %d must not be retryable", code)
		}
	}
	for _, code := range []int{429, 500, 502, 503, 504} {
		if !IsRetryableUpstreamStatus(code) {
			t.Fatalf("status %d must be retryable pre-first-byte", code)
		}
	}
}

func TestParseStatelessResponsesAndHybridPassthrough(t *testing.T) {
	for _, bad := range []string{
		`{"model":"gpt-4o","previous_response_id":"resp_123","input":"hi"}`,
		`{"model":"gpt-4o","store":true,"input":"hi"}`,
	} {
		if _, err := ParseInboundRequest(domain.EndpointResponses, strings.NewReader(bad), 1<<20, 4096); err == nil {
			t.Fatalf("expected 400 error for stateful body %s", bad)
		}
	}

	reqBody := `{"model":"gpt-4o","stream":true,"reasoning_effort":"high","seed":42,"metadata":{"a":"b"},"messages":[{"role":"user","content":"hi"}]}`
	parsed, err := ParseInboundRequest(domain.EndpointChatCompletions, strings.NewReader(reqBody), 1<<20, 4096)
	if err != nil {
		t.Fatalf("ParseInboundRequest failed: %v", err)
	}
	if parsed.MaxOutputTokens != 4096 {
		t.Fatalf("default MaxOutputTokens = %d, want 4096", parsed.MaxOutputTokens)
	}

	out, translated, err := parsed.BuildUpstreamPayload(UpstreamTarget{
		ProtocolMode:  domain.ProtocolChatCompletionsOnly,
		UpstreamModel: "gpt-4o-2024-11-20",
	})
	if err != nil || translated {
		t.Fatalf("BuildUpstreamPayload failed: translated=%v err=%v", translated, err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("unmarshal output failed: %v", err)
	}
	if decoded["model"] != "gpt-4o-2024-11-20" {
		t.Fatalf("model = %v, want mapped upstream model", decoded["model"])
	}
	if decoded["reasoning_effort"] != "high" || decoded["seed"] != float64(42) {
		t.Fatalf("passthrough lost extension fields: %v", decoded)
	}
	so, _ := decoded["stream_options"].(map[string]any)
	if so == nil || so["include_usage"] != true {
		t.Fatalf("expected stream_options.include_usage=true, got %v", decoded["stream_options"])
	}
}

func TestResponsesFallbackRejectsHostedTools(t *testing.T) {
	body := `{"model":"gpt-4o","input":"search web","tools":[{"type":"web_search_preview"}]}`
	parsed, err := ParseInboundRequest(domain.EndpointResponses, strings.NewReader(body), 1<<20, 4096)
	if err != nil {
		t.Fatalf("ParseInboundRequest failed: %v", err)
	}
	_, _, err = parsed.BuildUpstreamPayload(UpstreamTarget{
		ProtocolMode:  domain.ProtocolChatCompletionsOnly,
		UpstreamModel: "gpt-4o",
	})
	if err == nil {
		t.Fatal("expected error rejecting hosted tool on chat_completions_only channel")
	}
	gwErr := err.(*GatewayError)
	if gwErr.HTTPStatus != http.StatusBadRequest || gwErr.Code != ErrCodeUnsupportedTool {
		t.Fatalf("unexpected error: %+v", gwErr)
	}
}

func TestResponsesToChatFallbackStreamAndNonStream(t *testing.T) {
	var seenUpstream map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("unexpected upstream path %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-upstream-123" {
			t.Fatalf("missing upstream auth header: %q", r.Header.Get("Authorization"))
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &seenUpstream)

		if stream, _ := seenUpstream["stream"].(bool); !stream {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"id":"chatcmpl-1",
				"created":1700000000,
				"model":"gpt-4o-upstream",
				"choices":[{"index":0,"message":{"role":"assistant","content":"{\"ok\":true}","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{\"id\":1}"}}]},"finish_reason":"tool_calls"}],
				"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}
			}`)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		chunks := []string{
			`data: {"id":"c1","created":1700000000,"model":"gpt-4o-upstream","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello "}}]}`,
			`data: {"id":"c1","created":1700000000,"model":"gpt-4o-upstream","choices":[{"index":0,"delta":{"content":"world"}}]}`,
			`data: {"id":"c1","created":1700000000,"model":"gpt-4o-upstream","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_9","type":"function","function":{"name":"ping","arguments":"{\"x\":"}}]}}]}`,
			`data: {"id":"c1","created":1700000000,"model":"gpt-4o-upstream","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}`,
			`data: {"id":"c1","created":1700000000,"model":"gpt-4o-upstream","choices":[],"usage":{"prompt_tokens":15,"completion_tokens":7,"total_tokens":22}}`,
			`data: [DONE]`,
		}
		for _, c := range chunks {
			_, _ = io.WriteString(w, c+"\n\n")
			flusher.Flush()
		}
	}))
	defer upstream.Close()

	modelID := uuid.New()
	channelID := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{
			"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true},
		},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {{
				Route:         domain.Route{ID: uuid.New(), ModelID: modelID, ChannelID: channelID, Weight: 100, Enabled: true},
				ChannelID:     channelID,
				ChannelName:   "compat-chat",
				BaseURL:       upstream.URL,
				ProtocolMode:  domain.ProtocolChatCompletionsOnly,
				UpstreamModel: "gpt-4o-upstream",
				APIKey:        "sk-upstream-123",
			}},
		},
	}

	ledger := &recordingLedger{}
	svc, err := NewService(resolver, nil, ledger, config.Default().Relay, config.Default().Server, config.Default().Admission, nil)
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	tenant, vk := testIdent()

	// 1. Non-streaming Responses -> Chat translation
	reqBody := `{
		"model":"gpt-4o",
		"instructions":"be concise",
		"input":[
			{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]},
			{"type":"function_call","call_id":"call_0","name":"prev","arguments":"{}"},
			{"type":"function_call_output","call_id":"call_0","output":{"status":"ok"}}
		],
		"tools":[{"type":"function","name":"lookup","description":"d","parameters":{"type":"object"}}],
		"tool_choice":{"type":"function","name":"lookup"},
		"text":{"format":{"type":"json_object"}},
		"max_output_tokens":256,
		"stream":false
	}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, domain.EndpointResponses, strings.NewReader(reqBody))
	meta := svc.HandleInference(rec, req, domain.EndpointResponses, "req-nonstream", tenant, vk)
	if rec.Code != http.StatusOK {
		t.Fatalf("non-stream status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if meta.TotalTokens != 20 || meta.UsageEstimated {
		t.Fatalf("unexpected usage meta: %+v", meta)
	}
	var respJSON map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &respJSON); err != nil {
		t.Fatalf("invalid responses JSON: %v", err)
	}
	if respJSON["object"] != "response" || respJSON["status"] != "completed" {
		t.Fatalf("unexpected responses envelope: %v", respJSON)
	}

	// 2. Streaming Responses -> Chat translation
	streamBody := `{"model":"gpt-4o","input":"hello","stream":true}`
	recStream := httptest.NewRecorder()
	reqStream := httptest.NewRequest(http.MethodPost, domain.EndpointResponses, strings.NewReader(streamBody))
	metaStream := svc.HandleInference(recStream, reqStream, domain.EndpointResponses, "req-stream", tenant, vk)
	if recStream.Code != http.StatusOK {
		t.Fatalf("stream status = %d, body = %s", recStream.Code, recStream.Body.String())
	}
	if metaStream.TotalTokens != 22 || metaStream.UsageEstimated {
		t.Fatalf("unexpected stream usage meta: %+v", metaStream)
	}
	sseText := recStream.Body.String()
	for _, want := range []string{
		"event: response.created",
		"event: response.in_progress",
		"event: response.output_item.added",
		"event: response.output_text.delta",
		"event: response.function_call_arguments.delta",
		"event: response.completed",
		`"total_tokens":22`,
	} {
		if !strings.Contains(sseText, want) {
			t.Fatalf("translated SSE missing %q:\n%s", want, sseText)
		}
	}
	if strings.Contains(sseText, "data: [DONE]") {
		t.Fatalf("Responses stream must not emit Chat [DONE] sentinel:\n%s", sseText)
	}
}

func TestChatStreamUsageFallbackEstimationAndHeartbeat(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		// Emit first chunk, pause > HeartbeatInterval (20ms), emit second chunk without usage, then [DONE].
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"Hello \"}}]}\n\n")
		flusher.Flush()
		time.Sleep(45 * time.Millisecond)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"world\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer upstream.Close()

	modelID := uuid.New()
	channelID := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{
			"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true},
		},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {{
				Route:         domain.Route{ID: uuid.New(), ModelID: modelID, ChannelID: channelID, Weight: 100, Enabled: true},
				ChannelID:     channelID,
				BaseURL:       upstream.URL + "/v1",
				ProtocolMode:  domain.ProtocolChatCompletionsOnly,
				UpstreamModel: "gpt-4o",
				APIKey:        "sk-test",
			}},
		},
	}

	relayCfg := config.Default().Relay
	relayCfg.HeartbeatInterval = 20 * time.Millisecond
	relayCfg.FirstByteTimeout = time.Second
	relayCfg.UpstreamIdleTimeout = time.Second

	ledger := &recordingLedger{}
	svc, _ := NewService(resolver, nil, ledger, relayCfg, config.Default().Server, config.Default().Admission, nil)
	tenant, vk := testIdent()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions, strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	meta := svc.HandleInference(rec, req, domain.EndpointChatCompletions, "req-hb", tenant, vk)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !meta.UsageEstimated || meta.OutputTokens <= 0 || meta.InputTokens <= 0 {
		t.Fatalf("expected heuristic fallback usage_estimated=true, got %+v", meta)
	}
	if !strings.Contains(rec.Body.String(), ": ping\n\n") {
		t.Fatalf("expected : ping heartbeat in stream body:\n%s", rec.Body.String())
	}
}

func TestDrainPreFirstByteAndPostFirstByteBoundaries(t *testing.T) {
	firstChunkSent := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.RawQuery, "slowhead") || r.Header.Get("X-Mode") == "pre" {
			// Stall before sending any SSE data.
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"part1\"}}]}\n\n")
		flusher.Flush()
		close(firstChunkSent)
		<-r.Context().Done()
	}))
	defer upstream.Close()

	modelID := uuid.New()
	channelID := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{
			"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true},
		},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {{
				Route:         domain.Route{ID: uuid.New(), ModelID: modelID, ChannelID: channelID, Weight: 100, Enabled: true},
				ChannelID:     channelID,
				BaseURL:       upstream.URL,
				ProtocolMode:  domain.ProtocolChatCompletionsOnly,
				UpstreamModel: "gpt-4o",
				APIKey:        "sk-test",
			}},
		},
	}

	tenant, vk := testIdent()

	// Case 1: drainCh closes BEFORE upstream first byte -> HTTP 503 JSON, no SSE bytes.
	drainPre := make(chan struct{})
	svcPre, _ := NewService(resolver, nil, nil, config.Default().Relay, config.Default().Server, config.Default().Admission,
		func(context.Context) <-chan struct{} { return drainPre })
	reqPre := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions, strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	reqPre.Header.Set("X-Mode", "pre")
	recPre := httptest.NewRecorder()
	go func() {
		time.Sleep(25 * time.Millisecond)
		close(drainPre)
	}()
	// Force pre-first-byte path by having upstream write 200 headers but wait before first data event:
	upstreamStallAfterHead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer upstreamStallAfterHead.Close()
	resolver.targets[modelID][0].BaseURL = upstreamStallAfterHead.URL

	metaPre := svcPre.HandleInference(recPre, reqPre, domain.EndpointChatCompletions, "req-pre", tenant, vk)
	if recPre.Code != http.StatusServiceUnavailable || metaPre.ErrorCode != ErrCodeServerDraining {
		t.Fatalf("expected 503 server_draining pre-first-byte, got code=%d meta=%+v body=%s", recPre.Code, metaPre, recPre.Body.String())
	}

	// Case 2: drainCh closes AFTER first byte -> in-band server_draining frame + [DONE].
	resolver.targets[modelID][0].BaseURL = upstream.URL
	drainPost := make(chan struct{})
	svcPost, _ := NewService(resolver, nil, nil, config.Default().Relay, config.Default().Server, config.Default().Admission,
		func(context.Context) <-chan struct{} { return drainPost })
	recPost := httptest.NewRecorder()
	reqPost := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions, strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	go func() {
		<-firstChunkSent
		time.Sleep(10 * time.Millisecond)
		close(drainPost)
	}()
	metaPost := svcPost.HandleInference(recPost, reqPost, domain.EndpointChatCompletions, "req-post", tenant, vk)
	if recPost.Code != http.StatusOK || metaPost.ErrorCode != ErrCodeServerDraining {
		t.Fatalf("expected 200 + in-band server_draining, got code=%d meta=%+v", recPost.Code, metaPost)
	}
	bodyPost := recPost.Body.String()
	if !strings.Contains(bodyPost, `"code":"server_draining"`) || !strings.Contains(bodyPost, "data: [DONE]") {
		t.Fatalf("missing in-band server_draining frame:\n%s", bodyPost)
	}
}

func TestHandleModelsFilteredByWhitelist(t *testing.T) {
	resolver := &stubResolver{
		models: map[string]domain.Model{
			"gpt-4o":       {ID: uuid.New(), Name: "gpt-4o", Enabled: true},
			"gpt-4o-mini":  {ID: uuid.New(), Name: "gpt-4o-mini", Enabled: true},
			"disabled-mod": {ID: uuid.New(), Name: "disabled-mod", Enabled: false},
		},
	}
	svc, _ := NewService(resolver, nil, nil, config.Default().Relay, config.Default().Server, config.Default().Admission, nil)
	_, vk := testIdent() // AllowedModels: ["gpt-4o"]

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	svc.HandleModels(rec, req, vk)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"gpt-4o"`) || strings.Contains(rec.Body.String(), `"gpt-4o-mini"`) {
		t.Fatalf("unexpected models list: %s", rec.Body.String())
	}
}

func TestChatPassthroughPreservesFieldsAndUsageChunk(t *testing.T) {
	var seenUpstream map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &seenUpstream)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":3,\"total_tokens\":8}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer upstream.Close()

	modelID := uuid.New()
	channelID := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {{
				Route:         domain.Route{ID: uuid.New(), ModelID: modelID, ChannelID: channelID, Weight: 100, Enabled: true},
				ChannelID:     channelID,
				BaseURL:       upstream.URL,
				ProtocolMode:  domain.ProtocolDual,
				UpstreamModel: "gpt-4o-mapped",
				APIKey:        "sk-1",
			}},
		},
	}

	svc, _ := NewService(resolver, nil, nil, config.Default().Relay, config.Default().Server, config.Default().Admission, nil)
	tenant, vk := testIdent()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions,
		strings.NewReader(`{"model":"gpt-4o","stream":true,"reasoning_effort":"medium","seed":7,"messages":[{"role":"user","content":"hi"}]}`))
	meta := svc.HandleInference(rec, req, domain.EndpointChatCompletions, "req-pass", tenant, vk)

	if rec.Code != http.StatusOK || meta.TotalTokens != 8 || meta.UsageEstimated {
		t.Fatalf("unexpected passthrough result: code=%d meta=%+v", rec.Code, meta)
	}
	if seenUpstream["reasoning_effort"] != "medium" || seenUpstream["seed"] != float64(7) || seenUpstream["model"] != "gpt-4o-mapped" {
		t.Fatalf("upstream did not receive expected passthrough fields: %v", seenUpstream)
	}
	// Verify the final usage chunk is passed through to the client (per Q6=A).
	if !strings.Contains(rec.Body.String(), `"total_tokens":8`) {
		t.Fatalf("expected usage chunk passed through to client:\n%s", rec.Body.String())
	}
}

type stubAdmission struct {
	reserveFn func(ctx context.Context, req ReserveRequest) (Lease, error)
	commitMu  sync.Mutex
	commits   []CommitRequest
}

func (a *stubAdmission) Reserve(ctx context.Context, req ReserveRequest) (Lease, error) {
	return a.reserveFn(ctx, req)
}

func (a *stubAdmission) Commit(_ context.Context, req CommitRequest) error {
	a.commitMu.Lock()
	defer a.commitMu.Unlock()
	a.commits = append(a.commits, req)
	return nil
}

func TestRelay429RetryAfterAndPreFirstByteCancelLedger(t *testing.T) {
	modelID := uuid.New()
	channelID := uuid.New()
	stopUpstream := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-stopUpstream:
		}
	}))
	defer func() {
		close(stopUpstream)
		upstream.CloseClientConnections()
		upstream.Close()
	}()

	resolver := &stubResolver{
		models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {{
				Route:         domain.Route{ID: uuid.New(), ModelID: modelID, ChannelID: channelID, Weight: 100, Enabled: true},
				ChannelID:     channelID,
				BaseURL:       upstream.URL,
				ProtocolMode:  domain.ProtocolDual,
				UpstreamModel: "gpt-4o",
				APIKey:        "sk-1",
			}},
		},
	}

	tenant, vk := testIdent()
	ledger := &recordingLedger{}

	// 1. 429 from admission must write Retry-After header and record ModelID + ChannelID.
	adm429 := &stubAdmission{
		reserveFn: func(context.Context, ReserveRequest) (Lease, error) {
			return Lease{}, &GatewayError{
				HTTPStatus:    http.StatusTooManyRequests,
				Type:          ErrTypeRateLimit,
				Code:          ErrCodeQuotaExceeded,
				Message:       "quota exceeded",
				RetryAfterSec: 17,
			}
		},
	}
	svc429, _ := NewService(resolver, adm429, ledger, config.Default().Relay, config.Default().Server, config.Default().Admission, nil)
	rec429 := httptest.NewRecorder()
	req429 := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions, strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	meta429 := svc429.HandleInference(rec429, req429, domain.EndpointChatCompletions, "req-429", tenant, vk)
	if rec429.Code != http.StatusTooManyRequests || rec429.Header().Get("Retry-After") != "17" || meta429.ErrorCode != ErrCodeQuotaExceeded {
		t.Fatalf("unexpected 429 response: code=%d retry-after=%q meta=%+v", rec429.Code, rec429.Header().Get("Retry-After"), meta429)
	}

	// 2. Pre-first-byte client cancellation must commit 0 and record 499 client_canceled entry.
	admCancel := &stubAdmission{
		reserveFn: func(context.Context, ReserveRequest) (Lease, error) {
			return Lease{LeaseID: "lease-cancel", ReservedTokens: 100, Mode: "redis_lua"}, nil
		},
	}
	svcCancel, _ := NewService(resolver, admCancel, ledger, config.Default().Relay, config.Default().Server, config.Default().Admission, nil)
	reqCtx, cancel := context.WithCancel(context.Background())
	reqCancel := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions, strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`)).WithContext(reqCtx)
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	recCancel := httptest.NewRecorder()
	metaCancel := svcCancel.HandleInference(recCancel, reqCancel, domain.EndpointChatCompletions, "req-cancel", tenant, vk)
	if metaCancel.ErrorCode != "client_canceled" || metaCancel.AdmissionMode != "redis_lua" {
		t.Fatalf("unexpected cancel meta: %+v", metaCancel)
	}
	if len(admCancel.commits) != 1 || admCancel.commits[0].ActualTotalTokens != 0 {
		t.Fatalf("expected 0-token commit on pre-byte cancel, got %+v", admCancel.commits)
	}

	entries := ledger.Entries()
	if len(entries) != 2 {
		t.Fatalf("expected 2 ledger entries, got %d", len(entries))
	}
	if entries[0].ModelID == nil || *entries[0].ModelID != modelID || entries[0].ChannelID != nil {
		t.Fatalf("429 admission rejection should record resolved modelID and nil channelID: %+v", entries[0])
	}
	if entries[1].HTTPStatus != 499 || entries[1].ErrorCode != "client_canceled" || entries[1].TotalTokens != 0 {
		t.Fatalf("expected 499 client_canceled ledger entry, got %+v", entries[1])
	}
}

func TestWeightedCandidateSelectionWithoutReplacement(t *testing.T) {
	chA := uuid.New()
	chB := uuid.New()
	chFallback := uuid.New()

	targets := []UpstreamTarget{
		{Route: domain.Route{ID: uuid.New(), ChannelID: chA, Priority: 0, Weight: 80}, ChannelID: chA},
		{Route: domain.Route{ID: uuid.New(), ChannelID: chB, Priority: 0, Weight: 20}, ChannelID: chB},
		{Route: domain.Route{ID: uuid.New(), ChannelID: chFallback, Priority: 1, Weight: 100}, ChannelID: chFallback},
	}

	firstCounts := map[uuid.UUID]int{}
	for i := 0; i < 1000; i++ {
		ordered := orderWeightedCandidates(targets, nil)
		if len(ordered) != 3 {
			t.Fatalf("expected 3 unique targets, got %d", len(ordered))
		}
		if ordered[2].ChannelID != chFallback {
			t.Fatalf("priority 1 fallback must always trail priority 0 tier, got %v", ordered[2].ChannelID)
		}
		if ordered[0].ChannelID == ordered[1].ChannelID {
			t.Fatal("duplicate channel in without-replacement selection")
		}
		firstCounts[ordered[0].ChannelID]++
	}
	if firstCounts[chA] < 650 || firstCounts[chB] < 100 {
		t.Fatalf("unexpected weighted distribution (80/20 over 1000 runs): %+v", firstCounts)
	}
}

func TestPreFirstByteFailoverAndSingleLedgerAndLease(t *testing.T) {
	var primaryHits, secondaryHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"boom","type":"server_error"}}`)
	}))
	defer primary.Close()

	secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondaryHits.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"recovered\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[],\"usage\":{\"prompt_tokens\":6,\"completion_tokens\":4,\"total_tokens\":10}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer secondary.Close()

	modelID := uuid.New()
	ch1 := uuid.New()
	ch2 := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {
				{
					Route:         domain.Route{ID: uuid.New(), ModelID: modelID, ChannelID: ch1, Priority: 0, Weight: 100, Enabled: true},
					ChannelID:     ch1,
					BaseURL:       primary.URL,
					ProtocolMode:  domain.ProtocolDual,
					UpstreamModel: "gpt-4o-p1",
					APIKey:        "sk-1",
				},
				{
					Route:         domain.Route{ID: uuid.New(), ModelID: modelID, ChannelID: ch2, Priority: 1, Weight: 100, Enabled: true},
					ChannelID:     ch2,
					BaseURL:       secondary.URL,
					ProtocolMode:  domain.ProtocolDual,
					UpstreamModel: "gpt-4o-p2",
					APIKey:        "sk-2",
				},
			},
		},
	}

	var reserveCount atomic.Int32
	adm := &stubAdmission{
		reserveFn: func(context.Context, ReserveRequest) (Lease, error) {
			reserveCount.Add(1)
			return Lease{LeaseID: "lease-failover", ReservedTokens: 500, Mode: "redis_lua"}, nil
		},
	}
	ledger := &recordingLedger{}
	relayCfg := config.Default().Relay
	relayCfg.RetryBaseBackoff = 5 * time.Millisecond
	relayCfg.RetryMaxBackoff = 10 * time.Millisecond

	svc, err := NewService(resolver, adm, ledger, relayCfg, config.Default().Server, config.Default().Admission, nil)
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	tenant, vk := testIdent()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions,
		strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	meta := svc.HandleInference(rec, req, domain.EndpointChatCompletions, "req-failover", tenant, vk)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "recovered") {
		t.Fatalf("expected failover stream 200 recovered, code=%d body=%s", rec.Code, rec.Body.String())
	}
	if primaryHits.Load() != 1 || secondaryHits.Load() != 1 {
		t.Fatalf("expected 1 primary hit and 1 secondary hit, got %d/%d", primaryHits.Load(), secondaryHits.Load())
	}
	if reserveCount.Load() != 1 || len(adm.commits) != 1 || adm.commits[0].ActualTotalTokens != 10 {
		t.Fatalf("expected 1 reserve & 1 commit(10), reserves=%d commits=%+v", reserveCount.Load(), adm.commits)
	}
	entries := ledger.Entries()
	if len(entries) != 1 || entries[0].ChannelID == nil || *entries[0].ChannelID != ch2 || entries[0].UpstreamModel != "gpt-4o-p2" || meta.TotalTokens != 10 {
		t.Fatalf("expected single ledger entry for winning secondary channel, got %+v meta=%+v", entries, meta)
	}
}

func TestDeterministicErrorsAndUpstreamAuthMappedTo502(t *testing.T) {
	var upstreamStatus atomic.Int32
	var secondaryHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st := int(upstreamStatus.Load())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(st)
		_, _ = io.WriteString(w, `{"error":{"message":"upstream secret sk-leak-check failed","type":"invalid_request_error"}}`)
	}))
	defer primary.Close()

	secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondaryHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer secondary.Close()

	modelID := uuid.New()
	ch1 := uuid.New()
	ch2 := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {
				{Route: domain.Route{ID: uuid.New(), ChannelID: ch1, Priority: 0, Weight: 100}, ChannelID: ch1, BaseURL: primary.URL, ProtocolMode: domain.ProtocolDual, UpstreamModel: "gpt-4o", APIKey: "sk-1"},
				{Route: domain.Route{ID: uuid.New(), ChannelID: ch2, Priority: 1, Weight: 100}, ChannelID: ch2, BaseURL: secondary.URL, ProtocolMode: domain.ProtocolDual, UpstreamModel: "gpt-4o", APIKey: "sk-2"},
			},
		},
	}

	relayCfg := config.Default().Relay
	relayCfg.CircuitBreaker.ConsecutiveFailures = 2
	svc, _ := NewService(resolver, nil, nil, relayCfg, config.Default().Server, config.Default().Admission, nil)
	tenant, vk := testIdent()

	// 1. Upstream 400 passes through verbatim with zero retry and zero circuit failure.
	upstreamStatus.Store(http.StatusBadRequest)
	rec400 := httptest.NewRecorder()
	req400 := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions, strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
	svc.HandleInference(rec400, req400, domain.EndpointChatCompletions, "req-400", tenant, vk)
	if rec400.Code != http.StatusBadRequest || secondaryHits.Load() != 0 {
		t.Fatalf("expected 400 passthrough without retry, code=%d secHits=%d", rec400.Code, secondaryHits.Load())
	}

	// 2. Upstream 401/403 must NOT retry, must map to 502 (never leak raw body/401), and must NOT trip circuit.
	for _, st := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		upstreamStatus.Store(int32(st))
		recAuth := httptest.NewRecorder()
		reqAuth := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions, strings.NewReader(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`))
		svc.HandleInference(recAuth, reqAuth, domain.EndpointChatCompletions, "req-auth", tenant, vk)
		if recAuth.Code != http.StatusBadGateway || secondaryHits.Load() != 0 {
			t.Fatalf("upstream %d expected mapped 502 without retry, code=%d secHits=%d", st, recAuth.Code, secondaryHits.Load())
		}
		if strings.Contains(recAuth.Body.String(), "sk-leak-check") {
			t.Fatalf("upstream auth error leaked upstream body: %s", recAuth.Body.String())
		}
	}
	if snap := svc.ChannelCircuit(ch1); snap.State != CircuitClosed || snap.ConsecutiveFailures != 0 {
		t.Fatalf("deterministic 4xx/401/403 must not increment circuit failures, got %+v", snap)
	}
}

func TestHostedToolsSkipChatOnlyChannelAndCircuitAllOpenReturns503WithoutReserve(t *testing.T) {
	dualSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","output":[],"usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}`)
	}))
	defer dualSrv.Close()

	chatOnlySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("chat_completions_only channel must not be called for hosted web_search tool")
	}))
	defer chatOnlySrv.Close()

	modelID := uuid.New()
	chChat := uuid.New()
	chDual := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {
				{Route: domain.Route{ID: uuid.New(), ChannelID: chChat, Priority: 0, Weight: 100}, ChannelID: chChat, BaseURL: chatOnlySrv.URL, ProtocolMode: domain.ProtocolChatCompletionsOnly, UpstreamModel: "gpt-4o", APIKey: "sk-1"},
				{Route: domain.Route{ID: uuid.New(), ChannelID: chDual, Priority: 1, Weight: 100}, ChannelID: chDual, BaseURL: dualSrv.URL, ProtocolMode: domain.ProtocolDual, UpstreamModel: "gpt-4o", APIKey: "sk-2"},
			},
		},
	}

	var reserveCalls atomic.Int32
	adm := &stubAdmission{
		reserveFn: func(context.Context, ReserveRequest) (Lease, error) {
			reserveCalls.Add(1)
			return Lease{LeaseID: "l1", ReservedTokens: 100, Mode: "redis_lua"}, nil
		},
	}
	svc, _ := NewService(resolver, adm, nil, config.Default().Relay, config.Default().Server, config.Default().Admission, nil)
	tenant, vk := testIdent()

	// Hosted tool request skips Priority 0 chat_completions_only and lands on Priority 1 dual.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, domain.EndpointResponses,
		strings.NewReader(`{"model":"gpt-4o","input":"search news","tools":[{"type":"web_search"}]}`))
	svc.HandleInference(rec, req, domain.EndpointResponses, "req-tool", tenant, vk)
	if rec.Code != http.StatusOK || reserveCalls.Load() != 1 {
		t.Fatalf("expected 200 on dual channel with 1 reserve, code=%d reserves=%d body=%s", rec.Code, reserveCalls.Load(), rec.Body.String())
	}

	// Trip chDual open directly -> now hosted tool request has no healthy compatible target -> 503 WITHOUT calling Reserve!
	for i := 0; i < 5; i++ {
		p, ok := svc.circuits.Acquire(chDual)
		if ok {
			p.Finish(OutcomeFailure)
		}
	}
	rec503 := httptest.NewRecorder()
	req503 := httptest.NewRequest(http.MethodPost, domain.EndpointResponses,
		strings.NewReader(`{"model":"gpt-4o","input":"search news","tools":[{"type":"web_search"}]}`))
	svc.HandleInference(rec503, req503, domain.EndpointResponses, "req-503", tenant, vk)
	if rec503.Code != http.StatusServiceUnavailable || reserveCalls.Load() != 1 {
		t.Fatalf("expected 503 without extra reserve when all compatible channels Open, code=%d reserves=%d", rec503.Code, reserveCalls.Load())
	}
}

func TestPostFirstByteUpstreamDropNoFailoverAndTripsCircuit(t *testing.T) {
	var secHits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n")
		flusher.Flush()
		// Abruptly end without [DONE]
	}))
	defer primary.Close()

	secondary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secHits.Add(1)
	}))
	defer secondary.Close()

	modelID := uuid.New()
	ch1 := uuid.New()
	ch2 := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {
				{Route: domain.Route{ID: uuid.New(), ChannelID: ch1, Priority: 0, Weight: 100}, ChannelID: ch1, BaseURL: primary.URL, ProtocolMode: domain.ProtocolDual, UpstreamModel: "gpt-4o", APIKey: "sk-1"},
				{Route: domain.Route{ID: uuid.New(), ChannelID: ch2, Priority: 1, Weight: 100}, ChannelID: ch2, BaseURL: secondary.URL, ProtocolMode: domain.ProtocolDual, UpstreamModel: "gpt-4o", APIKey: "sk-2"},
			},
		},
	}

	relayCfg := config.Default().Relay
	relayCfg.CircuitBreaker.ConsecutiveFailures = 1 // trip on single mid-stream failure
	svc, _ := NewService(resolver, nil, nil, relayCfg, config.Default().Server, config.Default().Admission, nil)
	tenant, vk := testIdent()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions,
		strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	meta := svc.HandleInference(rec, req, domain.EndpointChatCompletions, "req-drop", tenant, vk)

	if secHits.Load() != 0 {
		t.Fatalf("post-first-byte failure must NEVER failover to secondary, got %d hits", secHits.Load())
	}
	if !strings.Contains(rec.Body.String(), "upstream SSE stream interrupted") || meta.ErrorCode != ErrCodeUpstreamError {
		t.Fatalf("expected in-band upstream_error frame, meta=%+v body=%s", meta, rec.Body.String())
	}
	if snap := svc.ChannelCircuit(ch1); snap.State != CircuitOpen {
		t.Fatalf("expected post-first-byte upstream drop to trip circuit Open, got %+v", snap)
	}
}

func TestSharedPreFirstByteTimeoutAcrossAttempts(t *testing.T) {
	ch1Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(110 * time.Millisecond)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ch1Srv.Close()

	ch2Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(400 * time.Millisecond):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer ch2Srv.Close()

	modelID := uuid.New()
	ch1 := uuid.New()
	ch2 := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {
				{Route: domain.Route{ID: uuid.New(), ChannelID: ch1, Priority: 0, Weight: 100}, ChannelID: ch1, BaseURL: ch1Srv.URL, ProtocolMode: domain.ProtocolDual, UpstreamModel: "gpt-4o", APIKey: "sk-1"},
				{Route: domain.Route{ID: uuid.New(), ChannelID: ch2, Priority: 1, Weight: 100}, ChannelID: ch2, BaseURL: ch2Srv.URL, ProtocolMode: domain.ProtocolDual, UpstreamModel: "gpt-4o", APIKey: "sk-2"},
			},
		},
	}

	relayCfg := config.Default().Relay
	relayCfg.FirstByteTimeout = 180 * time.Millisecond
	relayCfg.RetryBaseBackoff = 10 * time.Millisecond
	relayCfg.RetryMaxBackoff = 20 * time.Millisecond
	svc, _ := NewService(resolver, nil, nil, relayCfg, config.Default().Server, config.Default().Admission, nil)
	tenant, vk := testIdent()

	start := time.Now()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions,
		strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	svc.HandleInference(rec, req, domain.EndpointChatCompletions, "req-shared-timeout", tenant, vk)
	elapsed := time.Since(start)

	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 shared pre-byte timeout, got %d body=%s", rec.Code, rec.Body.String())
	}
	if elapsed > 320*time.Millisecond {
		t.Fatalf("shared FirstByteTimeout took too long (%v), expected ~180ms total instead of per-attempt reset", elapsed)
	}
}

type spyTelemetry struct {
	mu           sync.Mutex
	ttftCalls    int
	itlCalls     int
	usageCalls   int
	attemptCalls int
	lastInput    int32
	lastOutput   int32
	lastChannel  string
	activeSSE    atomic.Int64
}

func (s *spyTelemetry) RecordStreamFirstToken(_ context.Context, _, _, channel string, _ float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ttftCalls++
	s.lastChannel = channel
}

func (s *spyTelemetry) RecordStreamITL(_ context.Context, _, _ string, _ float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.itlCalls++
}

func (s *spyTelemetry) RecordTokenUsage(_ context.Context, _, _ string, inTok, outTok int32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usageCalls++
	s.lastInput = inTok
	s.lastOutput = outTok
}

func (s *spyTelemetry) RecordUpstreamAttempt(_ context.Context, _, _ string, _ int, _ float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attemptCalls++
}

func (s *spyTelemetry) IncActiveSSEStreams() { s.activeSSE.Add(1) }
func (s *spyTelemetry) DecActiveSSEStreams() { s.activeSSE.Add(-1) }

func TestServiceTelemetryRecordingAndActiveStreamZeroing(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n")
		flusher.Flush()
		time.Sleep(15 * time.Millisecond)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":6,\"total_tokens\":16}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer upstream.Close()

	modelID := uuid.New()
	chID := uuid.New()
	resolver := &stubResolver{
		models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
		targets: map[uuid.UUID][]UpstreamTarget{
			modelID: {
				{
					Route:         domain.Route{ID: uuid.New(), ChannelID: chID, Priority: 0, Weight: 100},
					ChannelID:     chID,
					ChannelName:   "primary-chan",
					BaseURL:       upstream.URL,
					ProtocolMode:  domain.ProtocolDual,
					UpstreamModel: "gpt-4o",
					APIKey:        "sk-1",
				},
			},
		},
	}

	spy := &spyTelemetry{}
	svc, _ := NewService(resolver, nil, nil, config.Default().Relay, config.Default().Server, config.Default().Admission, nil)
	svc.SetTelemetry(spy)
	tenant, vk := testIdent()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, domain.EndpointChatCompletions,
		strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	svc.HandleInference(rec, req, domain.EndpointChatCompletions, "req-tel", tenant, vk)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if spy.activeSSE.Load() != 0 {
		t.Fatalf("activeSSE = %d, want 0", spy.activeSSE.Load())
	}
	spy.mu.Lock()
	defer spy.mu.Unlock()
	if spy.ttftCalls != 1 || spy.itlCalls != 1 || spy.usageCalls != 1 || spy.attemptCalls != 1 {
		t.Fatalf("unexpected telemetry counts: ttft=%d itl=%d usage=%d attempts=%d",
			spy.ttftCalls, spy.itlCalls, spy.usageCalls, spy.attemptCalls)
	}
	if spy.lastChannel != "primary-chan" || spy.lastInput != 10 || spy.lastOutput != 6 {
		t.Fatalf("unexpected recorded labels/tokens: chan=%q in=%d out=%d", spy.lastChannel, spy.lastInput, spy.lastOutput)
	}
}

func TestNativeResponsesStreamPrematureEOFTriggersInBandErrorAndTripsCircuit(t *testing.T) {
	t.Run("premature EOF without terminal event emits in-band error and trips circuit", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}\n\n")
			_, _ = io.WriteString(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n")
			flusher.Flush()
			// Abruptly close TCP cleanly without response.completed / response.failed / response.incomplete.
		}))
		defer upstream.Close()

		modelID := uuid.New()
		chID := uuid.New()
		resolver := &stubResolver{
			models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
			targets: map[uuid.UUID][]UpstreamTarget{
				modelID: {{
					Route:         domain.Route{ID: uuid.New(), ChannelID: chID, Priority: 0, Weight: 100},
					ChannelID:     chID,
					ChannelName:   "native-resp",
					BaseURL:       upstream.URL,
					ProtocolMode:  domain.ProtocolDual,
					UpstreamModel: "gpt-4o",
					APIKey:        "sk-1",
				}},
			},
		}

		relayCfg := config.Default().Relay
		relayCfg.CircuitBreaker.ConsecutiveFailures = 1
		ledger := &recordingLedger{}
		svc, err := NewService(resolver, nil, ledger, relayCfg, config.Default().Server, config.Default().Admission, nil)
		if err != nil {
			t.Fatalf("NewService failed: %v", err)
		}
		tenant, vk := testIdent()

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, domain.EndpointResponses,
			strings.NewReader(`{"model":"gpt-4o","stream":true,"input":"hi"}`))
		meta := svc.HandleInference(rec, req, domain.EndpointResponses, "req-resp-eof", tenant, vk)

		if meta.ErrorCode != ErrCodeUpstreamError {
			t.Fatalf("ErrorCode = %q, want %q", meta.ErrorCode, ErrCodeUpstreamError)
		}
		body := rec.Body.String()
		if !strings.Contains(body, "event: error") || !strings.Contains(body, "event: response.failed") || !strings.Contains(body, "upstream SSE stream interrupted") {
			t.Fatalf("expected Responses in-band error frames, got:\n%s", body)
		}
		if snap := svc.ChannelCircuit(chID); snap.State != CircuitOpen {
			t.Fatalf("expected circuit Open after premature native Responses EOF, got %+v", snap)
		}
		if len(ledger.entries) != 1 || ledger.entries[0].ErrorCode != ErrCodeUpstreamError {
			t.Fatalf("expected ledger entry with upstream_error, got %+v", ledger.entries)
		}
	})

	t.Run("data-only response.completed without event header completes cleanly", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			flusher := w.(http.Flusher)
			_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n")
			_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":5,\"output_tokens\":2,\"total_tokens\":7}}}\n\n")
			flusher.Flush()
		}))
		defer upstream.Close()

		modelID := uuid.New()
		chID := uuid.New()
		resolver := &stubResolver{
			models: map[string]domain.Model{"gpt-4o": {ID: modelID, Name: "gpt-4o", Enabled: true}},
			targets: map[uuid.UUID][]UpstreamTarget{
				modelID: {{
					Route:         domain.Route{ID: uuid.New(), ChannelID: chID, Priority: 0, Weight: 100},
					ChannelID:     chID,
					ChannelName:   "native-resp",
					BaseURL:       upstream.URL,
					ProtocolMode:  domain.ProtocolResponsesOnly,
					UpstreamModel: "gpt-4o",
					APIKey:        "sk-1",
				}},
			},
		}

		relayCfg := config.Default().Relay
		relayCfg.CircuitBreaker.ConsecutiveFailures = 1
		svc, _ := NewService(resolver, nil, nil, relayCfg, config.Default().Server, config.Default().Admission, nil)
		tenant, vk := testIdent()

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, domain.EndpointResponses,
			strings.NewReader(`{"model":"gpt-4o","stream":true,"input":"hi"}`))
		meta := svc.HandleInference(rec, req, domain.EndpointResponses, "req-resp-data-only", tenant, vk)

		if meta.ErrorCode != "" || meta.TotalTokens != 7 {
			t.Fatalf("unexpected meta for data-only completion: %+v", meta)
		}
		if strings.Contains(rec.Body.String(), "upstream SSE stream interrupted") {
			t.Fatalf("unexpected synthetic error frame:\n%s", rec.Body.String())
		}
		if snap := svc.ChannelCircuit(chID); snap.State != CircuitClosed {
			t.Fatalf("expected circuit Closed, got %+v", snap)
		}
	})
}

func TestResponsesFallbackRequiresInputEvenWithInstructions(t *testing.T) {
	target := UpstreamTarget{
		ProtocolMode:  domain.ProtocolChatCompletionsOnly,
		UpstreamModel: "gpt-4o",
	}
	for _, body := range []string{
		`{"model":"gpt-4o","instructions":"only system"}`,
		`{"model":"gpt-4o","instructions":"only system","input":null}`,
		`{"model":"gpt-4o","instructions":"only system","input":[]}`,
	} {
		parsed, err := ParseInboundRequest(domain.EndpointResponses, strings.NewReader(body), 1<<20, 4096)
		if err != nil {
			t.Fatalf("ParseInboundRequest(%s) unexpected err: %v", body, err)
		}
		_, _, err = parsed.BuildUpstreamPayload(target)
		if err == nil {
			t.Fatalf("expected 400 error when translating %s", body)
		}
		gwErr, ok := err.(*GatewayError)
		if !ok || gwErr.HTTPStatus != http.StatusBadRequest || !strings.Contains(gwErr.Message, "field 'input' is required") {
			t.Fatalf("unexpected error for %s: %+v", body, err)
		}
	}
}

