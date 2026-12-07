package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-gateway/internal/store"
)

const (
	upstreamProbeTimeout   = 10 * time.Second
	maxUpstreamModelsBytes = 4 << 20 // 4 MiB
)

type createTenantRequest struct {
	Name                   string              `json:"name"`
	TotalQuotaTokens       *int64              `json:"total_quota_tokens"`
	TPMLimit               int64               `json:"tpm_limit"`
	MaxSingleRequestTokens *int32              `json:"max_single_request_tokens"`
	Status                 domain.TenantStatus `json:"status"`
}

type updateTenantRequest struct {
	Name                   *string                      `json:"name"`
	TotalQuotaTokens       store.OptionalNullable[int64] `json:"total_quota_tokens"`
	TPMLimit               *int64                       `json:"tpm_limit"`
	MaxSingleRequestTokens *int32                       `json:"max_single_request_tokens"`
	Status                 *domain.TenantStatus         `json:"status"`
}

// ListTenants handles GET /admin/v1/tenants.
func (h *Handler) ListTenants(c *gin.Context) {
	items, err := h.repo.ListTenants(c.Request.Context())
	if err != nil {
		writeStoreError(c, err)
		return
	}
	out := make([]TenantDTO, 0, len(items))
	for _, t := range items {
		out = append(out, toTenantDTO(t))
	}
	writeData(c, http.StatusOK, out)
}

// CreateTenant handles POST /admin/v1/tenants.
func (h *Handler) CreateTenant(c *gin.Context) {
	var req createTenantRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	maxSingle := int32(4096)
	if req.MaxSingleRequestTokens != nil {
		maxSingle = *req.MaxSingleRequestTokens
	}
	t, err := h.repo.CreateTenant(c.Request.Context(), store.CreateTenantInput{
		Name:                   req.Name,
		TotalQuotaTokens:       req.TotalQuotaTokens,
		TPMLimit:               req.TPMLimit,
		MaxSingleRequestTokens: maxSingle,
		Status:                 req.Status,
	})
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "tenant_created", nil)
	writeData(c, http.StatusCreated, toTenantDTO(t))
}

// UpdateTenant handles PATCH /admin/v1/tenants/:id.
func (h *Handler) UpdateTenant(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req updateTenantRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	t, err := h.repo.UpdateTenant(c.Request.Context(), id, store.UpdateTenantInput{
		Name:                   req.Name,
		TotalQuotaTokens:       req.TotalQuotaTokens,
		TPMLimit:               req.TPMLimit,
		MaxSingleRequestTokens: req.MaxSingleRequestTokens,
		Status:                 req.Status,
	})
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "tenant_updated", nil)
	writeData(c, http.StatusOK, toTenantDTO(t))
}

type createVirtualKeyRequest struct {
	TenantID      uuid.UUID               `json:"tenant_id"`
	Name          string                  `json:"name"`
	AllowedModels []string                `json:"allowed_models"`
	RPMLimit      int32                   `json:"rpm_limit"`
	Status        domain.VirtualKeyStatus `json:"status"`
	ExpiresAt     *time.Time              `json:"expires_at"`
}

type updateVirtualKeyRequest struct {
	Name          *string                           `json:"name"`
	AllowedModels *[]string                         `json:"allowed_models"`
	RPMLimit      *int32                            `json:"rpm_limit"`
	Status        *domain.VirtualKeyStatus          `json:"status"`
	ExpiresAt     store.OptionalNullable[time.Time] `json:"expires_at"`
}

// ListVirtualKeys handles GET /admin/v1/virtual-keys?tenant_id=...
func (h *Handler) ListVirtualKeys(c *gin.Context) {
	var tenantID *uuid.UUID
	if rawTID := strings.TrimSpace(c.Query("tenant_id")); rawTID != "" {
		parsed, err := uuid.Parse(rawTID)
		if err != nil || parsed == uuid.Nil {
			writeError(c, http.StatusBadRequest, "bad_request", "invalid tenant_id filter")
			return
		}
		tenantID = &parsed
	}
	items, err := h.repo.ListVirtualKeys(c.Request.Context(), tenantID)
	if err != nil {
		writeStoreError(c, err)
		return
	}
	out := make([]VirtualKeyDTO, 0, len(items))
	for _, vk := range items {
		out = append(out, toVirtualKeyDTO(vk))
	}
	writeData(c, http.StatusOK, out)
}

// CreateVirtualKey handles POST /admin/v1/virtual-keys, returning the plaintext secret_key once.
func (h *Handler) CreateVirtualKey(c *gin.Context) {
	var req createVirtualKeyRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if req.Status == domain.VirtualKeyStatusRevoked {
		writeError(c, http.StatusBadRequest, "bad_request", "cannot create virtual key directly in revoked status")
		return
	}
	gen, err := auth.GenerateVirtualKey()
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "failed to generate virtual key")
		return
	}
	vk, err := h.repo.CreateVirtualKey(c.Request.Context(), store.CreateVirtualKeyInput{
		TenantID:      req.TenantID,
		Name:          req.Name,
		KeyPrefix:     gen.Prefix,
		KeyHash:       gen.Hash,
		AllowedModels: req.AllowedModels,
		RPMLimit:      req.RPMLimit,
		Status:        req.Status,
		ExpiresAt:     req.ExpiresAt,
	})
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "virtual_key_created", nil)
	writeData(c, http.StatusCreated, CreatedVirtualKeyDTO{
		VirtualKeyDTO: toVirtualKeyDTO(vk),
		SecretKey:     gen.Plaintext,
	})
}

// UpdateVirtualKey handles PATCH /admin/v1/virtual-keys/:id.
func (h *Handler) UpdateVirtualKey(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req updateVirtualKeyRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	vk, err := h.repo.UpdateVirtualKey(c.Request.Context(), id, store.UpdateVirtualKeyInput{
		Name:          req.Name,
		AllowedModels: req.AllowedModels,
		RPMLimit:      req.RPMLimit,
		Status:        req.Status,
		ExpiresAt:     req.ExpiresAt,
	})
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "virtual_key_updated", nil)
	writeData(c, http.StatusOK, toVirtualKeyDTO(vk))
}

// RevokeVirtualKey handles DELETE /admin/v1/virtual-keys/:id via soft-revocation.
func (h *Handler) RevokeVirtualKey(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	vk, err := h.repo.RevokeVirtualKey(c.Request.Context(), id)
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "virtual_key_revoked", nil)
	writeData(c, http.StatusOK, toVirtualKeyDTO(vk))
}

type createModelRequest struct {
	Name    string `json:"name"`
	Enabled *bool  `json:"enabled"`
}

type updateModelRequest struct {
	Name    *string `json:"name"`
	Enabled *bool   `json:"enabled"`
}

// ListModels handles GET /admin/v1/models.
func (h *Handler) ListModels(c *gin.Context) {
	items, err := h.repo.ListModels(c.Request.Context())
	if err != nil {
		writeStoreError(c, err)
		return
	}
	out := make([]ModelDTO, 0, len(items))
	for _, m := range items {
		out = append(out, toModelDTO(m))
	}
	writeData(c, http.StatusOK, out)
}

// CreateModel handles POST /admin/v1/models.
func (h *Handler) CreateModel(c *gin.Context) {
	var req createModelRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	m, err := h.repo.CreateModel(c.Request.Context(), req.Name, enabled)
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "model_created", nil)
	writeData(c, http.StatusCreated, toModelDTO(m))
}

// UpdateModel handles PATCH /admin/v1/models/:id.
func (h *Handler) UpdateModel(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req updateModelRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	m, err := h.repo.UpdateModel(c.Request.Context(), id, req.Name, req.Enabled)
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "model_updated", nil)
	writeData(c, http.StatusOK, toModelDTO(m))
}

type createChannelRequest struct {
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	Enabled *bool  `json:"enabled"`
}

type updateChannelRequest struct {
	Name    *string `json:"name"`
	BaseURL *string `json:"base_url"`
	APIKey  *string `json:"api_key"`
	Enabled *bool   `json:"enabled"`
}

// ListChannels handles GET /admin/v1/channels, enriching masked channels with live circuit state.
func (h *Handler) ListChannels(c *gin.Context) {
	items, err := h.repo.ListChannels(c.Request.Context())
	if err != nil {
		writeStoreError(c, err)
		return
	}
	writeData(c, http.StatusOK, h.attachCircuitStates(items))
}

// CreateChannel handles POST /admin/v1/channels.
func (h *Handler) CreateChannel(c *gin.Context) {
	var req createChannelRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	ch, err := h.repo.CreateChannel(c.Request.Context(), store.CreateChannelInput{
		Name:        req.Name,
		BaseURL:     req.BaseURL,
		PlainAPIKey: req.APIKey,
		Enabled:     enabled,
	})
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "channel_created", nil)
	writeData(c, http.StatusCreated, h.toChannelDTO(ch, h.channelCircuit(ch.ID)))
}

// UpdateChannel handles PATCH /admin/v1/channels/:id.
func (h *Handler) UpdateChannel(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req updateChannelRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	ch, resetCircuit, err := h.repo.UpdateChannel(c.Request.Context(), id, store.UpdateChannelInput{
		Name:        req.Name,
		BaseURL:     req.BaseURL,
		PlainAPIKey: req.APIKey,
		Enabled:     req.Enabled,
	})
	if err != nil {
		writeStoreError(c, err)
		return
	}
	var resetID *uuid.UUID
	if resetCircuit {
		resetID = &ch.ID
	}
	h.syncAfterWrite(c, "channel_updated", resetID)
	writeData(c, http.StatusOK, h.toChannelDTO(ch, h.channelCircuit(ch.ID)))
}

// ResetChannelCircuit handles POST /admin/v1/channels/:id/circuit/reset.
func (h *Handler) ResetChannelCircuit(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	ch, err := h.repo.GetChannel(c.Request.Context(), id)
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "circuit_reset", &id)
	writeData(c, http.StatusOK, h.toChannelDTO(ch, h.channelCircuit(ch.ID)))
}

// FetchChannelUpstreamModels handles GET /admin/v1/channels/:id/upstream-models.
func (h *Handler) FetchChannelUpstreamModels(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	ch, err := h.repo.GetDecryptedChannel(c.Request.Context(), id)
	if err != nil {
		writeStoreError(c, err)
		return
	}

	probeCtx, cancel := context.WithTimeout(c.Request.Context(), upstreamProbeTimeout)
	defer cancel()

	targetURL := domain.BuildUpstreamEndpointURL(ch.BaseURL, domain.EndpointModels)
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		writeError(c, http.StatusBadRequest, "invalid_channel", "无法构造上游模型列表请求地址")
		return
	}
	req.Header.Set("Authorization", "Bearer "+ch.APIKey())
	req.Header.Set("Accept", "application/json")

	resp, err := h.upstreamClient.Do(req)
	if err != nil {
		if errors.Is(probeCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			writeError(c, http.StatusGatewayTimeout, "upstream_timeout", "拉取上游模型列表超时，请检查上游响应速度或网络连通性")
			return
		}
		writeError(c, http.StatusBadGateway, "upstream_unreachable", "无法连接上游服务，请检查接口地址与网络配置")
		return
	}
	defer func() { _ = resp.Body.Close() }()

	rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamModelsBytes+1))
	if readErr != nil {
		writeError(c, http.StatusBadGateway, "upstream_error", "读取上游模型列表响应失败")
		return
	}
	if len(rawBody) > maxUpstreamModelsBytes {
		writeError(c, http.StatusBadGateway, "upstream_response_too_large", "上游模型列表响应体超过 4 MiB 上限")
		return
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := extractUpstreamErrorMessage(rawBody)
		suffix := ""
		if detail != "" {
			suffix = "：" + detail
		}
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			writeError(c, http.StatusBadGateway, "upstream_auth_failed", fmt.Sprintf("上游鉴权失败 (HTTP %d)，请检查接入密钥%s", resp.StatusCode, suffix))
		case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
			writeError(c, http.StatusBadGateway, "upstream_models_unsupported", fmt.Sprintf("上游接口返回 HTTP %d，可能不支持标准 OpenAI /models 列表接口%s", resp.StatusCode, suffix))
		default:
			writeError(c, http.StatusBadGateway, "upstream_error", fmt.Sprintf("上游服务返回 HTTP %d%s", resp.StatusCode, suffix))
		}
		return
	}

	models, parseErr := parseUpstreamModelsPayload(rawBody)
	if parseErr != nil {
		writeError(c, http.StatusBadGateway, "invalid_upstream_response", "上游返回了无法识别的 /models 响应格式")
		return
	}

	writeData(c, http.StatusOK, UpstreamModelsResultDTO{
		ChannelID: id,
		Models:    models,
	})
}

type importChannelModelItemRequest struct {
	ModelName     string              `json:"model_name"`
	UpstreamModel string              `json:"upstream_model"`
	ProtocolMode  domain.ProtocolMode `json:"protocol_mode"`
	Priority      *int32              `json:"priority"`
	Weight        *int32              `json:"weight"`
	Enabled       *bool               `json:"enabled"`
}

type importChannelModelsRequest struct {
	Items []importChannelModelItemRequest `json:"items"`
}

// ImportChannelModels handles POST /admin/v1/channels/:id/models/import.
func (h *Handler) ImportChannelModels(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req importChannelModelsRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}

	items := make([]store.ImportChannelModelItem, 0, len(req.Items))
	for _, raw := range req.Items {
		mode := raw.ProtocolMode
		if mode == "" {
			mode = domain.ProtocolDual
		}
		priority := int32(0)
		if raw.Priority != nil {
			priority = *raw.Priority
		}
		weight := int32(100)
		if raw.Weight != nil {
			weight = *raw.Weight
		}
		enabled := true
		if raw.Enabled != nil {
			enabled = *raw.Enabled
		}
		items = append(items, store.ImportChannelModelItem{
			ModelName:     raw.ModelName,
			UpstreamModel: raw.UpstreamModel,
			ProtocolMode:  mode,
			Priority:      priority,
			Weight:        weight,
			Enabled:       enabled,
		})
	}

	res, err := h.repo.ImportChannelModels(c.Request.Context(), id, items)
	if err != nil {
		writeStoreError(c, err)
		return
	}

	h.syncAfterWrite(c, "channel_models_imported", nil)
	routeDTOs := make([]RouteDTO, 0, len(res.Routes))
	for _, rt := range res.Routes {
		routeDTOs = append(routeDTOs, toRouteDTO(rt))
	}
	writeData(c, http.StatusOK, ImportChannelModelsResultDTO{
		ChannelID:     res.ChannelID,
		CreatedModels: res.CreatedModels,
		ReusedModels:  res.ReusedModels,
		CreatedRoutes: res.CreatedRoutes,
		SkippedRoutes: res.SkippedRoutes,
		Routes:        routeDTOs,
	})
}

type createRouteRequest struct {
	ModelID       uuid.UUID           `json:"model_id"`
	ChannelID     uuid.UUID           `json:"channel_id"`
	ProtocolMode  domain.ProtocolMode `json:"protocol_mode"`
	Priority      *int32              `json:"priority"`
	Weight        *int32              `json:"weight"`
	UpstreamModel string              `json:"upstream_model"`
	Enabled       *bool               `json:"enabled"`
}

type updateRouteRequest struct {
	ProtocolMode  *domain.ProtocolMode `json:"protocol_mode"`
	Priority      *int32               `json:"priority"`
	Weight        *int32               `json:"weight"`
	UpstreamModel *string              `json:"upstream_model"`
	Enabled       *bool                `json:"enabled"`
}

// ListRoutes handles GET /admin/v1/routes?model_id=...
func (h *Handler) ListRoutes(c *gin.Context) {
	var modelID *uuid.UUID
	if rawMID := strings.TrimSpace(c.Query("model_id")); rawMID != "" {
		parsed, err := uuid.Parse(rawMID)
		if err != nil || parsed == uuid.Nil {
			writeError(c, http.StatusBadRequest, "bad_request", "invalid model_id filter")
			return
		}
		modelID = &parsed
	}
	items, err := h.repo.ListRoutes(c.Request.Context(), modelID)
	if err != nil {
		writeStoreError(c, err)
		return
	}
	out := make([]RouteDTO, 0, len(items))
	for _, rt := range items {
		out = append(out, toRouteDTO(rt))
	}
	writeData(c, http.StatusOK, out)
}

// CreateRoute handles POST /admin/v1/routes.
func (h *Handler) CreateRoute(c *gin.Context) {
	var req createRouteRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	mode := req.ProtocolMode
	if mode == "" {
		mode = domain.ProtocolDual
	}
	priority := int32(0)
	if req.Priority != nil {
		priority = *req.Priority
	}
	weight := int32(100)
	if req.Weight != nil {
		weight = *req.Weight
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	rt, err := h.repo.CreateRoute(c.Request.Context(), store.CreateRouteInput{
		ModelID:       req.ModelID,
		ChannelID:     req.ChannelID,
		ProtocolMode:  mode,
		Priority:      priority,
		Weight:        weight,
		UpstreamModel: req.UpstreamModel,
		Enabled:       enabled,
	})
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "route_created", nil)
	writeData(c, http.StatusCreated, toRouteDTO(rt))
}

// UpdateRoute handles PATCH /admin/v1/routes/:id.
func (h *Handler) UpdateRoute(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	var req updateRouteRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	rt, err := h.repo.UpdateRoute(c.Request.Context(), id, store.UpdateRouteInput{
		ProtocolMode:  req.ProtocolMode,
		Priority:      req.Priority,
		Weight:        req.Weight,
		UpstreamModel: req.UpstreamModel,
		Enabled:       req.Enabled,
	})
	if err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "route_updated", nil)
	writeData(c, http.StatusOK, toRouteDTO(rt))
}

// DeleteRoute handles DELETE /admin/v1/routes/:id.
func (h *Handler) DeleteRoute(c *gin.Context) {
	id, ok := parseUUIDParam(c, "id")
	if !ok {
		return
	}
	if err := h.repo.DeleteRoute(c.Request.Context(), id); err != nil {
		writeStoreError(c, err)
		return
	}
	h.syncAfterWrite(c, "route_deleted", nil)
	writeData(c, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (h *Handler) attachCircuitStates(channels []domain.Channel) []ChannelDTO {
	var snaps map[uuid.UUID]relay.ChannelCircuitSnapshot
	if h.circuits != nil {
		snaps = h.circuits.CircuitSnapshots()
	}
	out := make([]ChannelDTO, 0, len(channels))
	for _, ch := range channels {
		snap, ok := snaps[ch.ID]
		if !ok {
			snap = relay.ChannelCircuitSnapshot{ChannelID: ch.ID, State: relay.CircuitClosed}
		}
		out = append(out, h.toChannelDTO(ch, snap))
	}
	return out
}

func (h *Handler) channelCircuit(channelID uuid.UUID) relay.ChannelCircuitSnapshot {
	if h.circuits == nil {
		return relay.ChannelCircuitSnapshot{ChannelID: channelID, State: relay.CircuitClosed}
	}
	return h.circuits.ChannelCircuit(channelID)
}

func (h *Handler) toChannelDTO(ch domain.Channel, snap relay.ChannelCircuitSnapshot) ChannelDTO {
	state := snap.State
	if state == "" {
		state = relay.CircuitClosed
	}
	return ChannelDTO{
		ID:                  ch.ID,
		Name:                ch.Name,
		BaseURL:             ch.BaseURL,
		APIKeyMask:          ch.APIKeyMask,
		Enabled:             ch.Enabled,
		CircuitState:        state,
		ConsecutiveFailures: snap.ConsecutiveFailures,
		OpenUntil:           snap.OpenUntil,
		CreatedAt:           ch.CreatedAt,
		UpdatedAt:           ch.UpdatedAt,
	}
}

func toTenantDTO(t domain.Tenant) TenantDTO {
	return TenantDTO{
		ID:                     t.ID,
		Name:                   t.Name,
		TotalQuotaTokens:       t.TotalQuotaTokens,
		UsedQuotaTokens:        t.UsedQuotaTokens,
		TPMLimit:               t.TPMLimit,
		MaxSingleRequestTokens: t.MaxSingleRequestTokens,
		Status:                 t.Status,
		CreatedAt:              t.CreatedAt,
		UpdatedAt:              t.UpdatedAt,
	}
}

func toVirtualKeyDTO(vk domain.VirtualKey) VirtualKeyDTO {
	allowed := vk.AllowedModels
	if allowed == nil {
		allowed = []string{}
	}
	return VirtualKeyDTO{
		ID:            vk.ID,
		TenantID:      vk.TenantID,
		Name:          vk.Name,
		KeyPrefix:     vk.KeyPrefix,
		AllowedModels: allowed,
		RPMLimit:      vk.RPMLimit,
		Status:        vk.Status,
		ExpiresAt:     vk.ExpiresAt,
		CreatedAt:     vk.CreatedAt,
		UpdatedAt:     vk.UpdatedAt,
	}
}

func toModelDTO(m domain.Model) ModelDTO {
	return ModelDTO{
		ID:        m.ID,
		Name:      m.Name,
		Enabled:   m.Enabled,
		CreatedAt: m.CreatedAt,
		UpdatedAt: m.UpdatedAt,
	}
}

func toRouteDTO(rt domain.Route) RouteDTO {
	return RouteDTO{
		ID:            rt.ID,
		ModelID:       rt.ModelID,
		ChannelID:     rt.ChannelID,
		ProtocolMode:  rt.ProtocolMode,
		Priority:      rt.Priority,
		Weight:        rt.Weight,
		UpstreamModel: rt.UpstreamModel,
		Enabled:       rt.Enabled,
		CreatedAt:     rt.CreatedAt,
		UpdatedAt:     rt.UpdatedAt,
	}
}

type rawUpstreamModelObject struct {
	ID      string          `json:"id"`
	OwnedBy string          `json:"owned_by"`
	Created json.RawMessage `json:"created"`
}

func parseUpstreamModelsPayload(raw []byte) ([]UpstreamModelDTO, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, errors.New("empty upstream response")
	}

	var entries []rawUpstreamModelObject
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal([]byte(trimmed), &entries); err != nil {
			var strIDs []string
			if strErr := json.Unmarshal([]byte(trimmed), &strIDs); strErr != nil {
				return nil, err
			}
			for _, id := range strIDs {
				entries = append(entries, rawUpstreamModelObject{ID: id})
			}
		}
	} else {
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(trimmed), &envelope); err != nil {
			return nil, err
		}
		if len(envelope.Data) == 0 || strings.TrimSpace(string(envelope.Data)) == "null" {
			return nil, errors.New("missing data array")
		}
		if err := json.Unmarshal(envelope.Data, &entries); err != nil {
			var strIDs []string
			if strErr := json.Unmarshal(envelope.Data, &strIDs); strErr != nil {
				return nil, err
			}
			for _, id := range strIDs {
				entries = append(entries, rawUpstreamModelObject{ID: id})
			}
		}
	}

	byID := make(map[string]UpstreamModelDTO, len(entries))
	for _, e := range entries {
		id := strings.TrimSpace(e.ID)
		if id == "" {
			continue
		}
		ownedBy := strings.TrimSpace(e.OwnedBy)
		created := parseFlexibleCreatedUnix(e.Created)
		if existing, exists := byID[id]; exists {
			if existing.OwnedBy == "" && ownedBy != "" {
				existing.OwnedBy = ownedBy
			}
			if existing.Created == 0 && created > 0 {
				existing.Created = created
			}
			byID[id] = existing
			continue
		}
		byID[id] = UpstreamModelDTO{
			ID:      id,
			OwnedBy: ownedBy,
			Created: created,
		}
	}

	out := make([]UpstreamModelDTO, 0, len(byID))
	for _, item := range byID {
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b UpstreamModelDTO) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

func parseFlexibleCreatedUnix(raw json.RawMessage) int64 {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 {
		return int64(f)
	}
	return 0
}

func extractUpstreamErrorMessage(raw []byte) string {
	var body struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return ""
	}
	msg := body.Message
	if body.Error != nil && strings.TrimSpace(body.Error.Message) != "" {
		msg = body.Error.Message
	}
	msg = strings.TrimSpace(msg)
	if len(msg) > 200 {
		msg = msg[:200] + "..."
	}
	return msg
}
