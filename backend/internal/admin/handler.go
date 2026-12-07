package admin

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-gateway/internal/store"
)

const maxAdminBodyBytes = 1 << 20 // 1 MiB

// Handler serves all /admin/v1/* control-plane HTTP endpoints.
type Handler struct {
	repo           Repository
	sessions       *auth.AdminSessionManager
	syncer         ConfigSynchronizer
	circuits       CircuitController
	upstreamClient *http.Client
}

// NewHandler constructs a control-plane Handler.
func NewHandler(
	repo Repository,
	sessions *auth.AdminSessionManager,
	syncer ConfigSynchronizer,
	circuits CircuitController,
) (*Handler, error) {
	if repo == nil {
		return nil, errors.New("admin repository must not be nil")
	}
	if sessions == nil {
		return nil, errors.New("admin session manager must not be nil")
	}
	return &Handler{
		repo:           repo,
		sessions:       sessions,
		syncer:         syncer,
		circuits:       circuits,
		upstreamClient: newDefaultUpstreamClient(),
	}, nil
}

// SetUpstreamHTTPClient overrides the HTTP client used to probe upstream /v1/models (primarily for tests).
func (h *Handler) SetUpstreamHTTPClient(client *http.Client) {
	if h == nil || client == nil {
		return
	}
	h.upstreamClient = client
}

func newDefaultUpstreamClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       60 * time.Second,
		},
	}
}

func (h *Handler) syncAfterWrite(c *gin.Context, reason string, resetChannelID *uuid.UUID) {
	if h.syncer == nil {
		return
	}
	h.syncer.SyncAfterMutation(c.Request.Context(), reason, resetChannelID)
}

func decodeJSONStrict(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxAdminBodyBytes+1))
	if err != nil {
		return errors.New("failed to read request body")
	}
	if len(raw) > maxAdminBodyBytes {
		return errors.New("request body exceeds maximum size")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func parseUUIDParam(c *gin.Context, name string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(c.Param(name))
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		writeError(c, http.StatusBadRequest, "bad_request", "invalid UUID parameter: "+name)
		return uuid.Nil, false
	}
	return id, true
}

func writeData(c *gin.Context, status int, data any) {
	c.JSON(status, Envelope[any]{Data: data})
}

func writeError(c *gin.Context, status int, code, message string) {
	c.JSON(status, ErrorEnvelope{
		Error: ErrorDetail{
			Code:    code,
			Message: message,
		},
	})
}

func writeStoreError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(c, http.StatusNotFound, "not_found", "resource not found")
	case errors.Is(err, store.ErrConflict):
		writeError(c, http.StatusConflict, "conflict", "resource already exists or conflicts with an existing record")
	case errors.Is(err, store.ErrInvalidReference):
		writeError(c, http.StatusBadRequest, "invalid_reference", "referenced resource does not exist")
	case errors.Is(err, store.ErrInvalidTransition):
		writeError(c, http.StatusConflict, "invalid_transition", err.Error())
	case errors.Is(err, store.ErrInvalidInput):
		writeError(c, http.StatusBadRequest, "bad_request", err.Error())
	default:
		writeError(c, http.StatusInternalServerError, "internal_error", "internal server error")
	}
}
