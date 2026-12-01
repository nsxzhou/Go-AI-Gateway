package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/telemetry"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/webui"
	"testing/fstest"
)

type deadlineFlushSpyWriter struct {
	header      http.Header
	buf         bytes.Buffer
	status      int
	flushed     bool
	deadlineSet bool
}

func (s *deadlineFlushSpyWriter) Header() http.Header {
	if s.header == nil {
		s.header = make(http.Header)
	}
	return s.header
}

func (s *deadlineFlushSpyWriter) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.buf.Write(p)
}

func (s *deadlineFlushSpyWriter) WriteHeader(code int) {
	s.status = code
}

func (s *deadlineFlushSpyWriter) Flush() {
	s.flushed = true
}

func (s *deadlineFlushSpyWriter) SetWriteDeadline(time.Time) error {
	s.deadlineSet = true
	return nil
}

func TestResponseCaptureUnwrapThroughFullMiddlewareChain(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(
		RequestIDMiddleware(),
		HTTPMetricsMiddleware(func(string, int) {}),
		AccessLogMiddleware(slog.New(slog.NewJSONHandler(io.Discard, nil))),
		RecoveryMiddleware(slog.New(slog.NewJSONHandler(io.Discard, nil))),
	)

	var flushErr, deadlineErr error
	engine.GET("/sse-test", func(c *gin.Context) {
		rc := http.NewResponseController(c.Writer)
		deadlineErr = rc.SetWriteDeadline(time.Time{})
		c.Writer.WriteHeader(http.StatusOK)
		_, _ = c.Writer.Write([]byte("data: ok\n\n"))
		flushErr = rc.Flush()
	})

	spy := &deadlineFlushSpyWriter{}
	req := httptest.NewRequest(http.MethodGet, "/sse-test", nil)
	engine.ServeHTTP(spy, req)

	if deadlineErr != nil {
		t.Fatalf("ResponseController.SetWriteDeadline failed through wrapper chain: %v", deadlineErr)
	}
	if flushErr != nil {
		t.Fatalf("ResponseController.Flush failed through wrapper chain: %v", flushErr)
	}
	if !spy.deadlineSet || !spy.flushed {
		t.Fatalf("expected Unwrap() chain to reach underlying writer (deadlineSet=%v flushed=%v)", spy.deadlineSet, spy.flushed)
	}
}

func TestRecoveryMiddlewareAbortHandlerAndWrittenStream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(
		RequestIDMiddleware(),
		HTTPMetricsMiddleware(func(string, int) {}),
		AccessLogMiddleware(slog.New(slog.NewJSONHandler(io.Discard, nil))),
		RecoveryMiddleware(slog.New(slog.NewJSONHandler(io.Discard, nil))),
	)

	engine.GET("/abort", func(c *gin.Context) {
		panic(http.ErrAbortHandler)
	})
	engine.GET("/written-panic", func(c *gin.Context) {
		c.Writer.WriteHeader(http.StatusOK)
		_, _ = c.Writer.Write([]byte("data: first\n\n"))
		panic("boom after headers")
	})
	engine.GET("/unwritten-panic", func(c *gin.Context) {
		panic("boom before headers")
	})

	func() {
		defer func() {
			r := recover()
			if r != http.ErrAbortHandler {
				t.Fatalf("expected http.ErrAbortHandler re-panicked intact, got %v", r)
			}
		}()
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
	}()

	recWritten := httptest.NewRecorder()
	engine.ServeHTTP(recWritten, httptest.NewRequest(http.MethodGet, "/written-panic", nil))
	if recWritten.Code != http.StatusOK || strings.Contains(recWritten.Body.String(), "internal_error") {
		t.Fatalf("recovery must not overwrite already-written stream: code=%d body=%s", recWritten.Code, recWritten.Body.String())
	}

	recUnwritten := httptest.NewRecorder()
	engine.ServeHTTP(recUnwritten, httptest.NewRequest(http.MethodGet, "/unwritten-panic", nil))
	if recUnwritten.Code != http.StatusInternalServerError || !strings.Contains(recUnwritten.Body.String(), "internal_error") {
		t.Fatalf("expected 500 JSON error for unwritten panic: code=%d body=%s", recUnwritten.Code, recUnwritten.Body.String())
	}
}

func TestProbesHealthzAndReadyz(t *testing.T) {
	drain := NewDrainCoordinator()
	var redisErr error
	var mu sync.Mutex

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/healthz", HealthzHandler)
	engine.GET("/readyz", ReadyzHandler(
		drain,
		func(context.Context) error { return nil },
		func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			return redisErr
		},
	))

	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("readyz = %d, want 200", rec.Code)
	}

	mu.Lock()
	redisErr = errors.New("connection refused")
	mu.Unlock()
	recFail := httptest.NewRecorder()
	engine.ServeHTTP(recFail, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with broken redis = %d, want 503", recFail.Code)
	}

	recHealth := httptest.NewRecorder()
	engine.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recHealth.Code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200 even when redis down", recHealth.Code)
	}

	mu.Lock()
	redisErr = nil
	mu.Unlock()
	drain.MarkDraining()
	recDrain := httptest.NewRecorder()
	engine.ServeHTTP(recDrain, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if recDrain.Code != http.StatusServiceUnavailable || !strings.Contains(recDrain.Body.String(), "draining") {
		t.Fatalf("readyz during drain = %d (%s), want 503 draining", recDrain.Code, recDrain.Body.String())
	}
}

type staticTargetResolver struct {
	model  domain.Model
	target relay.UpstreamTarget
}

func (r *staticTargetResolver) ResolveModel(_ context.Context, name string) (domain.Model, bool) {
	if name == r.model.Name {
		return r.model, true
	}
	return domain.Model{}, false
}

func (r *staticTargetResolver) PlanTargets(_ context.Context, _ domain.Model, _ string) ([]relay.UpstreamTarget, error) {
	return []relay.UpstreamTarget{r.target}, nil
}

func (r *staticTargetResolver) ListAllowedModels(_ context.Context, vk domain.VirtualKey) []domain.Model {
	if vk.AllowsModel(r.model.Name) {
		return []domain.Model{r.model}
	}
	return nil
}

func TestStagedGracefulShutdownAndAccessLogPrivacy(t *testing.T) {
	streamFirstSent := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"chunk1\"}}]}\n\n")
		flusher.Flush()
		select {
		case <-streamFirstSent:
		default:
			close(streamFirstSent)
		}
		<-r.Context().Done()
	}))
	defer upstream.Close()

	vkGen, _ := auth.GenerateVirtualKey()
	tenantID := uuid.New()
	modelID := uuid.New()
	channelID := uuid.New()
	const upstreamKey = "sk-super-secret-upstream-key-999"

	snap := &store.RoutingSnapshot{
		TenantsByID: map[uuid.UUID]domain.Tenant{
			tenantID: {ID: tenantID, Name: "acme", MaxSingleRequestTokens: 4096, Status: domain.TenantStatusActive},
		},
		VirtualKeysByHash: map[[sha256.Size]byte]domain.VirtualKey{
			auth.HashVirtualKey(vkGen.Plaintext): {
				ID:            uuid.New(),
				TenantID:      tenantID,
				Name:          "dev",
				KeyPrefix:     vkGen.Prefix,
				KeyHash:       vkGen.Hash,
				AllowedModels: []string{"gpt-4o"},
				Status:        domain.VirtualKeyStatusActive,
			},
		},
	}
	authenticator, _ := auth.NewSnapshotAuthenticator(store.NewStaticSnapshotStore(snap))
	resolver := &staticTargetResolver{
		model: domain.Model{ID: modelID, Name: "gpt-4o", Enabled: true},
		target: relay.UpstreamTarget{
			Route:         domain.Route{ID: uuid.New(), ModelID: modelID, ChannelID: channelID, Weight: 100, Enabled: true},
			ChannelID:     channelID,
			ChannelName:   "mock",
			BaseURL:       upstream.URL,
			ProtocolMode:  domain.ProtocolChatCompletionsOnly,
			UpstreamModel: "gpt-4o",
			APIKey:        upstreamKey,
		},
	}

	relaySvc, err := relay.NewService(resolver, nil, nil, config.Default().Relay, config.Default().Server, config.Default().Admission, DrainChanFromContext)
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	var logBuf bytes.Buffer
	var logMu sync.Mutex
	logger := slog.New(slog.NewJSONHandler(&syncWriter{mu: &logMu, buf: &logBuf}, nil))

	drain := NewDrainCoordinator()
	engine, err := NewEngine(RouterDeps{
		Logger:        logger,
		ServerConfig:  config.Default().Server,
		Drain:         drain,
		Authenticator: authenticator,
		Relay:         relaySvc,
	})
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}

	// Add a slow non-streaming test route to confirm drainCh does NOT cancel ordinary requests.
	shortStarted := make(chan struct{})
	engine.GET("/slow-short", func(c *gin.Context) {
		close(shortStarted)
		time.Sleep(80 * time.Millisecond)
		if c.Request.Context().Err() != nil {
			c.Status(http.StatusRequestTimeout)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	srv := &http.Server{
		Handler:           engine,
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return WithDrainChan(context.Background(), drain.Chan())
		},
	}
	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	baseURL := "http://" + ln.Addr().String()

	// Start in-flight SSE stream with sensitive prompt payload to also test log privacy.
	const secretPrompt = "MY_PRIVATE_SECRET_PROMPT_DO_NOT_LOG"
	clientHeadersReady := make(chan struct{})
	sseBodyCh := make(chan string, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, baseURL+"/v1/chat/completions",
			strings.NewReader(`{"model":"gpt-4o","stream":true,"messages":[{"role":"user","content":"`+secretPrompt+`"}]}`))
		req.Header.Set("Authorization", "Bearer "+vkGen.Plaintext)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			close(clientHeadersReady)
			sseBodyCh <- "ERR:" + err.Error()
			return
		}
		close(clientHeadersReady)
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		sseBodyCh <- string(b)
	}()

	<-streamFirstSent
	<-clientHeadersReady

	// Start slow ordinary request that must survive drainCh closing.
	shortStatusCh := make(chan int, 1)
	go func() {
		resp, err := http.Get(baseURL + "/slow-short")
		if err != nil {
			shortStatusCh <- 0
			return
		}
		_ = resp.Body.Close()
		shortStatusCh <- resp.StatusCode
	}()
	<-shortStarted

	// Execute staged graceful shutdown sequence.
	drain.MarkDraining()
	drain.Close()

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		t.Fatalf("srv.Shutdown failed: %v", err)
	}
	if err := <-errCh; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("expected http.ErrServerClosed, got %v", err)
	}

	if got := <-shortStatusCh; got != http.StatusOK {
		t.Fatalf("short request status during drain = %d, want 200", got)
	}
	sseOut := <-sseBodyCh
	if !strings.Contains(sseOut, `"code":"server_draining"`) || !strings.Contains(sseOut, "data: [DONE]") {
		t.Fatalf("SSE stream missing server_draining termination frame:\n%s", sseOut)
	}

	logMu.Lock()
	logs := logBuf.String()
	logMu.Unlock()
	for _, secret := range []string{secretPrompt, vkGen.Plaintext, upstreamKey} {
		if strings.Contains(logs, secret) {
			t.Fatalf("access log leaked sensitive value %q:\n%s", secret, logs)
		}
	}
}

type syncWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func TestAdminAuthMiddlewareCookieAndBearer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sessions, err := auth.NewAdminSessionManager("0123456789abcdef0123456789abcdef", time.Hour)
	if err != nil {
		t.Fatalf("NewAdminSessionManager: %v", err)
	}
	user := domain.AdminUser{ID: uuid.New(), Username: "admin"}
	token, _, err := sessions.IssueToken(user)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}

	eng := gin.New()
	eng.GET("/admin/v1/protected", AdminAuthMiddleware(sessions, auth.AdminSessionCookieName), func(c *gin.Context) {
		ident, ok := auth.AdminIdentityFromContext(c.Request.Context())
		if !ok {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.JSON(http.StatusOK, gin.H{"username": ident.Username})
	})

	// 1. Missing credentials -> 401 {"error":{"code":"unauthorized",...}}.
	recNoAuth := httptest.NewRecorder()
	eng.ServeHTTP(recNoAuth, httptest.NewRequest(http.MethodGet, "/admin/v1/protected", nil))
	if recNoAuth.Code != http.StatusUnauthorized || !strings.Contains(recNoAuth.Body.String(), `"unauthorized"`) {
		t.Fatalf("expected 401 unauthorized envelope, got %d body=%s", recNoAuth.Code, recNoAuth.Body.String())
	}

	// 2. Valid HttpOnly Cookie succeeds.
	reqCookie := httptest.NewRequest(http.MethodGet, "/admin/v1/protected", nil)
	reqCookie.AddCookie(&http.Cookie{Name: auth.AdminSessionCookieName, Value: token})
	recCookie := httptest.NewRecorder()
	eng.ServeHTTP(recCookie, reqCookie)
	if recCookie.Code != http.StatusOK || !strings.Contains(recCookie.Body.String(), `"admin"`) {
		t.Fatalf("cookie auth failed: code=%d body=%s", recCookie.Code, recCookie.Body.String())
	}

	// 3. Valid Bearer header also succeeds.
	reqBearer := httptest.NewRequest(http.MethodGet, "/admin/v1/protected", nil)
	reqBearer.Header.Set("Authorization", "Bearer "+token)
	recBearer := httptest.NewRecorder()
	eng.ServeHTTP(recBearer, reqBearer)
	if recBearer.Code != http.StatusOK || !strings.Contains(recBearer.Body.String(), `"admin"`) {
		t.Fatalf("bearer auth failed: code=%d body=%s", recBearer.Code, recBearer.Body.String())
	}
}

func TestRouterTelemetryPprofAndWebUIFallback(t *testing.T) {
	snapStore := store.NewStaticSnapshotStore(&store.RoutingSnapshot{})
	authenticator, err := auth.NewSnapshotAuthenticator(snapStore)
	if err != nil {
		t.Fatalf("NewSnapshotAuthenticator: %v", err)
	}
	relaySvc, err := relay.NewService(
		&stubRelayResolver{},
		nil,
		nil,
		config.Default().Relay,
		config.Default().Server,
		config.Default().Admission,
		nil,
	)
	if err != nil {
		t.Fatalf("relay.NewService: %v", err)
	}

	telCfg := config.TelemetryConfig{
		MetricsEnabled: true,
		PprofEnabled:   false,
	}
	tp, err := telemetry.NewProvider(telCfg, telemetry.CollectorSources{})
	if err != nil {
		t.Fatalf("telemetry.NewProvider: %v", err)
	}
	defer func() { _ = tp.Shutdown(context.Background()) }()

	spa := webui.NewSPAHandler(fstest.MapFS{
		"index.html": {Data: []byte("<html>SPA</html>")},
	})

	eng, err := NewEngine(RouterDeps{
		Logger:          slog.New(slog.NewJSONHandler(io.Discard, nil)),
		ServerConfig:    config.Default().Server,
		TelemetryConfig: telCfg,
		Authenticator:   authenticator,
		Relay:           relaySvc,
		MetricsHandler:  tp.MetricsHandler(),
		HTTPMetrics:     tp.RecordHTTPRequest,
		WebUIHandler:    spa,
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	// SPA route returns embedded HTML.
	recSPA := httptest.NewRecorder()
	eng.ServeHTTP(recSPA, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if recSPA.Code != http.StatusOK || !strings.Contains(recSPA.Body.String(), "SPA") {
		t.Fatalf("expected SPA fallback 200, got %d body=%s", recSPA.Code, recSPA.Body.String())
	}

	// Unmatched /v1/* route must return JSON 404, never index.html.
	recV1Miss := httptest.NewRecorder()
	eng.ServeHTTP(recV1Miss, httptest.NewRequest(http.MethodGet, "/v1/unknown", nil))
	if recV1Miss.Code != http.StatusNotFound || !strings.Contains(recV1Miss.Body.String(), `"not_found"`) {
		t.Fatalf("expected JSON 404 for /v1/unknown, got %d body=%s", recV1Miss.Code, recV1Miss.Body.String())
	}

	// pprof disabled by default -> JSON 404.
	recPprofOff := httptest.NewRecorder()
	eng.ServeHTTP(recPprofOff, httptest.NewRequest(http.MethodGet, "/debug/pprof/goroutine", nil))
	if recPprofOff.Code != http.StatusNotFound {
		t.Fatalf("expected 404 when pprof disabled, got %d", recPprofOff.Code)
	}

	// /metrics succeeds and records gateway_http_requests_total.
	recMetrics := httptest.NewRecorder()
	eng.ServeHTTP(recMetrics, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if recMetrics.Code != http.StatusOK || !strings.Contains(recMetrics.Body.String(), `gateway_http_requests_total{endpoint="unmatched",status="404"}`) {
		t.Fatalf("unexpected /metrics response: code=%d body=%s", recMetrics.Code, recMetrics.Body.String())
	}

	// pprof enabled mounts /debug/pprof/goroutine.
	telCfgOn := config.TelemetryConfig{MetricsEnabled: false, PprofEnabled: true}
	engPprof, err := NewEngine(RouterDeps{
		Logger:          slog.New(slog.NewJSONHandler(io.Discard, nil)),
		ServerConfig:    config.Default().Server,
		TelemetryConfig: telCfgOn,
		Authenticator:   authenticator,
		Relay:           relaySvc,
	})
	if err != nil {
		t.Fatalf("NewEngine pprof: %v", err)
	}
	recPprofOn := httptest.NewRecorder()
	engPprof.ServeHTTP(recPprofOn, httptest.NewRequest(http.MethodGet, "/debug/pprof/goroutine?debug=1", nil))
	if recPprofOn.Code != http.StatusOK || !strings.Contains(recPprofOn.Body.String(), "goroutine profile") {
		t.Fatalf("expected goroutine profile 200, got %d body=%s", recPprofOn.Code, recPprofOn.Body.String())
	}
}

type stubRelayResolver struct{}

func (*stubRelayResolver) ResolveModel(context.Context, string) (domain.Model, bool) {
	return domain.Model{}, false
}
func (*stubRelayResolver) PlanTargets(context.Context, domain.Model, string) ([]relay.UpstreamTarget, error) {
	return nil, nil
}
func (*stubRelayResolver) ListAllowedModels(context.Context, domain.VirtualKey) []domain.Model {
	return nil
}

