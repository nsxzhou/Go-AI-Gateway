package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-gateway/internal/store"
)

type stubRepo struct {
	adminUser    domain.AdminUser
	tenants      map[uuid.UUID]domain.Tenant
	virtualKeys  map[uuid.UUID]domain.VirtualKey
	models       map[uuid.UUID]domain.Model
	channels     map[uuid.UUID]domain.Channel
	routes       map[uuid.UUID]domain.Route
	ledgerRows   []store.LedgerRow
	dashboardAgg store.DashboardAggregate
}

func newStubRepo() *stubRepo {
	hash, _ := auth.HashPassword("secret-pass")
	return &stubRepo{
		adminUser: domain.AdminUser{
			ID:           uuid.New(),
			Username:     "admin",
			PasswordHash: hash,
		},
		tenants:     make(map[uuid.UUID]domain.Tenant),
		virtualKeys: make(map[uuid.UUID]domain.VirtualKey),
		models:      make(map[uuid.UUID]domain.Model),
		channels:    make(map[uuid.UUID]domain.Channel),
		routes:      make(map[uuid.UUID]domain.Route),
	}
}

func (r *stubRepo) GetAdminUserByUsername(_ context.Context, username string) (domain.AdminUser, error) {
	if username == r.adminUser.Username {
		return r.adminUser, nil
	}
	return domain.AdminUser{}, store.ErrNotFound
}

func (r *stubRepo) ListTenants(context.Context) ([]domain.Tenant, error) {
	out := make([]domain.Tenant, 0, len(r.tenants))
	for _, t := range r.tenants {
		out = append(out, t)
	}
	return out, nil
}

func (r *stubRepo) CreateTenant(_ context.Context, in store.CreateTenantInput) (domain.Tenant, error) {
	st := in.Status
	if st == "" {
		st = domain.TenantStatusActive
	}
	t := domain.Tenant{
		ID:                     uuid.New(),
		Name:                   in.Name,
		TotalQuotaTokens:       in.TotalQuotaTokens,
		TPMLimit:               in.TPMLimit,
		MaxSingleRequestTokens: in.MaxSingleRequestTokens,
		Status:                 st,
		CreatedAt:              time.Now().UTC(),
		UpdatedAt:              time.Now().UTC(),
	}
	if err := t.Validate(); err != nil {
		return domain.Tenant{}, store.ErrInvalidInput
	}
	r.tenants[t.ID] = t
	return t, nil
}

func (r *stubRepo) UpdateTenant(_ context.Context, id uuid.UUID, in store.UpdateTenantInput) (domain.Tenant, error) {
	t, ok := r.tenants[id]
	if !ok {
		return domain.Tenant{}, store.ErrNotFound
	}
	if in.TotalQuotaTokens.Set {
		if in.TotalQuotaTokens.Valid {
			v := in.TotalQuotaTokens.Value
			t.TotalQuotaTokens = &v
		} else {
			t.TotalQuotaTokens = nil
		}
	}
	if in.Status != nil {
		t.Status = *in.Status
	}
	r.tenants[id] = t
	return t, nil
}

func (r *stubRepo) ListVirtualKeys(_ context.Context, tenantID *uuid.UUID) ([]domain.VirtualKey, error) {
	out := make([]domain.VirtualKey, 0)
	for _, vk := range r.virtualKeys {
		if tenantID == nil || vk.TenantID == *tenantID {
			out = append(out, vk)
		}
	}
	return out, nil
}

func (r *stubRepo) CreateVirtualKey(_ context.Context, in store.CreateVirtualKeyInput) (domain.VirtualKey, error) {
	if _, ok := r.tenants[in.TenantID]; !ok {
		return domain.VirtualKey{}, store.ErrInvalidReference
	}
	st := in.Status
	if st == "" {
		st = domain.VirtualKeyStatusActive
	}
	vk := domain.VirtualKey{
		ID:            uuid.New(),
		TenantID:      in.TenantID,
		Name:          in.Name,
		KeyPrefix:     in.KeyPrefix,
		KeyHash:       in.KeyHash,
		AllowedModels: in.AllowedModels,
		RPMLimit:      in.RPMLimit,
		Status:        st,
		ExpiresAt:     in.ExpiresAt,
	}
	r.virtualKeys[vk.ID] = vk
	return vk, nil
}

func (r *stubRepo) UpdateVirtualKey(_ context.Context, id uuid.UUID, in store.UpdateVirtualKeyInput) (domain.VirtualKey, error) {
	vk, ok := r.virtualKeys[id]
	if !ok {
		return domain.VirtualKey{}, store.ErrNotFound
	}
	if in.Status != nil {
		if vk.Status == domain.VirtualKeyStatusRevoked && *in.Status != domain.VirtualKeyStatusRevoked {
			return domain.VirtualKey{}, store.ErrInvalidTransition
		}
		vk.Status = *in.Status
	}
	r.virtualKeys[id] = vk
	return vk, nil
}

func (r *stubRepo) RevokeVirtualKey(_ context.Context, id uuid.UUID) (domain.VirtualKey, error) {
	vk, ok := r.virtualKeys[id]
	if !ok {
		return domain.VirtualKey{}, store.ErrNotFound
	}
	vk.Status = domain.VirtualKeyStatusRevoked
	r.virtualKeys[id] = vk
	return vk, nil
}

func (r *stubRepo) ListModels(context.Context) ([]domain.Model, error) {
	out := make([]domain.Model, 0, len(r.models))
	for _, m := range r.models {
		out = append(out, m)
	}
	return out, nil
}

func (r *stubRepo) CreateModel(_ context.Context, name string, enabled bool) (domain.Model, error) {
	m := domain.Model{ID: uuid.New(), Name: name, Enabled: enabled}
	r.models[m.ID] = m
	return m, nil
}

func (r *stubRepo) UpdateModel(_ context.Context, id uuid.UUID, name *string, enabled *bool) (domain.Model, error) {
	m, ok := r.models[id]
	if !ok {
		return domain.Model{}, store.ErrNotFound
	}
	if name != nil {
		m.Name = *name
	}
	if enabled != nil {
		m.Enabled = *enabled
	}
	r.models[id] = m
	return m, nil
}

func (r *stubRepo) ListChannels(context.Context) ([]domain.Channel, error) {
	out := make([]domain.Channel, 0, len(r.channels))
	for _, ch := range r.channels {
		out = append(out, ch)
	}
	return out, nil
}

func (r *stubRepo) GetChannel(_ context.Context, id uuid.UUID) (domain.Channel, error) {
	ch, ok := r.channels[id]
	if !ok {
		return domain.Channel{}, store.ErrNotFound
	}
	return ch, nil
}

func (r *stubRepo) CreateChannel(_ context.Context, in store.CreateChannelInput) (domain.Channel, error) {
	ch := domain.Channel{
		ID:         uuid.New(),
		Name:       in.Name,
		BaseURL:    in.BaseURL,
		APIKeyMask: store.MaskAPIKey(in.PlainAPIKey),
		Enabled:    in.Enabled,
	}
	r.channels[ch.ID] = ch
	return ch, nil
}

func (r *stubRepo) UpdateChannel(_ context.Context, id uuid.UUID, in store.UpdateChannelInput) (domain.Channel, bool, error) {
	ch, ok := r.channels[id]
	if !ok {
		return domain.Channel{}, false, store.ErrNotFound
	}
	reset := false
	if in.PlainAPIKey != nil && strings.TrimSpace(*in.PlainAPIKey) != "" {
		ch.APIKeyMask = store.MaskAPIKey(*in.PlainAPIKey)
		reset = true
	}
	if in.BaseURL != nil && *in.BaseURL != ch.BaseURL {
		ch.BaseURL = *in.BaseURL
		reset = true
	}
	r.channels[id] = ch
	return ch, reset, nil
}

func (r *stubRepo) ListRoutes(_ context.Context, modelID *uuid.UUID) ([]domain.Route, error) {
	out := make([]domain.Route, 0)
	for _, rt := range r.routes {
		if modelID == nil || rt.ModelID == *modelID {
			out = append(out, rt)
		}
	}
	return out, nil
}

func (r *stubRepo) CreateRoute(_ context.Context, in store.CreateRouteInput) (domain.Route, error) {
	rt := domain.Route{
		ID:            uuid.New(),
		ModelID:       in.ModelID,
		ChannelID:     in.ChannelID,
		ProtocolMode:  in.ProtocolMode,
		Priority:      in.Priority,
		Weight:        in.Weight,
		UpstreamModel: in.UpstreamModel,
		Enabled:       in.Enabled,
	}
	if err := rt.Validate(); err != nil {
		return domain.Route{}, store.ErrInvalidInput
	}
	r.routes[rt.ID] = rt
	return rt, nil
}

func (r *stubRepo) UpdateRoute(_ context.Context, id uuid.UUID, in store.UpdateRouteInput) (domain.Route, error) {
	rt, ok := r.routes[id]
	if !ok {
		return domain.Route{}, store.ErrNotFound
	}
	if in.ProtocolMode != nil {
		rt.ProtocolMode = *in.ProtocolMode
	}
	if in.Priority != nil {
		rt.Priority = *in.Priority
	}
	if in.Weight != nil {
		rt.Weight = *in.Weight
	}
	if in.UpstreamModel != nil {
		rt.UpstreamModel = strings.TrimSpace(*in.UpstreamModel)
	}
	if in.Enabled != nil {
		rt.Enabled = *in.Enabled
	}
	if err := rt.Validate(); err != nil {
		return domain.Route{}, store.ErrInvalidInput
	}
	r.routes[id] = rt
	return rt, nil
}

func (r *stubRepo) DeleteRoute(_ context.Context, id uuid.UUID) error {
	if _, ok := r.routes[id]; !ok {
		return store.ErrNotFound
	}
	delete(r.routes, id)
	return nil
}

func (r *stubRepo) ListLedgerEntries(_ context.Context, _ store.LedgerFilter) ([]store.LedgerRow, int64, error) {
	return r.ledgerRows, int64(len(r.ledgerRows)), nil
}

func (r *stubRepo) GetDashboardSummary(_ context.Context, window string) (store.DashboardAggregate, error) {
	if window != "1h" && window != "24h" && window != "7d" {
		return store.DashboardAggregate{}, store.ErrInvalidInput
	}
	agg := r.dashboardAgg
	agg.Window = window
	return agg, nil
}

type stubSyncer struct {
	events []string
	resets []uuid.UUID
	cb     *stubCircuits
}

func (s *stubSyncer) SyncAfterMutation(_ context.Context, reason string, resetChannelID *uuid.UUID) {
	s.events = append(s.events, reason)
	if resetChannelID != nil {
		s.resets = append(s.resets, *resetChannelID)
		if s.cb != nil {
			s.cb.snaps[*resetChannelID] = relay.ChannelCircuitSnapshot{
				ChannelID: *resetChannelID,
				State:     relay.CircuitClosed,
			}
		}
	}
}

type stubCircuits struct {
	snaps map[uuid.UUID]relay.ChannelCircuitSnapshot
}

func (c *stubCircuits) CircuitSnapshots() map[uuid.UUID]relay.ChannelCircuitSnapshot {
	return c.snaps
}

func (c *stubCircuits) ChannelCircuit(id uuid.UUID) relay.ChannelCircuitSnapshot {
	if s, ok := c.snaps[id]; ok {
		return s
	}
	return relay.ChannelCircuitSnapshot{ChannelID: id, State: relay.CircuitClosed}
}

func TestAdminHandlersLoginVirtualKeyChannelResetAndDashboard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newStubRepo()
	sessions, _ := auth.NewAdminSessionManager("0123456789abcdef0123456789abcdef", time.Hour)
	cb := &stubCircuits{snaps: make(map[uuid.UUID]relay.ChannelCircuitSnapshot)}
	syncer := &stubSyncer{cb: cb}
	h, err := NewHandler(repo, sessions, syncer, cb)
	if err != nil {
		t.Fatalf("NewHandler failed: %v", err)
	}

	eng := gin.New()
	eng.POST("/admin/v1/auth/login", h.Login)
	eng.POST("/admin/v1/auth/logout", h.Logout)
	eng.GET("/admin/v1/auth/me", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithAdminIdentity(c.Request.Context(), auth.AdminIdentity{
			UserID:   repo.adminUser.ID,
			Username: repo.adminUser.Username,
		}))
		h.Me(c)
	})
	eng.POST("/admin/v1/tenants", h.CreateTenant)
	eng.PATCH("/admin/v1/tenants/:id", h.UpdateTenant)
	eng.POST("/admin/v1/virtual-keys", h.CreateVirtualKey)
	eng.PATCH("/admin/v1/virtual-keys/:id", h.UpdateVirtualKey)
	eng.DELETE("/admin/v1/virtual-keys/:id", h.RevokeVirtualKey)
	eng.POST("/admin/v1/channels", h.CreateChannel)
	eng.GET("/admin/v1/channels", h.ListChannels)
	eng.POST("/admin/v1/channels/:id/circuit/reset", h.ResetChannelCircuit)
	eng.GET("/admin/v1/dashboard/summary", h.DashboardSummary)

	// 1. Login sets HttpOnly cookie and hides raw JWT from body.
	loginRec := httptest.NewRecorder()
	loginReq := httptest.NewRequest(http.MethodPost, "/admin/v1/auth/login", strings.NewReader(`{"username":"admin","password":"secret-pass"}`))
	eng.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login expected 200, got %d body=%s", loginRec.Code, loginRec.Body.String())
	}
	cookies := loginRec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != auth.AdminSessionCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected login cookies: %+v", cookies)
	}
	if _, err := sessions.VerifyToken(cookies[0].Value); err != nil {
		t.Fatalf("cookie JWT did not verify: %v", err)
	}

	// 2. Create Tenant -> PATCH total_quota_tokens: null resets to unlimited.
	tRec := httptest.NewRecorder()
	eng.ServeHTTP(tRec, httptest.NewRequest(http.MethodPost, "/admin/v1/tenants", strings.NewReader(`{"name":"acme","total_quota_tokens":1000,"tpm_limit":500,"max_single_request_tokens":200}`)))
	if tRec.Code != http.StatusCreated {
		t.Fatalf("create tenant status=%d body=%s", tRec.Code, tRec.Body.String())
	}
	var tenantEnv Envelope[TenantDTO]
	_ = json.Unmarshal(tRec.Body.Bytes(), &tenantEnv)

	patchRec := httptest.NewRecorder()
	eng.ServeHTTP(patchRec, httptest.NewRequest(http.MethodPatch, "/admin/v1/tenants/"+tenantEnv.Data.ID.String(), strings.NewReader(`{"total_quota_tokens":null}`)))
	if patchRec.Code != http.StatusOK {
		t.Fatalf("patch tenant status=%d body=%s", patchRec.Code, patchRec.Body.String())
	}
	_ = json.Unmarshal(patchRec.Body.Bytes(), &tenantEnv)
	if tenantEnv.Data.TotalQuotaTokens != nil {
		t.Fatalf("expected nil total_quota_tokens after explicit null patch, got %v", *tenantEnv.Data.TotalQuotaTokens)
	}

	// 3. Create Virtual Key returns secret_key once -> Revoke -> block restoration.
	vkRec := httptest.NewRecorder()
	eng.ServeHTTP(vkRec, httptest.NewRequest(http.MethodPost, "/admin/v1/virtual-keys", strings.NewReader(`{"tenant_id":"`+tenantEnv.Data.ID.String()+`","name":"prod","allowed_models":["gpt-4o"]}`)))
	if vkRec.Code != http.StatusCreated {
		t.Fatalf("create vk status=%d body=%s", vkRec.Code, vkRec.Body.String())
	}
	var vkEnv Envelope[CreatedVirtualKeyDTO]
	_ = json.Unmarshal(vkRec.Body.Bytes(), &vkEnv)
	if !strings.HasPrefix(vkEnv.Data.SecretKey, auth.VirtualKeyPrefix) || strings.Contains(vkRec.Body.String(), "key_hash") {
		t.Fatalf("unexpected create virtual key payload: %s", vkRec.Body.String())
	}

	delVK := httptest.NewRecorder()
	eng.ServeHTTP(delVK, httptest.NewRequest(http.MethodDelete, "/admin/v1/virtual-keys/"+vkEnv.Data.ID.String(), nil))
	if delVK.Code != http.StatusOK {
		t.Fatalf("revoke vk status=%d", delVK.Code)
	}
	reviveVK := httptest.NewRecorder()
	eng.ServeHTTP(reviveVK, httptest.NewRequest(http.MethodPatch, "/admin/v1/virtual-keys/"+vkEnv.Data.ID.String(), strings.NewReader(`{"status":"active"}`)))
	if reviveVK.Code != http.StatusConflict {
		t.Fatalf("expected 409 restoring revoked key, got %d body=%s", reviveVK.Code, reviveVK.Body.String())
	}

	// 4. Create Channel, mark Open in stub circuit, verify GET exposes open and reset restores closed.
	chRec := httptest.NewRecorder()
	eng.ServeHTTP(chRec, httptest.NewRequest(http.MethodPost, "/admin/v1/channels", strings.NewReader(`{"name":"openai","base_url":"https://api.openai.com/v1","api_key":"sk-secret-12345678"}`)))
	if chRec.Code != http.StatusCreated {
		t.Fatalf("create channel status=%d body=%s", chRec.Code, chRec.Body.String())
	}
	var chEnv Envelope[ChannelDTO]
	_ = json.Unmarshal(chRec.Body.Bytes(), &chEnv)
	cb.snaps[chEnv.Data.ID] = relay.ChannelCircuitSnapshot{ChannelID: chEnv.Data.ID, State: relay.CircuitOpen, ConsecutiveFailures: 5}

	dashRec := httptest.NewRecorder()
	eng.ServeHTTP(dashRec, httptest.NewRequest(http.MethodGet, "/admin/v1/dashboard/summary?window=24h", nil))
	if dashRec.Code != http.StatusOK || !strings.Contains(dashRec.Body.String(), `"circuit_state":"open"`) {
		t.Fatalf("unexpected dashboard summary: code=%d body=%s", dashRec.Code, dashRec.Body.String())
	}

	resetRec := httptest.NewRecorder()
	eng.ServeHTTP(resetRec, httptest.NewRequest(http.MethodPost, "/admin/v1/channels/"+chEnv.Data.ID.String()+"/circuit/reset", nil))
	if resetRec.Code != http.StatusOK || !strings.Contains(resetRec.Body.String(), `"circuit_state":"closed"`) {
		t.Fatalf("unexpected circuit reset response: code=%d body=%s", resetRec.Code, resetRec.Body.String())
	}
}
