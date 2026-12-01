package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

// DrainChanFunc extracts the read-only graceful drain signal channel from a request context.
type DrainChanFunc func(ctx context.Context) <-chan struct{}

// Service orchestrates OpenAI dual-protocol validation, weighted failover, circuit breaking, and upstream forwarding.
type Service struct {
	resolver   RouteResolver
	admission  AdmissionController
	ledger     LedgerRecorder
	telemetry  TelemetryRecorder
	httpClient *http.Client
	circuits   *CircuitRegistry
	relayCfg   config.RelayConfig
	serverCfg  config.ServerConfig
	admCfg     config.AdmissionConfig
	drainFn    DrainChanFunc
	rngInt64   func(n int64) int64
	rngFloat   func() float64
}

type preparedCandidate struct {
	target                UpstreamTarget
	payload               []byte
	translatedToResponses bool
}

type attemptResult struct {
	handled   bool
	retryable bool
	gwErr     *GatewayError
	rawErr    error
	outcome   CircuitOutcome
}

// NewService constructs a relay Service with safe HTTP transport defaults, circuit breakers, and no-op fallbacks.
func NewService(
	resolver RouteResolver,
	admission AdmissionController,
	ledger LedgerRecorder,
	relayCfg config.RelayConfig,
	serverCfg config.ServerConfig,
	admCfg config.AdmissionConfig,
	drainFn DrainChanFunc,
) (*Service, error) {
	if resolver == nil {
		return nil, errors.New("route resolver must not be nil")
	}
	if admission == nil {
		admission = NoopAdmissionController{}
	}
	if ledger == nil {
		ledger = NoopLedgerRecorder{}
	}
	if drainFn == nil {
		drainFn = func(context.Context) <-chan struct{} { return nil }
	}
	if relayCfg.FirstByteTimeout <= 0 {
		relayCfg.FirstByteTimeout = 30 * time.Second
	}
	if relayCfg.UpstreamIdleTimeout <= 0 {
		relayCfg.UpstreamIdleTimeout = 60 * time.Second
	}
	if relayCfg.HeartbeatInterval <= 0 {
		relayCfg.HeartbeatInterval = 15 * time.Second
	}
	if relayCfg.MaxAttempts < 1 {
		relayCfg.MaxAttempts = 3
	}
	if relayCfg.RetryMaxBackoff < relayCfg.RetryBaseBackoff {
		relayCfg.RetryMaxBackoff = relayCfg.RetryBaseBackoff
	}

	dialTimeout := relayCfg.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = 5 * time.Second
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:        256,
		MaxIdleConnsPerHost: 64,
		IdleConnTimeout:     90 * time.Second,
	}

	return &Service{
		resolver:  resolver,
		admission: admission,
		ledger:    ledger,
		telemetry: NoopTelemetryRecorder{},
		// Do not set http.Client.Timeout globally; long SSE streams are bounded by first-byte and idle timeouts.
		httpClient: &http.Client{Transport: transport},
		circuits:   NewCircuitRegistry(relayCfg.CircuitBreaker),
		relayCfg:   relayCfg,
		serverCfg:  serverCfg,
		admCfg:     admCfg,
		drainFn:    drainFn,
		rngInt64:   rand.Int64N,
		rngFloat:   rand.Float64,
	}, nil
}

// SetTelemetry attaches an observability recorder to the relay service.
func (s *Service) SetTelemetry(t TelemetryRecorder) {
	if s == nil {
		return
	}
	if t == nil {
		s.telemetry = NoopTelemetryRecorder{}
		return
	}
	s.telemetry = t
}

// CircuitSnapshots returns a copy of all tracked per-Channel circuit breaker states.
func (s *Service) CircuitSnapshots() map[uuid.UUID]ChannelCircuitSnapshot {
	return s.circuits.Snapshots()
}

// ChannelCircuit returns the live circuit breaker state for a single Channel.
func (s *Service) ChannelCircuit(channelID uuid.UUID) ChannelCircuitSnapshot {
	return s.circuits.Snapshot(channelID)
}

// ResetCircuit restores channelID's circuit breaker back to Closed immediately.
func (s *Service) ResetCircuit(channelID uuid.UUID) {
	s.circuits.Reset(channelID)
}

// HandleModels serves GET /v1/models filtered by the caller's Virtual Key whitelist.
func (s *Service) HandleModels(w http.ResponseWriter, r *http.Request, vk domain.VirtualKey) {
	models := s.resolver.ListAllowedModels(r.Context(), vk)
	items := make([]map[string]any, 0, len(models))
	for _, m := range models {
		created := m.CreatedAt.Unix()
		if created <= 0 {
			created = 0
		}
		items = append(items, map[string]any{
			"id":       m.Name,
			"object":   "model",
			"created":  created,
			"owned_by": "gateway",
		})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"object": "list",
		"data":   items,
	})
}

// HandleInference processes POST /v1/chat/completions or POST /v1/responses.
func (s *Service) HandleInference(
	w http.ResponseWriter,
	r *http.Request,
	endpoint string,
	requestID string,
	tenant domain.Tenant,
	vk domain.VirtualKey,
) RequestMeta {
	started := time.Now()
	meta := RequestMeta{
		TenantID:     tenant.ID,
		VirtualKeyID: vk.ID,
	}
	var resolvedModelID *uuid.UUID
	var resolvedChannelID *uuid.UUID

	parsed, err := ParseInboundRequest(endpoint, r.Body, s.relayCfg.MaxRequestBodyBytes, s.admCfg.DefaultMaxOutputTokens)
	if err != nil {
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, err)
		return meta
	}
	meta.Model = parsed.Model
	meta.Stream = parsed.Stream

	if !vk.AllowsModel(parsed.Model) {
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta,
			NewGatewayError(http.StatusForbidden, ErrTypePermission, ErrCodeModelNotAllowed, "virtual key is not allowed to access model "+parsed.Model))
		return meta
	}

	model, ok := s.resolver.ResolveModel(r.Context(), parsed.Model)
	if !ok || !model.Enabled {
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta,
			NewGatewayError(http.StatusNotFound, ErrTypeInvalidRequest, ErrCodeModelNotFound, "model not found or disabled: "+parsed.Model))
		return meta
	}
	if model.ID != uuid.Nil {
		id := model.ID
		resolvedModelID = &id
	}

	targets, err := s.resolver.PlanTargets(r.Context(), model, endpoint)
	if err != nil || len(targets) == 0 {
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta,
			NewGatewayError(http.StatusServiceUnavailable, ErrTypeServer, ErrCodeServiceUnavail, "no available channel for model "+parsed.Model))
		return meta
	}

	// Order by priority tier + weighted without-replacement, then filter out payload-incompatible targets
	// (e.g. chat_completions_only channels when /v1/responses carries hosted tools) before Reserve.
	orderedTargets := orderWeightedCandidates(targets, s.rngInt64)
	candidates, compatErr := prepareCompatibleCandidates(parsed, orderedTargets)
	if len(candidates) == 0 {
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, compatErr)
		return meta
	}

	if !s.hasAvailableCandidate(candidates) {
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta,
			NewGatewayError(http.StatusServiceUnavailable, ErrTypeServer, ErrCodeServiceUnavail, "no healthy channel available for model "+parsed.Model))
		return meta
	}

	lease, err := s.admission.Reserve(r.Context(), ReserveRequest{
		RequestID:            requestID,
		Tenant:               tenant,
		VirtualKey:           vk,
		EstimatedInputTokens: EstimateInputTokensFromJSON(parsed.RawBody),
		MaxOutputTokens:      parsed.MaxOutputTokens,
	})
	if err != nil {
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, err)
		return meta
	}
	meta.AdmissionMode = lease.Mode

	commitTokens := func(actual int32) {
		_ = s.admission.Commit(context.Background(), CommitRequest{
			LeaseID:           lease.LeaseID,
			TenantID:          tenant.ID,
			TPMLimit:          tenant.TPMLimit,
			ActualTotalTokens: actual,
		})
	}

	reqCtx := r.Context()
	var cancelTimeout context.CancelFunc
	if parsed.Stream {
		s.telemetry.IncActiveSSEStreams()
		defer s.telemetry.DecActiveSSEStreams()
	} else {
		timeout := s.serverCfg.NonStreamTimeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		reqCtx, cancelTimeout = context.WithTimeout(reqCtx, timeout)
		defer cancelTimeout()
	}

	preByteDeadline := started.Add(s.relayCfg.FirstByteTimeout)
	drainCh := s.drainFn(r.Context())
	maxAttempts := max(1, s.relayCfg.MaxAttempts)

	var lastErr error
	attempts := 0

	for _, cand := range candidates {
		if attempts >= maxAttempts {
			break
		}
		if !s.circuits.CanAcquire(cand.target.ChannelID) {
			continue
		}

		if attempts > 0 {
			backoff := jitteredBackoff(attempts, s.relayCfg.RetryBaseBackoff, s.relayCfg.RetryMaxBackoff, s.rngFloat)
			if remaining := remainingAttemptBudget(parsed.Stream, reqCtx, preByteDeadline); remaining <= 0 {
				if lastErr == nil {
					lastErr = NewGatewayError(http.StatusGatewayTimeout, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream request timed out")
				}
				break
			} else if backoff > remaining {
				backoff = remaining
			}
			if waitErr := sleepWithContextAndDrain(reqCtx, drainCh, backoff); waitErr != nil {
				commitTokens(0)
				s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, waitErr)
				return meta
			}
		}

		if remaining := remainingAttemptBudget(parsed.Stream, reqCtx, preByteDeadline); remaining <= 0 {
			if lastErr == nil {
				lastErr = NewGatewayError(http.StatusGatewayTimeout, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream request timed out")
			}
			break
		}

		permit, ok := s.circuits.Acquire(cand.target.ChannelID)
		if !ok {
			continue
		}

		attempts++
		meta.ChannelID = cand.target.ChannelID
		meta.UpstreamModel = cand.target.UpstreamModel
		if cand.target.ChannelID != uuid.Nil {
			id := cand.target.ChannelID
			resolvedChannelID = &id
		} else {
			resolvedChannelID = nil
		}

		var res attemptResult
		if !parsed.Stream {
			res = s.executeNonStreamAttempt(w, r, reqCtx, requestID, endpoint, started, model, cand, parsed, commitTokens, &meta)
		} else {
			res = s.executeStreamAttempt(w, r, reqCtx, requestID, endpoint, started, preByteDeadline, drainCh, model, cand, parsed, commitTokens, &meta)
		}
		permit.Finish(res.outcome)

		if res.handled {
			return meta
		}
		if res.rawErr != nil {
			commitTokens(0)
			s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, res.rawErr)
			return meta
		}
		lastErr = res.gwErr
		if !res.retryable {
			commitTokens(0)
			s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, lastErr)
			return meta
		}
		if remainingAttemptBudget(parsed.Stream, reqCtx, preByteDeadline) <= 0 {
			break
		}
	}

	commitTokens(0)
	if lastErr == nil {
		lastErr = NewGatewayError(http.StatusServiceUnavailable, ErrTypeServer, ErrCodeServiceUnavail, "no healthy channel available for model "+parsed.Model)
	}
	s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, lastErr)
	return meta
}

func prepareCompatibleCandidates(parsed *ParsedInboundRequest, targets []UpstreamTarget) ([]preparedCandidate, error) {
	candidates := make([]preparedCandidate, 0, len(targets))
	var firstErr error
	for _, target := range targets {
		payload, translated, err := parsed.BuildUpstreamPayload(target)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		candidates = append(candidates, preparedCandidate{
			target:                target,
			payload:               payload,
			translatedToResponses: translated,
		})
	}
	if len(candidates) == 0 && firstErr == nil {
		firstErr = NewGatewayError(http.StatusServiceUnavailable, ErrTypeServer, ErrCodeServiceUnavail, "no compatible channel available")
	}
	return candidates, firstErr
}

func (s *Service) hasAvailableCandidate(candidates []preparedCandidate) bool {
	for _, c := range candidates {
		if s.circuits.CanAcquire(c.target.ChannelID) {
			return true
		}
	}
	return false
}

func remainingAttemptBudget(stream bool, reqCtx context.Context, preByteDeadline time.Time) time.Duration {
	if stream {
		rem := time.Until(preByteDeadline)
		if dl, ok := reqCtx.Deadline(); ok {
			if d := time.Until(dl); d < rem {
				rem = d
			}
		}
		return rem
	}
	if dl, ok := reqCtx.Deadline(); ok {
		return time.Until(dl)
	}
	return time.Hour
}

func (s *Service) buildUpstreamRequest(
	ctx context.Context,
	endpoint string,
	cand preparedCandidate,
	stream bool,
) (*http.Request, error) {
	upstreamURL := buildUpstreamURL(cand.target.BaseURL, endpoint, cand.translatedToResponses)
	upstreamReq, err := http.NewRequestWithContext(ctx, http.MethodPost, upstreamURL, bytes.NewReader(cand.payload))
	if err != nil {
		return nil, NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "failed to construct upstream request")
	}
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Authorization", "Bearer "+cand.target.APIKey)
	if stream {
		upstreamReq.Header.Set("Accept", "text/event-stream")
	}
	return upstreamReq, nil
}

func (s *Service) executeNonStreamAttempt(
	w http.ResponseWriter,
	r *http.Request,
	reqCtx context.Context,
	requestID string,
	endpoint string,
	started time.Time,
	model domain.Model,
	cand preparedCandidate,
	parsed *ParsedInboundRequest,
	commitTokens func(int32),
	meta *RequestMeta,
) attemptResult {
	upstreamReq, gwErr := s.buildUpstreamRequest(reqCtx, endpoint, cand, false)
	if gwErr != nil {
		return attemptResult{retryable: true, gwErr: gwErr.(*GatewayError), outcome: OutcomeFailure}
	}

	attemptStarted := time.Now()
	resp, err := s.httpClient.Do(upstreamReq)
	if err != nil {
		s.telemetry.RecordUpstreamAttempt(reqCtx, parsed.Model, cand.target.ChannelName, 0, time.Since(attemptStarted).Seconds())
		if errors.Is(reqCtx.Err(), context.Canceled) {
			return attemptResult{rawErr: context.Canceled, outcome: OutcomeNeutral}
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return attemptResult{
				retryable: true,
				gwErr:     NewGatewayError(http.StatusGatewayTimeout, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream request timed out"),
				outcome:   OutcomeFailure,
			}
		}
		return attemptResult{
			retryable: true,
			gwErr:     NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "upstream request failed"),
			outcome:   OutcomeFailure,
		}
	}

	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	_ = resp.Body.Close()
	if readErr != nil {
		s.telemetry.RecordUpstreamAttempt(reqCtx, parsed.Model, cand.target.ChannelName, resp.StatusCode, time.Since(attemptStarted).Seconds())
		return attemptResult{
			retryable: true,
			gwErr:     NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "failed reading upstream response"),
			outcome:   OutcomeFailure,
		}
	}

	if resp.StatusCode != http.StatusOK {
		s.telemetry.RecordUpstreamAttempt(reqCtx, parsed.Model, cand.target.ChannelName, resp.StatusCode, time.Since(attemptStarted).Seconds())
		return classifyUpstreamStatusFailure(resp.StatusCode, respBody, resp.Header.Get("Retry-After"))
	}

	outBody, usage, convErr := s.prepareNonStreamResponse(endpoint, cand.translatedToResponses, parsed.Model, parsed.RawBody, respBody)
	s.telemetry.RecordUpstreamAttempt(reqCtx, parsed.Model, cand.target.ChannelName, resp.StatusCode, time.Since(attemptStarted).Seconds())
	if convErr != nil {
		return attemptResult{
			retryable: true,
			gwErr:     NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "invalid upstream JSON response"),
			outcome:   OutcomeFailure,
		}
	}

	commitTokens(usage.TotalTokens)
	s.telemetry.RecordTokenUsage(r.Context(), parsed.Model, cand.target.ChannelName, usage.InputTokens, usage.OutputTokens)
	meta.InputTokens = usage.InputTokens
	meta.OutputTokens = usage.OutputTokens
	meta.TotalTokens = usage.TotalTokens
	meta.UsageEstimated = usage.Estimated
	meta.DurationMs = max(0, int32(time.Since(started).Milliseconds()))

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(outBody)

	s.recordLedger(r.Context(), requestID, endpoint, model, cand.target, http.StatusOK, *meta)
	return attemptResult{handled: true, outcome: OutcomeSuccess}
}

func (s *Service) executeStreamAttempt(
	w http.ResponseWriter,
	r *http.Request,
	reqCtx context.Context,
	requestID string,
	endpoint string,
	started time.Time,
	preByteDeadline time.Time,
	drainCh <-chan struct{},
	model domain.Model,
	cand preparedCandidate,
	parsed *ParsedInboundRequest,
	commitTokens func(int32),
	meta *RequestMeta,
) attemptResult {
	remainingPreByte := time.Until(preByteDeadline)
	if remainingPreByte <= 0 {
		return attemptResult{
			retryable: false,
			gwErr:     NewGatewayError(http.StatusGatewayTimeout, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream timed out before first SSE event"),
			outcome:   OutcomeNeutral,
		}
	}

	upstreamReq, gwErr := s.buildUpstreamRequest(reqCtx, endpoint, cand, true)
	if gwErr != nil {
		return attemptResult{retryable: true, gwErr: gwErr.(*GatewayError), outcome: OutcomeFailure}
	}

	streamCtx, cancelStream := context.WithCancel(reqCtx)
	defer cancelStream()

	attemptStarted := time.Now()
	resp, err := s.doRequestWithPreByteTimeout(reqCtx, streamCtx, cancelStream, upstreamReq, remainingPreByte, drainCh)
	if err != nil {
		s.telemetry.RecordUpstreamAttempt(reqCtx, parsed.Model, cand.target.ChannelName, 0, time.Since(attemptStarted).Seconds())
		var typedErr *GatewayError
		if errors.As(err, &typedErr) {
			if typedErr.Code == ErrCodeServerDraining {
				return attemptResult{retryable: false, gwErr: typedErr, outcome: OutcomeNeutral}
			}
			return attemptResult{retryable: true, gwErr: typedErr, outcome: OutcomeFailure}
		}
		return attemptResult{rawErr: err, outcome: OutcomeNeutral}
	}

	if resp.StatusCode != http.StatusOK {
		s.telemetry.RecordUpstreamAttempt(reqCtx, parsed.Model, cand.target.ChannelName, resp.StatusCode, time.Since(attemptStarted).Seconds())
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		return classifyUpstreamStatusFailure(resp.StatusCode, errBody, resp.Header.Get("Retry-After"))
	}

	remainingSSE := time.Until(preByteDeadline)
	if remainingSSE <= 0 {
		s.telemetry.RecordUpstreamAttempt(reqCtx, parsed.Model, cand.target.ChannelName, resp.StatusCode, time.Since(attemptStarted).Seconds())
		_ = resp.Body.Close()
		return attemptResult{
			retryable: false,
			gwErr:     NewGatewayError(http.StatusGatewayTimeout, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream timed out before first SSE event"),
			outcome:   OutcomeNeutral,
		}
	}

	outcome, preByteErr := streamUpstreamSSE(streamCtx, w, resp, sseConfig{
		Endpoint:              endpoint,
		TranslatedToResponses: cand.translatedToResponses,
		LogicalModel:          parsed.Model,
		RawRequestBody:        parsed.RawBody,
		FirstByteTimeout:      remainingSSE,
		IdleTimeout:           s.relayCfg.UpstreamIdleTimeout,
		HeartbeatInterval:     s.relayCfg.HeartbeatInterval,
		DrainCh:               drainCh,
		StartedAt:             started,
	})
	s.telemetry.RecordUpstreamAttempt(reqCtx, parsed.Model, cand.target.ChannelName, resp.StatusCode, time.Since(attemptStarted).Seconds())
	if preByteErr != nil {
		if outcome.ErrorCode == ErrCodeServerDraining {
			var drainErr *GatewayError
			if errors.As(preByteErr, &drainErr) {
				return attemptResult{retryable: false, gwErr: drainErr, outcome: OutcomeNeutral}
			}
		}
		if errors.Is(preByteErr, context.Canceled) {
			return attemptResult{rawErr: preByteErr, outcome: OutcomeNeutral}
		}
		var gwPreErr *GatewayError
		if errors.As(preByteErr, &gwPreErr) {
			return attemptResult{retryable: true, gwErr: gwPreErr, outcome: OutcomeFailure}
		}
		return attemptResult{
			retryable: true,
			gwErr:     NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "upstream stream failed before first event"),
			outcome:   OutcomeFailure,
		}
	}

	// First byte already written to client: never retry; settle ledger & update circuit breaker.
	commitTokens(outcome.Usage.TotalTokens)
	totalDuration := max(0, time.Since(started))
	respModel := cand.target.UpstreamModel
	if respModel == "" {
		respModel = parsed.Model
	}
	s.telemetry.RecordStreamFirstToken(r.Context(), parsed.Model, respModel, cand.target.ChannelName, outcome.TTFT.Seconds())
	if outcome.Usage.OutputTokens >= 2 {
		genDuration := max(0, totalDuration-outcome.TTFT)
		itlSec := genDuration.Seconds() / float64(outcome.Usage.OutputTokens-1)
		s.telemetry.RecordStreamITL(r.Context(), parsed.Model, cand.target.ChannelName, itlSec)
	}
	s.telemetry.RecordTokenUsage(r.Context(), parsed.Model, cand.target.ChannelName, outcome.Usage.InputTokens, outcome.Usage.OutputTokens)

	meta.TTFTMs = outcome.TTFTMs
	meta.DurationMs = max(0, int32(totalDuration.Milliseconds()))
	meta.InputTokens = outcome.Usage.InputTokens
	meta.OutputTokens = outcome.Usage.OutputTokens
	meta.TotalTokens = outcome.Usage.TotalTokens
	meta.UsageEstimated = outcome.Usage.Estimated
	meta.ErrorCode = outcome.ErrorCode

	s.recordLedger(r.Context(), requestID, endpoint, model, cand.target, outcome.HTTPStatus, *meta)

	cbOutcome := OutcomeSuccess
	if outcome.UpstreamFailure {
		cbOutcome = OutcomeFailure
	} else if outcome.ErrorCode == "client_canceled" || outcome.ErrorCode == ErrCodeServerDraining || outcome.ErrorCode == "client_write_error" {
		cbOutcome = OutcomeNeutral
	}
	return attemptResult{handled: true, outcome: cbOutcome}
}

func classifyUpstreamStatusFailure(status int, body []byte, retryAfterHeader string) attemptResult {
	if IsUpstreamAuthStatus(status) {
		return attemptResult{
			retryable: false,
			gwErr:     NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, fmt.Sprintf("upstream channel authentication failed with status %d", status)),
			outcome:   OutcomeNeutral,
		}
	}
	gwErr := fmtUpstreamBadStatus(status, body)
	if IsRetryableUpstreamStatus(status) {
		if status == http.StatusTooManyRequests {
			if sec, err := strconv.Atoi(strings.TrimSpace(retryAfterHeader)); err == nil && sec > 0 {
				gwErr.RetryAfterSec = sec
			}
		}
		return attemptResult{
			retryable: true,
			gwErr:     gwErr,
			outcome:   OutcomeFailure,
		}
	}
	return attemptResult{
		retryable: false,
		gwErr:     gwErr,
		outcome:   OutcomeNeutral,
	}
}

func (s *Service) doRequestWithPreByteTimeout(
	reqCtx context.Context,
	streamCtx context.Context,
	cancelStream context.CancelFunc,
	upstreamReq *http.Request,
	firstByteBudget time.Duration,
	drainCh <-chan struct{},
) (*http.Response, error) {
	var headersDone atomic.Bool
	var timedOut atomic.Bool
	headerTimer := time.AfterFunc(firstByteBudget, func() {
		if headersDone.CompareAndSwap(false, true) {
			timedOut.Store(true)
			cancelStream()
		}
	})
	defer headerTimer.Stop()

	// Cancel upstream header wait promptly if drainCh closes before headers arrive.
	if drainCh != nil {
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			select {
			case <-drainCh:
				if headersDone.CompareAndSwap(false, true) {
					cancelStream()
				}
			case <-stop:
			}
		}()
	}

	resp, err := s.httpClient.Do(upstreamReq.Clone(streamCtx))
	headersDone.Store(true)
	if err != nil {
		if drainCh != nil {
			select {
			case <-drainCh:
				return nil, NewGatewayError(http.StatusServiceUnavailable, ErrTypeServer, ErrCodeServerDraining, "gateway is shutting down")
			default:
			}
		}
		if reqCtx.Err() != nil {
			return nil, reqCtx.Err()
		}
		if timedOut.Load() {
			return nil, NewGatewayError(http.StatusGatewayTimeout, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream timed out waiting for response headers")
		}
		return nil, NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "upstream request failed")
	}
	return resp, nil
}

func (s *Service) prepareNonStreamResponse(
	endpoint string,
	translatedToResponses bool,
	logicalModel string,
	rawReq []byte,
	respBody []byte,
) ([]byte, CanonicalUsage, error) {
	if translatedToResponses {
		return TranslateChatResponseToResponses(respBody, logicalModel, rawReq)
	}
	if !json.Valid(respBody) {
		return nil, CanonicalUsage{}, errors.New("non-json upstream body")
	}
	var usage CanonicalUsage
	var ok bool
	if endpoint == domain.EndpointChatCompletions {
		usage, ok = extractUsageFromChatPayload(respBody)
	} else {
		usage, ok = extractUsageFromResponsesPayload(respBody)
	}
	if !ok {
		inTok := EstimateInputTokensFromJSON(rawReq)
		outTok := EstimateTextTokens(string(respBody))
		usage = CanonicalUsage{
			InputTokens:  inTok,
			OutputTokens: outTok,
			TotalTokens:  inTok + outTok,
			Estimated:    true,
		}
	}
	return respBody, usage, nil
}

func (s *Service) writeErrorAndRecord(
	w http.ResponseWriter,
	r *http.Request,
	requestID string,
	endpoint string,
	started time.Time,
	modelID *uuid.UUID,
	channelID *uuid.UUID,
	meta *RequestMeta,
	err error,
) {
	meta.DurationMs = max(0, int32(time.Since(started).Milliseconds()))
	var gwErr *GatewayError
	if errors.As(err, &gwErr) {
		meta.ErrorCode = gwErr.Code
		WriteGatewayError(w, gwErr)
		s.ledger.Record(r.Context(), domain.LedgerEntry{
			RequestID:     requestID,
			TenantID:      meta.TenantID,
			VirtualKeyID:  meta.VirtualKeyID,
			ModelID:       modelID,
			ChannelID:     channelID,
			Endpoint:      endpoint,
			UpstreamModel: meta.UpstreamModel,
			Stream:        meta.Stream,
			HTTPStatus:    int32(gwErr.HTTPStatus),
			DurationMs:    meta.DurationMs,
			ErrorCode:     gwErr.Code,
			CreatedAt:     time.Now().UTC(),
		})
		return
	}
	if errors.Is(err, context.Canceled) {
		meta.ErrorCode = "client_canceled"
		s.ledger.Record(r.Context(), domain.LedgerEntry{
			RequestID:     requestID,
			TenantID:      meta.TenantID,
			VirtualKeyID:  meta.VirtualKeyID,
			ModelID:       modelID,
			ChannelID:     channelID,
			Endpoint:      endpoint,
			UpstreamModel: meta.UpstreamModel,
			Stream:        meta.Stream,
			HTTPStatus:    499,
			DurationMs:    meta.DurationMs,
			ErrorCode:     "client_canceled",
			CreatedAt:     time.Now().UTC(),
		})
		return
	}
	meta.ErrorCode = ErrCodeInternalError
	WriteOpenAIError(w, http.StatusInternalServerError, ErrTypeServer, ErrCodeInternalError, "", "internal gateway error")
	s.ledger.Record(r.Context(), domain.LedgerEntry{
		RequestID:     requestID,
		TenantID:      meta.TenantID,
		VirtualKeyID:  meta.VirtualKeyID,
		ModelID:       modelID,
		ChannelID:     channelID,
		Endpoint:      endpoint,
		UpstreamModel: meta.UpstreamModel,
		Stream:        meta.Stream,
		HTTPStatus:    http.StatusInternalServerError,
		DurationMs:    meta.DurationMs,
		ErrorCode:     ErrCodeInternalError,
		CreatedAt:     time.Now().UTC(),
	})
}

func (s *Service) recordLedger(
	ctx context.Context,
	requestID string,
	endpoint string,
	model domain.Model,
	target UpstreamTarget,
	status int,
	meta RequestMeta,
) {
	modelID := model.ID
	var channelPtr *uuid.UUID
	if target.ChannelID != uuid.Nil {
		id := target.ChannelID
		channelPtr = &id
	}
	s.ledger.Record(ctx, domain.LedgerEntry{
		RequestID:      requestID,
		TenantID:       meta.TenantID,
		VirtualKeyID:   meta.VirtualKeyID,
		ModelID:        &modelID,
		ChannelID:      channelPtr,
		Endpoint:       endpoint,
		UpstreamModel:  target.UpstreamModel,
		Stream:         meta.Stream,
		InputTokens:    meta.InputTokens,
		OutputTokens:   meta.OutputTokens,
		TotalTokens:    meta.TotalTokens,
		UsageEstimated: meta.UsageEstimated,
		HTTPStatus:     int32(status),
		TTFTMs:         meta.TTFTMs,
		DurationMs:     meta.DurationMs,
		ErrorCode:      meta.ErrorCode,
		CreatedAt:      time.Now().UTC(),
	})
}

func buildUpstreamURL(baseURL, inboundEndpoint string, translatedToResponses bool) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	targetEndpoint := inboundEndpoint
	if translatedToResponses {
		targetEndpoint = domain.EndpointChatCompletions
	}
	if strings.HasSuffix(trimmed, "/v1") {
		return trimmed + strings.TrimPrefix(targetEndpoint, "/v1")
	}
	return trimmed + targetEndpoint
}
