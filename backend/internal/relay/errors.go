package relay

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

const (
	ErrTypeInvalidRequest = "invalid_request_error"
	ErrTypeAuth           = "authentication_error"
	ErrTypePermission     = "permission_error"
	ErrTypeRateLimit      = "rate_limit_error"
	ErrTypeServer         = "server_error"
	ErrTypeUpstream       = "upstream_error"

	ErrCodeInvalidAPIKey     = "invalid_api_key"
	ErrCodeInvalidRequest    = "invalid_request"
	ErrCodeModelNotAllowed   = "model_not_allowed"
	ErrCodeModelNotFound     = "model_not_found"
	ErrCodeUnsupportedTool   = "unsupported_tool_type"
	ErrCodeStatefulRejected  = "stateful_responses_unsupported"
	ErrCodeQuotaExceeded     = "quota_exceeded"
	ErrCodeRateLimitExceeded = "rate_limit_exceeded"
	ErrCodeServiceUnavail    = "service_unavailable"
	ErrCodeServerDraining    = "server_draining"
	ErrCodeUpstreamError     = "upstream_error"
	ErrCodeUpstreamTimeout   = "upstream_timeout"
	ErrCodeRequestTooLarge   = "request_too_large"
	ErrCodeInternalError     = "internal_error"
)

// OpenAIErrorBody matches OpenAI's standard data-plane error payload structure.
type OpenAIErrorBody struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
}

// OpenAIErrorEnvelope wraps OpenAIErrorBody under the top-level "error" key.
type OpenAIErrorEnvelope struct {
	Error OpenAIErrorBody `json:"error"`
}

// GatewayError represents a classified HTTP/OpenAI error returned prior to writing SSE bytes.
type GatewayError struct {
	HTTPStatus    int
	Type          string
	Code          string
	Message       string
	Param         string
	RetryAfterSec int
	Err           error
}

func (e *GatewayError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("http %d (%s/%s): %s: %v", e.HTTPStatus, e.Type, e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("http %d (%s/%s): %s", e.HTTPStatus, e.Type, e.Code, e.Message)
}

func (e *GatewayError) Unwrap() error {
	return e.Err
}

// NewGatewayError constructs a GatewayError.
func NewGatewayError(status int, errType, code, message string) *GatewayError {
	return &GatewayError{
		HTTPStatus: status,
		Type:       errType,
		Code:       code,
		Message:    message,
	}
}

// NewOpenAIErrorEnvelope builds an OpenAIErrorEnvelope with optional param and code pointers.
func NewOpenAIErrorEnvelope(errType, code, param, message string) OpenAIErrorEnvelope {
	var paramPtr *string
	if param != "" {
		paramPtr = &param
	}
	var codePtr *string
	if code != "" {
		codePtr = &code
	}
	return OpenAIErrorEnvelope{
		Error: OpenAIErrorBody{
			Message: message,
			Type:    errType,
			Param:   paramPtr,
			Code:    codePtr,
		},
	}
}

// WriteOpenAIError writes an OpenAI-formatted JSON error response before headers are sent.
func WriteOpenAIError(w http.ResponseWriter, status int, errType, code, param, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(NewOpenAIErrorEnvelope(errType, code, param, message))
}

// WriteGatewayError writes a GatewayError as an OpenAI error payload, attaching Retry-After when positive.
func WriteGatewayError(w http.ResponseWriter, gwErr *GatewayError) {
	if gwErr == nil {
		return
	}
	if gwErr.RetryAfterSec > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(gwErr.RetryAfterSec))
	}
	WriteOpenAIError(w, gwErr.HTTPStatus, gwErr.Type, gwErr.Code, gwErr.Param, gwErr.Message)
}

// IsRetryableUpstreamStatus reports whether an upstream HTTP status code may trigger
// pre-first-byte failover in Step 4 (never retries deterministic 4xx client/auth errors).
func IsRetryableUpstreamStatus(status int) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	return status >= 500 && status <= 599
}

// IsUpstreamAuthStatus reports whether the upstream rejected the Channel credential or permission.
func IsUpstreamAuthStatus(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}
