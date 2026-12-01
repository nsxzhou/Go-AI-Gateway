package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/config"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
)

// RouterDeps bundles dependencies required to assemble the HTTP server router.
type RouterDeps struct {
	Logger        *slog.Logger
	ServerConfig  config.ServerConfig
	Drain         *DrainCoordinator
	PostgresPing  DependencyPing
	RedisPing     DependencyPing
	Authenticator auth.VirtualKeyAuthenticator
	Relay         *relay.Service
}

// NewEngine constructs the Gin router with Unwrap()-safe middlewares, probes, and /v1 data-plane endpoints.
func NewEngine(deps RouterDeps) (*gin.Engine, error) {
	if deps.Authenticator == nil {
		return nil, errors.New("authenticator must not be nil")
	}
	if deps.Relay == nil {
		return nil, errors.New("relay service must not be nil")
	}

	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(
		RequestIDMiddleware(),
		AccessLogMiddleware(deps.Logger),
		RecoveryMiddleware(deps.Logger),
	)

	engine.GET("/healthz", HealthzHandler)
	engine.GET("/readyz", ReadyzHandler(deps.Drain, deps.PostgresPing, deps.RedisPing))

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
