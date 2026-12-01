package admission

import (
	"fmt"
	"net/http"
)

const (
	ErrCodeInvalidRequest    = "invalid_request"
	ErrCodeQuotaExceeded     = "quota_exceeded"
	ErrCodeRateLimitExceeded = "rate_limit_exceeded"
)

// RejectionError classifies an admission rejection (HTTP 400 or 429) without importing internal/relay.
type RejectionError struct {
	HTTPStatus    int
	Code          string
	Message       string
	RetryAfterSec int
}

func (e *RejectionError) Error() string {
	if e.RetryAfterSec > 0 {
		return fmt.Sprintf("admission rejected (%d %s, retry_after=%ds): %s", e.HTTPStatus, e.Code, e.RetryAfterSec, e.Message)
	}
	return fmt.Sprintf("admission rejected (%d %s): %s", e.HTTPStatus, e.Code, e.Message)
}

func newBadRequestError(code, msg string) *RejectionError {
	return &RejectionError{
		HTTPStatus: http.StatusBadRequest,
		Code:       code,
		Message:    msg,
	}
}

func newRateLimitError(code, msg string, retryAfterSec int) *RejectionError {
	if retryAfterSec < 1 {
		retryAfterSec = 1
	}
	return &RejectionError{
		HTTPStatus:    http.StatusTooManyRequests,
		Code:          code,
		Message:       msg,
		RetryAfterSec: retryAfterSec,
	}
}
