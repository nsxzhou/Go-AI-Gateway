package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

const (
	// AdminSessionCookieName is the HttpOnly cookie carrying the signed Admin JWT.
	AdminSessionCookieName = "gw_admin_token"
	adminJWTIssuer         = "go-ai-mcp-gateway"
)

var (
	ErrInvalidAdminToken = errors.New("invalid or expired admin session token")
)

type adminIdentityCtxKey struct{}

// AdminIdentity represents an authenticated control-plane Admin User extracted from a verified JWT.
type AdminIdentity struct {
	UserID    uuid.UUID `json:"id"`
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expires_at"`
}

// WithAdminIdentity attaches ident to ctx.
func WithAdminIdentity(ctx context.Context, ident AdminIdentity) context.Context {
	return context.WithValue(ctx, adminIdentityCtxKey{}, ident)
}

// AdminIdentityFromContext extracts the authenticated AdminIdentity from ctx.
func AdminIdentityFromContext(ctx context.Context) (AdminIdentity, bool) {
	ident, ok := ctx.Value(adminIdentityCtxKey{}).(AdminIdentity)
	return ident, ok
}

type adminClaims struct {
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// AdminSessionManager signs and verifies HS256 JWT tokens for the single-admin control plane.
type AdminSessionManager struct {
	secret []byte
	ttl    time.Duration
	nowFn  func() time.Time
}

// NewAdminSessionManager constructs an AdminSessionManager validating secret length and TTL.
func NewAdminSessionManager(secret string, ttl time.Duration) (*AdminSessionManager, error) {
	trimmed := strings.TrimSpace(secret)
	if len(trimmed) < 16 {
		return nil, errors.New("jwt secret must be at least 16 characters")
	}
	if ttl <= 0 {
		return nil, errors.New("jwt ttl must be positive")
	}
	return &AdminSessionManager{
		secret: []byte(trimmed),
		ttl:    ttl,
		nowFn:  func() time.Time { return time.Now().UTC() },
	}, nil
}

// TTL returns the configured session lifetime.
func (m *AdminSessionManager) TTL() time.Duration {
	return m.ttl
}

// IssueToken mints an HS256 JWT for user and returns the token string and expiration timestamp.
func (m *AdminSessionManager) IssueToken(user domain.AdminUser) (string, time.Time, error) {
	if user.ID == uuid.Nil || strings.TrimSpace(user.Username) == "" {
		return "", time.Time{}, errors.New("admin user id and username are required")
	}
	now := m.nowFn()
	expiresAt := now.Add(m.ttl)
	claims := adminClaims{
		Username: user.Username,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    adminJWTIssuer,
			Subject:   user.ID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := tok.SignedString(m.secret)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("sign admin jwt: %w", err)
	}
	return signed, expiresAt, nil
}

// VerifyToken validates tokenString strictly under HS256 and returns the embedded AdminIdentity.
func (m *AdminSessionManager) VerifyToken(tokenString string) (AdminIdentity, error) {
	raw := strings.TrimSpace(tokenString)
	if raw == "" {
		return AdminIdentity{}, ErrInvalidAdminToken
	}

	var claims adminClaims
	parsed, err := jwt.ParseWithClaims(
		raw,
		&claims,
		func(*jwt.Token) (any, error) {
			return m.secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
		jwt.WithIssuer(adminJWTIssuer),
		jwt.WithTimeFunc(m.nowFn),
	)
	if err != nil || !parsed.Valid {
		return AdminIdentity{}, ErrInvalidAdminToken
	}
	uid, err := uuid.Parse(claims.Subject)
	if err != nil || uid == uuid.Nil || strings.TrimSpace(claims.Username) == "" {
		return AdminIdentity{}, ErrInvalidAdminToken
	}
	var exp time.Time
	if claims.ExpiresAt != nil {
		exp = claims.ExpiresAt.Time.UTC()
	}
	return AdminIdentity{
		UserID:    uid,
		Username:  claims.Username,
		ExpiresAt: exp,
	}, nil
}
