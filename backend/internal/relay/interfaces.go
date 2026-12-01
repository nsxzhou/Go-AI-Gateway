package relay

import (
	"context"

	"github.com/google/uuid"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

// UpstreamTarget represents one resolved Route + Channel destination for an outbound request.
type UpstreamTarget struct {
	Route         domain.Route
	ChannelID     uuid.UUID
	ChannelName   string
	BaseURL       string
	ProtocolMode  domain.ProtocolMode
	UpstreamModel string
	APIKey        string // memory-only decrypted key; never serialize or log
}

// RouteResolver resolves logical Models and ordered candidate Channels without exposing storage details.
type RouteResolver interface {
	ResolveModel(ctx context.Context, modelName string) (domain.Model, bool)
	PlanTargets(ctx context.Context, model domain.Model, endpoint string) ([]UpstreamTarget, error)
	ListAllowedModels(ctx context.Context, vk domain.VirtualKey) []domain.Model
}

// ReserveRequest describes a pre-execution token reservation request for Step 3 Admission.
type ReserveRequest struct {
	RequestID            string
	Tenant               domain.Tenant
	VirtualKey           domain.VirtualKey
	EstimatedInputTokens int32
	MaxOutputTokens      int32
}

// Lease represents an active token Reservation handle returned by AdmissionController.Reserve.
type Lease struct {
	LeaseID        string
	ReservedTokens int32
	Mode           string
}

// CommitRequest describes post-response token Settlement for an active Reservation.
type CommitRequest struct {
	LeaseID           string
	TenantID          uuid.UUID
	TPMLimit          int64
	ActualTotalTokens int32
}

// AdmissionController abstracts three-stage Quota Reservation and Settlement.
type AdmissionController interface {
	Reserve(ctx context.Context, req ReserveRequest) (Lease, error)
	Commit(ctx context.Context, req CommitRequest) error
}

// NoopAdmissionController is the Step 2 default stub used before Step 3 Redis Lua admission is wired.
type NoopAdmissionController struct{}

// Reserve admits all requests with a synthetic noop lease.
func (NoopAdmissionController) Reserve(_ context.Context, req ReserveRequest) (Lease, error) {
	return Lease{
		LeaseID:        "noop-" + req.RequestID,
		ReservedTokens: req.EstimatedInputTokens + req.MaxOutputTokens,
		Mode:           "noop",
	}, nil
}

// Commit is a no-op settlement in Step 2.
func (NoopAdmissionController) Commit(_ context.Context, _ CommitRequest) error {
	return nil
}

// LedgerRecorder abstracts non-blocking Ledger Entry persistence.
type LedgerRecorder interface {
	Record(ctx context.Context, entry domain.LedgerEntry)
}

// NoopLedgerRecorder drops entries in Step 2 until Step 3 async ledger worker is wired.
type NoopLedgerRecorder struct{}

// Record is a no-op in Step 2.
func (NoopLedgerRecorder) Record(_ context.Context, _ domain.LedgerEntry) {}

// TelemetryRecorder captures GenAI latency, token usage, upstream call duration, and active SSE streams.
type TelemetryRecorder interface {
	RecordStreamFirstToken(ctx context.Context, requestModel, responseModel, channel string, ttftSeconds float64)
	RecordStreamITL(ctx context.Context, requestModel, channel string, itlSeconds float64)
	RecordTokenUsage(ctx context.Context, requestModel, channel string, inputTokens, outputTokens int32)
	RecordUpstreamAttempt(ctx context.Context, requestModel, channel string, statusCode int, durationSeconds float64)
	IncActiveSSEStreams()
	DecActiveSSEStreams()
}

// NoopTelemetryRecorder is a zero-overhead no-op implementation used when telemetry is unconfigured.
type NoopTelemetryRecorder struct{}

func (NoopTelemetryRecorder) RecordStreamFirstToken(context.Context, string, string, string, float64) {
}
func (NoopTelemetryRecorder) RecordStreamITL(context.Context, string, string, float64) {}
func (NoopTelemetryRecorder) RecordTokenUsage(context.Context, string, string, int32, int32) {
}
func (NoopTelemetryRecorder) RecordUpstreamAttempt(context.Context, string, string, int, float64) {
}
func (NoopTelemetryRecorder) IncActiveSSEStreams() {}
func (NoopTelemetryRecorder) DecActiveSSEStreams() {}

// RequestMeta carries non-sensitive telemetry and access-log attributes populated by relay handlers.
type RequestMeta struct {
	TenantID       uuid.UUID
	VirtualKeyID   uuid.UUID
	Model          string
	ChannelID      uuid.UUID
	UpstreamModel  string
	AdmissionMode  string
	Stream         bool
	TTFTMs         int32
	DurationMs     int32
	InputTokens    int32
	OutputTokens   int32
	TotalTokens    int32
	UsageEstimated bool
	ErrorCode      string
}
