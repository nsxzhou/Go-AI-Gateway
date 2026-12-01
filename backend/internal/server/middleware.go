package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/admin"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
)

const (
	ctxKeyRequestID = "gateway.request_id"
	ctxKeyIdentity  = "gateway.caller_identity"
	ctxKeyRelayMeta = "gateway.relay_meta"
)

type requestIDCtxKey struct{}

// RequestIDMiddleware propagates a sanitized X-Request-Id or generates a fresh UUIDv4.
func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := sanitizeRequestID(c.GetHeader("X-Request-Id"))
		if reqID == "" {
			reqID = uuid.NewString()
		}
		c.Set(ctxKeyRequestID, reqID)
		c.Header("X-Request-Id", reqID)
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), requestIDCtxKey{}, reqID))
		c.Next()
	}
}

// RequestIDFromGin returns the request ID bound to c.
func RequestIDFromGin(c *gin.Context) string {
	if v, ok := c.Get(ctxKeyRequestID); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

// HTTPMetricsMiddleware records request counts by normalized route template and HTTP status code
// without wrapping c.Writer, keeping the ResponseController Unwrap() chain intact.
func HTTPMetricsMiddleware(record func(endpoint string, status int)) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if record == nil {
			return
		}
		endpoint := c.FullPath()
		if endpoint == "" {
			endpoint = "unmatched"
		}
		record(endpoint, c.Writer.Status())
	}
}

// AccessLogMiddleware wraps c.Writer with an Unwrap()-compliant capture writer and logs
// privacy-safe structured request metadata via slog (never logging bodies or credentials).
func AccessLogMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		capture := NewResponseCaptureWriter(c.Writer)
		c.Writer = capture

		c.Next()

		if logger == nil {
			return
		}

		durationMs := max(int64(0), time.Since(start).Milliseconds())
		attrs := []slog.Attr{
			slog.String("request_id", RequestIDFromGin(c)),
			slog.String("method", c.Request.Method),
			slog.String("path", c.Request.URL.Path),
			slog.Int("status", capture.Status()),
			slog.Int64("bytes", capture.BytesWritten()),
			slog.Int64("duration_ms", durationMs),
		}

		if v, ok := c.Get(ctxKeyRelayMeta); ok {
			if meta, ok := v.(relay.RequestMeta); ok {
				attrs = append(attrs,
					slog.String("tenant_id", meta.TenantID.String()),
					slog.String("virtual_key_id", meta.VirtualKeyID.String()),
					slog.String("model", meta.Model),
					slog.String("channel_id", meta.ChannelID.String()),
					slog.String("upstream_model", meta.UpstreamModel),
					slog.Bool("stream", meta.Stream),
					slog.Int("ttft_ms", int(meta.TTFTMs)),
					slog.Int("input_tokens", int(meta.InputTokens)),
					slog.Int("output_tokens", int(meta.OutputTokens)),
					slog.Int("total_tokens", int(meta.TotalTokens)),
					slog.Bool("usage_estimated", meta.UsageEstimated),
				)
				if meta.AdmissionMode != "" {
					attrs = append(attrs, slog.String("admission_mode", meta.AdmissionMode))
				}
				if meta.ErrorCode != "" {
					attrs = append(attrs, slog.String("error_code", meta.ErrorCode))
				}
			}
		}

		logger.LogAttrs(c.Request.Context(), slog.LevelInfo, "http_request", attrs...)
	}
}

// RecoveryMiddleware handles panics safely: http.ErrAbortHandler is re-thrown intact,
// and already-written streams are never overwritten with HTTP 500.
func RecoveryMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			rec := recover()
			if rec == nil {
				return
			}
			if rec == http.ErrAbortHandler {
				panic(http.ErrAbortHandler)
			}
			if logger != nil {
				logger.Error("http handler panic recovered",
					slog.String("request_id", RequestIDFromGin(c)),
					slog.String("path", c.Request.URL.Path),
					slog.Bool("headers_written", c.Writer.Written()),
				)
			}
			if c.Writer.Written() {
				c.Abort()
				return
			}
			relay.WriteOpenAIError(c.Writer, http.StatusInternalServerError, relay.ErrTypeServer, relay.ErrCodeInternalError, "", "internal gateway error")
			c.Abort()
		}()
		c.Next()
	}
}

// NonStreamTimeoutMiddleware applies a bounded request deadline to purely non-streaming endpoints.
func NonStreamTimeoutMiddleware(timeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		if timeout <= 0 {
			c.Next()
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// VirtualKeyAuthMiddleware authenticates inbound data-plane requests using Bearer Virtual Keys.
func VirtualKeyAuthMiddleware(authenticator auth.VirtualKeyAuthenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		rawAuth := c.GetHeader("Authorization")
		token, ok := extractBearerToken(rawAuth)
		if !ok {
			relay.WriteOpenAIError(c.Writer, http.StatusUnauthorized, relay.ErrTypeAuth, relay.ErrCodeInvalidAPIKey, "", "missing or malformed Authorization bearer header")
			c.Abort()
			return
		}

		ident, err := authenticator.AuthenticateVirtualKey(c.Request.Context(), token)
		if err != nil {
			relay.WriteOpenAIError(c.Writer, http.StatusUnauthorized, relay.ErrTypeAuth, relay.ErrCodeInvalidAPIKey, "", "invalid or inactive virtual key")
			c.Abort()
			return
		}

		c.Set(ctxKeyIdentity, ident)
		c.Next()
	}
}

// AdminAuthMiddleware authenticates /admin/v1/* requests via HttpOnly Cookie or Authorization Bearer JWT.
func AdminAuthMiddleware(sessions *auth.AdminSessionManager, cookieName string) gin.HandlerFunc {
	return func(c *gin.Context) {
		var token string
		if cookieName != "" {
			if cv, err := c.Cookie(cookieName); err == nil && strings.TrimSpace(cv) != "" {
				token = strings.TrimSpace(cv)
			}
		}
		if token == "" {
			if bearer, ok := extractBearerToken(c.GetHeader("Authorization")); ok {
				token = bearer
			}
		}
		if token == "" {
			c.JSON(http.StatusUnauthorized, admin.ErrorEnvelope{
				Error: admin.ErrorDetail{
					Code:    "unauthorized",
					Message: "missing admin session token",
				},
			})
			c.Abort()
			return
		}

		ident, err := sessions.VerifyToken(token)
		if err != nil {
			c.JSON(http.StatusUnauthorized, admin.ErrorEnvelope{
				Error: admin.ErrorDetail{
					Code:    "unauthorized",
					Message: "invalid or expired admin session token",
				},
			})
			c.Abort()
			return
		}

		c.Request = c.Request.WithContext(auth.WithAdminIdentity(c.Request.Context(), ident))
		c.Next()
	}
}

func extractBearerToken(header string) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	if token == "" {
		return "", false
	}
	return token, true
}

func sanitizeRequestID(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 128 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x21 || b > 0x7e {
			return ""
		}
	}
	return s
}
