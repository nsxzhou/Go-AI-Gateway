package admin

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/auth"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/store"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type adminUserDTO struct {
	ID       uuid.UUID `json:"id"`
	Username string    `json:"username"`
}

type loginResponse struct {
	User      adminUserDTO `json:"user"`
	ExpiresAt time.Time    `json:"expires_at"`
}

// Login authenticates an Admin User with bcrypt and sets an HttpOnly SameSite=Lax JWT session cookie.
func (h *Handler) Login(c *gin.Context) {
	var req loginRequest
	if err := decodeJSONStrict(c.Request, &req); err != nil {
		writeError(c, http.StatusBadRequest, "bad_request", "invalid login payload")
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || req.Password == "" {
		writeError(c, http.StatusBadRequest, "bad_request", "username and password are required")
		return
	}

	user, err := h.repo.GetAdminUserByUsername(c.Request.Context(), username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(c, http.StatusUnauthorized, "unauthorized", "invalid username or password")
			return
		}
		writeStoreError(c, err)
		return
	}

	if !auth.VerifyPassword(user.PasswordHash, req.Password) {
		writeError(c, http.StatusUnauthorized, "unauthorized", "invalid username or password")
		return
	}

	token, expiresAt, err := h.sessions.IssueToken(user)
	if err != nil {
		writeError(c, http.StatusInternalServerError, "internal_error", "failed to issue session token")
		return
	}

	setSessionCookie(c, token, int(h.sessions.TTL().Seconds()))
	writeData(c, http.StatusOK, loginResponse{
		User: adminUserDTO{
			ID:       user.ID,
			Username: user.Username,
		},
		ExpiresAt: expiresAt,
	})
}

// Logout clears the HttpOnly Admin session cookie.
func (h *Handler) Logout(c *gin.Context) {
	setSessionCookie(c, "", -1)
	writeData(c, http.StatusOK, map[string]bool{"logged_out": true})
}

// Me returns the authenticated Admin User identity attached by AdminAuthMiddleware.
func (h *Handler) Me(c *gin.Context) {
	ident, ok := auth.AdminIdentityFromContext(c.Request.Context())
	if !ok {
		writeError(c, http.StatusUnauthorized, "unauthorized", "missing admin session")
		return
	}
	writeData(c, http.StatusOK, ident)
}

func setSessionCookie(c *gin.Context, value string, maxAgeSec int) {
	secure := c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(auth.AdminSessionCookieName, value, maxAgeSec, "/", "", secure, true)
}
