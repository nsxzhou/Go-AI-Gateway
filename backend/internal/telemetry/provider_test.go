package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
)

func TestProviderMetricsExpositionAndLabels(t *testing.T) {
	ctx := context.Background()
	p, err := NewProvider(config.TelemetryConfig{MetricsEnabled: true}, CollectorSources{
		AdmissionStats: func() AdmissionStats {
			return AdmissionStats{
				AllowedTotal:         12,
				RejectedQuotaTotal:   1,
				RejectedRateTotal:    2,
				Rejected400Total:     3,
				DegradedLocalTotal:   4,
				RedisLeaseSweptTotal: 32,
			}
		},
		LedgerStats: func() LedgerStats {
			return LedgerStats{
				DroppedTotal: 1,
				QueueDepth:   7,
			}
		},
		CircuitStates: func() []CircuitStateValue {
			return []CircuitStateValue{
				{ChannelName: "openai-primary", StateValue: 0},
				{ChannelName: "openai-backup", StateValue: 1},
				{ChannelName: "openai-probe", StateValue: 2},
			}
		},
	})
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}
	defer func() {
		if err := p.Shutdown(ctx); err != nil {
			t.Fatalf("Shutdown failed: %v", err)
		}
	}()

	p.RecordHTTPRequest("/v1/chat/completions", http.StatusOK)
	p.RecordHTTPRequest("", http.StatusNotFound)
	p.RecordStreamFirstToken(ctx, "gpt-4o", "gpt-4o-2024-08-06", "openai-primary", 0.512)
	p.RecordStreamITL(ctx, "gpt-4o", "openai-primary", 0.021)
	p.RecordTokenUsage(ctx, "gpt-4o", "openai-primary", 120, 48)
	p.RecordUpstreamAttempt(ctx, "gpt-4o", "openai-primary", http.StatusOK, 0.94)

	var wg sync.WaitGroup
	for range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.IncActiveSSEStreams()
			p.DecActiveSSEStreams()
		}()
	}
	wg.Wait()
	if got := p.ActiveSSEStreams(); got != 0 {
		t.Fatalf("ActiveSSEStreams = %d, want 0", got)
	}

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	p.MetricsHandler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	if strings.Contains(body, "otel_scope_") || strings.Contains(body, "target_info") {
		t.Fatalf("expected WithoutScopeInfo/WithoutTargetInfo to suppress metadata series; got:\n%s", body)
	}

	requiredSnippets := []string{
		"gen_ai_server_time_to_first_token_seconds_bucket",
		"gen_ai_server_time_per_output_token_seconds_bucket",
		"gen_ai_client_operation_duration_seconds_bucket",
		"gen_ai_client_token_usage",
		`gen_ai_token_type="input"`,
		`gen_ai_token_type="output"`,
		`channel="openai-primary"`,
		`http_response_status_code="200"`,
		`gateway_http_requests_total{endpoint="/v1/chat/completions",status="200"} 1`,
		`gateway_http_requests_total{endpoint="unmatched",status="404"} 1`,
		`gateway_admission_decisions_total{decision="allowed"} 12`,
		`gateway_admission_decisions_total{decision="rejected_quota"} 1`,
		`gateway_admission_decisions_total{decision="rejected_rate"} 2`,
		`gateway_admission_decisions_total{decision="rejected_400"} 3`,
		`gateway_admission_decisions_total{decision="degraded_local"} 4`,
		`gateway_redis_lease_swept_total 32`,
		`gateway_ledger_dropped_total 1`,
		`gateway_ledger_queue_depth 7`,
		`gateway_channel_circuit_state{channel="openai-primary"} 0`,
		`gateway_channel_circuit_state{channel="openai-backup"} 1`,
		`gateway_channel_circuit_state{channel="openai-probe"} 2`,
		`gateway_active_sse_streams 0`,
	}
	for _, s := range requiredSnippets {
		if !strings.Contains(body, s) {
			t.Fatalf("metrics output missing %q\nfull output:\n%s", s, body)
		}
	}
}

func TestProviderBearerAuth(t *testing.T) {
	p, err := NewProvider(config.TelemetryConfig{
		MetricsEnabled:     true,
		MetricsBearerToken: "scrape-token-xyz",
	}, CollectorSources{})
	if err != nil {
		t.Fatalf("NewProvider failed: %v", err)
	}
	defer func() { _ = p.Shutdown(context.Background()) }()

	// Missing auth -> 401
	rec1 := httptest.NewRecorder()
	p.MetricsHandler().ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec1.Code != http.StatusUnauthorized {
		t.Fatalf("status without token = %d, want 401", rec1.Code)
	}

	// Wrong auth -> 401
	reqBad := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqBad.Header.Set("Authorization", "Bearer wrong")
	rec2 := httptest.NewRecorder()
	p.MetricsHandler().ServeHTTP(rec2, reqBad)
	if rec2.Code != http.StatusUnauthorized {
		t.Fatalf("status with wrong token = %d, want 401", rec2.Code)
	}

	// Valid auth -> 200
	reqOK := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	reqOK.Header.Set("Authorization", "Bearer scrape-token-xyz")
	rec3 := httptest.NewRecorder()
	p.MetricsHandler().ServeHTTP(rec3, reqOK)
	if rec3.Code != http.StatusOK {
		t.Fatalf("status with valid token = %d, want 200", rec3.Code)
	}
}
