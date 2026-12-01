package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

// DrainChanFunc extracts the read-only graceful drain signal channel from a request context.
type DrainChanFunc func(ctx context.Context) <-chan struct{}

// Service orchestrates OpenAI dual-protocol validation, adaptation, and upstream forwarding.
type Service struct {
	resolver   RouteResolver
	admission  AdmissionController
	ledger     LedgerRecorder
	httpClient *http.Client
	relayCfg   config.RelayConfig
	serverCfg  config.ServerConfig
	admCfg     config.AdmissionConfig
	drainFn    DrainChanFunc
}

// NewService constructs a relay Service with safe HTTP transport defaults and no-op fallbacks.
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
		// Do not set http.Client.Timeout globally; long SSE streams are bounded by first-byte and idle timeouts.
		httpClient: &http.Client{Transport: transport},
		relayCfg:   relayCfg,
		serverCfg:  serverCfg,
		admCfg:     admCfg,
		drainFn:    drainFn,
	}, nil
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

	// Step 2/3 use the top candidate target; Step 4 plugs priority/weight retries & circuit breaker here.
	target := targets[0]
	meta.ChannelID = target.ChannelID
	meta.UpstreamModel = target.UpstreamModel
	if target.ChannelID != uuid.Nil {
		id := target.ChannelID
		resolvedChannelID = &id
	}

	payload, translatedToResponses, err := parsed.BuildUpstreamPayload(target)
	if err != nil {
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, err)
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
	if !parsed.Stream {
		timeout := s.serverCfg.NonStreamTimeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		reqCtx, cancelTimeout = context.WithTimeout(reqCtx, timeout)
		defer cancelTimeout()
	}

	upstreamURL := buildUpstreamURL(target.BaseURL, endpoint, translatedToResponses)
	upstreamReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, upstreamURL, bytes.NewReader(payload))
	if err != nil {
		commitTokens(0)
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta,
			NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "failed to construct upstream request"))
		return meta
	}
	upstreamReq.Header.Set("Content-Type", "application/json")
	upstreamReq.Header.Set("Authorization", "Bearer "+target.APIKey)
	if parsed.Stream {
		upstreamReq.Header.Set("Accept", "text/event-stream")
	}

	drainCh := s.drainFn(r.Context())
	if !parsed.Stream {
		resp, err := s.httpClient.Do(upstreamReq)
		if err != nil {
			commitTokens(0)
			gwErr := NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "upstream request failed")
			if errors.Is(err, context.DeadlineExceeded) {
				gwErr = NewGatewayError(http.StatusGatewayTimeout, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream request timed out")
			}
			s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, gwErr)
			return meta
		}
		defer resp.Body.Close()

		respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		if readErr != nil {
			commitTokens(0)
			s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta,
				NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "failed reading upstream response"))
			return meta
		}
		if resp.StatusCode != http.StatusOK {
			commitTokens(0)
			s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, fmtUpstreamBadStatus(resp.StatusCode, respBody))
			return meta
		}

		outBody, usage, convErr := s.prepareNonStreamResponse(endpoint, translatedToResponses, parsed.Model, parsed.RawBody, respBody)
		if convErr != nil {
			commitTokens(0)
			s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta,
				NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "invalid upstream JSON response"))
			return meta
		}

		commitTokens(usage.TotalTokens)
		meta.InputTokens = usage.InputTokens
		meta.OutputTokens = usage.OutputTokens
		meta.TotalTokens = usage.TotalTokens
		meta.UsageEstimated = usage.Estimated
		meta.DurationMs = max(0, int32(time.Since(started).Milliseconds()))

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(outBody)

		s.recordLedger(r.Context(), requestID, endpoint, model, target, http.StatusOK, meta)
		return meta
	}

	// Streaming branch: bound upstream header wait under FirstByteTimeout without canceling resp.Body on return.
	streamCtx, cancelStream := context.WithCancel(reqCtx)
	defer cancelStream()

	resp, err := s.doRequestWithPreByteTimeout(reqCtx, streamCtx, cancelStream, upstreamReq, drainCh)
	if err != nil {
		commitTokens(0)
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, err)
		return meta
	}
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		commitTokens(0)
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, fmtUpstreamBadStatus(resp.StatusCode, errBody))
		return meta
	}

	outcome, preByteErr := streamUpstreamSSE(streamCtx, w, resp, sseConfig{
		Endpoint:              endpoint,
		TranslatedToResponses: translatedToResponses,
		LogicalModel:          parsed.Model,
		RawRequestBody:        parsed.RawBody,
		FirstByteTimeout:      s.relayCfg.FirstByteTimeout,
		IdleTimeout:           s.relayCfg.UpstreamIdleTimeout,
		HeartbeatInterval:     s.relayCfg.HeartbeatInterval,
		DrainCh:               drainCh,
		StartedAt:             started,
	})
	if preByteErr != nil {
		commitTokens(0)
		s.writeErrorAndRecord(w, r, requestID, endpoint, started, resolvedModelID, resolvedChannelID, &meta, preByteErr)
		return meta
	}

	commitTokens(outcome.Usage.TotalTokens)
	meta.TTFTMs = outcome.TTFTMs
	meta.DurationMs = max(0, int32(time.Since(started).Milliseconds()))
	meta.InputTokens = outcome.Usage.InputTokens
	meta.OutputTokens = outcome.Usage.OutputTokens
	meta.TotalTokens = outcome.Usage.TotalTokens
	meta.UsageEstimated = outcome.Usage.Estimated
	meta.ErrorCode = outcome.ErrorCode

	s.recordLedger(r.Context(), requestID, endpoint, model, target, outcome.HTTPStatus, meta)
	return meta
}

func (s *Service) doRequestWithPreByteTimeout(
	reqCtx context.Context,
	streamCtx context.Context,
	cancelStream context.CancelFunc,
	upstreamReq *http.Request,
	drainCh <-chan struct{},
) (*http.Response, error) {
	var headersDone atomic.Bool
	var timedOut atomic.Bool
	headerTimer := time.AfterFunc(s.relayCfg.FirstByteTimeout, func() {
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
	channelID := target.ChannelID
	s.ledger.Record(ctx, domain.LedgerEntry{
		RequestID:      requestID,
		TenantID:       meta.TenantID,
		VirtualKeyID:   meta.VirtualKeyID,
		ModelID:        &modelID,
		ChannelID:      &channelID,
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
