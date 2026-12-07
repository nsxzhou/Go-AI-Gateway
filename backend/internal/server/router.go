package server

import (
	"errors"
	"log/slog"
	"net/http"
	"net/http/pprof"

	"github.com/gin-gonic/gin"

	"github.com/nsxzhou/go-ai-gateway/internal/admin"
	"github.com/nsxzhou/go-ai-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-gateway/internal/config"
	"github.com/nsxzhou/go-ai-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-gateway/internal/relay"
	"github.com/nsxzhou/go-ai-gateway/internal/webui"
)

// RouterDeps bundles dependencies required to assemble the HTTP server router.
type RouterDeps struct {
	Logger          *slog.Logger
	ServerConfig    config.ServerConfig
	TelemetryConfig config.TelemetryConfig
	Drain           *DrainCoordinator
	PostgresPing    DependencyPing
	RedisPing       DependencyPing
	Authenticator   auth.VirtualKeyAuthenticator
	Relay           *relay.Service
	AdminSession    *auth.AdminSessionManager
	AdminHandler    *admin.Handler
	MetricsHandler  http.Handler
	HTTPMetrics     func(endpoint string, status int)
	WebUIHandler    http.Handler
}

// NewEngine constructs the Gin router with Unwrap()-safe middlewares, probes, /v1 data-plane, optional /metrics, pprof, /admin/v1, and WebUI fallback.
func NewEngine(deps RouterDeps) (*gin.Engine, error) {
	if deps.Authenticator == nil {
		return nil, errors.New("authenticator must not be nil")
	}
	if deps.Relay == nil {
		return nil, errors.New("relay service must not be nil")
	}
	if deps.AdminHandler != nil && deps.AdminSession == nil {
		return nil, errors.New("admin session manager must not be nil when admin handler is enabled")
	}

	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(
		RequestIDMiddleware(),
		HTTPMetricsMiddleware(deps.HTTPMetrics),
		AccessLogMiddleware(deps.Logger),
		RecoveryMiddleware(deps.Logger),
	)

	engine.GET("/healthz", HealthzHandler)
	engine.GET("/readyz", ReadyzHandler(deps.Drain, deps.PostgresPing, deps.RedisPing))

	if deps.TelemetryConfig.MetricsEnabled && deps.MetricsHandler != nil {
		engine.GET("/metrics", gin.WrapH(deps.MetricsHandler))
	}

	if deps.TelemetryConfig.PprofEnabled {
		pprofGroup := engine.Group("/debug/pprof")
		pprofGroup.GET("/", gin.WrapF(pprof.Index))
		pprofGroup.GET("/cmdline", gin.WrapF(pprof.Cmdline))
		pprofGroup.GET("/profile", gin.WrapF(pprof.Profile))
		pprofGroup.GET("/symbol", gin.WrapF(pprof.Symbol))
		pprofGroup.POST("/symbol", gin.WrapF(pprof.Symbol))
		pprofGroup.GET("/trace", gin.WrapF(pprof.Trace))
		for _, name := range []string{"allocs", "block", "goroutine", "heap", "mutex", "threadcreate"} {
			pprofGroup.GET("/"+name, gin.WrapH(pprof.Handler(name)))
		}
	}

	v1 := engine.Group("/v1")
	v1.Use(VirtualKeyAuthMiddleware(deps.Authenticator))
	{
		v1.GET("/models", NonStreamTimeoutMiddleware(deps.ServerConfig.NonStreamTimeout), func(c *gin.Context) {
			ident, ok := callerIdentityFromGin(c)
			if !ok {
				relay.WriteOpenAIError(c.Writer, http.StatusUnauthorized, relay.ErrTypeAuth, relay.ErrCodeInvalidAPIKey, "", "missing caller identity")
				return
			}
			deps.Relay.HandleModels(c.Writer, c.Request, ident.VirtualKey)
		})

		v1.POST("/chat/completions", func(c *gin.Context) {
			handleRelayEndpoint(c, deps.Relay, domain.EndpointChatCompletions)
		})
		v1.POST("/responses", func(c *gin.Context) {
			handleRelayEndpoint(c, deps.Relay, domain.EndpointResponses)
		})
	}

	if deps.AdminHandler != nil {
		adminV1 := engine.Group("/admin/v1")
		adminV1.Use(NonStreamTimeoutMiddleware(deps.ServerConfig.NonStreamTimeout))
		{
			adminV1.POST("/auth/login", deps.AdminHandler.Login)
			adminV1.POST("/auth/logout", deps.AdminHandler.Logout)

			authed := adminV1.Group("")
			authed.Use(AdminAuthMiddleware(deps.AdminSession, auth.AdminSessionCookieName))
			{
				authed.GET("/auth/me", deps.AdminHandler.Me)
				authed.GET("/dashboard/summary", deps.AdminHandler.DashboardSummary)

				authed.GET("/tenants", deps.AdminHandler.ListTenants)
				authed.POST("/tenants", deps.AdminHandler.CreateTenant)
				authed.PATCH("/tenants/:id", deps.AdminHandler.UpdateTenant)

				authed.GET("/virtual-keys", deps.AdminHandler.ListVirtualKeys)
				authed.POST("/virtual-keys", deps.AdminHandler.CreateVirtualKey)
				authed.PATCH("/virtual-keys/:id", deps.AdminHandler.UpdateVirtualKey)
				authed.DELETE("/virtual-keys/:id", deps.AdminHandler.RevokeVirtualKey)

				authed.GET("/models", deps.AdminHandler.ListModels)
				authed.POST("/models", deps.AdminHandler.CreateModel)
				authed.PATCH("/models/:id", deps.AdminHandler.UpdateModel)

				authed.GET("/channels", deps.AdminHandler.ListChannels)
				authed.POST("/channels", deps.AdminHandler.CreateChannel)
				authed.PATCH("/channels/:id", deps.AdminHandler.UpdateChannel)
				authed.POST("/channels/:id/circuit/reset", deps.AdminHandler.ResetChannelCircuit)
				authed.GET("/channels/:id/upstream-models", deps.AdminHandler.FetchChannelUpstreamModels)
				authed.POST("/channels/:id/models/import", deps.AdminHandler.ImportChannelModels)

				authed.GET("/routes", deps.AdminHandler.ListRoutes)
				authed.POST("/routes", deps.AdminHandler.CreateRoute)
				authed.PATCH("/routes/:id", deps.AdminHandler.UpdateRoute)
				authed.DELETE("/routes/:id", deps.AdminHandler.DeleteRoute)

				authed.GET("/ledger", deps.AdminHandler.ListLedger)
			}
		}
	}

	if deps.WebUIHandler != nil {
		engine.NoRoute(func(c *gin.Context) {
			if webui.IsReservedGatewayPath(c.Request.URL.Path) || (c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead) {
				c.JSON(http.StatusNotFound, gin.H{
					"error": gin.H{
						"code":    "not_found",
						"message": "route not found",
					},
				})
				return
			}
			deps.WebUIHandler.ServeHTTP(c.Writer, c.Request)
		})
	}

	return engine, nil
}

func handleRelayEndpoint(c *gin.Context, svc *relay.Service, endpoint string) {
	ident, ok := callerIdentityFromGin(c)
	if !ok {
		relay.WriteOpenAIError(c.Writer, http.StatusUnauthorized, relay.ErrTypeAuth, relay.ErrCodeInvalidAPIKey, "", "missing caller identity")
		return
	}
	meta := svc.HandleInference(c.Writer, c.Request, endpoint, RequestIDFromGin(c), ident.Tenant, ident.VirtualKey)
	c.Set(ctxKeyRelayMeta, meta)
}

func callerIdentityFromGin(c *gin.Context) (auth.CallerIdentity, bool) {
	v, ok := c.Get(ctxKeyIdentity)
	if !ok {
		return auth.CallerIdentity{}, false
	}
	ident, ok := v.(auth.CallerIdentity)
	return ident, ok
}
