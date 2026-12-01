// Package telemetry wires locked-version OpenTelemetry GenAI semantic convention metrics
// (semconv/v1.37.0/genaiconv) and lock-free gateway operational collectors to Prometheus /metrics.
package telemetry

import (
	"context"
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel/attribute"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	semconv "go.opentelemetry.io/otel/semconv/v1.37.0"
	"go.opentelemetry.io/otel/semconv/v1.37.0/genaiconv"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
)

const meterName = "github.com/nsxzhou/go-ai-mcp-gateway/internal/telemetry"

var (
	latencyBucketsSeconds = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 10, 30, 60}
	itlBucketsSeconds     = []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5}
	tokenUsageBuckets     = []float64{1, 16, 64, 256, 1024, 4096, 16384, 65536}
)

// AdmissionStats mirrors lock-free atomic admission counters without importing internal/admission.
type AdmissionStats struct {
	AllowedTotal         int64
	RejectedQuotaTotal   int64
	RejectedRateTotal    int64
	Rejected400Total     int64
	DegradedLocalTotal   int64
	RedisLeaseSweptTotal int64
}

// LedgerStats mirrors lock-free async ledger counters without importing internal/ledger.
type LedgerStats struct {
	DroppedTotal int64
	QueueDepth   int
}

// CircuitStateValue holds the Prometheus numeric state (0=closed, 1=open, 2=half_open) for a Channel.
type CircuitStateValue struct {
	ChannelName string
	StateValue  float64
}

// CollectorSources provides read-only point-in-time callbacks invoked on /metrics scrapes.
type CollectorSources struct {
	AdmissionStats func() AdmissionStats
	LedgerStats    func() LedgerStats
	CircuitStates  func() []CircuitStateValue
}

// Provider manages the isolated Prometheus registry, OTel MeterProvider, and metric instruments.
type Provider struct {
	cfg           config.TelemetryConfig
	reg           *prometheus.Registry
	meterProvider *sdkmetric.MeterProvider
	metricsHTTP   http.Handler

	ttft       genaiconv.ServerTimeToFirstToken
	itl        genaiconv.ServerTimePerOutputToken
	tokenUsage genaiconv.ClientTokenUsage
	opDuration genaiconv.ClientOperationDuration

	httpRequests     *prometheus.CounterVec
	activeSSEStreams atomic.Int64
}

// NewProvider initializes OTel GenAI instruments (v1.37.0/genaiconv) and Prometheus collectors.
func NewProvider(cfg config.TelemetryConfig, sources CollectorSources) (*Provider, error) {
	reg := prometheus.NewRegistry()

	exporter, err := otelprom.New(
		otelprom.WithRegisterer(reg),
		otelprom.WithoutScopeInfo(),
		otelprom.WithoutTargetInfo(),
	)
	if err != nil {
		return nil, err
	}

	mp := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(exporter),
		sdkmetric.WithView(
			sdkmetric.NewView(
				sdkmetric.Instrument{Name: "gen_ai.server.time_to_first_token"},
				sdkmetric.Stream{Aggregation: sdkmetric.AggregationExplicitBucketHistogram{Boundaries: latencyBucketsSeconds}},
			),
			sdkmetric.NewView(
				sdkmetric.Instrument{Name: "gen_ai.client.operation.duration"},
				sdkmetric.Stream{Aggregation: sdkmetric.AggregationExplicitBucketHistogram{Boundaries: latencyBucketsSeconds}},
			),
			sdkmetric.NewView(
				sdkmetric.Instrument{Name: "gen_ai.server.time_per_output_token"},
				sdkmetric.Stream{Aggregation: sdkmetric.AggregationExplicitBucketHistogram{Boundaries: itlBucketsSeconds}},
			),
			sdkmetric.NewView(
				sdkmetric.Instrument{Name: "gen_ai.client.token.usage"},
				sdkmetric.Stream{Aggregation: sdkmetric.AggregationExplicitBucketHistogram{Boundaries: tokenUsageBuckets}},
			),
		),
	)

	meter := mp.Meter(meterName)
	ttft, err := genaiconv.NewServerTimeToFirstToken(meter)
	if err != nil {
		_ = mp.Shutdown(context.Background())
		return nil, err
	}
	itl, err := genaiconv.NewServerTimePerOutputToken(meter)
	if err != nil {
		_ = mp.Shutdown(context.Background())
		return nil, err
	}
	tokenUsage, err := genaiconv.NewClientTokenUsage(meter)
	if err != nil {
		_ = mp.Shutdown(context.Background())
		return nil, err
	}
	opDuration, err := genaiconv.NewClientOperationDuration(meter)
	if err != nil {
		_ = mp.Shutdown(context.Background())
		return nil, err
	}

	httpReqs := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "gateway_http_requests_total",
		Help: "Total HTTP requests processed by the gateway partitioned by route template and status code.",
	}, []string{"endpoint", "status"})
	if err := reg.Register(httpReqs); err != nil {
		_ = mp.Shutdown(context.Background())
		return nil, err
	}

	p := &Provider{
		cfg:           cfg,
		reg:           reg,
		meterProvider: mp,
		ttft:          ttft,
		itl:           itl,
		tokenUsage:    tokenUsage,
		opDuration:    opDuration,
		httpRequests:  httpReqs,
	}

	collector := newStatsCollector(sources, &p.activeSSEStreams)
	if err := reg.Register(collector); err != nil {
		_ = mp.Shutdown(context.Background())
		return nil, err
	}

	baseHandler := promhttp.HandlerFor(reg, promhttp.HandlerOpts{Registry: reg})
	p.metricsHTTP = wrapBearerAuth(baseHandler, strings.TrimSpace(cfg.MetricsBearerToken))
	return p, nil
}

// MetricsHandler returns the HTTP handler serving Prometheus /metrics (with optional Bearer auth).
func (p *Provider) MetricsHandler() http.Handler {
	if p == nil {
		return http.NotFoundHandler()
	}
	return p.metricsHTTP
}

// Shutdown flushes and tears down the underlying OTel MeterProvider.
func (p *Provider) Shutdown(ctx context.Context) error {
	if p == nil || p.meterProvider == nil {
		return nil
	}
	return p.meterProvider.Shutdown(ctx)
}

// RecordHTTPRequest increments gateway_http_requests_total for a normalized route template and status code.
func (p *Provider) RecordHTTPRequest(endpoint string, status int) {
	if p == nil || p.httpRequests == nil {
		return
	}
	if endpoint == "" {
		endpoint = "unmatched"
	}
	p.httpRequests.WithLabelValues(endpoint, strconv.Itoa(status)).Inc()
}

// RecordStreamFirstToken records gen_ai.server.time_to_first_token in seconds.
func (p *Provider) RecordStreamFirstToken(ctx context.Context, requestModel, responseModel, channel string, ttftSeconds float64) {
	if p == nil {
		return
	}
	if ttftSeconds < 0 {
		ttftSeconds = 0
	}
	attrs := make([]attribute.KeyValue, 0, 3)
	attrs = append(attrs, p.ttft.AttrRequestModel(requestModel))
	if responseModel != "" {
		attrs = append(attrs, p.ttft.AttrResponseModel(responseModel))
	}
	if channel != "" {
		attrs = append(attrs, attribute.String("channel", channel))
	}
	p.ttft.Record(ctx, ttftSeconds, genaiconv.OperationNameChat, genaiconv.ProviderNameOpenAI, attrs...)
}

// RecordStreamITL records gen_ai.server.time_per_output_token in seconds.
func (p *Provider) RecordStreamITL(ctx context.Context, requestModel, channel string, itlSeconds float64) {
	if p == nil {
		return
	}
	if itlSeconds < 0 {
		itlSeconds = 0
	}
	attrs := make([]attribute.KeyValue, 0, 2)
	attrs = append(attrs, p.itl.AttrRequestModel(requestModel))
	if channel != "" {
		attrs = append(attrs, attribute.String("channel", channel))
	}
	p.itl.Record(ctx, itlSeconds, genaiconv.OperationNameChat, genaiconv.ProviderNameOpenAI, attrs...)
}

// RecordTokenUsage records gen_ai.client.token.usage for input and output tokens.
func (p *Provider) RecordTokenUsage(ctx context.Context, requestModel, channel string, inputTokens, outputTokens int32) {
	if p == nil {
		return
	}
	attrs := make([]attribute.KeyValue, 0, 2)
	attrs = append(attrs, p.tokenUsage.AttrRequestModel(requestModel))
	if channel != "" {
		attrs = append(attrs, attribute.String("channel", channel))
	}
	if inputTokens > 0 {
		p.tokenUsage.Record(ctx, int64(inputTokens), genaiconv.OperationNameChat, genaiconv.ProviderNameOpenAI, genaiconv.TokenTypeInput, attrs...)
	}
	if outputTokens > 0 {
		p.tokenUsage.Record(ctx, int64(outputTokens), genaiconv.OperationNameChat, genaiconv.ProviderNameOpenAI, genaiconv.TokenTypeOutput, attrs...)
	}
}

// RecordUpstreamAttempt records gen_ai.client.operation.duration in seconds per upstream attempt.
func (p *Provider) RecordUpstreamAttempt(ctx context.Context, requestModel, channel string, statusCode int, durationSeconds float64) {
	if p == nil {
		return
	}
	if durationSeconds < 0 {
		durationSeconds = 0
	}
	attrs := make([]attribute.KeyValue, 0, 3)
	attrs = append(attrs, p.opDuration.AttrRequestModel(requestModel))
	if channel != "" {
		attrs = append(attrs, attribute.String("channel", channel))
	}
	if statusCode > 0 {
		attrs = append(attrs, semconv.HTTPResponseStatusCode(statusCode))
	}
	p.opDuration.Record(ctx, durationSeconds, genaiconv.OperationNameChat, genaiconv.ProviderNameOpenAI, attrs...)
}

// IncActiveSSEStreams increments gateway_active_sse_streams.
func (p *Provider) IncActiveSSEStreams() {
	if p != nil {
		p.activeSSEStreams.Add(1)
	}
}

// DecActiveSSEStreams decrements gateway_active_sse_streams.
func (p *Provider) DecActiveSSEStreams() {
	if p != nil {
		p.activeSSEStreams.Add(-1)
	}
}

// ActiveSSEStreams returns the current number of active SSE streams.
func (p *Provider) ActiveSSEStreams() int64 {
	if p == nil {
		return 0
	}
	return p.activeSSEStreams.Load()
}

func wrapBearerAuth(next http.Handler, expectedToken string) http.Handler {
	if expectedToken == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimSpace(r.Header.Get("Authorization"))
		parts := strings.SplitN(raw, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") ||
			subtle.ConstantTimeCompare([]byte(strings.TrimSpace(parts[1])), []byte(expectedToken)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"invalid or missing metrics bearer token"}}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statsCollector struct {
	sources          CollectorSources
	activeSSEStreams *atomic.Int64

	admissionDesc *prometheus.Desc
	sweptDesc     *prometheus.Desc
	droppedDesc   *prometheus.Desc
	queueDesc     *prometheus.Desc
	circuitDesc   *prometheus.Desc
	activeSSEDesc *prometheus.Desc
}

func newStatsCollector(sources CollectorSources, activeSSE *atomic.Int64) *statsCollector {
	return &statsCollector{
		sources:          sources,
		activeSSEStreams: activeSSE,
		admissionDesc: prometheus.NewDesc(
			"gateway_admission_decisions_total",
			"Total quota and rate admission decisions partitioned by outcome.",
			[]string{"decision"},
			nil,
		),
		sweptDesc: prometheus.NewDesc(
			"gateway_redis_lease_swept_total",
			"Cumulative expired Reservation leases swept during Redis Lua Reserve calls.",
			nil,
			nil,
		),
		droppedDesc: prometheus.NewDesc(
			"gateway_ledger_dropped_total",
			"Total Ledger Entries dropped due to queue saturation or invalid fields.",
			nil,
			nil,
		),
		queueDesc: prometheus.NewDesc(
			"gateway_ledger_queue_depth",
			"Current buffered depth of the asynchronous ledger channel.",
			nil,
			nil,
		),
		circuitDesc: prometheus.NewDesc(
			"gateway_channel_circuit_state",
			"Current per-Channel circuit breaker state (0=closed, 1=open, 2=half_open).",
			[]string{"channel"},
			nil,
		),
		activeSSEDesc: prometheus.NewDesc(
			"gateway_active_sse_streams",
			"Current number of active downstream SSE connections managed by the gateway.",
			nil,
			nil,
		),
	}
}

func (c *statsCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.admissionDesc
	ch <- c.sweptDesc
	ch <- c.droppedDesc
	ch <- c.queueDesc
	ch <- c.circuitDesc
	ch <- c.activeSSEDesc
}

func (c *statsCollector) Collect(ch chan<- prometheus.Metric) {
	if c.sources.AdmissionStats != nil {
		st := c.sources.AdmissionStats()
		decisions := []struct {
			label string
			val   int64
		}{
			{"allowed", st.AllowedTotal},
			{"rejected_quota", st.RejectedQuotaTotal},
			{"rejected_rate", st.RejectedRateTotal},
			{"rejected_400", st.Rejected400Total},
			{"degraded_local", st.DegradedLocalTotal},
		}
		for _, d := range decisions {
			ch <- prometheus.MustNewConstMetric(c.admissionDesc, prometheus.CounterValue, float64(d.val), d.label)
		}
		ch <- prometheus.MustNewConstMetric(c.sweptDesc, prometheus.CounterValue, float64(st.RedisLeaseSweptTotal))
	}

	if c.sources.LedgerStats != nil {
		lst := c.sources.LedgerStats()
		ch <- prometheus.MustNewConstMetric(c.droppedDesc, prometheus.CounterValue, float64(lst.DroppedTotal))
		ch <- prometheus.MustNewConstMetric(c.queueDesc, prometheus.GaugeValue, float64(lst.QueueDepth))
	}

	if c.sources.CircuitStates != nil {
		states := c.sources.CircuitStates()
		seen := make(map[string]struct{}, len(states))
		for _, item := range states {
			if item.ChannelName == "" {
				continue
			}
			if _, dup := seen[item.ChannelName]; dup {
				continue
			}
			seen[item.ChannelName] = struct{}{}
			ch <- prometheus.MustNewConstMetric(c.circuitDesc, prometheus.GaugeValue, item.StateValue, item.ChannelName)
		}
	}

	var active int64
	if c.activeSSEStreams != nil {
		active = c.activeSSEStreams.Load()
	}
	ch <- prometheus.MustNewConstMetric(c.activeSSEDesc, prometheus.GaugeValue, float64(active))
}
