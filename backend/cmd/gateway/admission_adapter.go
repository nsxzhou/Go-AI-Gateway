package main

import (
	"context"
	"errors"
	"net/http"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/admission"
	"github.com/nsxzhou/go-ai-mcp-gateway/internal/relay"
)

// admissionAdapter bridges *admission.Controller to relay.AdmissionController
// without introducing a direct import cycle between internal/relay and internal/admission.
type admissionAdapter struct {
	ctrl *admission.Controller
}

func (a *admissionAdapter) Reserve(ctx context.Context, req relay.ReserveRequest) (relay.Lease, error) {
	lease, err := a.ctrl.Reserve(ctx, admission.ReserveRequest{
		Tenant:               req.Tenant,
		VirtualKey:           req.VirtualKey,
		EstimatedInputTokens: req.EstimatedInputTokens,
		MaxOutputTokens:      req.MaxOutputTokens,
	})
	if err != nil {
		var rej *admission.RejectionError
		if errors.As(err, &rej) {
			errType := relay.ErrTypeInvalidRequest
			if rej.HTTPStatus == http.StatusTooManyRequests {
				errType = relay.ErrTypeRateLimit
			}
			return relay.Lease{}, &relay.GatewayError{
				HTTPStatus:    rej.HTTPStatus,
				Type:          errType,
				Code:          rej.Code,
				Message:       rej.Message,
				RetryAfterSec: rej.RetryAfterSec,
				Err:           err,
			}
		}
		return relay.Lease{}, err
	}
	return relay.Lease{
		LeaseID:        lease.LeaseID,
		ReservedTokens: lease.ReservedTokens,
		Mode:           lease.Mode,
	}, nil
}

func (a *admissionAdapter) Commit(ctx context.Context, req relay.CommitRequest) error {
	return a.ctrl.Commit(ctx, admission.CommitRequest{
		LeaseID:           req.LeaseID,
		TenantID:          req.TenantID,
		TPMLimit:          req.TPMLimit,
		ActualTotalTokens: req.ActualTotalTokens,
	})
}
