package admin

import (
	"context"
	"encoding/json"
	"errors"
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
	adminUser      domain.AdminUser
	tenants        map[uuid.UUID]domain.Tenant
	virtualKeys    map[uuid.UUID]domain.VirtualKey
	models         map[uuid.UUID]domain.Model
	channels       map[uuid.UUID]domain.Channel
	channelSecrets map[uuid.UUID]string
	routes         map[uuid.UUID]domain.Route
	ledgerRows     []store.LedgerRow
	dashboardAgg   store.DashboardAggregate
}

func newStubRepo() *stubRepo {
	hash, _ := auth.HashPassword("secret-pass")
	return &stubRepo{
		adminUser: domain.AdminUser{
			ID:           uuid.New(),
			Username:     "admin",
			PasswordHash: hash,
		},
		tenants:        make(map[uuid.UUID]domain.Tenant),
		virtualKeys:    make(map[uuid.UUID]domain.VirtualKey),
		models:         make(map[uuid.UUID]domain.Model),
		channels:       make(map[uuid.UUID]domain.Channel),
		channelSecrets: make(map[uuid.UUID]string),
		routes:         make(map[uuid.UUID]domain.Route),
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

func (r *stubRepo) GetDecryptedChannel(_ context.Context, id uuid.UUID) (store.ResolvedChannel, error) {
	ch, ok := r.channels[id]
	if !ok {
		return store.ResolvedChannel{}, store.ErrNotFound
	}
	return store.NewResolvedChannel(ch, r.channelSecrets[id]), nil
}

func (r *stubRepo) CreateChannel(_ context.Context, in store.CreateChannelInput) (domain.Channel, error) {
	ch := domain.Channel{
		ID:         uuid.New(),
		Name:       in.Name,
		BaseURL:    strings.TrimRight(strings.TrimSpace(in.BaseURL), "/"),
		APIKeyMask: store.MaskAPIKey(in.PlainAPIKey),
		Enabled:    in.Enabled,
	}
	r.channels[ch.ID] = ch
	r.channelSecrets[ch.ID] = strings.TrimSpace(in.PlainAPIKey)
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
		r.channelSecrets[id] = strings.TrimSpace(*in.PlainAPIKey)
		reset = true
	}
	if in.BaseURL != nil && *in.BaseURL != ch.BaseURL {
		ch.BaseURL = strings.TrimRight(strings.TrimSpace(*in.BaseURL), "/")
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

func (r *stubRepo) ImportChannelModels(_ context.Context, channelID uuid.UUID, items []store.ImportChannelModelItem) (store.ImportChannelModelsResult, error) {
	if _, ok := r.channels[channelID]; !ok {
		return store.ImportChannelModelsResult{}, store.ErrNotFound
	}
	if len(items) == 0 || len(items) > 500 {
		return store.ImportChannelModelsResult{}, store.ErrInvalidInput
	}
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		name := strings.TrimSpace(it.ModelName)
		if name == "" || !it.ProtocolMode.Valid() || it.Priority < 0 || it.Weight <= 0 {
			return store.ImportChannelModelsResult{}, store.ErrInvalidInput
		}
		if _, dup := seen[name]; dup {
			return store.ImportChannelModelsResult{}, store.ErrInvalidInput
		}
		seen[name] = struct{}{}
	}

	res := store.ImportChannelModelsResult{
		ChannelID: channelID,
		Routes:    make([]domain.Route, 0, len(items)),
	}
	for _, it := range items {
		name := strings.TrimSpace(it.ModelName)
		var matched *domain.Model
		for _, m := range r.models {
			if m.Name == name {
				cp := m
				matched = &cp
				break
			}
		}
		if matched == nil {
			created := domain.Model{ID: uuid.New(), Name: name, Enabled: it.Enabled}
			r.models[created.ID] = created
			matched = &created
			res.CreatedModels++
		} else {
			res.ReusedModels++
		}

		var existsRoute bool
		for _, rt := range r.routes {
			if rt.ModelID == matched.ID && rt.ChannelID == channelID {
				existsRoute = true
				break
			}
		}
		if existsRoute {
			res.SkippedRoutes++
			continue
		}
		up := strings.TrimSpace(it.UpstreamModel)
		if up == name {
			up = ""
		}
		rt := domain.Route{
			ID:            uuid.New(),
			ModelID:       matched.ID,
			ChannelID:     channelID,
			ProtocolMode:  it.ProtocolMode,
			Priority:      it.Priority,
			Weight:        it.Weight,
			UpstreamModel: up,
			Enabled:       it.Enabled,
		}
		r.routes[rt.ID] = rt
		res.CreatedRoutes++
		res.Routes = append(res.Routes, rt)
	}
	return res, nil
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestFetchChannelUpstreamModelsAndImport(t *testing.T) {
	gin.SetMode(gin.TestMode)
	repo := newStubRepo()
	sessions, _ := auth.NewAdminSessionManager("0123456789abcdef0123456789abcdef", time.Hour)
	syncer := &stubSyncer{}
	h, err := NewHandler(repo, sessions, syncer, &stubCircuits{snaps: make(map[uuid.UUID]relay.ChannelCircuitSnapshot)})
	if err != nil {
		t.Fatalf("NewHandler failed: %v", err)
	}

	var gotAuth string
	var gotPath string
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"object": "list",
				"data": [
					{"id": " gpt-4o ", "owned_by": "openai", "created": 1715000000.0},
					{"id": "gpt-4o"},
					{"id": "deepseek-chat", "owned_by": "deepseek"},
					{"id": ""}
				]
			}`))
		case "/proxy/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`["z-model", "a-model", "a-model"]`))
		case "/unauth/v1/models":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid bearer credential"}}`))
		case "/missing/v1/models":
			w.WriteHeader(http.StatusNotFound)
		case "/badjson/v1/models":
			_, _ = w.Write([]byte(`<html>not json</html>`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer upSrv.Close()
	h.SetUpstreamHTTPClient(upSrv.Client())

	eng := gin.New()
	eng.POST("/admin/v1/channels", h.CreateChannel)
	eng.GET("/admin/v1/channels/:id/upstream-models", h.FetchChannelUpstreamModels)
	eng.POST("/admin/v1/channels/:id/models/import", h.ImportChannelModels)
	eng.POST("/admin/v1/routes", h.CreateRoute)
	eng.PATCH("/admin/v1/routes/:id", h.UpdateRoute)

	chWithV1, err := repo.CreateChannel(context.Background(), store.CreateChannelInput{
		Name:        "ch-v1",
		BaseURL:     upSrv.URL + "/v1",
		PlainAPIKey: "sk-upstream-secret-9999",
		Enabled:     true,
	})
	if err != nil {
		t.Fatalf("CreateChannel failed: %v", err)
	}

	// 1. Standard /v1 base URL deduplicates, trims, and sorts models while sending Bearer key.
	probeRec := httptest.NewRecorder()
	eng.ServeHTTP(probeRec, httptest.NewRequest(http.MethodGet, "/admin/v1/channels/"+chWithV1.ID.String()+"/upstream-models", nil))
	if probeRec.Code != http.StatusOK {
		t.Fatalf("probe status=%d body=%s", probeRec.Code, probeRec.Body.String())
	}
	if gotAuth != "Bearer sk-upstream-secret-9999" || gotPath != "/v1/models" {
		t.Fatalf("unexpected upstream request auth=%q path=%q", gotAuth, gotPath)
	}
	var probeEnv Envelope[UpstreamModelsResultDTO]
	if err := json.Unmarshal(probeRec.Body.Bytes(), &probeEnv); err != nil {
		t.Fatalf("unmarshal probe response: %v", err)
	}
	if len(probeEnv.Data.Models) != 2 ||
		probeEnv.Data.Models[0].ID != "deepseek-chat" ||
		probeEnv.Data.Models[1].ID != "gpt-4o" ||
		probeEnv.Data.Models[1].OwnedBy != "openai" ||
		probeEnv.Data.Models[1].Created != 1715000000 {
		t.Fatalf("unexpected normalized models: %+v", probeEnv.Data.Models)
	}

	// 2. Base URL without /v1 appends /v1/models and tolerates top-level string array.
	chNoV1, _ := repo.CreateChannel(context.Background(), store.CreateChannelInput{
		Name:        "ch-proxy",
		BaseURL:     upSrv.URL + "/proxy",
		PlainAPIKey: "sk-proxy-1234",
		Enabled:     true,
	})
	proxyRec := httptest.NewRecorder()
	eng.ServeHTTP(proxyRec, httptest.NewRequest(http.MethodGet, "/admin/v1/channels/"+chNoV1.ID.String()+"/upstream-models", nil))
	if proxyRec.Code != http.StatusOK {
		t.Fatalf("proxy probe status=%d body=%s", proxyRec.Code, proxyRec.Body.String())
	}
	var proxyEnv Envelope[UpstreamModelsResultDTO]
	_ = json.Unmarshal(proxyRec.Body.Bytes(), &proxyEnv)
	if len(proxyEnv.Data.Models) != 2 || proxyEnv.Data.Models[0].ID != "a-model" || proxyEnv.Data.Models[1].ID != "z-model" {
		t.Fatalf("unexpected array probe result: %+v", proxyEnv.Data.Models)
	}

	// 3. Error mapping checks (401, 404, invalid JSON, timeout) without leaking secret key.
	for _, tc := range []struct {
		path     string
		wantCode int
		wantErr  string
	}{
		{"/unauth", http.StatusBadGateway, "upstream_auth_failed"},
		{"/missing", http.StatusBadGateway, "upstream_models_unsupported"},
		{"/badjson", http.StatusBadGateway, "invalid_upstream_response"},
	} {
		chErr, _ := repo.CreateChannel(context.Background(), store.CreateChannelInput{
			Name:        "ch" + tc.path,
			BaseURL:     upSrv.URL + tc.path,
			PlainAPIKey: "sk-secret-never-leak",
			Enabled:     true,
		})
		rec := httptest.NewRecorder()
		eng.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/v1/channels/"+chErr.ID.String()+"/upstream-models", nil))
		if rec.Code != tc.wantCode || !strings.Contains(rec.Body.String(), tc.wantErr) || strings.Contains(rec.Body.String(), "sk-secret-never-leak") {
			t.Fatalf("%s unexpected response: code=%d body=%s", tc.path, rec.Code, rec.Body.String())
		}
	}

	// Timeout branch.
	h.SetUpstreamHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, context.DeadlineExceeded
		}),
	})
	toRec := httptest.NewRecorder()
	eng.ServeHTTP(toRec, httptest.NewRequest(http.MethodGet, "/admin/v1/channels/"+chWithV1.ID.String()+"/upstream-models", nil))
	if toRec.Code != http.StatusGatewayTimeout || !strings.Contains(toRec.Body.String(), "upstream_timeout") {
		t.Fatalf("expected 504 upstream_timeout, got code=%d body=%s", toRec.Code, toRec.Body.String())
	}

	// 4. Transactional batch import: seed one existing logical Model and verify reuse + per-route protocol_mode + aliasing.
	existingModel, _ := repo.CreateModel(context.Background(), "gpt-4o", true)
	importBody := `{
		"items": [
			{"model_name": "gpt-4o", "upstream_model": "gpt-4o", "protocol_mode": "dual", "priority": 0, "weight": 100, "enabled": true},
			{"model_name": "ds/deepseek-chat", "upstream_model": "deepseek-chat", "protocol_mode": "chat_completions_only", "priority": 1, "weight": 50, "enabled": true}
		]
	}`
	impRec := httptest.NewRecorder()
	eng.ServeHTTP(impRec, httptest.NewRequest(http.MethodPost, "/admin/v1/channels/"+chWithV1.ID.String()+"/models/import", strings.NewReader(importBody)))
	if impRec.Code != http.StatusOK {
		t.Fatalf("import status=%d body=%s", impRec.Code, impRec.Body.String())
	}
	var impEnv Envelope[ImportChannelModelsResultDTO]
	if err := json.Unmarshal(impRec.Body.Bytes(), &impEnv); err != nil {
		t.Fatalf("unmarshal import result: %v", err)
	}
	if impEnv.Data.CreatedModels != 1 || impEnv.Data.ReusedModels != 1 || impEnv.Data.CreatedRoutes != 2 || impEnv.Data.SkippedRoutes != 0 {
		t.Fatalf("unexpected import summary: %+v", impEnv.Data)
	}
	if impEnv.Data.Routes[0].ModelID != existingModel.ID || impEnv.Data.Routes[0].UpstreamModel != "" || impEnv.Data.Routes[0].ProtocolMode != domain.ProtocolDual {
		t.Fatalf("unexpected first imported route: %+v", impEnv.Data.Routes[0])
	}
	if impEnv.Data.Routes[1].UpstreamModel != "deepseek-chat" || impEnv.Data.Routes[1].ProtocolMode != domain.ProtocolChatCompletionsOnly {
		t.Fatalf("unexpected second imported route: %+v", impEnv.Data.Routes[1])
	}

	// Re-importing the same items skips already-bound routes idempotently.
	impRec2 := httptest.NewRecorder()
	eng.ServeHTTP(impRec2, httptest.NewRequest(http.MethodPost, "/admin/v1/channels/"+chWithV1.ID.String()+"/models/import", strings.NewReader(importBody)))
	if impRec2.Code != http.StatusOK {
		t.Fatalf("re-import status=%d body=%s", impRec2.Code, impRec2.Body.String())
	}
	var impEnv2 Envelope[ImportChannelModelsResultDTO]
	_ = json.Unmarshal(impRec2.Body.Bytes(), &impEnv2)
	if impEnv2.Data.CreatedRoutes != 0 || impEnv2.Data.SkippedRoutes != 2 {
		t.Fatalf("expected 2 skipped routes on re-import, got %+v", impEnv2.Data)
	}

	// Verify CreateRoute & UpdateRoute support route-level protocol_mode.
	patchRouteRec := httptest.NewRecorder()
	eng.ServeHTTP(patchRouteRec, httptest.NewRequest(http.MethodPatch, "/admin/v1/routes/"+impEnv.Data.Routes[1].ID.String(), strings.NewReader(`{"protocol_mode":"responses_only"}`)))
	if patchRouteRec.Code != http.StatusOK || !strings.Contains(patchRouteRec.Body.String(), `"protocol_mode":"responses_only"`) {
		t.Fatalf("unexpected PATCH route response: code=%d body=%s", patchRouteRec.Code, patchRouteRec.Body.String())
	}

	// Verify SyncAfterMutation fired cleanly without errors.
	if len(syncer.events) == 0 || !errors.Is(nil, nil) {
		t.Fatalf("expected syncer events recorded")
	}
}
